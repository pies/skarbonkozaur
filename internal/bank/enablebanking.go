// Package bank talks to banks: the Enable Banking open-banking API, and CSV exports from internet banking.
package bank

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"skarbonkozaur/internal/logic"
)

// Payment is one payment read from a bank's export or API. Spending is negative.
type Payment struct {
	Day          logic.Day
	Amount       int64
	Currency     string
	Counterparty string
	Description  string
	BankCategory string
	MCC          string
	Pending      bool
	// Reference is the bank's own id for the payment, when it gives one.
	Reference string
	// OtherAccount is the other side's account number.
	OtherAccount string
	// OwnParty is our own side's name (the debtor of money going out, the creditor of money coming in).
	OwnParty string
	// Raw is the bank's JSON for it, as it came (API only).
	Raw string
}

// Aspsp is a bank Enable Banking can connect to.
type Aspsp struct {
	Name               string   `json:"name"`
	Country            string   `json:"country"`
	MaxConsentSeconds  int64    `json:"maximum_consent_validity"`
	Logo               string   `json:"logo"`
	RequiredPsuHeaders []string `json:"required_psu_headers"`
}

// Account is an account as the bank describes it. Name is what to call it by default; the rest are the bank's own fields.
type Account struct {
	UID, IBAN, Name, Currency                string
	Owner, Product, Details, Usage, CashType string
	Raw                                      string
}

// Session is a login's accounts; Raw is the bank's whole reply.
type Session struct {
	ID, Aspsp, Country string
	ValidUntil         time.Time
	Accounts           []Account
	Raw                string
}

// App is our application as registered in the control panel. Until Active (own accounts linked there) no bank can be connected.
type App struct {
	Name         string   `json:"name"`
	Active       bool     `json:"active"`
	RedirectURLs []string `json:"redirect_urls"`
}

