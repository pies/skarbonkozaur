package receipt

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"skarbonkozaur/internal/logic"
)

// The shops whose apps keep e-receipts. None has a public API: these are the calls their own apps make, as found by
// open-source clients (Lidl: github.com/Andre0512/lidl-plus and zsobix/lidlplus-api; Biedronka: Rei-x/biedronka-client;
// Allegro: uded/ha-parcels-allegro). They can change without notice.

// App is a shop's app.
type App string

const (
	Lidl      App = "LIDL"
	Biedronka App = "BIEDRONKA"
	Allegro   App = "ALLEGRO"
	Leclerc   App = "LECLERC"
	Kaufland  App = "KAUFLAND"
)

// Apps are all of them, in the order they are shown.
var Apps = []App{Lidl, Biedronka, Kaufland, Leclerc, Allegro}

// Shop is the shop's name.
func (a App) Shop() string {
	return map[App]string{Lidl: "Lidl", Biedronka: "Biedronka", Allegro: "Allegro", Leclerc: "E.Leclerc", Kaufland: "Kaufland"}[a]
}

// Account is an account in a shop's app: each of a household's two people can have their own. Receipt ids are the
// shop's, so one both accounts list is the same receipt.
type Account struct {
	App    App
	Second bool
}

// ID is what its login is saved under: "LIDL", "LIDL2".
func (a Account) ID() string {
	if a.Second {
		return string(a.App) + "2"
	}
	return string(a.App)
}

func (a Account) Label() string {
	if a.Second {
		return a.App.Shop() + " 2"
	}
	return a.App.Shop()
}

// AccountOf is the account with that ID.
func AccountOf(id string) (Account, bool) {
	for _, a := range Accounts {
		if a.ID() == id {
			return a, true
		}
	}
	return Account{}, false
}

// Accounts are every shop's two.
var Accounts = func() []Account {
	var out []Account
	for _, a := range Apps {
		out = append(out, Account{a, false}, Account{a, true})
	}
	return out
}()

// Tokens are a login.
type Tokens struct {
	Access, Refresh string
	Expires         time.Time
}

// Listed is a receipt as a list gives it: its id and, when given, its day and total.
type Listed struct {
	ID    string
	Day   logic.Day // 0: not given
	Total int64     // -1: not given
}

// Page is a page of a list of receipts.
type Page struct {
	Receipts []Listed
	More     bool
}

// ShopReceipt is a receipt from a shop's app. Raw is the data as received, kept to read again.
type ShopReceipt struct {
	ID, Shop string
	Day      logic.Day
	Total    int64
	Lines    []Line
	Raw      string
}

// ShopError is an error from a shop. HTTP 401 or 403: log in again.
type ShopError struct {
	HTTP    int
	Message string
}

func (e *ShopError) Error() string { return e.Message }

// NeedsLogin says if the error asks to log in again.
func NeedsLogin(err error) bool {
	var e *ShopError
	return errors.As(err, &e) && (e.HTTP == 401 || e.HTTP == 403)
}

// Sender sends a request; tests give their own.
type Sender func(method, url string, headers map[string]string, body string) (int, string, error)

// Web sends over the internet.
func Web(client *http.Client) Sender {
	return func(method, u string, headers map[string]string, body string) (int, string, error) {
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, u, r)
		if err != nil {
			return 0, "", err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := client.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer res.Body.Close()
		b, err := io.ReadAll(io.LimitReader(res.Body, 20<<20))
		return res.StatusCode, string(b), err
	}
}

// Client talks to one shop.
type Client interface {
	// Redirect is the address the login page sends its code to (meant for the shop's app); "" if it has none.
	Redirect() string
	// LoginURL is the login page, for a code challenge (PKCE).
	LoginURL(challenge string) string
	// Login finishes logging in with what came back: the redirect's address, or a session cookie.
	Login(reply, verifier string) (Tokens, error)
	Refresh(refresh string) (Tokens, error)
	List(token string, page int) (Page, error)
	// Archive is the older receipts when the shop keeps them apart; nil, nil when it doesn't.
	Archive(token string, page int) (*Page, error)
	Receipt(token string, l Listed) (ShopReceipt, error)
}

// FormLogin is a shop signed in to with a card number and password.
type FormLogin interface {
	LoginForm(login, password string) (Tokens, error)
}

// Cookie is a shop without a login for apps: the user signs in on its website, and its session cookie is kept.
type Cookie interface {
	Cookie() (site, name string)
}

// ClientOf is the client of a shop's app. Leclerc needs its app's certificate (see LeclercTLS).
func ClientOf(app App, send Sender) Client {
	switch app {
	case Lidl:
		return &lidl{send}
	case Biedronka:
		return &biedronka{send}
	case Allegro:
		return &allegro{send: send, groups: map[string]string{}}
	case Leclerc:
		return &leclerc{send}
	default:
		return &kaufland{send: send, stored: map[string]string{}}
	}
}

