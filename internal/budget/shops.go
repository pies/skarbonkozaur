package budget

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"skarbonkozaur/internal/logic"
	"skarbonkozaur/internal/receipt"
)

// Shop apps and the mailbox: their logins are kept in the keyring, as "shop.LIDL.access" and the like.

const (
	maxPages = 200
	mailID   = "MAIL"
)

func (b *Budget) secret(account receipt.Account, name string) string {
	return b.Secrets.Get("shop." + account.ID() + "." + name)
}

func (b *Budget) setSecret(account receipt.Account, name, value string) {
	if err := b.Secrets.Set("shop."+account.ID()+"."+name, value); err != nil {
		log.Printf("keyring: %v", err)
	}
}

// leclercCert is E.Leclerc's app's client certificate, which its server asks for. It isn't in the app's sources: put
// it in the data dir as leclerc.pem (certificate and key) with the server's own certificates in leclerc-pins.pem.
func leclercClient() (*http.Client, error) {
	dir, err := DataDir()
	if err != nil {
		return nil, err
	}
	cert, err := os.ReadFile(filepath.Join(dir, "leclerc.pem"))
	if err != nil {
		return nil, fmt.Errorf("brak certyfikatu aplikacji E.Leclerc (%s)", filepath.Join(dir, "leclerc.pem"))
	}
	pins, _ := os.ReadFile(filepath.Join(dir, "leclerc-pins.pem"))
	return receipt.LeclercTLS(cert, pins)
}

// HasLeclercCert says if E.Leclerc can be reached: its app's certificate is in the data dir.
func HasLeclercCert() bool {
	dir, err := DataDir()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(dir, "leclerc.pem"))
	return err == nil
}

func (b *Budget) shopClient(app receipt.App) (receipt.Client, error) {
	if b.ShopSender != nil {
		return receipt.ClientOf(app, b.ShopSender), nil
	}
	c := &http.Client{Timeout: 60 * time.Second}
	if app == receipt.Leclerc {
		var err error
		if c, err = leclercClient(); err != nil {
			return nil, err
		}
	}
	return receipt.ClientOf(app, receipt.Web(c)), nil
}

// ShopConnected says if the user is logged in to a shop account.
func (b *Budget) ShopConnected(a receipt.Account) bool {
	return b.secret(a, "refresh") != "" || b.secret(a, "access") != "" || b.secret(a, "password") != ""
}

// ShopStatus is how a shop account's (or the mailbox's) fetching went.
type ShopStatus struct {
	Complete  bool
	LastSync  int64 // unix seconds; 0: never
	LastError string
}

func (b *Budget) sourceStatus(id string) ShopStatus {
	var s ShopStatus
	var last sql.NullInt64
	_ = b.db.QueryRow("SELECT complete, last_sync, last_error FROM receipt_source WHERE id = ?", id).Scan(&s.Complete, &last, &s.LastError)
	s.LastSync = last.Int64
	return s
}

func (b *Budget) setSource(id string, f func(*ShopStatus)) {
	s := b.sourceStatus(id)
	f(&s)
	var last any
	if s.LastSync > 0 {
		last = s.LastSync
	}
	_, _ = b.db.Exec(`INSERT INTO receipt_source(id, complete, last_sync, last_error) VALUES(?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET complete = excluded.complete, last_sync = excluded.last_sync, last_error = excluded.last_error`,
		id, s.Complete, last, s.LastError)
}

// ShopStatusOf is how a shop account's fetching went.
func (b *Budget) ShopStatusOf(a receipt.Account) ShopStatus { return b.sourceStatus(a.ID()) }

// UsesForm says if a shop is logged in to with a card number and password, not a web page.
func UsesForm(app receipt.App) bool {
	_, ok := receipt.ClientOf(app, nil).(receipt.FormLogin)
	return ok
}

