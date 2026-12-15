package budget

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"skarbonkozaur/internal/ai"
	"skarbonkozaur/internal/places"
	"skarbonkozaur/internal/registry"
	"skarbonkozaur/internal/bank"
	"skarbonkozaur/internal/logic"
	"skarbonkozaur/internal/receipt"
)

// SortVersion goes up when the sorting rules change: saved payments are then sorted again.
const SortVersion = 1

// Budget is the household's money: everything the app knows and does.
type Budget struct {
	db  *sql.DB
	dir string // the data dir; "" in tests
	// adding: one at a time, since two banks are fetched at once and each payment is compared with the saved ones.
	adding sync.Mutex
	// Changed is called after anything shown may have changed (set by the UI).
	Changed func(what string)
	Secrets Secrets
	// ShopSender sends the shops' requests instead of the internet, in tests.
	ShopSender receipt.Sender
	// Brain answers instead of Claude, in tests.
	Brain ai.Brain
	// Registers are the public business registers; tests give their own.
	Registers *registry.Registers
	// Places are the businesses on the map, loaded when first needed; tests give their own.
	Places *places.Index

	syncMu  sync.Mutex
	syncing map[string]*SyncProgress
}

// Payment is a saved payment.
type Payment struct {
	ID           string         `json:"id"`
	Account      string         `json:"account"`
	Day          logic.Day      `json:"-"`
	Amount       int64          `json:"amount"`
	Currency     string         `json:"currency"`
	Counterparty string         `json:"counterparty"`
	Description  string         `json:"description"`
	PayeeKey     string         `json:"payeeKey"`
	Payee        string         `json:"payee"`
	MCC          string         `json:"mcc"`
	BankCategory string         `json:"bankCategory"`
	Pending      bool           `json:"pending"`
	Category     logic.Category `json:"category"`
	Source       logic.Source   `json:"source"`
	Origin       string         `json:"origin"`
	OtherAccount string         `json:"otherAccount"`
	OwnParty     string         `json:"ownParty"`
	Person       string         `json:"person"`
	Note         string         `json:"note"`
}

// Fields of facts.
const (
	FactName      = "name" // a payee's real name
	FactSame      = "same" // a payee is the same as another one (value: its key)
	FactWho       = "who"  // "person" or "business"
	FactUser      = "user" // who mostly uses a bank
	FactTag       = "tag"
	FactIrregular = "irregular" // a recurring payment paid only sometimes (value: its usual amount)
)

// Open opens the budget kept in dir.
func Open(dir string, secrets Secrets) (*Budget, error) {
	db, err := OpenDB(filepath.Join(dir, "budget.db"))
	if err != nil {
		return nil, err
	}
	b := &Budget{db: db, dir: dir, Secrets: secrets, syncing: map[string]*SyncProgress{}}
	return b, nil
}

// OpenMemory is an empty budget, for tests.
func OpenMemory() (*Budget, error) {
	db, err := OpenDB(":memory:")
	if err != nil {
		return nil, err
	}
	return &Budget{db: db, Secrets: memSecrets{}, syncing: map[string]*SyncProgress{}}, nil
}

func (b *Budget) Close() error { return b.db.Close() }

func (b *Budget) changed(what string) {
	if b.Changed != nil {
		b.Changed(what)
	}
}

// ---- Settings and log ----

func (b *Budget) setting(key string) string {
	var v string
	_ = b.db.QueryRow("SELECT value FROM setting WHERE key = ?", key).Scan(&v)
	return v
}

func (b *Budget) setSetting(key, value string) error {
	if value == "" {
		_, err := b.db.Exec("DELETE FROM setting WHERE key = ?", key)
		return err
	}
	_, err := b.db.Exec("INSERT INTO setting(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value", key, value)
	return err
}

// Log adds a line to the activity log, shown in the status line.
func (b *Budget) Log(format string, args ...any) {
	_, _ = b.db.Exec("INSERT INTO log(at, text) VALUES(?, ?)", time.Now().Unix(), fmt.Sprintf(format, args...))
	_, _ = b.db.Exec("DELETE FROM log WHERE id <= (SELECT MAX(id) - 500 FROM log)")
	b.changed("log")
}

type LogLine struct {
	At   int64  `json:"at"`
	Text string `json:"text"`
}