// Error is an error from the API: Code is its code ("EXPIRED_SESSION", "ASPSP_RATE_LIMIT_EXCEEDED"...).
type Error struct {
	HTTP    int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

// NeedsConsent: the bank no longer lets us in, the user has to connect again.
func (e *Error) NeedsConsent() bool {
	return e.Code == "EXPIRED_SESSION" || e.Code == "ACCESS_DENIED" && (e.HTTP == 401 || e.HTTP == 403) || e.HTTP == 401
}

// Client is the Enable Banking API (https://enablebanking.com/docs/api/reference/). Each call carries a short-lived token
// signed with the application's private key (RS256), whose certificate was registered with the application AppID.
type Client struct {
	AppID string
	Key   *rsa.PrivateKey
	HTTP  *http.Client
	Base  string

	mu sync.Mutex
	// psu: PSU headers ("Psu-Ip-Address", ...) for when the user asked for the fetch themselves. They tell the bank the user
	// is there, and banks don't count such fetches against the 4 a day they allow without the user. Sent to the account
	// endpoints only; when a bank turns them down, the call is made again without them, and they are dropped.
	psu map[string]string
}

func NewClient(appID string, key *rsa.PrivateKey, present bool) *Client {
	c := &Client{AppID: appID, Key: key, HTTP: &http.Client{Timeout: 120 * time.Second}, Base: "https://api.enablebanking.com"}
	if present {
		c.psu = PsuHeaders()
	}
	return c
}

// ParseKey reads the private key in a PEM file (PKCS#8, as the control panel's "generate in the browser" saves it, or PKCS#1).
func ParseKey(pemText []byte) (*rsa.PrivateKey, error) {
	for {
		var b *pem.Block
		b, pemText = pem.Decode(pemText)
		if b == nil {
			return nil, errors.New("no private key in the file")
		}
		switch b.Type {
		case "PRIVATE KEY":
			k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
			if err != nil {
				return nil, err
			}
			if r, ok := k.(*rsa.PrivateKey); ok {
				return r, nil
			}
			return nil, errors.New("the key is not an RSA key")
		case "RSA PRIVATE KEY":
			return x509.ParsePKCS1PrivateKey(b.Bytes)
		}
	}
}

var uuid = regexp.MustCompile(`(?i)\b[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\b`)

// AppIDIn is the application ID (a UUID) anywhere in text, such as a page address or a file name.
func AppIDIn(text string) string { return strings.ToLower(uuid.FindString(text)) }

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (c *Client) token(now time.Time) (string, error) {
	h, _ := json.Marshal(map[string]string{"typ": "JWT", "alg": "RS256", "kid": c.AppID})
	cl, _ := json.Marshal(map[string]any{"iss": "enablebanking.com", "aud": "api.enablebanking.com", "iat": now.Unix(), "exp": now.Unix() + 3600})
	in := b64(h) + "." + b64(cl)
	sum := sha256.Sum256([]byte(in))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.Key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return in + "." + b64(sig), nil
}

func (c *Client) call(method, path string, body any, out any) error {
	tok, err := c.token(time.Now())
	if err != nil {
		return err
	}
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.Base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.mu.Lock()
	present := map[string]string{}
	if strings.HasPrefix(path, "/accounts/") {
		for k, v := range c.psu {
			present[k] = v
		}
	}
	c.mu.Unlock()
	for k, v := range present {
		req.Header.Set(k, v)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	text, _ := io.ReadAll(res.Body)
	if res.StatusCode < 200 || res.StatusCode > 299 {
		var e struct {
			Error   string `json:"error"`
			Message string `json:"message"`
			Detail  any    `json:"detail"`
		}
		_ = json.Unmarshal(text, &e)
		if len(present) > 0 && strings.HasPrefix(e.Error, "PSU_HEADER") {
			c.mu.Lock()
			c.psu = nil
			c.mu.Unlock()
			return c.call(method, path, body, out)
		}
		msg := e.Message
		if e.Detail != nil {
			msg += fmt.Sprintf(": %v", e.Detail)
		}
		if msg == "" {
			msg = string(text)
			if len(msg) > 200 {
				msg = msg[:200]
			}
		}
		return &Error{res.StatusCode, e.Error, fmt.Sprintf("HTTP %d %s", res.StatusCode, msg)}
	}
	if out == nil || len(bytes.TrimSpace(text)) == 0 {
		return nil
	}
	if raw, ok := out.(*json.RawMessage); ok {
		*raw = append((*raw)[:0], text...)
		return nil
	}
	return json.Unmarshal(text, out)
}

func (c *Client) Application() (App, error) {
	var a App
	err := c.call("GET", "/application", nil, &a)
	return a, err
}

func (c *Client) Banks(country string) ([]Aspsp, error) {
	var r struct {
		Aspsps []Aspsp `json:"aspsps"`
	}
	err := c.call("GET", "/aspsps?country="+url.QueryEscape(country)+"&psu_type=personal", nil, &r)
	return r.Aspsps, err
}

// StartAuth starts connecting a bank; it returns the address where the user logs in to the bank.
func (c *Client) StartAuth(b Aspsp, redirectURL, state string) (string, error) {
	// Consent for as long as the bank allows, up to 180 days.
	seconds := int64(180 * 86400)
	if b.MaxConsentSeconds > 0 && b.MaxConsentSeconds < seconds {
		seconds = b.MaxConsentSeconds
	}
	until := time.Now().UTC().Add(time.Duration(seconds-600) * time.Second)
	body := map[string]any{
		"access":       map[string]any{"valid_until": until.Format("2006-01-02T15:04:05.000000-07:00"), "balances": true, "transactions": true},
		"aspsp":        map[string]string{"name": b.Name, "country": b.Country},
		"state":        state,
		"redirect_url": redirectURL,
		"psu_type":     "personal",
	}
	var r struct {
		URL string `json:"url"`
	}
	err := c.call("POST", "/auth", body, &r)
	return r.URL, err
}

// CreateSession finishes connecting with the code the bank sent back to the redirect address.
func (c *Client) CreateSession(code string) (Session, error) {
	var raw json.RawMessage
	if err := c.call("POST", "/sessions", map[string]string{"code": code}, &raw); err != nil {
		return Session{}, err
	}
	return ParseSession(raw)
}

func (c *Client) DeleteSession(id string) error { return c.call("DELETE", "/sessions/"+id, nil, nil) }

// Transactions gives payments since from (inclusive) to page, page by page as they arrive.
func (c *Client) Transactions(accountUID string, from logic.Day, page func([]Payment) error) error {
	key := ""
	for n := 0; n < 200; n++ {
		q := "date_from=" + from.String()
		if key != "" {
			q += "&continuation_key=" + url.QueryEscape(key)
		}
		var raw json.RawMessage
		if err := c.call("GET", "/accounts/"+accountUID+"/transactions?"+q, nil, &raw); err != nil {
			return err
		}
		ps, next, err := ParseTransactions(raw)
		if err != nil {
			return err
		}
		if err := page(ps); err != nil {
			return err
		}
		if key = next; key == "" {
			return nil
		}
	}
	return nil
}

// Details is what the bank says about an account (its product, whether it is private or a business's, ...).
func (c *Client) Details(accountUID string) (Account, error) {
	var raw json.RawMessage
	if err := c.call("GET", "/accounts/"+accountUID+"/details", nil, &raw); err != nil {
		return Account{}, err
	}
	var a jsonAccount
	if err := json.Unmarshal(raw, &a); err != nil {
		return Account{}, err
	}
	return a.account(string(raw)), nil
}

// Balance is the account's balance (the bank's "available" one if given, else the first), and the bank's whole reply.
func (c *Client) Balance(accountUID string) (amount int64, ok bool, raw string, err error) {
	var r json.RawMessage
	if err = c.call("GET", "/accounts/"+accountUID+"/balances", nil, &r); err != nil {
		return
	}
	var b struct {
		Balances []struct {
			Type   string `json:"balance_type"`
			Amount struct {
				Amount string `json:"amount"`
			} `json:"balance_amount"`
		} `json:"balances"`
	}
	raw = string(r)
	if json.Unmarshal(r, &b) != nil || len(b.Balances) == 0 {
		return
	}
	pick := b.Balances[0].Amount.Amount
outer:
	for _, t := range []string{"ITAV", "CLAV", "ITBD", "CLBD"} {
		for _, x := range b.Balances {
			if x.Type == t {
				pick = x.Amount.Amount
				break outer
			}
		}
	}
	amount, ok = logic.ParseMoney(pick)
	return
}

type jsonAccount struct {
	UID       string `json:"uid"`
	AccountID struct {
		IBAN string `json:"iban"`
	} `json:"account_id"`
	Name     string `json:"name"`
	Product  string `json:"product"`
	Details  string `json:"details"`
	Usage    string `json:"usage"`
	Type     string `json:"cash_account_type"`
	Currency string `json:"currency"`
}

func (a jsonAccount) account(raw string) Account {
	name := firstOf(a.Name, a.Product, a.Details)
	cur := a.Currency
	if cur == "" {
		cur = "PLN"
	}
	return Account{UID: a.UID, IBAN: a.AccountID.IBAN, Name: name, Currency: cur, Owner: a.Name, Product: a.Product, Details: a.Details, Usage: a.Usage, CashType: a.Type, Raw: raw}
}

func firstOf(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

func ParseSession(raw []byte) (Session, error) {
	var s struct {
		ID    string `json:"session_id"`
		Aspsp struct {
			Name    string `json:"name"`
			Country string `json:"country"`
		} `json:"aspsp"`
		Access struct {
			ValidUntil string `json:"valid_until"`
		} `json:"access"`
		Accounts []json.RawMessage `json:"accounts"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return Session{}, err
	}
	until, err := time.Parse(time.RFC3339Nano, s.Access.ValidUntil)
	if err != nil {
		until = time.Now().Add(90 * 24 * time.Hour)
	}
	out := Session{ID: s.ID, Aspsp: s.Aspsp.Name, Country: s.Aspsp.Country, ValidUntil: until, Raw: string(raw)}
	for _, r := range s.Accounts {
		var a jsonAccount
		if err := json.Unmarshal(r, &a); err != nil {
			return Session{}, err
		}
		out.Accounts = append(out.Accounts, a.account(string(r)))
	}
	return out, nil
}

type party struct {
	Name string `json:"name"`
}

type accountRef struct {
	IBAN  string `json:"iban"`
	Other struct {
		Identification string `json:"identification"`
	} `json:"other"`
}

func (a *accountRef) number() string {
	if a == nil {
		return ""
	}
	return firstOf(a.IBAN, a.Other.Identification)
}

// ParseTransactions reads a page of payments, and the key to the next page ("" for the last).
func ParseTransactions(raw []byte) ([]Payment, string, error) {
	var page struct {
		Transactions []json.RawMessage `json:"transactions"`
		Next         *string           `json:"continuation_key"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, "", err
	}
	var out []Payment
	for _, r := range page.Transactions {
		var t struct {
			Status string `json:"status"`
			Amount *struct {
				Amount   string `json:"amount"`
				Currency string `json:"currency"`
			} `json:"transaction_amount"`
			Indicator       string      `json:"credit_debit_indicator"`
			BookingDate     string      `json:"booking_date"`
			TransactionDate string      `json:"transaction_date"`
			ValueDate       string      `json:"value_date"`
			Creditor        *party      `json:"creditor"`
			Debtor          *party      `json:"debtor"`
			CreditorAccount *accountRef `json:"creditor_account"`
			DebtorAccount   *accountRef `json:"debtor_account"`
			Remittance      []*string   `json:"remittance_information"`
			Code            *struct {
				Description string `json:"description"`
			} `json:"bank_transaction_code"`
			Note      string `json:"note"`
			MCC       string `json:"merchant_category_code"`
			Reference string `json:"entry_reference"`
		}
		if err := json.Unmarshal(r, &t); err != nil {
			return nil, "", err
		}
		if t.Status == "RJCT" || t.Status == "CNCL" || t.Amount == nil {
			continue
		}
		v, ok := logic.ParseMoney(t.Amount.Amount)
		if !ok {
			continue
		}
		var day logic.Day
		found := false
		for _, d := range []string{t.BookingDate, t.TransactionDate, t.ValueDate} {
			if len(d) >= 10 {
				if day, found = logic.ParseDay(d[:10]); found {
					break
				}
			}
		}
		if !found {
			continue
		}
		debit := t.Indicator == "DBIT"
		if v < 0 {
			v = -v
		}
		other, own, otherAcc := t.Debtor, t.Creditor, t.DebtorAccount
		if debit {
			v = -v
			other, own, otherAcc = t.Creditor, t.Debtor, t.CreditorAccount
		}
		var parts []string
		for _, s := range t.Remittance {
			if s != nil && *s != "" {
				parts = append(parts, *s)
			}
		}
		desc := []string{strings.Join(parts, " ")}
		if t.Code != nil {
			desc = append(desc, t.Code.Description)
		}
		desc = append(desc, t.Note)
		var kept []string
		for _, d := range desc {
			if strings.TrimSpace(d) != "" {
				kept = append(kept, d)
			}
		}
		cur := t.Amount.Currency
		if cur == "" {
			cur = "PLN"
		}
		p := Payment{Day: day, Amount: v, Currency: cur, Description: strings.TrimSpace(strings.Join(kept, " ")), MCC: t.MCC,
			Pending: t.Status == "PDNG" || t.Status == "HOLD", Reference: t.Reference, OtherAccount: otherAcc.number(), Raw: string(r)}
		if other != nil {
			p.Counterparty = strings.TrimSpace(other.Name)
		}
		if own != nil {
			p.OwnParty = strings.TrimSpace(own.Name)
		}
		out = append(out, p)
	}
	next := ""
	if page.Next != nil {
		next = *page.Next
	}
	return out, next, nil
}

// PsuHeaders are the PSU headers for a fetch the user started, from this computer: its address as near as it knows (a
// global IPv6 address, else a public IPv4 one, else its IPv4 address on the local network) and what it accepts.
func PsuHeaders() map[string]string {
	ip := deviceIP()
	if ip == "" {
		return nil
	}
	return map[string]string{
		"Psu-Ip-Address": ip, "Psu-User-Agent": "Mozilla/5.0 (X11; Linux x86_64) Skarbonkozaur", "Psu-Accept": "application/json",
		"Psu-Accept-Charset": "utf-8", "Psu-Accept-Encoding": "gzip", "Psu-Accept-Language": "pl-PL,pl;q=0.9,en;q=0.8",
	}
}

func deviceIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	var v6, public4, local4 string
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.IsLoopback() || n.IP.IsLinkLocalUnicast() {
			continue
		}
		ip := n.IP
		switch {
		case ip.To4() == nil && ip.IsGlobalUnicast() && !ip.IsPrivate():
			if v6 == "" {
				v6 = ip.String()
			}
		case ip.To4() != nil && !ip.IsPrivate():
			if public4 == "" {
				public4 = ip.String()
			}
		case ip.To4() != nil:
			if local4 == "" {
				local4 = ip.String()
			}
		}
	}
	return firstOf(v6, public4, local4)
}