// ParseAgain reads a saved receipt's raw data again; id is the one it was saved with ("lidl:123").
func ParseAgain(id string, l Listed, raw string) (ShopReceipt, error) {
	switch strings.SplitN(id, ":", 2)[0] {
	case "lidl":
		return parseLidl(l, raw)
	case "allegro":
		return parseAllegro(l, raw)
	case "leclerc":
		return parseLeclerc(l, raw)
	case "kaufland":
		return parseKaufland(l, raw)
	}
	return parseBiedronka(l, raw)
}

func call(send Sender, method, u string, headers map[string]string, body string) (string, error) {
	code, text, err := send(method, u, headers, body)
	if err != nil {
		return "", err
	}
	if code < 200 || code > 299 {
		if len(text) > 200 {
			text = text[:200]
		}
		return "", &ShopError{code, fmt.Sprintf("HTTP %d %s", code, text)}
	}
	return text, nil
}

func form(kv ...string) string {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return v.Encode()
}

func tokens(text string, now time.Time) (Tokens, error) {
	o, err := object(text)
	if err != nil {
		return Tokens{}, err
	}
	access := str(o, "access_token")
	if access == "" {
		return Tokens{}, &ShopError{0, "no access token in the answer"}
	}
	expires := int64(300)
	if n, ok := o["expires_in"].(json.Number); ok {
		if v, err := n.Int64(); err == nil {
			expires = v
		}
	}
	return Tokens{access, str(o, "refresh_token"), now.Add(time.Duration(expires) * time.Second)}, nil
}

// Challenge is PKCE's (RFC 7636) challenge for a verifier.
func Challenge(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// UserOf is whose account an access token (a JWT) is for; "" when it doesn't say.
func UserOf(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return ""
	}
	var o struct{ Sub string }
	if json.Unmarshal(b, &o) != nil {
		return ""
	}
	return o.Sub
}

// CodeFrom is the code in a login's redirect address, or the error the login page sent.
func CodeFrom(redirect string) (string, error) {
	q := ""
	if i := strings.IndexByte(redirect, '?'); i >= 0 {
		q = redirect[i+1:]
	}
	if i := strings.IndexByte(q, '#'); i >= 0 {
		q = q[:i]
	}
	v, _ := url.ParseQuery(q)
	if e := v.Get("error"); e != "" {
		if d := v.Get("error_description"); d != "" {
			e = d
		}
		return "", &ShopError{0, e}
	}
	if c := v.Get("code"); c != "" {
		return c, nil
	}
	return "", &ShopError{0, "no login code in the reply"}
}

// JSON as maps, with numbers kept as written (a whole number can be grosze).
func decode(text string) (any, error) {
	d := json.NewDecoder(strings.NewReader(text))
	d.UseNumber()
	var v any
	err := d.Decode(&v)
	return v, err
}

func object(text string) (map[string]any, error) {
	v, err := decode(text)
	if err != nil {
		return nil, err
	}
	o, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("not a JSON object")
	}
	return o, nil
}

func objects(v any) []map[string]any {
	a, _ := v.([]any)
	var out []map[string]any
	for _, x := range a {
		if o, ok := x.(map[string]any); ok {
			out = append(out, o)
		}
	}
	return out
}

func str(o map[string]any, k string) string {
	switch v := o[k].(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	}
	return ""
}

func whole(n json.Number) bool { return !strings.ContainsAny(n.String(), ".eE") }

// Money is an amount in a shop's JSON: "3,49" or "3.49" strings, or numbers. Whole numbers are złoty unless grosze.
func Money(v any, grosze bool) (int64, bool) {
	switch x := v.(type) {
	case string:
		return logic.ParseMoney(x)
	case json.Number:
		if whole(x) {
			n, err := x.Int64()
			if err != nil {
				return 0, false
			}
			if grosze {
				return n, true
			}
			return n * 100, true
		}
		f, err := x.Float64()
		if err != nil {
			return 0, false
		}
		return int64(math.Round(f * 100)), true
	}
	return 0, false
}

func dayOf(s string) logic.Day {
	if len(s) < 10 {
		return 0
	}
	t, err := time.Parse("2006-01-02", s[:10])
	if err != nil {
		return 0
	}
	return logic.DayOf(t)
}

func or(d, e logic.Day) logic.Day {
	if d != 0 {
		return d
	}
	if e != 0 {
		return e
	}
	return logic.Today()
}

var paidOther = regexp.MustCompile(`(?i)cash|voucher|coupon`)

