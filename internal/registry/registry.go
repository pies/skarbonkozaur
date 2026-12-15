// Package registry finds businesses in Poland's public registers and says what they do, by their PKD code (the
// official kind of business): the VAT white list (who owns a bank account; no key), KRS (companies; no key) and
// CEIDG (sole traders; a free token from biznes.gov.pl). Only a business's account number, name, town or tax number
// is sent.
package registry

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"skarbonkozaur/internal/logic"
)

// Get fetches a URL with headers and returns the status and body; tests replace it.
type Get func(u string, headers map[string]string) (int, []byte, error)

// Web is Get over the internet.
func Web() Get {
	c := &http.Client{Timeout: 30 * time.Second}
	return func(u string, headers map[string]string) (int, []byte, error) {
		req, err := http.NewRequest("GET", u, nil)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("User-Agent", "Skarbonkozaur/1.0")
		req.Header.Set("Accept", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := c.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer res.Body.Close()
		body, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
		return res.StatusCode, body, err
	}
}

// Firm is a business found in a register.
type Firm struct {
	Name     string `json:"name"`
	NIP      string `json:"nip"`
	KRS      string `json:"krs"`
	Town     string `json:"town"`
	PKD      string `json:"pkd"`      // the main kind of business: "5610A"
	PKDName  string `json:"pkdName"`  // in words: "Restauracje i inne stałe placówki gastronomiczne"
	PKDYear  string `json:"pkdYear"`  // "2007" or "2025"
	Register string `json:"register"` // where it was found: "KRS", "CEIDG"
}

// Category is what the business's main kind says it is; "" when it says nothing useful.
func (f Firm) Category() logic.Category { return PKDCategory(f.PKD, f.PKDYear) }

// Registers asks the registers.
type Registers struct {
	Get   Get
	Token string // CEIDG's; "" without one
	// The registers' addresses; tests give their own.
	WhiteList, KRS, CEIDG string
}

// New is the registers on the internet, with a CEIDG token or "".
func New(token string) *Registers {
	return &Registers{Get: Web(), Token: strings.TrimSpace(token), WhiteList: "https://wl-api.mf.gov.pl",
		KRS: "https://api-krs.ms.gov.pl", CEIDG: "https://dane.biznes.gov.pl/api/ceidg/v3"}
}

func (r *Registers) json(u string, headers map[string]string, v any) (int, error) {
	code, body, err := r.Get(u, headers)
	if err != nil {
		return 0, err
	}
	if code == 200 {
		if err := json.Unmarshal(body, v); err != nil {
			return code, fmt.Errorf("%s: %w", host(u), err)
		}
	}
	return code, nil
}

func host(u string) string {
	if p, err := url.Parse(u); err == nil {
		return p.Host
	}
	return u
}

// ByAccount is the business that owns a Polish bank account, from the VAT white list, with what it does from KRS or
// CEIDG; nil when the account isn't a VAT payer's.
func (r *Registers) ByAccount(account string) (*Firm, error) {
	digits := onlyDigits(account)
	if len(digits) != 26 {
		return nil, nil
	}
	var res struct {
		Result struct {
			Subjects []struct {
				Name, Nip, Krs, WorkingAddress, ResidenceAddress string
			} `json:"subjects"`
		} `json:"result"`
	}
	code, err := r.json(r.WhiteList+"/api/search/bank-account/"+digits+"?date="+time.Now().Format("2006-01-02"), nil, &res)
	if err != nil {
		return nil, err
	}
	if code != 200 && code != 400 && code != 404 {
		return nil, fmt.Errorf("biała lista VAT: HTTP %d", code)
	}
	if len(res.Result.Subjects) == 0 {
		return nil, nil
	}
	s := res.Result.Subjects[0]
	address := s.WorkingAddress
	if address == "" {
		address = s.ResidenceAddress
	}
	f := &Firm{Name: s.Name, NIP: s.Nip, KRS: s.Krs, Town: townOf(address)}
	if operator(f) {
		return nil, nil
	}
	switch {
	case f.KRS != "":
		err = r.fromKRS(f)
	case r.Token != "" && f.NIP != "":
		err = r.fromCEIDG(f, "nip="+url.QueryEscape(f.NIP))
	}
	if err == nil && operator(f) {
		return nil, nil
	}
	return f, err
}

// operators collect payments for shops (online payments, BLIK, card terminals): the account is theirs, not the shop's.
var operators = []string{"autopay", "blue media", "payu", "paypro", "przelewy24", "krajowy integrator", "tpay", "dotpay",
	"paynow", "stripe", "adyen", "paypal", "revolut", "zen.com", "polskie eplatnosci", "elavon", "first data", "fiserv",
	"global payments", "worldline", "nexi", "planet pay", "sumup", "imoje", "ing bank", "polski standard platnosci",
	"comfino", "espago", "cashbill", "hotpay", "paybylink", "billon", "skycash", "mobilet", "moje bilety"}

// operator says if the business is one that takes payments for others: by its name, or by its kind (financial
// go-betweens: PKD 64.19, 64.99, 66.12, 66.19).
func operator(f *Firm) bool {
	n := " " + logic.Key(f.Name) + " "
	for _, o := range operators {
		if strings.Contains(n, " "+logic.Key(o)+" ") {
			return true
		}
	}
	d := onlyDigits(f.PKD)
	return strings.HasPrefix(d, "6419") || strings.HasPrefix(d, "6499") || strings.HasPrefix(d, "6612") || strings.HasPrefix(d, "6619")
}

// townOf is the town at the end of a white list address: "UL. DŁUGA 1, 82-300 ELBLĄG" is "ELBLĄG".
func townOf(address string) string {
	_, after, ok := strings.Cut(address, ",")
	if !ok {
		return ""
	}
	after = strings.TrimSpace(after)
	if len(after) > 7 && after[2] == '-' {
		after = strings.TrimSpace(after[6:])
	}
	return after
}

func (r *Registers) fromKRS(f *Firm) error {
	type kind struct{ Opis, KodDzial, KodKlasa, KodPodklasa string }
	var res struct {
		Odpis struct {
			Dane struct {
				Dzial3 struct {
					PrzedmiotDzialalnosci struct {
						Main []kind `json:"przedmiotPrzewazajacejDzialalnosci"`
					} `json:"przedmiotDzialalnosci"`
				} `json:"dzial3"`
			} `json:"dane"`
		} `json:"odpis"`
	}
	// Companies are in register P; foundations and associations in S.
	for _, reg := range []string{"P", "S"} {
		code, err := r.json(r.KRS+"/api/krs/OdpisAktualny/"+url.PathEscape(f.KRS)+"?rejestr="+reg+"&format=json", nil, &res)
		if err != nil {
			return err
		}
		if code == 200 {
			if m := res.Odpis.Dane.Dzial3.PrzedmiotDzialalnosci.Main; len(m) > 0 {
				f.PKD, f.PKDName, f.PKDYear = m[0].KodDzial+m[0].KodKlasa+m[0].KodPodklasa, capital(m[0].Opis), "2007"
			}
			f.Register = "KRS"
			return nil
		}
		if code != 404 {
			return fmt.Errorf("KRS: HTTP %d", code)
		}
	}
	return nil
}

type ceidgFirm struct {
	ID                string
	Nazwa             string
	Status            string
	AdresDzialalnosci struct{ Miasto string }
	Wlasciciel        struct{ Nip string }
}

// fromCEIDG fills in a sole trader's kind of business, found by a query ("nip=...").
func (r *Registers) fromCEIDG(f *Firm, query string) error {
	var res struct {
		Firma []struct {
			RokPkd    string
			PkdGlowny struct{ Kod, Nazwa string }
		} `json:"firma"`
	}
	code, err := r.json(r.CEIDG+"/firma?"+query, r.auth(), &res)
	if err != nil {
		return err
	}
	switch code {
	case 200:
		if len(res.Firma) > 0 {
			x := res.Firma[0]
			f.PKD, f.PKDName, f.PKDYear, f.Register = x.PkdGlowny.Kod, x.PkdGlowny.Nazwa, x.RokPkd, "CEIDG"
		}
	case 204, 404:
	case 401, 403:
		return ErrToken
	default:
		return fmt.Errorf("CEIDG: HTTP %d", code)
	}
	return nil
}

// ErrToken is CEIDG not taking the token.
var ErrToken = fmt.Errorf("CEIDG nie przyjął klucza")

func (r *Registers) auth() map[string]string {
	return map[string]string{"Authorization": "Bearer " + r.Token}
}

// ByName is the one active sole trader in town whose name has every word of name (a card terminal's shop name), with
// what it does; nil when there is none, or more than one. Needs the CEIDG token.
func (r *Registers) ByName(name, town string) (*Firm, error) {
	words := logic.Words(name)
	if r.Token == "" || len(words) == 0 || town == "" {
		return nil, nil
	}
	q := url.Values{"nazwa": {name}, "miasto": {town}, "status": {"AKTYWNY"}, "limit": {"25"}}
	var res struct{ Firmy []ceidgFirm }
	code, err := r.json(r.CEIDG+"/firmy?"+q.Encode(), r.auth(), &res)
	if err != nil {
		return nil, err
	}
	switch code {
	case 200:
	case 204, 404:
		return nil, nil
	case 401, 403:
		return nil, ErrToken
	default:
		return nil, fmt.Errorf("CEIDG: HTTP %d", code)
	}
	var found []ceidgFirm
	for _, x := range res.Firmy {
		title := logic.Words(x.Nazwa)
		all := true
		for _, w := range words {
			if !contains(title, w) {
				all = false
			}
		}
		if all {
			found = append(found, x)
		}
	}
	if len(found) != 1 {
		return nil, nil
	}
	x := found[0]
	f := &Firm{Name: x.Nazwa, NIP: x.Wlasciciel.Nip, Town: x.AdresDzialalnosci.Miasto}
	return f, r.fromCEIDG(f, "ids="+url.QueryEscape(x.ID))
}

// Check says if the CEIDG token works.
func (r *Registers) Check() error {
	code, _, err := r.Get(r.CEIDG+"/firmy?nip=5260250995&limit=1", r.auth())
	if err != nil {
		return err
	}
	switch code {
	case 200, 204, 404:
		return nil
	case 401, 403:
		return ErrToken
	}
	return fmt.Errorf("CEIDG: HTTP %d", code)
}

func contains(ws []string, w string) bool {
	for _, x := range ws {
		if x == w || len(w) >= 4 && strings.HasPrefix(x, w) {
			return true
		}
	}
	return false
}

func onlyDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func capital(s string) string {
	r := []rune(strings.ToLower(s))
	if len(r) > 0 {
		r[0] = []rune(strings.ToUpper(string(r[0])))[0]
	}
	return string(r)
}