// UsesCookie says if a shop is logged in to on its website, and its session cookie kept.
func UsesCookie(app receipt.App) bool {
	_, ok := receipt.ClientOf(app, nil).(receipt.Cookie)
	return ok
}

// ShopLoginURL is a shop's login page. Its reply comes back to the shop app's address (receipt.Client.Redirect), which
// opens Skarbonkozaur.
func (b *Budget) ShopLoginURL(a receipt.Account) (string, error) {
	c, err := b.shopClient(a.App)
	if err != nil {
		return "", err
	}
	buf := make([]byte, 48)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	verifier := base64.RawURLEncoding.EncodeToString(buf)
	b.setSecret(a, "verifier", verifier)
	if err := b.setSetting("shop.pending", a.ID()); err != nil {
		return "", err
	}
	return c.LoginURL(receipt.Challenge(verifier)), nil
}

// ShopRedirects are the shop apps' addresses their logins send the user back to.
func ShopRedirects() []string {
	var out []string
	for _, app := range receipt.Apps {
		if r := receipt.ClientOf(app, nil).Redirect(); r != "" {
			out = append(out, r)
		}
	}
	return out
}

// IsShopReply says if an address is a shop's login coming back.
func IsShopReply(uri string) bool {
	for _, r := range ShopRedirects() {
		if strings.HasPrefix(uri, r) {
			return true
		}
	}
	return false
}

// ErrSameShopAccount: the login was to the shop account already connected as the other one.
var ErrSameShopAccount = errors.New("to konto jest już połączone")

// FinishShopLogin finishes the login started last, with the shop's reply. Returns the account.
func (b *Budget) FinishShopLogin(reply string) (receipt.Account, error) {
	a, ok := receipt.AccountOf(b.setting("shop.pending"))
	if !ok {
		for _, x := range receipt.Accounts {
			if r := receipt.ClientOf(x.App, nil).Redirect(); r != "" && strings.HasPrefix(reply, r) {
				a, ok = x, true
				break
			}
		}
	}
	if !ok {
		return a, errors.New("nie wiadomo, do którego sklepu było logowanie")
	}
	c, err := b.shopClient(a.App)
	if err != nil {
		return a, err
	}
	t, err := c.Login(reply, b.secret(a, "verifier"))
	if err != nil {
		return a, err
	}
	return a, b.connected(a, t)
}

// connected keeps a new login, unless it is the other account's.
func (b *Budget) connected(a receipt.Account, t receipt.Tokens) error {
	b.setSecret(a, "verifier", "")
	_ = b.setSetting("shop.pending", "")
	other := receipt.Account{App: a.App, Second: !a.Second}
	user := receipt.UserOf(t.Access)
	if user != "" && b.ShopConnected(other) && receipt.UserOf(b.secret(other, "access")) == user {
		return ErrSameShopAccount
	}
	// Someone else's account now: its history isn't here.
	if user == "" || user != receipt.UserOf(b.secret(a, "access")) {
		b.setSource(a.ID(), func(s *ShopStatus) { s.Complete = false })
	}
	b.store(a, t)
	b.Log("Połączono: %s", a.Label())
	b.changed("shops")
	return nil
}

// LoginShopForm logs in to a shop with a card number (or e-mail) and password: E.Leclerc.
func (b *Budget) LoginShopForm(a receipt.Account, login, password string) error {
	c, err := b.shopClient(a.App)
	if err != nil {
		return err
	}
	f, ok := c.(receipt.FormLogin)
	if !ok {
		return errors.New("ten sklep loguje się przez stronę")
	}
	login = strings.TrimSpace(login)
	t, err := f.LoginForm(login, password)
	if err != nil {
		return err
	}
	if b.secret(a, "login") != login {
		b.setSource(a.ID(), func(s *ShopStatus) { s.Complete = false })
	}
	b.setSecret(a, "login", login)
	b.setSecret(a, "password", password)
	b.store(a, t)
	b.Log("Połączono: %s", a.Label())
	b.changed("shops")
	return nil
}