// PaidFromAccount is what a shop's receipt says was paid by card or BLIK: without cash and vouchers, which the bank
// doesn't see. False when it doesn't say.
func PaidFromAccount(raw string) (int64, bool) {
	if !strings.HasPrefix(raw, "{") {
		return 0, false
	}
	o, err := object(raw)
	if err != nil {
		return 0, false
	}
	ps := objects(o["payments"])
	if len(ps) == 0 {
		return 0, false
	}
	var sum int64
	for _, p := range ps {
		if paidOther.MatchString(str(p, "payment_type") + str(p, "type")) {
			continue
		}
		a, ok := p["value"]
		if !ok {
			a = p["amount"]
		}
		m, ok := Money(a, false)
		if !ok {
			return 0, false
		}
		sum += m
	}
	return sum, true
}

var (
	breaks   = regexp.MustCompile(`(?i)<br\s*/?>|</(p|div|tr|li|h\d)>`)
	cells    = regexp.MustCompile(`(?i)</t[dh]>`)
	tags     = regexp.MustCompile(`<[^>]+>`)
	entityRe = regexp.MustCompile(`&(#x[0-9a-fA-F]+|#\d+|[a-zA-Z]+);`)
	blanks   = regexp.MustCompile("[ \t ]+")
	htmlTag  = regexp.MustCompile(`<\w+[^>]*>`)
)

var entities = map[string]string{"nbsp": " ", "amp": "&", "lt": "<", "gt": ">", "quot": `"`, "apos": "'", "oacute": "ó",
	"Oacute": "Ó", "aacute": "á", "eacute": "é", "iacute": "í", "uacute": "ú", "auml": "ä", "ouml": "ö", "uuml": "ü",
	"Auml": "Ä", "Ouml": "Ö", "Uuml": "Ü", "szlig": "ß", "ccedil": "ç", "ntilde": "ñ", "deg": "°", "euro": "€",
	"times": "×", "middot": "·"}

