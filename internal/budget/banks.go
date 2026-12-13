package budget

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"skarbonkozaur/internal/bank"
	"skarbonkozaur/internal/logic"
)

const (
	secretBankKey = "bank.key"
	setAppID      = "bank.appId"
	setRedirect   = "bank.redirect"
	setAuthState  = "bank.authState"
	// DefaultRedirect is where the bank sends the browser after login. Enable Banking takes only https addresses,
	// so a page on ninozaur.com hands the reply on to skarbonkozaur://, which opens the app. If that fails, the page
	// shows the address to paste into the app.
	DefaultRedirect = "https://ninozaur.com/skarbonkozaur/callback"
)

// BankSetup is how far connecting to Enable Banking has got.
type BankSetup struct {
	AppID    string `json:"appId"`
	HasKey   bool   `json:"hasKey"`
	Redirect string `json:"redirect"`
}

func (b *Budget) BankSetup() BankSetup {
	r := b.setting(setRedirect)
	if r == "" {
		r = DefaultRedirect
	}
	return BankSetup{b.setting(setAppID), b.Secrets.Get(secretBankKey) != "", r}
}

// UseKeyFile takes the private key downloaded from the Enable Banking control panel ("<application id>.pem").
func (b *Budget) UseKeyFile(fileName string, pemText []byte) error {
	if _, err := bank.ParseKey(pemText); err != nil {
		return fmt.Errorf("not a private key file: %w", err)
	}
	if id := bank.AppIDIn(fileName); id != "" {
		if err := b.setSetting(setAppID, id); err != nil {
			return err
		}
	}
	if err := b.Secrets.Set(secretBankKey, string(pemText)); err != nil {
		return fmt.Errorf("couldn't keep the key in the keyring: %w", err)
	}
	b.changed("banks")
	return nil
}

func (b *Budget) SetAppID(text string) error {
	id := bank.AppIDIn(text)
	if id == "" {
		return errors.New("no application ID (a UUID) in that text")
	}
	return b.setSetting(setAppID, id)
}

func (b *Budget) SetRedirect(u string) error {
	u = strings.TrimSpace(u)
	if u != "" {
		if p, err := url.Parse(u); err != nil || p.Scheme == "" || p.Host == "" {
			return errors.New("not a web address")
		}
	}
	return b.setSetting(setRedirect, u)
}

func (b *Budget) client(present bool) (*bank.Client, error) {
	id := b.setting(setAppID)
	pem := b.Secrets.Get(secretBankKey)
	if id == "" || pem == "" {
		return nil, errors.New("Enable Banking is not set up yet")
	}
	key, err := bank.ParseKey([]byte(pem))
	if err != nil {
		return nil, err
	}
	return bank.NewClient(id, key, present), nil
}

// BankApp says whether the application is active and which redirect addresses it has.
func (b *Budget) BankApp() (bank.App, error) {
	c, err := b.client(false)
	if err != nil {
		return bank.App{}, err
	}
	return c.Application()
}

// Banks are the Polish banks that can be connected.
func (b *Budget) Banks() ([]bank.Aspsp, error) {
	c, err := b.client(false)
	if err != nil {
		return nil, err
	}
	return c.Banks("PL")
}

// StartAuth starts logging in to the named bank; it returns the address to open in the browser.
func (b *Budget) StartAuth(name string) (string, error) {
	c, err := b.client(false)
	if err != nil {
		return "", err
	}
	banks, err := c.Banks("PL")
	if err != nil {
		return "", err
	}
	for _, a := range banks {
		if a.Name == name {
			s := make([]byte, 16)
			_, _ = rand.Read(s)
			state := hex.EncodeToString(s)
			if err := b.setSetting(setAuthState, state); err != nil {
				return "", err
			}
			return c.StartAuth(a, b.BankSetup().Redirect, state)
		}
	}
	return "", fmt.Errorf("no bank called %s", name)
}

// NoAccountsError: the bank's login gave no accounts (often: own accounts not linked in the control panel).
type NoAccountsError struct{ Bank string }

func (e NoAccountsError) Error() string {
	return e.Bank + " gave no accounts. In the Enable Banking control panel, check the application has your accounts linked."
}

