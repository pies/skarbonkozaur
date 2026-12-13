package budget

import (
	"database/sql"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"skarbonkozaur/internal/logic"
)

// Polish: labels are shown in Polish.
var Polish = true

// CategoryInfo is a category as the UI shows it.
type CategoryInfo struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Path     string `json:"path"`
	Depth    int    `json:"depth"`
	Spending bool   `json:"spending"`
	Own      bool   `json:"own"`
}

func info(c logic.Category) CategoryInfo {
	return CategoryInfo{string(c), c.Label(Polish), c.PathLabel(Polish), c.Depth(), c.Spending(), c.Own()}
}

// Categories is the whole tree, the user's own included, in order; without OTHER, which only means "not sorted yet".
func (b *Budget) Categories() ([]CategoryInfo, error) {
	all := append([]logic.Category{}, logic.BuiltIn()...)
	rows, err := b.db.Query("SELECT path FROM own_category")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		rows.Scan(&p)
		if c := logic.CategoryOf(p); c != "" {
			all = append(all, c)
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Less(all[j]) })
	var out []CategoryInfo
	for _, c := range all {
		if c != logic.Other {
			out = append(out, info(c))
		}
	}
	return out, nil
}

// Account is an account as the UI shows it.
type Account struct {
	UID      string   `json:"uid"`
	Bank     string   `json:"bank"`
	Name     string   `json:"name"`
	Label    string   `json:"label"`
	IBAN     string   `json:"iban"`
	Currency string   `json:"currency"`
	Balance  *int64   `json:"balance"`
	Product  string   `json:"product"`
	Session  string   `json:"session"`
	Payments int      `json:"payments"`
	Usage    string   `json:"usage"`    // PRIV or ORGA, when the bank says
	Named    bool     `json:"named"`    // the user named it
	Last     string   `json:"last"`     // its newest payment's day, "2026-12-01"
	MostPaid []string `json:"mostPaid"` // the payees it pays most often, the most first
}