// HTMLRows are a page's text, as rows.
func HTMLRows(html string) []string {
	s := breaks.ReplaceAllString(html, "\n")
	s = cells.ReplaceAllString(s, "  ")
	s = tags.ReplaceAllString(s, "")
	s = entityRe.ReplaceAllStringFunc(s, func(m string) string {
		ref := m[1 : len(m)-1]
		switch {
		case strings.HasPrefix(ref, "#x"):
			if n, err := strconv.ParseInt(ref[2:], 16, 32); err == nil {
				return string(rune(n))
			}
		case strings.HasPrefix(ref, "#"):
			if n, err := strconv.Atoi(ref[1:]); err == nil {
				return string(rune(n))
			}
		default:
			if e, ok := entities[ref]; ok {
				return e
			}
		}
		return m
	})
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(blanks.ReplaceAllString(l, " ")); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// findHTML is the first long string holding HTML, anywhere in v.
func findHTML(v any) string {
	switch x := v.(type) {
	case string:
		if len(x) > 100 && htmlTag.MatchString(x) {
			return x
		}
	case map[string]any:
		for _, k := range sortedKeys(x) {
			if h := findHTML(x[k]); h != "" {
				return h
			}
		}
	case []any:
		for _, y := range x {
			if h := findHTML(y); h != "" {
				return h
			}
		}
	}
	return ""
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

func sum(ls []Line) int64 {
	var s int64
	for _, l := range ls {
		s += l.Amount
	}
	return s
}

// ---- Lidl Plus: login at accounts.lidl.com, receipts at tickets.lidlplus.com.

type lidl struct{ send Sender }

const lidlAPI = "https://tickets.lidlplus.com/api"

var lidlAuth = "Basic " + base64.StdEncoding.EncodeToString([]byte("LidlPlusNativeClient:secret"))

func (c *lidl) Redirect() string { return "com.lidlplus.app://callback" }

func (c *lidl) LoginURL(challenge string) string {
	return "https://accounts.lidl.com/connect/authorize?" + form("client_id", "LidlPlusNativeClient", "response_type", "code",
		"scope", "openid profile offline_access lpprofile lpapis", "redirect_uri", c.Redirect(), "code_challenge", challenge,
		"code_challenge_method", "S256", "Country", "PL", "language", "pl-PL")
}

func (c *lidl) token(body string) (Tokens, error) {
	now := time.Now()
	t, err := call(c.send, "POST", "https://accounts.lidl.com/connect/token",
		map[string]string{"Authorization": lidlAuth, "Content-Type": "application/x-www-form-urlencoded"}, body)
	if err != nil {
		return Tokens{}, err
	}
	return tokens(t, now)
}

func (c *lidl) Login(reply, verifier string) (Tokens, error) {
	code, err := CodeFrom(reply)
	if err != nil {
		return Tokens{}, err
	}
	return c.token(form("grant_type", "authorization_code", "code", code, "redirect_uri", c.Redirect(), "code_verifier", verifier))
}

func (c *lidl) Refresh(r string) (Tokens, error) {
	return c.token(form("grant_type", "refresh_token", "refresh_token", r))
}

func (c *lidl) headers(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token, "App-Version": "16.43.4", "Operating-System": "Android",
		"App": "com.lidl.eci.lidlplus", "Accept-Language": "pl", "User-Agent": "okhttp/5.4.0", "Accept": "application/json"}
}

func (c *lidl) List(token string, page int) (Page, error) {
	t, err := call(c.send, "GET", fmt.Sprintf("%s/v2/PL/tickets?pageNumber=%d&onlyFavorite=false", lidlAPI, page), c.headers(token), "")
	if err != nil {
		return Page{}, err
	}
	o, err := object(t)
	if err != nil {
		return Page{}, err
	}
	tickets := objects(o["tickets"])
	size, total := len(tickets), 0
	if n, err := strconv.Atoi(str(o, "size")); err == nil {
		size = n
	}
	if n, err := strconv.Atoi(str(o, "totalCount")); err == nil {
		total = n
	}
	var p Page
	for _, x := range tickets {
		l := Listed{ID: str(x, "id"), Day: dayOf(str(x, "date")), Total: -1}
		if m, ok := Money(x["totalAmount"], false); ok {
			l.Total = m
		}
		p.Receipts = append(p.Receipts, l)
	}
	p.More = page*max(size, 1) < total
	return p, nil
}

func (c *lidl) Archive(string, int) (*Page, error) { return nil, nil }

func (c *lidl) Receipt(token string, l Listed) (ShopReceipt, error) {
	// Newer apps use v3; v2 before.
	t, err := call(c.send, "GET", lidlAPI+"/v3/PL/tickets/"+l.ID, c.headers(token), "")
	var e *ShopError
	if errors.As(err, &e) && (e.HTTP == 404 || e.HTTP == 400) {
		t, err = call(c.send, "GET", lidlAPI+"/v2/PL/tickets/"+l.ID, c.headers(token), "")
	}
	if err != nil {
		return ShopReceipt{}, err
	}
	return parseLidl(l, t)
}

func parseLidl(l Listed, text string) (ShopReceipt, error) {
	o, err := object(text)
	if err != nil {
		return ShopReceipt{}, err
	}
	r := ShopReceipt{ID: "lidl:" + l.ID, Shop: "Lidl", Day: or(dayOf(str(o, "date")), l.Day), Total: l.Total, Raw: text}
	if m, ok := Money(o["totalAmount"], false); ok {
		r.Total = m
	}
	var deposits int64
	for _, i := range objects(o["itemsLine"]) {
		name := str(i, "name")
		if name == "" {
			name = str(i, "description")
		}
		a, ok := Money(i["originalAmount"], false)
		if !ok {
			a, ok = Money(i["amount"], false)
		}
		if !ok {
			continue
		}
		for _, d := range objects(i["discounts"]) {
			if m, ok := Money(d["amount"], false); ok {
				a -= abs(m)
			}
		}
		r.Lines = append(r.Lines, Line{strings.TrimSpace(name), a})
		// Bottle deposits are attached to the drinks: a line of their own.
		if d, ok := i["deposit"].(map[string]any); ok {
			if m, ok := Money(d["amount"], false); ok {
				deposits += m
			}
		}
	}
	if deposits != 0 {
		r.Lines = append(r.Lines, Line{"Kaucja", deposits})
	}
	if len(r.Lines) > 0 {
		if r.Total < 0 {
			r.Total = sum(r.Lines)
		}
		return r, nil
	}
	// Newer receipts come as the printed receipt in HTML: read like a photo's text.
	if h := findHTML(o); h != "" {
		p := Parse(HTMLRows(h))
		r.Lines = p.Lines
		if p.Day != 0 && dayOf(str(o, "date")) == 0 {
			r.Day = p.Day
		}
		if r.Total < 0 {
			r.Total = p.Total
		}
	}
	r.Total = max(r.Total, 0)
	return r, nil
}

// ---- Moja Biedronka: login (phone number and SMS code) at konto.biedronka.pl, data at api.prod.biedronka.cloud.

type biedronka struct{ send Sender }

const (
	biedronkaToken = "https://konto.biedronka.pl/realms/loyalty/protocol/openid-connect/token"
	biedronkaAPI   = "https://api.prod.biedronka.cloud/api/v1"
)

func (c *biedronka) Redirect() string { return "app://cma20.biedronka.pl" }

// The known working client sends no PKCE challenge, so none is sent here either.
func (c *biedronka) LoginURL(string) string {
	return "https://konto.biedronka.pl/realms/loyalty/protocol/openid-connect/auth?" + form("response_type", "code",
		"client_id", "cma20", "redirect_uri", c.Redirect(), "ui_locales", "pl")
}

func (c *biedronka) token(body string) (Tokens, error) {
	now := time.Now()
	t, err := call(c.send, "POST", biedronkaToken, map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, body)
	if err != nil {
		return Tokens{}, err
	}
	return tokens(t, now)
}

func (c *biedronka) Login(reply, _ string) (Tokens, error) {
	code, err := CodeFrom(reply)
	if err != nil {
		return Tokens{}, err
	}
	return c.token(form("grant_type", "authorization_code", "client_id", "cma20", "redirect_uri", c.Redirect(), "code", code))
}

func (c *biedronka) Refresh(r string) (Tokens, error) {
	return c.token(form("grant_type", "refresh_token", "refresh_token", r, "client_id", "cma20", "redirect_uri", c.Redirect(),
		"scope", "email profile forcom-loyalty"))
}

func (c *biedronka) headers(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token, "User-Agent": "okhttp/4.12.0", "Accept-Language": "pl-PL",
		"Accept": "application/json"}
}