// FinishAuth finishes logging in with the bank's reply: the address its redirect opened. Its payments are fetched
// afterwards, by Sync.
func (b *Budget) FinishAuth(redirect string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(redirect))
	if err != nil {
		return "", errors.New("that isn't the address the bank sent you to")
	}
	q := u.Query()
	if e := q.Get("error"); e != "" {
		if d := q.Get("error_description"); d != "" {
			e = d
		}
		return "", errors.New(e)
	}
	code := q.Get("code")
	if code == "" {
		return "", errors.New("the bank's reply has no code: copy the whole address from the browser")
	}
	if st := b.setting(setAuthState); st != "" && q.Get("state") != st {
		return "", errors.New("the bank's reply doesn't match this login: start again")
	}
	_ = b.setSetting(setAuthState, "")
	c, err := b.client(false)
	if err != nil {
		return "", err
	}
	s, err := c.CreateSession(code)
	if err != nil {
		return "", err
	}
	b.keepRaw("session", s.ID, s.Raw)
	if len(s.Accounts) == 0 {
		return "", NoAccountsError{s.Aspsp}
	}
	// Logging in again gives the same accounts new ids. Their payments move to the new ones; when every account was
	// here already, only what is new since then is fetched.
	tx, err := b.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var lastSync sql.NullInt64
	allKnown := true
	oldSessions := map[string]bool{}
	for _, a := range s.Accounts {
		name := a.Name
		if name == "" && len(a.IBAN) >= 4 {
			name = "…" + a.IBAN[len(a.IBAN)-4:]
		}
		var oldUID, oldSession string
		err := tx.QueryRow(`SELECT uid, session_id FROM account WHERE bank = ? AND uid NOT LIKE 'csv:%' AND (uid = ? OR (iban <> '' AND iban = ? AND currency = ?)) LIMIT 1`,
			s.Aspsp, a.UID, a.IBAN, a.Currency).Scan(&oldUID, &oldSession)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			allKnown = false
			if _, err := tx.Exec("INSERT INTO account(uid, session_id, bank, name, iban, currency, product, usage) VALUES(?,?,?,?,?,?,?,?)",
				a.UID, s.ID, s.Aspsp, name, a.IBAN, a.Currency, a.Product, a.Usage); err != nil {
				return "", err
			}
		case err != nil:
			return "", err
		default:
			oldSessions[oldSession] = true
			var ls sql.NullInt64
			_ = tx.QueryRow("SELECT last_sync FROM bank_link WHERE session_id = ?", oldSession).Scan(&ls)
			if !ls.Valid {
				allKnown = false
			} else if !lastSync.Valid || ls.Int64 < lastSync.Int64 {
				lastSync = ls
			}
			if _, err := tx.Exec("UPDATE account SET uid = ?, session_id = ?, name = ?, iban = ?, currency = ? WHERE uid = ?", a.UID, s.ID, name, a.IBAN, a.Currency, oldUID); err != nil {
				return "", err
			}
			if oldUID != a.UID {
				if _, err := tx.Exec("UPDATE payment SET account = ? WHERE account = ?", a.UID, oldUID); err != nil {
					return "", err
				}
			}
		}
		b.keepRawTx(tx, "account", a.UID, a.Raw)
	}
	if !allKnown {
		lastSync = sql.NullInt64{}
	}
	if _, err := tx.Exec("INSERT INTO bank_link(session_id, bank, country, valid_until, last_sync) VALUES(?,?,?,?,?)", s.ID, s.Aspsp, s.Country, s.ValidUntil.Unix(), lastSync); err != nil {
		return "", err
	}
	for old := range oldSessions {
		if old != s.ID {
			if _, err := tx.Exec("DELETE FROM bank_link WHERE session_id = ? AND NOT EXISTS (SELECT 1 FROM account WHERE session_id = ?)", old, old); err != nil {
				return "", err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	b.Log("Połączono z %s: %d kont", s.Aspsp, len(s.Accounts))
	b.changed("banks")
	return s.ID, nil
}

func (b *Budget) keepRaw(kind, id, json string) { b.keepRawTx(b.db, kind, id, json) }

func (b *Budget) keepRawTx(e execer, kind, id, json string) {
	if json == "" {
		return
	}
	_, _ = e.Exec("INSERT INTO bank_raw(kind, id, at, json) VALUES(?, ?, ?, ?) ON CONFLICT(kind, id) DO UPDATE SET at = excluded.at, json = excluded.json", kind, id, time.Now().Unix(), json)
}

// Link is a connected bank.
type Link struct {
	SessionID  string `json:"sessionId"`
	Bank       string `json:"bank"`
	ValidUntil int64  `json:"validUntil"`
	LastSync   int64  `json:"lastSync"`
	LastError  string `json:"lastError"`
	firstDone  string
}

func (b *Budget) Links() ([]Link, error) {
	rows, err := b.db.Query("SELECT session_id, bank, valid_until, COALESCE(last_sync, 0), last_error, first_done FROM bank_link ORDER BY bank")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Link
	for rows.Next() {
		var l Link
		if err := rows.Scan(&l.SessionID, &l.Bank, &l.ValidUntil, &l.LastSync, &l.LastError, &l.firstDone); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// Disconnect ends a bank's consent and its fetching. Payments already fetched stay, and so do its accounts, to recognise
// them if it is connected again.
func (b *Budget) Disconnect(sessionID string) error {
	if c, err := b.client(false); err == nil {
		_ = c.DeleteSession(sessionID)
	}
	if _, err := b.db.Exec("DELETE FROM bank_link WHERE session_id = ?", sessionID); err != nil {
		return err
	}
	_, err := b.db.Exec("UPDATE account SET session_id = '' WHERE session_id = ?", sessionID)
	b.changed("banks")
	return err
}

// SyncProgress is how a bank's fetch is going.
type SyncProgress struct {
	Bank         string `json:"bank"`
	Running      bool   `json:"running"`
	AccountsDone int    `json:"accountsDone"`
	Accounts     int    `json:"accounts"`
	Account      string `json:"account"`
	Received     int    `json:"received"`
	Added        int    `json:"added"`
}

// Syncing is the fetches going on now, and what the last fetch of each bank brought.
func (b *Budget) Syncing() []SyncProgress {
	b.syncMu.Lock()
	defer b.syncMu.Unlock()
	var out []SyncProgress
	for _, p := range b.syncing {
		out = append(out, *p)
	}
	return out
}

func (b *Budget) progress(id string, f func(*SyncProgress)) {
	b.syncMu.Lock()
	if p := b.syncing[id]; p != nil {
		f(p)
	}
	b.syncMu.Unlock()
	b.changed("sync")
}

// SyncResult is what a fetch brought.
type SyncResult struct {
	Added       int      `json:"added"`
	Errors      []string `json:"errors"`
	NeedConsent []string `json:"needConsent"`
}

// Sync fetches new payments from every connected bank (or only session), the banks at the same time. Right after
// connecting, two years of history (banks allow more just after login); later, from 10 days before the last fetch, since
// pending payments can change. Banks allow 4 fetches a day without the user; present: the user asked for this fetch, so
// it doesn't count against those.
func (b *Budget) Sync(session string, present bool) (SyncResult, error) {
	links, err := b.Links()
	if err != nil {
		return SyncResult{}, err
	}
	if len(links) == 0 {
		return SyncResult{}, nil
	}
	c, err := b.client(present)
	if err != nil {
		return SyncResult{}, err
	}
	var wg sync.WaitGroup
	results := make([]SyncResult, len(links))
	for i, l := range links {
		if session != "" && l.SessionID != session {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = b.syncBank(c, l)
		}()
	}
	wg.Wait()
	var out SyncResult
	for _, r := range results {
		out.Added += r.Added
		out.Errors = append(out.Errors, r.Errors...)
		out.NeedConsent = append(out.NeedConsent, r.NeedConsent...)
	}
	if err := b.Resort(false); err != nil {
		return out, err
	}
	if out.Added > 0 {
		if err := b.markHomeTransfers(); err != nil {
			return out, err
		}
	}
	b.changed("payments")
	return out, nil
}

func (b *Budget) syncBank(c *bank.Client, l Link) SyncResult {
	id := l.SessionID
	if l.ValidUntil < time.Now().Unix() {
		b.db.Exec("UPDATE bank_link SET last_error = 'consent expired' WHERE session_id = ?", id)
		return SyncResult{NeedConsent: []string{l.Bank}}
	}
	type acc struct{ uid, name string }
	var accounts []acc
	rows, err := b.db.Query("SELECT uid, name FROM account WHERE session_id = ? ORDER BY uid", id)
	if err != nil {
		return SyncResult{Errors: []string{err.Error()}}
	}
	for rows.Next() {
		var a acc
		rows.Scan(&a.uid, &a.name)
		accounts = append(accounts, a)
	}
	rows.Close()
	b.syncMu.Lock()
	if p := b.syncing[id]; p != nil && p.Running {
		b.syncMu.Unlock()
		return SyncResult{}
	}
	b.syncing[id] = &SyncProgress{Bank: l.Bank, Running: true, Accounts: len(accounts)}
	b.syncMu.Unlock()
	defer b.progress(id, func(p *SyncProgress) { p.Running = false })

	first := l.LastSync == 0
	done := map[string]bool{}
	for _, u := range strings.Fields(l.firstDone) {
		done[u] = true
	}
	var errText string
	consent := false
	added := 0
	for i, a := range accounts {
		b.progress(id, func(p *SyncProgress) { p.AccountsDone, p.Account = i, a.name })
		if first && done[a.uid] {
			continue
		}
		from := logic.Today().AddMonths(-24)
		if !first {
			from = logic.DayOf(time.Unix(l.LastSync, 0)) - 10
		}
		n, err := b.fetch(c, id, a.uid, from)
		var be *bank.Error
		if errors.As(err, &be) && be.Code == "WRONG_TRANSACTIONS_PERIOD" {
			// Some banks give less history: fall back to the 90 days every bank must give.
			n, err = b.fetch(c, id, a.uid, logic.Today()-89)
		}
		added += n
		if err != nil {
			if errors.As(err, &be) && be.NeedsConsent() {
				consent = true
			}
			errText = err.Error()
			continue
		}
		if amount, ok, raw, err := c.Balance(a.uid); err == nil {
			if ok {
				b.db.Exec("UPDATE account SET balance = ?, balance_at = ? WHERE uid = ?", amount, time.Now().Unix(), a.uid)
			}
			b.keepRaw("balances", a.uid, raw)
		}
		// What the bank says about the account: asked once.
		var described int
		b.db.QueryRow("SELECT COUNT(*) FROM bank_raw WHERE kind = 'account_details' AND id = ?", a.uid).Scan(&described)
		if described == 0 {
			if d, err := c.Details(a.uid); err == nil {
				b.db.Exec("UPDATE account SET product = CASE WHEN ? <> '' THEN ? ELSE product END, usage = CASE WHEN ? <> '' THEN ? ELSE usage END WHERE uid = ?", d.Product, d.Product, d.Usage, d.Usage, a.uid)
				b.keepRaw("account_details", a.uid, d.Raw)
			}
		}
		if first {
			b.db.Exec("UPDATE bank_link SET first_done = first_done || ' ' || ? WHERE session_id = ?", a.uid, id)
		}
	}
	if errText == "" {
		b.db.Exec("UPDATE bank_link SET last_sync = ?, last_error = '', first_done = '' WHERE session_id = ?", time.Now().Unix(), id)
		b.Log("%s: %d nowych płatności", l.Bank, added)
	} else {
		b.db.Exec("UPDATE bank_link SET last_error = ? WHERE session_id = ?", errText, id)
		b.Log("%s: błąd pobierania (%d nowych): %s", l.Bank, added, errText)
	}
	r := SyncResult{Added: added}
	if errText != "" {
		r.Errors = []string{l.Bank + ": " + errText}
	}
	if consent {
		r.NeedConsent = []string{l.Bank}
	}
	return r
}

// fetch saves one account's payments since from, page by page as they arrive; it returns how many were new.
func (b *Budget) fetch(c *bank.Client, session, uid string, from logic.Day) (int, error) {
	added, page := 0, 0
	seen := map[string]int{}
	err := c.Transactions(uid, from, func(ps []bank.Payment) error {
		var linked int
		b.db.QueryRow("SELECT COUNT(*) FROM bank_link WHERE session_id = ?", session).Scan(&linked)
		if linked == 0 {
			return errors.New("disconnected")
		}
		if page == 0 {
			// Pending payments are sent again, maybe changed, once booked.
			b.db.Exec("DELETE FROM payment WHERE account = ? AND pending = 1 AND day >= ?", uid, int(from))
		}
		page++
		n, err := b.add(uid, "bank", ps, seen)
		added += n
		b.progress(session, func(p *SyncProgress) { p.Received += len(ps); p.Added += n })
		return err
	})
	return added, err
}

// ConsentEnding: the bank's consent ends within days.
func (l Link) ConsentEnding(days int) bool { return l.ValidUntil-time.Now().Unix() < int64(days)*86400 }

// SyncHours are when banks are fetched without the user: 4 a day, as many as banks allow.
var SyncHours = []int{6, 11, 16, 21}

// DueSync: a scheduled fetch time has passed since the last fetch of some bank.
func (b *Budget) DueSync(now time.Time) bool {
	links, err := b.Links()
	if err != nil {
		return false
	}
	var last time.Time
	for _, h := range SyncHours {
		t := time.Date(now.Year(), now.Month(), now.Day(), h, 0, 0, 0, now.Location())
		if t.After(now) {
			t = t.AddDate(0, 0, -1)
		}
		if t.After(last) {
			last = t
		}
	}
	for _, l := range links {
		if l.LastSync < last.Unix() && l.ValidUntil > now.Unix() {
			return true
		}
	}
	return false
}