// LoginShopCookie logs in to a shop with its website's session cookie: Allegro.
func (b *Budget) LoginShopCookie(a receipt.Account, cookie string) error {
	c, err := b.shopClient(a.App)
	if err != nil {
		return err
	}
	t, err := c.Login(strings.TrimSpace(cookie), "")
	if err != nil {
		if receipt.NeedsLogin(err) {
			return errors.New("ta sesja nie jest zalogowana: zaloguj się na allegro.pl w przeglądarce")
		}
		return err
	}
	return b.connected(a, t)
}

func (b *Budget) store(a receipt.Account, t receipt.Tokens) {
	b.setSecret(a, "access", t.Access)
	b.setSecret(a, "expires", strconv.FormatInt(t.Expires.Unix(), 10))
	if t.Refresh != "" {
		b.setSecret(a, "refresh", t.Refresh)
	}
}

func (b *Budget) token(a receipt.Account, c receipt.Client) (string, error) {
	access := b.secret(a, "access")
	expires, _ := strconv.ParseInt(b.secret(a, "expires"), 10, 64)
	if access != "" && expires > time.Now().Add(time.Minute).Unix() {
		return access, nil
	}
	if r := b.secret(a, "refresh"); r != "" {
		t, err := c.Refresh(r)
		if err != nil {
			return "", err
		}
		b.store(a, t)
		return t.Access, nil
	}
	// A form shop keeps no refresh token: log in again with the saved card number and password.
	if f, ok := c.(receipt.FormLogin); ok && b.secret(a, "password") != "" {
		t, err := f.LoginForm(b.secret(a, "login"), b.secret(a, "password"))
		if err != nil {
			return "", err
		}
		b.store(a, t)
		return t.Access, nil
	}
	return "", &receipt.ShopError{HTTP: 401, Message: a.Label() + ": zaloguj się ponownie"}
}

// DisconnectShop logs out of a shop account. Its receipts stay.
func (b *Budget) DisconnectShop(a receipt.Account) {
	for _, n := range []string{"access", "refresh", "expires", "verifier", "login", "password"} {
		b.setSecret(a, n, "")
	}
	_, _ = b.db.Exec("DELETE FROM receipt_source WHERE id = ?", a.ID())
	b.changed("shops")
}

// FetchReceipts fetches a shop account's receipts not seen before: newest first, page by page, until a page has nothing
// new. Until its whole history was fetched once, it goes through every page, so a fetch that stopped carries on.
func (b *Budget) FetchReceipts(a receipt.Account) (int, error) {
	c, err := b.shopClient(a.App)
	if err != nil {
		return 0, err
	}
	prefix := strings.ToLower(string(a.App)) + ":"
	ids, err := b.strings("SELECT external_id FROM receipt WHERE external_id LIKE ? || '%'", prefix)
	if err != nil {
		return 0, err
	}
	known := map[string]bool{}
	for _, id := range ids {
		known[id] = true
	}
	complete := b.sourceStatus(a.ID()).Complete
	added := 0
	walk := func(list func(string, int) (*receipt.Page, error)) error {
		for page := 1; page <= maxPages; page++ {
			tok, err := b.token(a, c)
			if err != nil {
				return err
			}
			p, err := list(tok, page)
			if err != nil || p == nil {
				return err
			}
			fresh := 0
			for _, l := range p.Receipts {
				if known[prefix+l.ID] {
					continue
				}
				fresh++
				r, err := c.Receipt(tok, l)
				var se *receipt.ShopError
				if errors.As(err, &se) && (se.HTTP == 404 || se.HTTP == 410) {
					continue // listed but no longer kept: the others can still be fetched
				}
				if err != nil {
					return err
				}
				known[prefix+l.ID], known[r.ID] = true, true
				_, ok, err := b.saveReceipt(r.Shop, r.Day, r.Total, r.Lines, r.Raw, r.ID, "")
				if err != nil {
					return err
				}
				if ok {
					added++
					if added%20 == 0 {
						b.changed("receipts")
					}
				}
				time.Sleep(300 * time.Millisecond) // gently: one receipt at a time
			}
			if !p.More || len(p.Receipts) == 0 || (complete && fresh == 0) {
				return nil
			}
		}
		return nil
	}
	err = walk(func(t string, n int) (*receipt.Page, error) {
		p, err := c.List(t, n)
		return &p, err
	})
	if err == nil {
		err = walk(c.Archive)
	}
	b.setSource(a.ID(), func(s *ShopStatus) {
		if err == nil {
			s.Complete, s.LastSync, s.LastError = true, time.Now().Unix(), ""
		} else {
			s.LastError = err.Error()
		}
	})
	if err != nil {
		b.Log("%s: błąd pobierania paragonów: %v", a.Label(), err)
	} else {
		b.Log("%s: %d nowych paragonów", a.Label(), added)
	}
	if added > 0 {
		if merr := b.MatchReceipts(); merr != nil && err == nil {
			err = merr
		}
		b.changed("receipts")
		b.changed("payments")
	}
	if added > 0 && err != nil && !receipt.NeedsLogin(err) {
		return added, nil // the rest next time
	}
	return added, err
}