func (b *Budget) LogLines() ([]LogLine, error) {
	rows, err := b.db.Query("SELECT at, text FROM log ORDER BY id DESC LIMIT 200")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LogLine
	for rows.Next() {
		var l LogLine
		if err := rows.Scan(&l.At, &l.Text); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ---- Payments ----

const paymentCols = "id, account, day, amount, currency, counterparty, description, payee_key, payee, mcc, bank_category, pending, category, category_source, origin, other_account, own_party, person, note"

func scanPayments(rows *sql.Rows, err error) ([]Payment, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Payment
	for rows.Next() {
		var p Payment
		var day int
		if err := rows.Scan(&p.ID, &p.Account, &day, &p.Amount, &p.Currency, &p.Counterparty, &p.Description, &p.PayeeKey, &p.Payee, &p.MCC, &p.BankCategory,
			&p.Pending, &p.Category, &p.Source, &p.Origin, &p.OtherAccount, &p.OwnParty, &p.Person, &p.Note); err != nil {
			return nil, err
		}
		p.Day = logic.Day(day)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (b *Budget) payments(where string, args ...any) ([]Payment, error) {
	q := "SELECT " + paymentCols + " FROM payment"
	if where != "" {
		q += " WHERE " + where
	}
	return scanPayments(b.db.Query(q+" ORDER BY day, id", args...))
}

func (b *Budget) Payment(id string) (Payment, error) {
	ps, err := b.payments("id = ?", id)
	if err != nil {
		return Payment{}, err
	}
	if len(ps) == 0 {
		return Payment{}, errors.New("no such payment")
	}
	return ps[0], nil
}

type execer interface {
	Exec(string, ...any) (sql.Result, error)
}

func insertPayment(e execer, p Payment) (bool, error) {
	r, err := e.Exec("INSERT OR IGNORE INTO payment("+paymentCols+") VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		p.ID, p.Account, int(p.Day), p.Amount, p.Currency, p.Counterparty, p.Description, p.PayeeKey, p.Payee, p.MCC, p.BankCategory,
		p.Pending, string(p.Category), string(p.Source), p.Origin, p.OtherAccount, p.OwnParty, p.Person, p.Note)
	if err != nil {
		return false, err
	}
	n, _ := r.RowsAffected()
	return n > 0, nil
}

// sorted is how a payment is sorted now: its payee and category.
type sorted struct {
	payeeKey, payee string
	category        logic.Category
	source          logic.Source
}

func (b *Budget) updateSorted(e execer, id string, s sorted) error {
	_, err := e.Exec("UPDATE payment SET payee_key = ?, payee = ?, category = ?, category_source = ? WHERE id = ?", s.payeeKey, s.payee, string(s.category), string(s.source), id)
	return err
}

func (b *Budget) facts(about, field string) (map[string]string, error) {
	rows, err := b.db.Query("SELECT subject, value FROM fact WHERE about = ? AND field = ?", about, field)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var s, v string
		if err := rows.Scan(&s, &v); err != nil {
			return nil, err
		}
		out[s] = v
	}
	return out, rows.Err()
}

func (b *Budget) setFact(about, subject, field, value string) error {
	if _, err := b.db.Exec("DELETE FROM fact WHERE about = ? AND subject = ? AND field = ?", about, subject, field); err != nil {
		return err
	}
	if value == "" {
		return nil
	}
	_, err := b.db.Exec("INSERT INTO fact(about, subject, field, value) VALUES(?, ?, ?, ?)", about, subject, field, value)
	return err
}

// said is what the user said about payees, which changes how payments are read.
func (b *Budget) said() (*logic.Said, error) {
	names, err := b.facts("payee", FactName)
	if err != nil {
		return nil, err
	}
	merged, err := b.facts("payee", FactSame)
	if err != nil {
		return nil, err
	}
	rows, err := b.db.Query("SELECT DISTINCT payee_key, payee, description FROM payment WHERE description LIKE '%DO: 4%' AND payee_key NOT LIKE 'phone:%'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var named []logic.Named
	for rows.Next() {
		var n logic.Named
		if err := rows.Scan(&n.Key, &n.Name, &n.Description); err != nil {
			return nil, err
		}
		named = append(named, n)
	}
	return &logic.Said{Names: names, Merged: merged, Phones: logic.PhonesOf(named)}, rows.Err()
}

func (b *Budget) holders() (*logic.Holders, error) {
	rows, err := b.db.Query("SELECT name FROM account")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		names = append(names, n)
	}
	return logic.NewHolders(names), rows.Err()
}

// learner learns from what the user said about payees and payments.
func (b *Budget) learner() (*logic.Learner, error) {
	rows, err := b.db.Query("SELECT about, subject, words, value FROM answer WHERE field = 'category' AND undone = 0 AND about IN ('payee', 'payment') AND value IS NOT NULL ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var taught []logic.Taught
	for rows.Next() {
		var about, subject, words, value string
		if err := rows.Scan(&about, &subject, &words, &value); err != nil {
			return nil, err
		}
		if c := logic.CategoryOf(value); c != "" {
			taught = append(taught, logic.Taught{Subject: about + ":" + subject, Words: words, Category: c})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	l := logic.NewLearner(taught)
	// Until the user has picked enough, the categories most payments already have are the likeliest.
	if len(l.Usual) < logic.MaxGuesses {
		common, err := b.strings("SELECT category FROM payment WHERE category != '' GROUP BY category ORDER BY COUNT(*) DESC LIMIT 12")
		if err != nil {
			return nil, err
		}
		for _, c := range common {
			if c := logic.Category(c); c.Spending() && !slices.Contains(l.Usual, c) {
				l.Usual = append(l.Usual, c)
			}
		}
	}
	return l, nil
}

func (b *Budget) rules() (map[string]logic.Category, error) {
	rows, err := b.db.Query("SELECT payee_key, category FROM rule")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]logic.Category{}
	for rows.Next() {
		var k, c string
		if err := rows.Scan(&k, &c); err != nil {
			return nil, err
		}
		out[k] = logic.CategoryOf(c)
	}
	return out, rows.Err()
}

// sorter reads and sorts payments with what is known now.
type sorter struct {
	said *logic.Said
	cat  *logic.Categorizer
}

func (b *Budget) sorter() (*sorter, error) {
	said, err := b.said()
	if err != nil {
		return nil, err
	}
	h, err := b.holders()
	if err != nil {
		return nil, err
	}
	l, err := b.learner()
	if err != nil {
		return nil, err
	}
	r, err := b.rules()
	if err != nil {
		return nil, err
	}
	ideas, err := b.sureIdeas("payee", false)
	if err != nil {
		return nil, err
	}
	return &sorter{said, &logic.Categorizer{Holders: h, Learner: l, Rules: r, Ideas: ideas}}, nil
}

func (s *sorter) sort(counterparty, description string, amount int64, mcc, bankCategory string) sorted {
	p := s.said.Payee(counterparty, description)
	c, why := s.cat.Categorize(p, counterparty+" "+description, amount, mcc, bankCategory, counterparty)
	return sorted{p.Key, p.Name, c, why}
}

// resorted is p sorted again; what the user set by hand stays.
func (s *sorter) resorted(p Payment) sorted {
	n := s.sort(p.Counterparty, p.Description, p.Amount, p.MCC, p.BankCategory)
	if p.Source == logic.SourceUser {
		n.category, n.source = p.Category, p.Source
	}
	return n
}

func hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:10])
}

// add saves payments not seen before; it returns how many were new. seen counts how often each payment was seen,
// shared by the pages of one download.
func (b *Budget) add(account, origin string, payments []bank.Payment, seen map[string]int) (int, error) {
	b.adding.Lock()
	defer b.adding.Unlock()
	s, err := b.sorter()
	if err != nil {
		return 0, err
	}
	tx, err := b.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	added := 0
	for _, p := range payments {
		base := p.Reference
		if base == "" {
			base = hash(fmt.Sprintf("%s|%d|%s|%s", p.Day, p.Amount, p.Counterparty, p.Description))
		}
		// Identical payments in one file (two coffees) are both kept.
		seen[base]++
		id := origin + ":" + account + ":" + base
		if p.Reference == "" && seen[base] > 1 {
			id += fmt.Sprintf(":%d", seen[base])
		}
		if p.Raw != "" {
			if _, err := tx.Exec("INSERT INTO bank_raw(kind, id, at, json) VALUES('payment', ?, ?, ?) ON CONFLICT(kind, id) DO UPDATE SET at = excluded.at, json = excluded.json", id, now, p.Raw); err != nil {
				return 0, err
			}
		}
		var exists int
		if err := tx.QueryRow("SELECT COUNT(*) FROM payment WHERE id = ?", id).Scan(&exists); err != nil {
			return 0, err
		}
		if exists > 0 {
			// Fields added later are filled in when the bank sends the payment again.
			if _, err := tx.Exec("UPDATE payment SET other_account = CASE WHEN other_account = '' THEN ? ELSE other_account END, own_party = CASE WHEN own_party = '' THEN ? ELSE own_party END, pending = ? WHERE id = ?",
				p.OtherAccount, p.OwnParty, p.Pending, id); err != nil {
				return 0, err
			}
			continue
		}
		so := s.sort(p.Counterparty, p.Description, p.Amount, p.MCC, p.BankCategory)
		// The same payment may already be here from the other source (a CSV and the bank sync): same amount and payee
		// within two days. Banks word descriptions differently in each, so an unrecognised payee on either side also counts.
		var dup int
		if err := tx.QueryRow("SELECT COUNT(*) FROM payment WHERE amount = ? AND day BETWEEN ? AND ? AND origin <> ? AND (payee_key = ? OR payee_key = '' OR ? = '')",
			p.Amount, int(p.Day)-2, int(p.Day)+2, origin, so.payeeKey, so.payeeKey).Scan(&dup); err != nil {
			return 0, err
		}
		if dup > 0 {
			continue
		}
		cur := p.Currency
		if cur == "" {
			cur = "PLN"
		}
		ok, err := insertPayment(tx, Payment{ID: id, Account: account, Day: p.Day, Amount: p.Amount, Currency: cur, Counterparty: p.Counterparty,
			Description: p.Description, PayeeKey: so.payeeKey, Payee: so.payee, MCC: p.MCC, BankCategory: p.BankCategory, Pending: p.Pending,
			Category: so.category, Source: so.source, Origin: origin, OtherAccount: p.OtherAccount, OwnParty: p.OwnParty})
		if err != nil {
			return 0, err
		}
		if ok {
			added++
		}
	}
	return added, tx.Commit()
}

// ImportCSV adds the payments in a bank's CSV export.
func (b *Budget) ImportCSV(data []byte) (bankName string, added, total int, err error) {
	f, err := bank.ParseCSV(bank.DecodeCSV(data))
	if err != nil {
		return "", 0, 0, err
	}
	id := f.Account
	if id == "" {
		id = f.Bank
	}
	account := "csv:" + id
	name := "CSV"
	if len(f.Account) >= 4 {
		name = "…" + f.Account[len(f.Account)-4:]
	}
	if _, err := b.db.Exec("INSERT INTO account(uid, bank, name, iban) VALUES(?, ?, ?, ?) ON CONFLICT(uid) DO NOTHING", account, f.Bank, name, f.Account); err != nil {
		return "", 0, 0, err
	}
	added, err = b.add(account, "csv", f.Payments, map[string]int{})
	if err != nil {
		return "", 0, 0, err
	}
	if added > 0 {
		if err := b.markHomeTransfers(); err != nil {
			return "", 0, 0, err
		}
	}
	b.Log("CSV z %s: %d nowych płatności z %d", f.Bank, added, len(f.Payments))
	b.changed("payments")
	return f.Bank, added, len(f.Payments), nil
}

// Resort sorts the saved payments again when the rules have improved (SortVersion went up) or an account brought a new
// family name. What the user set stays.
func (b *Budget) Resort(force bool) error {
	h, err := b.holders()
	if err != nil {
		return err
	}
	var surnames []string
	for s := range h.Surnames {
		surnames = append(surnames, s)
	}
	sort.Strings(surnames)
	version := fmt.Sprintf("%d %s", SortVersion, strings.Join(surnames, " "))
	if !force && b.setting("sortedWith") == version {
		return nil
	}
	if err := b.resortAll(); err != nil {
		return err
	}
	if err := b.markHomeTransfers(); err != nil {
		return err
	}
	return b.setSetting("sortedWith", version)
}

func (b *Budget) resortAll() error {
	b.adding.Lock()
	defer b.adding.Unlock()
	all, err := b.payments("")
	if err != nil {
		return err
	}
	s, err := b.sorter()
	if err != nil {
		return err
	}
	// Payees may be named differently now: the user's rules follow them, and so does everything else said about a
	// payee, when all of its payments have one new key.
	now := map[string]string{}
	byOld := map[string]map[string]int{}
	for _, p := range all {
		k := s.said.Payee(p.Counterparty, p.Description).Key
		now[p.ID] = k
		if p.PayeeKey != "" {
			if byOld[p.PayeeKey] == nil {
				byOld[p.PayeeKey] = map[string]int{}
			}
			byOld[p.PayeeKey][k]++
		}
	}
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for was, to := range byOld {
		if len(to) != 1 {
			continue
		}
		for k := range to {
			if k == was || k == "" {
				continue
			}
			for _, q := range []string{
				"UPDATE OR IGNORE rule SET payee_key = ? WHERE payee_key = ?",
				"UPDATE OR IGNORE fact SET subject = ? WHERE about = 'payee' AND subject = ?",
				"UPDATE answer SET subject = ? WHERE about = 'payee' AND subject = ?",
			} {
				if _, err := tx.Exec(q, k, was); err != nil {
					return err
				}
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s, err = b.sorter(); err != nil {
		return err
	}
	tx, err = b.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, p := range all {
		n := s.resorted(p)
		if n.payeeKey != p.PayeeKey || n.payee != p.Payee || n.category != p.Category || n.source != p.Source {
			if err := b.updateSorted(tx, p.ID, n); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// markHomeTransfers puts transfers between the connected accounts under own transfers, whatever the other side is called,
// and what is sent to the household's children under pocket money.
func (b *Budget) markHomeTransfers() error {
	b.adding.Lock()
	defer b.adding.Unlock()
	h, err := b.holders()
	if err != nil {
		return err
	}
	all, err := b.payments("payee_key NOT LIKE 'm:%' AND payee_key NOT LIKE 'k:%'")
	if err != nil {
		return err
	}
	var numbers []string
	rows, err := b.db.Query("SELECT iban FROM account WHERE iban <> ''")
	if err != nil {
		return err
	}
	for rows.Next() {
		var n string
		rows.Scan(&n)
		numbers = append(numbers, n)
	}
	rows.Close()
	var transfers []Payment
	var moves []logic.Move
	for _, p := range all {
		if logic.ReadBankText(p.Counterparty, p.Description).Kind != logic.KindTransfer {
			continue
		}
		transfers = append(transfers, p)
		moves = append(moves, logic.Move{ID: p.ID, Account: p.Account, Day: p.Day, Amount: p.Amount, Currency: p.Currency, OtherAccount: p.OtherAccount, Family: h.IsFamily(p.Counterparty)})
	}
	own := logic.OwnTransfers(moves, numbers)
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var relatives []logic.Named
	for _, p := range transfers {
		if own[p.ID] {
			if p.Category != logic.Transfers && p.Source != logic.SourceUser && p.Source != logic.SourceRule {
				if _, err := tx.Exec("UPDATE payment SET category = ?, category_source = ? WHERE id = ?", string(logic.Transfers), string(logic.SourceOwn), p.ID); err != nil {
					return err
				}
			}
			continue
		}
		if h.IsFamily(p.Counterparty) && !h.IsHolder(p.Counterparty) {
			relatives = append(relatives, logic.Named{Key: p.PayeeKey, Name: p.Counterparty, Description: p.Description})
		}
	}
	children := logic.ChildrenOf(relatives)
	for _, p := range transfers {
		// Only what the app put there itself: not what the user said about a relative.
		if children[p.PayeeKey] && p.Amount < 0 && p.Category == logic.Family && p.Source == logic.SourceKeyword {
			if _, err := tx.Exec("UPDATE payment SET category = ? WHERE id = ?", string(logic.PocketMoney), p.ID); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (b *Budget) record(about, subject, words, field, value string) error {
	var v any
	if value != "" {
		v = value
	}
	_, err := b.db.Exec("INSERT INTO answer(at, about, subject, words, field, value) VALUES(?, ?, ?, ?, ?, ?)", time.Now().Unix(), about, subject, words, field, v)
	return err
}

// keep saves a category of the user's own, so it is offered again.
func (b *Budget) keep(c logic.Category) error {
	for _, p := range c.Path() {
		if p.Own() {
			if _, err := b.db.Exec("INSERT OR IGNORE INTO own_category(path) VALUES(?)", string(p)); err != nil {
				return err
			}
		}
	}
	return nil
}

// SetCategory puts one payment, or every payment to its payee (forPayee), in c. It returns how many other payees the app
// could work out from that.
func (b *Budget) SetCategory(id string, c logic.Category, forPayee bool) (int, error) {
	p, err := b.Payment(id)
	if err != nil {
		return 0, err
	}
	if err := b.keep(c); err != nil {
		return 0, err
	}
	if forPayee && p.PayeeKey != "" {
		if err := b.SetPayeeCategory(p.PayeeKey, p.Payee, c); err != nil {
			return 0, err
		}
		if _, err := b.db.Exec("UPDATE payment SET category = ?, category_source = ? WHERE id = ?", string(c), string(logic.SourceRule), id); err != nil {
			return 0, err
		}
	} else {
		if err := b.record("payment", id, p.Payee, "category", string(c)); err != nil {
			return 0, err
		}
		if _, err := b.db.Exec("UPDATE payment SET category = ?, category_source = ? WHERE id = ?", string(c), string(logic.SourceUser), id); err != nil {
			return 0, err
		}
	}
	n, err := b.applyLearned()
	b.changed("payments")
	return n, err
}

// SetPayeeCategory puts every payment to a payee in c, also those to come; payments the user sorted one by one stay.
func (b *Budget) SetPayeeCategory(key, name string, c logic.Category) error {
	if err := b.keep(c); err != nil {
		return err
	}
	if err := b.record("payee", key, name, "category", string(c)); err != nil {
		return err
	}
	if _, err := b.db.Exec("INSERT INTO rule(payee_key, category) VALUES(?, ?) ON CONFLICT(payee_key) DO UPDATE SET category = excluded.category", key, string(c)); err != nil {
		return err
	}
	if _, err := b.db.Exec("UPDATE payment SET category = ?, category_source = ? WHERE payee_key = ? AND category_source <> ?", string(c), string(logic.SourceRule), key, string(logic.SourceUser)); err != nil {
		return err
	}
	_, err := b.applyLearned()
	b.changed("payments")
	return err
}

// applyLearned goes over the payments the app wasn't sure of with what it knows now; it returns how many payees it has
// newly worked out.
func (b *Budget) applyLearned() (int, error) {
	b.adding.Lock()
	defer b.adding.Unlock()
	unsure, err := b.payments("category_source IN ('MCC', 'BANK', 'DEFAULT', 'LEARNED')")
	if err != nil {
		return 0, err
	}
	s, err := b.sorter()
	if err != nil {
		return 0, err
	}
	payees := map[string]bool{}
	tx, err := b.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, p := range unsure {
		n := s.sort(p.Counterparty, p.Description, p.Amount, p.MCC, p.BankCategory)
		if n.payeeKey != p.PayeeKey {
			continue
		}
		if n.source == logic.SourceLearned && p.Source != n.source {
			payees[p.PayeeKey] = true
		}
		if n.category != p.Category || n.source != p.Source {
			if err := b.updateSorted(tx, p.ID, sorted{p.PayeeKey, p.Payee, n.category, n.source}); err != nil {
				return 0, err
			}
		}
	}
	return len(payees), tx.Commit()
}

// SetPayeeName says what the payee with key is really called ("" takes it back to what the bank says). One the app knows
// ("Action") is from then on that business, with its category. It returns the payee's key now.
func (b *Budget) SetPayeeName(key, was, name string) (string, error) {
	name = strings.TrimSpace(name)
	if err := b.record("payee", key, was, FactName, name); err != nil {
		return "", err
	}
	before := ""
	if old, _ := b.facts("payee", FactName); old[key] != "" {
		if m := logic.KnownMerchant(old[key]); m != nil {
			before = m.Key()
		}
	}
	if err := b.setFact("payee", key, FactName, name); err != nil {
		return "", err
	}
	now := key
	if m := logic.KnownMerchant(name); name != "" && m != nil {
		now = m.Key()
		// What was said about the payee goes to the business it is.
		if _, err := b.db.Exec("UPDATE OR IGNORE rule SET payee_key = ? WHERE payee_key = ?", now, key); err != nil {
			return "", err
		}
	}
	b.adding.Lock()
	ps, err := b.payments("payee_key IN (?, ?)", key, before)
	if err == nil {
		var s *sorter
		if s, err = b.sorter(); err == nil {
			for _, p := range ps {
				n := s.resorted(p)
				// A shop named by a receipt isn't in the bank's text.
				if n.payeeKey != key && n.payeeKey != now {
					continue
				}
				if err = b.updateSorted(b.db, p.ID, n); err != nil {
					break
				}
			}
		}
	}
	b.adding.Unlock()
	if err != nil {
		return "", err
	}
	b.changed("payments")
	return now, nil
}

// SetNote gives a payment (or its payee) a plain description of what it was.
func (b *Budget) SetNote(id, note string) error {
	p, err := b.Payment(id)
	if err != nil {
		return err
	}
	if err := b.record("payment", id, p.Payee, "note", note); err != nil {
		return err
	}
	_, err = b.db.Exec("UPDATE payment SET note = ? WHERE id = ?", strings.TrimSpace(note), id)
	b.changed("payments")
	return err
}

// SetWho says whether a payee is a person or a business.
func (b *Budget) SetWho(key, name string, person bool) error {
	v := "business"
	if person {
		v = "person"
	}
	if err := b.record("payee", key, name, FactWho, v); err != nil {
		return err
	}
	err := b.setFact("payee", key, FactWho, v)
	b.changed("payments")
	return err
}

// SetBudget sets the monthly budget for c; 0 removes it.
func (b *Budget) SetBudget(c logic.Category, monthly int64) error {
	if err := b.record("budget", string(c), string(c), "monthly", fmt.Sprint(monthly)); err != nil {
		return err
	}
	var err error
	if monthly <= 0 {
		_, err = b.db.Exec("DELETE FROM budget WHERE category = ?", string(c))
	} else {
		_, err = b.db.Exec("INSERT INTO budget(category, monthly) VALUES(?, ?) ON CONFLICT(category) DO UPDATE SET monthly = excluded.monthly", string(c), monthly)
	}
	b.changed("budgets")
	return err
}

func (b *Budget) budgets() (map[logic.Category]int64, error) {
	rows, err := b.db.Query("SELECT category, monthly FROM budget")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[logic.Category]int64{}
	for rows.Next() {
		var c string
		var m int64
		if err := rows.Scan(&c, &m); err != nil {
			return nil, err
		}
		if cat := logic.CategoryOf(c); cat != "" {
			out[cat] = m
		}
	}
	return out, rows.Err()
}

// AddCategory makes a category of the user's own called title under parent.
func (b *Budget) AddCategory(parent logic.Category, title string) (logic.Category, error) {
	c := logic.OwnCategory(parent, title)
	if c == "" {
		return "", errors.New("the category needs a name")
	}
	if err := b.record("tree", string(c), title, "added", string(c)); err != nil {
		return "", err
	}
	return c, b.keep(c)
}

// RemoveCategory removes a category the user added; its payments, rules and budget go to the one above.
func (b *Budget) RemoveCategory(c logic.Category) error {
	if !c.Own() {
		return errors.New("only your own categories can be removed")
	}
	to := c.Parent()
	if to == "" {
		to = logic.Other
	}
	if err := b.record("tree", string(c), c.Label(false), "removed", string(to)); err != nil {
		return err
	}
	for _, q := range []string{"UPDATE payment SET category = ?1 WHERE category = ?2 OR category LIKE ?2 || '/%'",
		"UPDATE rule SET category = ?1 WHERE category = ?2 OR category LIKE ?2 || '/%'",
		"DELETE FROM budget WHERE category = ?2 OR category LIKE ?2 || '/%'",
		"DELETE FROM own_category WHERE path = ?2 OR path LIKE ?2 || '/%'"} {
		if _, err := b.db.Exec(q, string(to), string(c)); err != nil {
			return err
		}
	}
	b.changed("payments")
	return nil
}

// BudgetList is every monthly budget, by category.
func (b *Budget) BudgetList() (map[string]int64, error) {
	m, err := b.budgets()
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for c, v := range m {
		out[string(c)] = v
	}
	return out, nil
}

// Setting is one of the app's own settings ("" if not set).
func (b *Budget) Setting(key string) string { return b.setting("app." + key) }

func (b *Budget) SaveSetting(key, value string) error { return b.setSetting("app."+key, value) }