// Only the last weeks; before that, the archive.
func (c *biedronka) List(token string, page int) (Page, error) {
	return c.page(fmt.Sprintf("%s/transactions/?page=%d", biedronkaAPI, page), token)
}

func (c *biedronka) Archive(token string, page int) (*Page, error) {
	p, err := c.page(fmt.Sprintf("%s/transactions/archived/?page=%d", biedronkaAPI, page), token)
	return &p, err
}

func (c *biedronka) page(u, token string) (Page, error) {
	t, err := call(c.send, "GET", u, c.headers(token), "")
	if err != nil {
		return Page{}, err
	}
	o, err := object(t)
	if err != nil {
		return Page{}, err
	}
	var p Page
	for _, x := range objects(o["transactions"]) {
		p.Receipts = append(p.Receipts, Listed{ID: str(x, "id"), Day: dayOf(str(x, "date")), Total: -1})
	}
	next, has := o["next_page"]
	p.More = has && next != nil
	return p, nil
}

func (c *biedronka) Receipt(token string, l Listed) (ShopReceipt, error) {
	t, err := call(c.send, "GET", biedronkaAPI+"/transactions/"+l.ID+"/", c.headers(token), "")
	if err != nil {
		return ShopReceipt{}, err
	}
	return parseBiedronka(l, t)
}

func parseBiedronka(l Listed, text string) (ShopReceipt, error) {
	o, err := object(text)
	if err != nil {
		return ShopReceipt{}, err
	}
	items := objects(o["items"])
	// Prices are złoty with decimals or whole grosze: whole numbers everywhere means grosze.
	var nums []json.Number
	for _, v := range append([]any{o["total_price"]}, func() []any {
		var a []any
		for _, i := range items {
			a = append(a, i["total_price"], i["unit_price"])
		}
		return a
	}()...) {
		if n, ok := v.(json.Number); ok {
			nums = append(nums, n)
		}
	}
	grosze := len(nums) > 0
	for _, n := range nums {
		if !whole(n) {
			grosze = false
		}
	}
	r := ShopReceipt{ID: "biedronka:" + l.ID, Shop: "Biedronka", Day: or(dayOf(str(o, "date")), l.Day), Raw: text}
	for _, i := range items {
		a, ok := Money(i["total_price"], grosze)
		if !ok {
			if a, ok = Money(i["total_price_without_discount"], grosze); ok {
				if d, ok := Money(i["total_discount"], grosze); ok {
					a -= abs(d)
				}
			}
		}
		if ok {
			r.Lines = append(r.Lines, Line{strings.TrimSpace(str(i, "name")), a})
		}
	}
	if t, ok := Money(o["total_price"], grosze); ok {
		r.Total = t
	} else {
		r.Total = sum(r.Lines)
	}
	return r, nil
}

// ---- Allegro has no login or API for buyers, so this is its website's own: the user signs in on allegro.pl and its
// session cookie is kept. A "receipt" is everything bought in one go, also from several sellers.

type allegro struct {
	send   Sender
	groups map[string]string // the list has everything: nothing more is asked for each purchase
}

const allegroPage = 25

func (c *allegro) Redirect() string                   { return "" }
func (c *allegro) LoginURL(string) string             { return "https://allegro.pl/moje-allegro/zakupy/kupione" }
func (c *allegro) Cookie() (string, string)           { return "allegro.pl", "QXLSESSID" }
func (c *allegro) Archive(string, int) (*Page, error) { return nil, nil }

func (c *allegro) Login(reply, _ string) (Tokens, error) {
	// A visitor who isn't signed in has the cookie too.
	if _, err := c.List(reply, 1); err != nil {
		return Tokens{}, err
	}
	return Tokens{Access: reply, Expires: time.Now().AddDate(10, 0, 0)}, nil
}

func (c *allegro) Refresh(string) (Tokens, error) {
	return Tokens{}, &ShopError{401, "Allegro: zaloguj się ponownie"}
}