// ---- E-mail ----

// MailAddress is the mailbox read for e-mail receipts; "" when none is.
func (b *Budget) MailAddress() string {
	if b.Secrets.Get("mail.password") == "" {
		return ""
	}
	return b.setting("mail.address")
}

// MailStatus is how reading the mailbox went.
func (b *Budget) MailStatus() ShopStatus { return b.sourceStatus(mailID) }

// ConnectMail checks an address and app password by logging in, then keeps them.
func (b *Budget) ConnectMail(address, password string) error {
	address = strings.TrimSpace(address)
	m := receipt.NewMailbox(address, password)
	if err := m.Check(); err != nil {
		return err
	}
	if err := b.Secrets.Set("mail.password", m.Password); err != nil {
		return err
	}
	if err := b.setSetting("mail.address", address); err != nil {
		return err
	}
	_ = b.setSetting("mail.place", "")
	_, _ = b.db.Exec("DELETE FROM receipt_source WHERE id = ?", mailID)
	b.Log("Połączono pocztę: %s", address)
	b.changed("shops")
	return nil
}

// DisconnectMail stops reading the mailbox. The receipts read stay.
func (b *Budget) DisconnectMail() {
	_ = b.Secrets.Set("mail.password", "")
	_ = b.setSetting("mail.address", "")
	_ = b.setSetting("mail.place", "")
	_, _ = b.db.Exec("DELETE FROM receipt_source WHERE id = ?", mailID)
	b.changed("shops")
}