func (b *Budget) Accounts() ([]Account, error) {
	h, err := b.household()
	if err != nil {
		return nil, err
	}
	rows, err := b.db.Query(`SELECT uid, bank, name, iban, currency, balance, COALESCE(label, ''), label IS NOT NULL, product, session_id,
		(SELECT COUNT(*) FROM payment p WHERE p.account = a.uid), usage, (SELECT MAX(day) FROM payment p WHERE p.account = a.uid)
		FROM account a ORDER BY bank, uid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		var a Account
		var label string
		var labelled bool
		var last sql.NullInt64
		if err := rows.Scan(&a.UID, &a.Bank, &a.Name, &a.IBAN, &a.Currency, &a.Balance, &label, &labelled, &a.Product, &a.Session, &a.Payments, &a.Usage, &last); err != nil {
			return nil, err
		}
		if last.Valid {
			a.Last = logic.Day(last.Int64).String()
		}
		payer := ""
		if k := h.UserOf(a.Bank); k != "" {
			for _, p := range h.People {
				if p.Key == k {
					payer = p.Name
				}
			}
		}
		a.Label = logic.AccountLabel(a.Bank, a.Name, a.IBAN, a.Currency, payer)
		if labelled && label != "" {
			a.Label = label
			a.Named = true
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		if out[i].MostPaid, err = b.strings(`SELECT payee FROM payment WHERE account = ? AND amount < 0 AND payee <> ''
			GROUP BY payee_key ORDER BY COUNT(*) DESC, MAX(day) DESC LIMIT 4`, out[i].UID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// SetAccountLabel names an account; "" goes back to the made-up name.
func (b *Budget) SetAccountLabel(uid, label string) error {
	var v any
	if l := strings.TrimSpace(label); l != "" {
		v = l
	}
	_, err := b.db.Exec("UPDATE account SET label = ? WHERE uid = ?", v, uid)
	b.changed("banks")
	return err
}

func (b *Budget) household() (*logic.Household, error) {
	rows, err := b.db.Query("SELECT uid, bank, name FROM account")
	if err != nil {
		return nil, err
	}
	var holdings []logic.Holding
	var names []string
	for rows.Next() {
		var h logic.Holding
		rows.Scan(&h.ID, &h.Bank, &h.Name)
		holdings = append(holdings, h)
		names = append(names, h.Name)
	}
	rows.Close()
	parties, err := b.strings("SELECT DISTINCT own_party FROM payment WHERE own_party <> ''")
	if err != nil {
		return nil, err
	}
	// Relatives whose payments the user said only move: their money is shared too. The most paid first.
	holders := logic.NewHolders(names)
	rel, err := b.strings(`SELECT p.payee FROM payment p JOIN rule r ON r.payee_key = p.payee_key AND r.category = 'TRANSFERS'
		GROUP BY p.payee_key ORDER BY COUNT(*) DESC`)
	if err != nil {
		return nil, err
	}
	var sharing []string
	for _, r := range rel {
		if holders.IsFamily(r) && !holders.IsHolder(r) {
			sharing = append(sharing, r)
		}
	}
	chosen, err := b.facts("bank", FactUser)
	if err != nil {
		return nil, err
	}
	return logic.NewHousehold(holdings, parties, sharing, chosen), nil
}

func (b *Budget) strings(q string, args ...any) ([]string, error) {
	rows, err := b.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Person is someone in the household, for "who paid".
type Person struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

func (b *Budget) People() ([]Person, error) {
	h, err := b.household()
	if err != nil {
		return nil, err
	}
	var out []Person
	for _, p := range h.People {
		out = append(out, Person{p.Key, p.Name})
	}
	return out, nil
}

// SetBankUser says who mostly uses a bank's accounts.
func (b *Budget) SetBankUser(bankName, name string) error {
	err := b.setFact("bank", bankName, FactUser, strings.TrimSpace(name))
	b.changed("banks")
	return err
}

// SetPayer says who paid for one payment ("" : worked out).
func (b *Budget) SetPayer(id, person string) error {
	_, err := b.db.Exec("UPDATE payment SET person = ? WHERE id = ?", person, id)
	b.changed("payments")
	return err
}

func (b *Budget) rates() (*logic.Rates, error) {
	ps, err := b.payments("payee_key = ?", "k:"+string(logic.KindExchange))
	if err != nil {
		return nil, err
	}
	var ex []logic.Exchange
	for _, p := range ps {
		ex = append(ex, logic.Exchange{Day: p.Day, Amount: p.Amount, Currency: p.Currency})
	}
	return logic.NewRates(ex), nil
}

// Row is a payment as lists show it.
type Row struct {
	Payment
	Date         string       `json:"date"`
	PLN          int64        `json:"pln"`
	Cat          CategoryInfo `json:"cat"`
	Sure         bool         `json:"sure"`
	AccountLabel string       `json:"accountLabel"`
	Payer        string       `json:"payer"`
}

// Filter picks payments to list. Empty fields don't filter.
type Filter struct {
	Day      string `json:"day"`   // "2026-11-05", instead of a month or year
	Month    string `json:"month"` // "2026-11"
	Year     int    `json:"year"`
	Category string `json:"category"` // with everything under it
	PayeeKey string `json:"payeeKey"`
	Account  string `json:"account"`
	Person   string `json:"person"`
	Query    string `json:"query"`
	Unsure   bool   `json:"unsure"`
	Spent    bool   `json:"spent"` // only money going out
}

func (b *Budget) Rows(f Filter) ([]Row, error) {
	var where []string
	var args []any
	if d, ok := logic.ParseDay(f.Day); ok {
		where = append(where, "day = ?")
		args = append(args, int(d))
	} else if m, ok := logic.ParseMonth(f.Month); ok {
		where = append(where, "day BETWEEN ? AND ?")
		args = append(args, int(m.First()), int(m.Last()))
	} else if f.Year > 0 {
		first, _ := logic.ParseMonth(fmtYear(f.Year) + "-01")
		where = append(where, "day BETWEEN ? AND ?")
		args = append(args, int(first.First()), int((first + 11).Last()))
	}
	if f.Category != "" {
		where = append(where, "(category = ? OR category LIKE ? || '/%')")
		args = append(args, f.Category, f.Category)
	}
	if f.PayeeKey != "" {
		where = append(where, "payee_key = ?")
		args = append(args, f.PayeeKey)
	}
	if f.Account != "" {
		where = append(where, "account = ?")
		args = append(args, f.Account)
	}
	if f.Spent {
		where = append(where, "amount < 0")
	}
	ps, err := b.payments(strings.Join(where, " AND "), args...)
	if err != nil {
		return nil, err
	}
	accounts, err := b.Accounts()
	if err != nil {
		return nil, err
	}
	labels := map[string]string{}
	for _, a := range accounts {
		labels[a.UID] = a.Label
	}
	h, err := b.household()
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, p := range h.People {
		names[p.Key] = p.Name
	}
	r, err := b.rates()
	if err != nil {
		return nil, err
	}
	q := logic.Key(f.Query)
	out := make([]Row, 0, len(ps))
	for i := len(ps) - 1; i >= 0; i-- {
		p := ps[i]
		payer := h.Payer(p.Person, p.OwnParty, p.Account)
		if f.Person != "" && payer != f.Person {
			continue
		}
		sure := logic.Sure(p.Category, p.Source)
		if f.Unsure && sure {
			continue
		}
		if q != "" && !strings.Contains(logic.Key(p.Payee+" "+p.Counterparty+" "+p.Description+" "+p.Note), q) {
			continue
		}
		out = append(out, Row{p, p.Day.String(), r.ToPLN(p.Amount, p.Currency, p.Day), info(p.Category), sure, labels[p.Account], names[payer]})
	}
	return out, nil
}

func fmtYear(y int) string {
	s := "0000" + itoa(y)
	return s[len(s)-4:]
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

// Guesses are the few categories a payment most likely belongs to, the best first.
func (b *Budget) Guesses(id string) ([]CategoryInfo, error) {
	p, err := b.Payment(id)
	if err != nil {
		return nil, err
	}
	l, err := b.learner()
	if err != nil {
		return nil, err
	}
	var before []logic.Category
	if p.PayeeKey != "" {
		ps, err := b.payments("payee_key = ? AND category_source IN ('USER', 'RULE')", p.PayeeKey)
		if err != nil {
			return nil, err
		}
		for _, x := range ps {
			before = append(before, x.Category)
		}
	}
	subject := p.PayeeKey
	if subject == "" {
		subject = "id:" + p.ID
	}
	idea, _ := b.IdeaOf("payee", subject)
	gs := l.Guesses(logic.GuessInput{Text: p.Counterparty + " " + p.Description, Note: p.Note, PayeeKey: p.PayeeKey, PayeeName: p.Payee, MCC: p.MCC,
		BankCategory: p.BankCategory, Before: before, Ideas: idea.Options, Person: logic.IsPerson([]logic.Sides{{Party: p.Counterparty, Text: p.Description}})})
	var out []CategoryInfo
	for _, g := range gs {
		out = append(out, info(g))
	}
	return out, nil
}

// CategoryTotal is a category's spending in a month, as the UI shows it.
type CategoryTotal struct {
	Cat      CategoryInfo    `json:"cat"`
	Spent    int64           `json:"spent"`
	Budget   int64           `json:"budget"`
	Children []CategoryTotal `json:"children"`
}

type Upcoming struct {
	PayeeKey string       `json:"payeeKey"`
	Payee    string       `json:"payee"`
	Cat      CategoryInfo `json:"cat"`
	Usual    int64        `json:"usual"`
	Next     string       `json:"next"`
	Period   string       `json:"period"`
}

// MonthView is a month's summary.
type MonthView struct {
	Month         string          `json:"month"`
	Income        int64           `json:"income"`
	Spent         int64           `json:"spent"`
	HasBudget     bool            `json:"hasBudget"`
	BudgetLeft    int64           `json:"budgetLeft"`
	Categories    []CategoryTotal `json:"categories"`
	Upcoming      []Upcoming      `json:"upcoming"`
	UpcomingTotal int64           `json:"upcomingTotal"`
	Unsure        int             `json:"unsure"`
	UnsureAmount  int64           `json:"unsureAmount"`
	Payments      int             `json:"payments"`
}

func convert(ts []logic.CategoryTotal) []CategoryTotal {
	var out []CategoryTotal
	for _, t := range ts {
		out = append(out, CategoryTotal{info(t.Category), t.Spent, t.Budget, convert(t.Children)})
	}
	return out
}

// Month is the summary of month ("2026-11"), of everyone's payments or one person's.
func (b *Budget) Month(month, person string) (MonthView, error) {
	m, ok := logic.ParseMonth(month)
	if !ok {
		m = logic.Today().Month()
	}
	rows, err := b.Rows(Filter{Month: m.String(), Person: person})
	if err != nil {
		return MonthView{}, err
	}
	splits, err := b.splits()
	if err != nil {
		return MonthView{}, err
	}
	var entries []logic.Entry
	v := MonthView{Month: m.String(), Payments: len(rows)}
	for _, r := range rows {
		// A payment with a receipt counts in the categories of what was bought.
		if lines := splits[r.ID]; len(lines) > 0 && r.Amount != 0 {
			for _, part := range logic.Split(r.Amount, r.Category, lines) {
				entries = append(entries, logic.Entry{Day: r.Day, Amount: r.PLN * part.Amount / r.Amount, Category: part.Category})
			}
		} else {
			entries = append(entries, logic.Entry{Day: r.Day, Amount: r.PLN, Category: r.Category})
		}
		if !r.Sure && r.Category.Spending() {
			v.Unsure++
			v.UnsureAmount += r.PLN
		}
	}
	budgets, err := b.budgets()
	if err != nil {
		return MonthView{}, err
	}
	rec, _, err := b.recurring()
	if err != nil {
		return MonthView{}, err
	}
	s := logic.Summarize(m, entries, budgets, rec, logic.Today())
	v.Income, v.Spent, v.Categories = s.Income, s.Spent, convert(s.Categories)
	for _, c := range s.Categories {
		for _, x := range c.Budgeted() {
			v.HasBudget = true
			v.BudgetLeft += x.Budget - x.Spent
		}
	}
	for _, r := range s.Upcoming {
		v.Upcoming = append(v.Upcoming, Upcoming{r.PayeeKey, r.Payee, info(r.Category), r.Usual, r.Next.String(), string(r.Period)})
		v.UpcomingTotal -= r.Usual
	}
	return v, nil
}

// recurring are the recurring payments found in the last two years: the regular ones, and those the user said aren't.
func (b *Budget) recurring() (regular, irregular []logic.Recurring, err error) {
	today := logic.Today()
	ps, err := b.payments("day >= ?", int(today.AddMonths(-27)))
	if err != nil {
		return nil, nil, err
	}
	r, err := b.rates()
	if err != nil {
		return nil, nil, err
	}
	var in []logic.Payment
	for _, p := range ps {
		in = append(in, logic.Payment{PayeeKey: p.PayeeKey, Payee: p.Payee, Day: p.Day, Amount: r.ToPLN(p.Amount, p.Currency, p.Day), Category: p.Category})
	}
	not, err := b.irregular()
	if err != nil {
		return nil, nil, err
	}
	for _, x := range logic.DetectRecurring(in, today, func(k string) logic.Period {
		if m := logic.Business(k); m != nil {
			return m.Period
		}
		return logic.NoPeriod
	}) {
		if isIrregular(not, x) {
			irregular = append(irregular, x)
		} else {
			regular = append(regular, x)
		}
	}
	return regular, irregular, nil
}

func (b *Budget) irregular() (map[string][]int64, error) {
	rows, err := b.db.Query("SELECT subject, value FROM fact WHERE about = 'recurring' AND field = ?", FactIrregular)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]int64{}
	for rows.Next() {
		var k, v string
		rows.Scan(&k, &v)
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			out[k] = append(out[k], n)
		}
	}
	return out, rows.Err()
}

func isIrregular(not map[string][]int64, r logic.Recurring) bool {
	for _, u := range not[r.PayeeKey] {
		if r.About(u) {
			return true
		}
	}
	return false
}

// RecurringRow is a recurring payment as the UI shows it.
type RecurringRow struct {
	PayeeKey string       `json:"payeeKey"`
	Payee    string       `json:"payee"`
	Cat      CategoryInfo `json:"cat"`
	Period   string       `json:"period"`
	Amount   int64        `json:"amount"`
	Usual    int64        `json:"usual"`
	Monthly  int64        `json:"monthly"`
	Count    int          `json:"count"`
	Last     string       `json:"last"`
	Next     string       `json:"next"`
	Missed   bool         `json:"missed"`
	PriceUp  bool         `json:"priceUp"`
	Regular  bool         `json:"regular"`
}

func (b *Budget) Recurring() ([]RecurringRow, error) {
	reg, irr, err := b.recurring()
	if err != nil {
		return nil, err
	}
	today := logic.Today()
	var out []RecurringRow
	for i, list := range [][]logic.Recurring{reg, irr} {
		for _, r := range list {
			out = append(out, RecurringRow{r.PayeeKey, r.Payee, info(r.Category), string(r.Period), r.Amount, r.Usual, r.Monthly(), r.Count,
				r.Last.String(), r.Next.String(), r.Missed(today), r.PriceUp(), i == 0})
		}
	}
	return out, nil
}

// SetRegular says whether a payment found to repeat is regular: one paid only sometimes isn't expected.
func (b *Budget) SetRegular(payeeKey, payee string, usual int64, regular bool) error {
	if err := b.record("recurring", payeeKey, payee, "regular", fmt.Sprintf("%t %d", regular, usual)); err != nil {
		return err
	}
	not, err := b.irregular()
	if err != nil {
		return err
	}
	r := logic.Recurring{Usual: usual}
	for _, u := range not[payeeKey] {
		if r.About(u) {
			b.db.Exec("DELETE FROM fact WHERE about = 'recurring' AND subject = ? AND field = ? AND value = ?", payeeKey, FactIrregular, fmt.Sprint(u))
		}
	}
	if !regular {
		if _, err := b.db.Exec("INSERT OR IGNORE INTO fact(about, subject, field, value) VALUES('recurring', ?, ?, ?)", payeeKey, FactIrregular, fmt.Sprint(usual)); err != nil {
			return err
		}
	}
	b.changed("payments")
	return nil
}

// Unsorted is a payee the app couldn't sort for sure.
type Unsorted struct {
	Key      string         `json:"key"`
	Name     string         `json:"name"`
	Person   bool           `json:"person"`
	Count    int            `json:"count"`
	Total    int64          `json:"total"`
	Cat      CategoryInfo   `json:"cat"`
	Town     string         `json:"town"`
	Accounts []string       `json:"accounts"`
	Samples  []string       `json:"samples"`
	Guesses  []CategoryInfo `json:"guesses"`
	First    string         `json:"first"` // a payment's id, to sort by
	Asked    bool           `json:"asked"` // Claude was asked about it
	What     string         `json:"what"`  // what Claude or the map said it is
	From     string         `json:"from"`  // who said it: "claude" or "map"
}

// Unsorted are the payees the app isn't sure of: businesses first, then people, the most money first.
func (b *Budget) Unsorted() ([]Unsorted, error) {
	rows, err := b.Rows(Filter{Unsure: true})
	if err != nil {
		return nil, err
	}
	who, err := b.facts("payee", FactWho)
	if err != nil {
		return nil, err
	}
	l, err := b.learner()
	if err != nil {
		return nil, err
	}
	ideas, err := b.ideas("payee")
	if err != nil {
		return nil, err
	}
	byKey := map[string]*Unsorted{}
	sides := map[string][]logic.Sides{}
	var order []string
	for _, r := range rows {
		if !r.Category.Spending() && r.Category != "" {
			continue
		}
		k := r.PayeeKey
		if k == "" {
			k = "id:" + r.ID
		}
		u := byKey[k]
		if u == nil {
			u = &Unsorted{Key: r.PayeeKey, Name: r.Payee, Cat: r.Cat, First: r.ID}
			byKey[k] = u
			order = append(order, k)
		}
		u.Count++
		u.Total += r.PLN
		if u.Town == "" {
			u.Town = logic.ReadBankText(r.Counterparty, r.Description).Town
		}
		if !containsStr(u.Accounts, r.AccountLabel) {
			u.Accounts = append(u.Accounts, r.AccountLabel)
		}
		if s := strings.TrimSpace(r.Counterparty + " " + r.Description); len(u.Samples) < 3 && !containsStr(u.Samples, s) {
			u.Samples = append(u.Samples, s)
		}
		sides[k] = append(sides[k], logic.Sides{Party: r.Counterparty, Text: r.Description})
	}
	var out []Unsorted
	for _, k := range order {
		u := byKey[k]
		if v, ok := who[u.Key]; ok {
			u.Person = v == "person"
		} else {
			u.Person = logic.IsPerson(sides[k])
		}
		s := sides[k][0]
		subject := u.Key
		if subject == "" {
			subject = "id:" + u.First
		}
		idea := ideas[subject]
		u.Asked, u.What, u.From = idea.Source == "claude", idea.What, idea.Source
		for _, g := range l.Guesses(logic.GuessInput{Text: s.Party + " " + s.Text, PayeeKey: u.Key, PayeeName: u.Name, Person: u.Person, Ideas: idea.Options}) {
			u.Guesses = append(u.Guesses, info(g))
		}
		out = append(out, *u)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Person != out[j].Person {
			return !out[i].Person
		}
		return abs(out[i].Total) > abs(out[j].Total)
	})
	return out, nil
}

func containsStr(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func abs(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

// YearBar is one month's spending, for the chart.
type YearBar struct {
	Month  string `json:"month"`
	Spent  int64  `json:"spent"`
	Income int64  `json:"income"`
}

// LastMonths is the spending of the n months up to month.
func (b *Budget) LastMonths(month string, n int, person string) ([]YearBar, error) {
	m, ok := logic.ParseMonth(month)
	if !ok {
		m = logic.Today().Month()
	}
	var out []YearBar
	for x := m - logic.Month(n-1); x <= m; x++ {
		rows, err := b.Rows(Filter{Month: x.String(), Person: person})
		if err != nil {
			return nil, err
		}
		bar := YearBar{Month: x.String()}
		for _, r := range rows {
			if r.Category.Spending() {
				bar.Spent -= r.PLN
			} else if r.Category == logic.Income {
				bar.Income += r.PLN
			}
		}
		out = append(out, bar)
	}
	return out, nil
}

// FactIgnored marks a payee (or a payment without one) the user doesn't want to sort out now: a small BLIK payment to a
// number they don't know. It stays out of the sort-out list, in its own place, until they come back to it.
const FactIgnored = "ignored"

func ignoredSubject(u Unsorted) (about, subject string) {
	if u.Key != "" {
		return "payee", u.Key
	}
	return "payment", u.First
}

// SetIgnored puts a payee (or, for one without a key, the payment paymentID) aside, or brings it back.
func (b *Budget) SetIgnored(payeeKey, paymentID, name string, ignored bool) error {
	about, subject := "payee", payeeKey
	if payeeKey == "" {
		about, subject = "payment", paymentID
	}
	if err := b.record(about, subject, name, FactIgnored, map[bool]string{true: "yes"}[ignored]); err != nil {
		return err
	}
	err := b.setFact(about, subject, FactIgnored, map[bool]string{true: "yes"}[ignored])
	b.changed("payments")
	return err
}

func (b *Budget) ignored() (map[string]bool, error) {
	rows, err := b.db.Query("SELECT about, subject FROM fact WHERE field = ? AND about IN ('payee', 'payment')", FactIgnored)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var a, s string
		rows.Scan(&a, &s)
		out[a+":"+s] = true
	}
	return out, rows.Err()
}

// SortOut is what the sort-out window shows: payees to sort, and those put aside.
type SortOut struct {
	ToSort  []Unsorted `json:"toSort"`
	Ignored []Unsorted `json:"ignored"`
}

func (b *Budget) SortOut() (SortOut, error) {
	all, err := b.Unsorted()
	if err != nil {
		return SortOut{}, err
	}
	ig, err := b.ignored()
	if err != nil {
		return SortOut{}, err
	}
	var out SortOut
	for _, u := range all {
		a, s := ignoredSubject(u)
		if ig[a+":"+s] {
			out.Ignored = append(out.Ignored, u)
		} else {
			out.ToSort = append(out.ToSort, u)
		}
	}
	return out, nil
}

// BankUsers is who mostly uses each bank's accounts, by bank name.
func (b *Budget) BankUsers() (map[string]string, error) { return b.facts("bank", FactUser) }