func (c *allegro) List(token string, page int) (Page, error) {
	t, err := call(c.send, "GET", fmt.Sprintf("https://api.allegro.pl/myorder-api/myorders?limit=%d&offset=%d", allegroPage, (page-1)*allegroPage),
		map[string]string{"Cookie": "QXLSESSID=" + token, "Referer": "https://allegro.pl/", "Accept": "application/vnd.allegro.public.v3+json"}, "")
	if err != nil {
		return Page{}, err
	}
	// Signed out, it answers with the login page, or as to a guest.
	o, err := object(t)
	if err != nil || (str(o, "viewMode") != "" && str(o, "viewMode") != "REGISTERED") {
		return Page{}, &ShopError{401, "Allegro: zaloguj się ponownie"}
	}
	all, ok := o["orderGroups"].([]any)
	if !ok {
		return Page{}, &ShopError{0, "Allegro: no list of purchases in the answer"}
	}
	var p Page
	fresh := 0
	for _, g := range objects(all) {
		orders := allegroOrders(g)
		id := str(g, "groupId")
		if id == "" && len(orders) > 0 {
			id = str(orders[0], "id")
		}
		if len(orders) == 0 || id == "" {
			continue
		}
		var d logic.Day
		for _, x := range orders {
			if d = dayOf(str(x, "orderDate")); d != 0 {
				break
			}
		}
		p.Receipts = append(p.Receipts, Listed{ID: id, Day: d, Total: -1})
		b, _ := json.Marshal(g)
		if _, seen := c.groups[id]; !seen {
			fresh++
		}
		c.groups[id] = string(b)
	}
	// The same page again means there are no more.
	p.More = len(all) >= allegroPage && fresh > 0
	return p, nil
}

func (c *allegro) Receipt(_ string, l Listed) (ShopReceipt, error) {
	g, ok := c.groups[l.ID]
	if !ok {
		return ShopReceipt{}, &ShopError{404, "Allegro: no such purchase"}
	}
	return parseAllegro(l, g)
}

// allegroOrders are a purchase's orders, one for each seller, without the cancelled ones.
func allegroOrders(g map[string]any) []map[string]any {
	var out []map[string]any
	for _, o := range objects(g["myorders"]) {
		if b, _ := o["cancelled"].(bool); b {
			continue
		}
		if s, ok := o["status"].(map[string]any); ok {
			if p, ok := s["primary"].(map[string]any); ok && str(p, "status") == "ORDER_CANCELLED" {
				continue
			}
		}
		out = append(out, o)
	}
	return out
}

// allegroPrice is {"amount":"12.34","currency":"PLN"}, or the amount alone, in the first of names there is.
func allegroPrice(o map[string]any, names ...string) (int64, bool) {
	for _, n := range names {
		v := o[n]
		if m, ok := v.(map[string]any); ok {
			v = m["amount"]
		}
		if a, ok := Money(v, false); ok {
			return a, true
		}
	}
	return 0, false
}

func parseAllegro(l Listed, text string) (ShopReceipt, error) {
	g, err := object(text)
	if err != nil {
		return ShopReceipt{}, err
	}
	orders := allegroOrders(g)
	r := ShopReceipt{ID: "allegro:" + l.ID, Shop: "Allegro", Raw: text}
	var d logic.Day
	for _, o := range orders {
		if d == 0 {
			d = dayOf(str(o, "orderDate"))
		}
		var offers []Line
		for _, f := range objects(o["offers"]) {
			n := int64(1)
			if q, err := strconv.Atoi(str(f, "quantity")); err == nil && q > 0 {
				n = int64(q)
			}
			a, ok := allegroPrice(f, "totalPrice")
			if !ok {
				if a, ok = allegroPrice(f, "unitPrice", "offerPrice", "price"); ok {
					a *= n
				}
			}
			if ok {
				offers = append(offers, Line{strings.TrimSpace(str(f, "title")), a})
			}
		}
		goods := sum(offers)
		paid, ok := allegroPrice(o, "totalCost", "totalPrice", "total")
		if !ok {
			paid = goods
		}
		r.Lines = append(r.Lines, offers...)
		// What the things alone don't explain.
		if len(offers) > 0 && paid != goods {
			name := "Rabat"
			if paid > goods {
				name = "Dostawa"
			}
			r.Lines = append(r.Lines, Line{name, paid - goods})
		}
		r.Total += paid
	}
	r.Day = or(d, l.Day)
	return r, nil
}

// ---- E.Leclerc's loyalty service, as its app uses it: sign in with the loyalty card's number and password, over
// mutual TLS with the app's client certificate (see LeclercTLS). A receipt is one shopping trip.

type leclerc struct{ send Sender }

const leclercAPI = "https://app.leclerc.pl:7745/loyalty/v1"

func (c *leclerc) Redirect() string       { return "" }
func (c *leclerc) LoginURL(string) string { return "" }
func (c *leclerc) Login(string, string) (Tokens, error) {
	return Tokens{}, &ShopError{0, "use the form"}
}
func (c *leclerc) Refresh(string) (Tokens, error) {
	return Tokens{}, &ShopError{401, "E.Leclerc: zaloguj się ponownie"}
}
func (c *leclerc) Archive(string, int) (*Page, error) { return nil, nil }