// FetchMail reads the mails since the last time (the first time: the last year's) for purchases, and keeps them: they
// say which shop a payment was. Mails about a shop whose app is read already are left out, and so are further mails
// about the same purchase. Returns how many were kept.
func (b *Budget) FetchMail() (int, error) {
	address, password := b.setting("mail.address"), b.Secrets.Get("mail.password")
	if address == "" || password == "" {
		return 0, nil
	}
	var apps []string
	for _, a := range receipt.Apps {
		apps = append(apps, strings.Fields(logic.Key(a.Shop()))[0])
	}
	var from *receipt.MailPlace
	if v, u, ok := strings.Cut(b.setting("mail.place"), ":"); ok {
		validity, _ := strconv.ParseUint(v, 10, 32)
		uid, _ := strconv.ParseUint(u, 10, 32)
		from = &receipt.MailPlace{Validity: uint32(validity), UID: uint32(uid)}
	}
	added := 0
	err := receipt.NewMailbox(address, password).Purchases(from, time.Now().AddDate(-1, 0, 0), func(found []receipt.MailReceipt, place receipt.MailPlace) error {
		for _, m := range found {
			shop := m.Shop
			if k := logic.KnownMerchant(shop); k != nil && !logic.Services[k.Key()] {
				shop = k.Name
			}
			words := strings.Fields(logic.Key(shop))
			if containsAny(words, apps) {
				continue
			}
			// A payment service's mails are told apart by their codes.
			if !receipt.FromService(m.Text) {
				var n int
				_ = b.db.QueryRow("SELECT COUNT(*) FROM receipt WHERE external_id LIKE 'mail:%' AND shop = ? AND total = ? AND day BETWEEN ? AND ?",
					shop, m.Total, int(m.Day-7), int(m.Day+7)).Scan(&n)
				if n > 0 {
					continue
				}
			}
			if _, ok, err := b.saveReceipt(shop, m.Day, m.Total, nil, m.Text, m.ID, ""); err != nil {
				return err
			} else if ok {
				added++
			}
		}
		return b.setSetting("mail.place", fmt.Sprintf("%d:%d", place.Validity, place.UID))
	})
	b.setSource(mailID, func(s *ShopStatus) {
		if err == nil {
			s.Complete, s.LastSync, s.LastError = true, time.Now().Unix(), ""
		} else {
			s.LastError = err.Error()
		}
	})
	if err != nil {
		b.Log("Poczta: błąd: %v", err)
	} else {
		b.Log("Poczta: %d nowych zakupów", added)
	}
	if added > 0 {
		if merr := b.MatchReceipts(); merr != nil && err == nil {
			err = merr
		}
		b.changed("receipts")
		b.changed("payments")
	}
	return added, err
}

func containsAny(words, any []string) bool {
	for _, w := range words {
		for _, a := range any {
			if w == a {
				return true
			}
		}
	}
	return false
}

// ---- Everything ----

// SyncAll fetches from every bank, shop app and the mailbox. present: the user asked for it.
func (b *Budget) SyncAll(present bool) (SyncResult, error) {
	r, err := b.Sync("", present)
	for _, a := range receipt.Accounts {
		if !b.ShopConnected(a) {
			continue
		}
		if _, e := b.FetchReceipts(a); e != nil {
			if receipt.NeedsLogin(e) {
				r.NeedConsent = append(r.NeedConsent, a.Label())
			} else {
				r.Errors = append(r.Errors, a.Label()+": "+e.Error())
			}
		}
	}
	if b.MailAddress() != "" {
		if _, e := b.FetchMail(); e != nil {
			r.Errors = append(r.Errors, "Poczta: "+e.Error())
		}
	}
	// Payments fetched now may be what earlier receipts were waiting for.
	if e := b.MatchReceipts(); e != nil && err == nil {
		err = e
	}
	// New products and accounts: what Claude makes of them, when it is set up.
	if b.HasAI() {
		if _, e := b.AskClaude(4); e != nil {
			r.Errors = append(r.Errors, e.Error())
		}
		if _, e := b.NameAccounts(); e != nil {
			r.Errors = append(r.Errors, "Claude: "+e.Error())
		}
	}
	// New businesses: recognised before they reach the user to sort out.
	if _, e := b.Recognise(); e != nil {
		r.Errors = append(r.Errors, "Rozpoznawanie firm: "+e.Error())
	}
	b.changed("payments")
	return r, err
}

// dueReceipts: some shop account or the mailbox hasn't been fetched for SyncAfter.
func (b *Budget) dueReceipts(now time.Time) bool {
	var ids []string
	for _, a := range receipt.Accounts {
		if b.ShopConnected(a) {
			ids = append(ids, a.ID())
		}
	}
	if b.MailAddress() != "" {
		ids = append(ids, mailID)
	}
	for _, id := range ids {
		if now.Sub(time.Unix(b.sourceStatus(id).LastSync, 0)) > SyncAfter {
			return true
		}
	}
	return false
}