func (c *leclerc) headers(token string) map[string]string {
	h := map[string]string{"Accept": "application/json", "Content-Type": "application/json"}
	if token != "" {
		h["Authorization"] = token
	}
	return h
}

func (c *leclerc) LoginForm(login, password string) (Tokens, error) {
	body, _ := json.Marshal(struct{ Login, Password string }{login, password})
	t, err := call(c.send, "POST", leclercAPI+"/login", c.headers(""), string(body))
	if err != nil {
		return Tokens{}, err
	}
	o, err := object(t)
	if err != nil {
		return Tokens{}, err
	}
	s := str(o, "SessionId")
	if s == "" {
		return Tokens{}, &ShopError{401, "E.Leclerc: no session in the answer"}
	}
	// The session has no stated life: sign in again after a while, and on any 401.
	return Tokens{Access: s, Expires: time.Now().Add(6 * time.Hour)}, nil
}

func (c *leclerc) List(token string, page int) (Page, error) {
	t, err := call(c.send, "GET", fmt.Sprintf("%s/customers/current/receipts?page=%d&page-size=100", leclercAPI, page), c.headers(token), "")
	if err != nil {
		return Page{}, err
	}
	o, err := object(t)
	if err != nil {
		return Page{}, err
	}
	var p Page
	for _, x := range objects(o["Receipts"]) {
		id := str(x, "Id")
		if id == "" {
			id = str(x, "Number")
		}
		if id == "" {
			continue
		}
		l := Listed{ID: id, Day: dayOf(str(x, "DateTime")), Total: -1}
		if m, ok := Money(x["TotalValue"], false); ok {
			l.Total = m
		}
		p.Receipts = append(p.Receipts, l)
	}
	pages := 1
	if n, err := strconv.Atoi(str(o, "NumberOfPages")); err == nil {
		pages = n
	}
	p.More = page < pages
	return p, nil
}

func (c *leclerc) Receipt(token string, l Listed) (ShopReceipt, error) {
	t, err := call(c.send, "GET", leclercAPI+"/customers/current/receipts/"+l.ID, c.headers(token), "")
	if err != nil {
		return ShopReceipt{}, err
	}
	return parseLeclerc(l, t)
}

func parseLeclerc(l Listed, text string) (ShopReceipt, error) {
	o, err := object(text)
	if err != nil {
		return ShopReceipt{}, err
	}
	// Keyed on the list's id, which the detail's own "Id" can differ from: the next fetch must know it.
	r := ShopReceipt{ID: "leclerc:" + l.ID, Shop: "E.Leclerc", Raw: text}
	for _, p := range objects(o["Positions"]) {
		unit, ok := Money(p["UnitPrice"], false)
		if !ok {
			continue
		}
		qty := 1.0
		if n, ok := p["Quantity"].(json.Number); ok {
			qty, _ = n.Float64()
		}
		off, _ := Money(p["DiscountValue"], false)
		r.Lines = append(r.Lines, Line{strings.TrimSpace(str(p, "ProductName")), int64(math.Round(float64(unit)*qty)) - off})
	}
	when := str(o, "DateTime")
	d := dayOf(when)
	if d == 0 {
		if ms, err := strconv.ParseInt(when, 10, 64); err == nil {
			d = logic.Day(ms / 86_400_000)
		}
	}
	r.Day = or(d, l.Day)
	if t, ok := Money(o["TotalValue"], false); ok {
		r.Total = t
	} else if l.Total >= 0 {
		r.Total = l.Total
	} else {
		r.Total = sum(r.Lines)
	}
	return r, nil
}

// LeclercTLS is how E.Leclerc's server is reached: with the client certificate its app carries (certPEM: certificate
// and key), trusting only its own self-signed certificates (pins).
func LeclercTLS(certPEM []byte, pins ...[]byte) (*http.Client, error) {
	cert, err := tls.X509KeyPair(certPEM, certPEM)
	if err != nil {
		return nil, fmt.Errorf("E.Leclerc certificate: %w", err)
	}
	var trusted [][]byte
	for _, p := range pins {
		rest := p
		for {
			var c *x509.Certificate
			c, rest, err = parseCert(rest)
			if c == nil {
				break
			}
			trusted = append(trusted, c.Raw)
		}
	}
	cfg := &tls.Config{
		Certificates:       []tls.Certificate{cert},
		InsecureSkipVerify: true, // checked below: only E.Leclerc's own certificates
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			for _, r := range raw {
				for _, t := range trusted {
					if bytes.Equal(r, t) {
						return nil
					}
				}
			}
			return errors.New("not E.Leclerc's server")
		},
	}
	return &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{TLSClientConfig: cfg}}, nil
}

// ---- Kaufland's digital receipts, as its app gets them: sign in through the Kaufland account (cidaas, OAuth2 + PKCE);
// the customer id is the token's subject. The list already carries the lines. Amounts are whole grosze.

type kaufland struct {
	send   Sender
	stored map[string]string
}

const (
	kauflandAccount  = "https://account.kaufland.com"
	kauflandAPI      = "https://p.crm-dynamics.schwarz/api/v2"
	kauflandClient   = "fb1b425b-ab2f-4140-aef9-20263b6cfa49"
	kauflandLoyalty  = "88207bfc-780b-400d-92ee-893ae72dab40"
	kauflandPageSize = 50
)

func (c *kaufland) Redirect() string                   { return "com.kaufland.kaufland://oauth/callback" }
func (c *kaufland) Archive(string, int) (*Page, error) { return nil, nil }

// cidaas sends no scope at /authz-srv/authz (the client's scopes are set on its server), so none is sent here either.
func (c *kaufland) LoginURL(challenge string) string {
	return kauflandAccount + "/authz-srv/authz?" + form("client_id", kauflandClient, "response_type", "code",
		"redirect_uri", c.Redirect(), "ui_locales", "pl", "code_challenge", challenge, "code_challenge_method", "S256")
}

func (c *kaufland) token(body string) (Tokens, error) {
	now := time.Now()
	t, err := call(c.send, "POST", kauflandAccount+"/token-srv/token", map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, body)
	if err != nil {
		return Tokens{}, err
	}
	return tokens(t, now)
}

func (c *kaufland) Login(reply, verifier string) (Tokens, error) {
	code, err := CodeFrom(reply)
	if err != nil {
		return Tokens{}, err
	}
	return c.token(form("grant_type", "authorization_code", "client_id", kauflandClient, "redirect_uri", c.Redirect(), "code", code,
		"code_verifier", verifier))
}

func (c *kaufland) Refresh(r string) (Tokens, error) {
	return c.token(form("grant_type", "refresh_token", "client_id", kauflandClient, "refresh_token", r))
}

func (c *kaufland) List(token string, page int) (Page, error) {
	sub := UserOf(token)
	if sub == "" {
		return Page{}, &ShopError{401, "Kaufland: zaloguj się ponownie"}
	}
	t, err := call(c.send, "GET", fmt.Sprintf("%s/customers/%s/transactions?start=%d&limit=%d&country=PL&version=2", kauflandAPI, sub,
		(page-1)*kauflandPageSize, kauflandPageSize), map[string]string{"Authorization": "Bearer " + token, "client-id": kauflandLoyalty,
		"Accept": "application/json", "app-platform": "Android", "app-version": "6.22.2"}, "")
	if err != nil {
		return Page{}, err
	}
	v, err := decode(t)
	if err != nil {
		return Page{}, err
	}
	all := objects(v)
	var p Page
	fresh := 0
	for _, x := range all {
		id := str(x, "id")
		if id == "" {
			continue
		}
		l := Listed{ID: id, Day: dayOf(str(x, "timestamp")), Total: -1}
		if m, ok := Money(x["sum"], true); ok {
			l.Total = m
		}
		p.Receipts = append(p.Receipts, l)
		b, _ := json.Marshal(x)
		if _, seen := c.stored[id]; !seen {
			fresh++
		}
		c.stored[id] = string(b)
	}
	p.More = len(all) >= kauflandPageSize && fresh > 0
	return p, nil
}

func (c *kaufland) Receipt(_ string, l Listed) (ShopReceipt, error) {
	s, ok := c.stored[l.ID]
	if !ok {
		return ShopReceipt{}, &ShopError{404, "Kaufland: no such receipt"}
	}
	return parseKaufland(l, s)
}

func parseKaufland(l Listed, text string) (ShopReceipt, error) {
	o, err := object(text)
	if err != nil {
		return ShopReceipt{}, err
	}
	id := str(o, "id")
	if id == "" {
		id = l.ID
	}
	r := ShopReceipt{ID: "kaufland:" + id, Shop: "Kaufland", Day: or(dayOf(str(o, "timestamp")), l.Day), Raw: text}
	for _, p := range objects(o["positions"]) {
		if a, ok := Money(p["total"], true); ok {
			r.Lines = append(r.Lines, Line{strings.TrimSpace(str(p, "name")), a})
		}
	}
	if t, ok := Money(o["sum"], true); ok {
		r.Total = t
	} else if l.Total >= 0 {
		r.Total = l.Total
	} else {
		r.Total = sum(r.Lines)
	}
	return r, nil
}

func parseCert(pemBytes []byte) (*x509.Certificate, []byte, error) {
	for {
		block, rest := pemDecode(pemBytes)
		if block == nil {
			return nil, nil, nil
		}
		if block.Type == "CERTIFICATE" {
			c, err := x509.ParseCertificate(block.Bytes)
			return c, rest, err
		}
		pemBytes = rest
	}
}

func pemDecode(b []byte) (*pem.Block, []byte) { return pem.Decode(b) }
