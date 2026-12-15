package budget

import (
	"database/sql"
	"strings"
	"time"

	"skarbonkozaur/internal/ai"
	"skarbonkozaur/internal/logic"
)

// Claude, with the user's own API key, says what unknown products and payees are, and names bank accounts. Only names
// are sent: no amounts, dates, account numbers or transfer titles.

// FactNamed marks an account Claude was asked to name, so it isn't asked again.
const FactNamed = "named"

// AIKey is the user's Anthropic API key; "" when there is none.
func (b *Budget) AIKey() string { return b.Secrets.Get("ai.key") }

// SetAIKey keeps the key in the keyring; "" removes it.
func (b *Budget) SetAIKey(key string) error {
	err := b.Secrets.Set("ai.key", strings.TrimSpace(key))
	b.changed("settings")
	return err
}

// AIModel is the model asked; one of ai.Models.
func (b *Budget) AIModel() string {
	m := b.setting("ai.model")
	for _, x := range ai.Models {
		if x == m {
			return m
		}
	}
	return ai.Models[0]
}

func (b *Budget) SetAIModel(m string) error { return b.setSetting("ai.model", m) }

// AIVia is how Claude is asked: "code" (Claude Code on this computer, with the user's subscription) or "api" (an
// API key). Claude Code when it is installed, unless the user chose the key.
func (b *Budget) AIVia() string {
	if v := b.setting("ai.via"); v == "api" || v == "code" {
		return v
	}
	if ai.FindCode() != "" {
		return "code"
	}
	return "api"
}

func (b *Budget) SetAIVia(v string) error { return b.setSetting("ai.via", v) }

func (b *Budget) brain() ai.Brain {
	if b.Brain != nil {
		return b.Brain
	}
	// Not from tests (no data dir): they give their own Brain.
	if b.AIVia() == "code" && b.dir != "" {
		if p := ai.FindCode(); p != "" {
			return &ai.Code{Path: p, Model: b.AIModel()}
		}
	}
	if k := b.AIKey(); k != "" {
		return ai.New(k, b.AIModel())
	}
	return nil
}

// HasAI says if Claude can be asked.
func (b *Budget) HasAI() bool { return b.brain() != nil }

// Idea is what Claude made of something.
type Idea struct {
	Name, What string
	Sure       bool
	Options    []logic.Category
	Source     string // "claude", or "map" when only the map was asked
	Web        string // what a web search found
}

func (b *Budget) ideas(about string) (map[string]Idea, error) {
	rows, err := b.db.Query("SELECT subject, name, what, sure, options, source, web FROM idea WHERE about = ?", about)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Idea{}
	for rows.Next() {
		var subject, options string
		var i Idea
		if err := rows.Scan(&subject, &i.Name, &i.What, &i.Sure, &options, &i.Source, &i.Web); err != nil {
			return nil, err
		}
		for _, o := range strings.Split(options, "\n") {
			if c := logic.CategoryOf(o); c != "" {
				i.Options = append(i.Options, c)
			}
		}
		out[subject] = i
	}
	return out, rows.Err()
}

// IdeaOf is what Claude made of a payee ("payee") or product ("item", by its name); false when it wasn't asked.
func (b *Budget) IdeaOf(about, subject string) (Idea, bool) {
	if about == "item" {
		subject = itemKey(subject)
	}
	all, err := b.ideas(about)
	if err != nil {
		return Idea{}, false
	}
	i, ok := all[subject]
	return i, ok
}

// sureIdeas are the categories Claude was sure of, by subject, where that category exists: a new one is the user's to
// accept. alsoUnsure: the first usable option of the others too.
func (b *Budget) sureIdeas(about string, alsoUnsure bool) (map[string]logic.Category, error) {
	all, err := b.ideas(about)
	if err != nil {
		return nil, err
	}
	kept, err := b.strings("SELECT path FROM own_category")
	if err != nil {
		return nil, err
	}
	own := map[string]bool{}
	for _, k := range kept {
		own[k] = true
	}
	out := map[string]logic.Category{}
	for subject, i := range all {
		if !i.Sure && !alsoUnsure {
			continue
		}
		options := i.Options
		if !alsoUnsure && len(options) > 1 {
			options = options[:1]
		}
	next:
		for _, c := range options {
			for _, p := range c.Path() {
				if p.Own() && !own[string(p)] {
					continue next
				}
			}
			out[subject] = c
			break
		}
	}
	return out, nil
}

func (b *Budget) saveIdeas(about string, subjects []string, things []ai.Unknown, ideas []*ai.Idea) error {
	return b.saveIdeasFrom("claude", about, subjects, things, ideas)
}

func (b *Budget) saveIdeasFrom(source, about string, subjects []string, things []ai.Unknown, ideas []*ai.Idea) error {
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	for k, subject := range subjects {
		// One with no reply is kept as an empty idea, not to be asked about (and paid for) again and again.
		i := ideas[k]
		if i == nil {
			i = &ai.Idea{}
		}
		name := i.Name
		if name == "" {
			name = things[k].Name
		}
		var options []string
		for _, c := range i.Options {
			options = append(options, string(c))
		}
		if _, err := tx.Exec("INSERT OR REPLACE INTO idea(about, subject, name, what, sure, options, at, source, web) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)",
			about, subject, name, i.What, i.Sure, strings.Join(options, "\n"), now, source, things[k].Web); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// examples are the user's latest choices about businesses and products. Not about people: their names stay here.
func (b *Budget) examples() ([]ai.Example, error) {
	rows, err := b.db.Query(`SELECT about, subject, words, value FROM answer WHERE field = 'category' AND undone = 0 AND value IS NOT NULL
		AND (about = 'item' OR (about = 'payee' AND subject LIKE 'm:%')) ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	var out []ai.Example
	for rows.Next() && len(out) < 60 {
		var about, subject, words, value string
		if err := rows.Scan(&about, &subject, &words, &value); err != nil {
			return nil, err
		}
		c := logic.CategoryOf(value)
		if seen[about+subject] || c == "" || c == logic.Other || !c.Spending() {
			continue
		}
		seen[about+subject] = true
		out = append(out, ai.Example{Name: words, Category: c})
	}
	return out, rows.Err()
}

func (b *Budget) tree() ([]logic.Category, error) {
	cs, err := b.Categories()
	if err != nil {
		return nil, err
	}
	var out []logic.Category
	for _, c := range cs {
		out = append(out, logic.Category(c.ID))
	}
	return out, nil
}

func (b *Budget) ask(about string, subjects []string, things []ai.Unknown) (int, error) {
	brain := b.brain()
	if brain == nil || len(things) == 0 {
		return 0, nil
	}
	ex, err := b.examples()
	if err != nil {
		return 0, err
	}
	tree, err := b.tree()
	if err != nil {
		return 0, err
	}
	ideas, err := ai.Ask(brain, things, ex, tree)
	if err != nil {
		return 0, err
	}
	if err := b.saveIdeas(about, subjects, things, ideas); err != nil {
		return 0, err
	}
	n := 0
	for _, i := range ideas {
		if i != nil && len(i.Options) > 0 {
			n++
		}
	}
	return n, nil
}

// AskClaude asks Claude about the products on receipts that nothing places yet and it wasn't asked about, at most
// batches times 25 of them; returns how many it had ideas about. Businesses are only asked about one at a time, when
// the user asks (AskPayee).
func (b *Budget) AskClaude(batches int) (int, error) {
	if !b.HasAI() {
		return 0, nil
	}
	asked, err := b.ideas("item")
	if err != nil {
		return 0, err
	}
	rows, err := b.db.Query("SELECT i.name, r.shop, i.category FROM receipt_item i JOIN receipt r ON r.id = i.receipt ORDER BY i.id DESC")
	if err != nil {
		return 0, err
	}
	var subjects []string
	var things []ai.Unknown
	seen := map[string]bool{}
	for rows.Next() {
		var name, shop, category string
		if err := rows.Scan(&name, &shop, &category); err != nil {
			rows.Close()
			return 0, err
		}
		k := itemKey(name)
		if _, done := asked[k]; done || k == "" || seen[k] || category != "" {
			continue
		}
		seen[k] = true
		subjects = append(subjects, k)
		things = append(things, ai.Unknown{Kind: "product", Name: name, Where: shop})
	}
	rows.Close()
	if len(things) > batches*ai.Batch {
		things, subjects = things[:batches*ai.Batch], subjects[:batches*ai.Batch]
	}
	found := 0
	for start := 0; start < len(things); start += ai.Batch {
		end := min(start+ai.Batch, len(things))
		n, err := b.ask("item", subjects[start:end], things[start:end])
		found += n
		if err != nil {
			b.Log("Claude: %v", err)
			return found, err
		}
	}
	if len(things) > 0 {
		if err := b.placeItemsAgain(); err != nil {
			return found, err
		}
		b.Log("Claude: pomysły na %d z %d produktów", found, len(things))
		b.changed("receipts")
		b.changed("payments")
	}
	return found, nil
}

// AskPayee asks Claude about one payee (or a payment without one): the user asked to. Its payments are sorted again.
func (b *Budget) AskPayee(u Unsorted) (Idea, error) {
	if !b.HasAI() {
		return Idea{}, nil
	}
	p, err := b.Payment(u.First)
	if err != nil {
		return Idea{}, err
	}
	kind := "business"
	if u.Person {
		kind = "person"
	}
	name := u.Name
	if s := logic.SearchName(p.Counterparty, p.Description); s != "" && !u.Person {
		name = s
	}
	subject := u.Key
	if subject == "" {
		subject = "id:" + u.First
	}
	thing := ai.Unknown{Kind: kind, Name: name, Where: u.Town, CardCode: p.MCC, Note: p.Note}
	if _, err := b.ask("payee", []string{subject}, []ai.Unknown{thing}); err != nil {
		return Idea{}, err
	}
	if err := b.Resort(true); err != nil {
		return Idea{}, err
	}
	b.changed("payments")
	i, _ := b.IdeaOf("payee", subject)
	return i, nil
}

// NameAccounts asks Claude for a short name for each account that has none and wasn't asked about yet; returns how
// many it named. Never replaces a name the user gave.
func (b *Budget) NameAccounts() (int, error) {
	brain := b.brain()
	if brain == nil {
		return 0, nil
	}
	accounts, err := b.Accounts()
	if err != nil {
		return 0, err
	}
	done, err := b.facts("account", FactNamed)
	if err != nil {
		return 0, err
	}
	var people []string
	for _, a := range accounts {
		if _, ok := logic.PersonOf(a.Name); ok {
			people = append(people, a.Name)
		}
	}
	var all []ai.AccountFacts
	var ask []string
	for i, a := range accounts {
		id := itoa(i)
		f := ai.AccountFacts{ID: id, Bank: a.Bank, Profile: "private", Company: company(a.Name, people), Product: a.Product,
			Currency: a.Currency, Payments: a.Payments, LastDay: a.Last, Payees: []string{}}
		if f.Company != "" && a.Usage != "PRIV" || a.Usage == "ORGA" {
			f.Profile = "business"
		}
		if n := len(a.IBAN); n >= 4 {
			f.NumberEnd = a.IBAN[n-4:]
		}
		var first sql.NullInt64
		_ = b.db.QueryRow("SELECT MIN(day) FROM payment WHERE account = ?", a.UID).Scan(&first)
		if first.Valid {
			f.FirstDay = logic.Day(first.Int64).String()
		}
		// Businesses and the bank's own operations only: no people's names.
		if f.Payees, err = b.strings(`SELECT payee FROM payment WHERE account = ? AND (payee_key LIKE 'm:%' OR payee_key LIKE 'k:%')
			GROUP BY payee_key ORDER BY COUNT(*) DESC LIMIT 6`, a.UID); err != nil {
			return 0, err
		}
		if f.Payees == nil {
			f.Payees = []string{}
		}
		if a.Named {
			f.Name = a.Label
		} else if _, asked := done[a.UID]; !asked {
			ask = append(ask, id)
		}
		all = append(all, f)
	}
	if len(ask) == 0 {
		return 0, nil
	}
	names, err := ai.NameAccounts(brain, ask, all)
	if err != nil {
		return 0, err
	}
	for _, id := range ask {
		a := accounts[atoi(id)]
		if n := names[id]; n != "" {
			if err := b.SetAccountLabel(a.UID, n); err != nil {
				return 0, err
			}
		}
		if err := b.setFact("account", a.UID, FactNamed, "claude"); err != nil {
			return 0, err
		}
	}
	if len(names) > 0 {
		b.Log("Claude nazwał %d %s", len(names), map[bool]string{true: "konto", false: "konta"}[len(names) == 1])
	}
	return len(names), nil
}

// company is what may be said about an account's owner: nothing for a person, or a company's name without the
// household's names in it ("ZAKŁAD … NINOZAUR JAN KOWALSKI" is "ZAKŁAD … NINOZAUR").
func company(owner string, people []string) string {
	owner = strings.TrimSpace(owner)
	if owner == "" || owner == "CSV" || strings.HasPrefix(owner, "…") {
		return ""
	}
	if _, ok := logic.PersonOf(owner); ok {
		return ""
	}
	theirs := map[string]bool{}
	for _, p := range people {
		for _, w := range logic.Words(p) {
			theirs[w] = true
		}
	}
	var out []string
	for _, w := range strings.Fields(owner) {
		if k := logic.Key(w); k != "" && !theirs[k] && !logic.IsFirstName(w) {
			out = append(out, w)
		}
	}
	return strings.Join(out, " ")
}

func atoi(s string) int {
	n := 0
	for _, r := range s {
		n = n*10 + int(r-'0')
	}
	return n
}

// itemIdeas are the categories of products Claude was sure of (sure) or thought likely, by key.
func (b *Budget) itemIdeas() (sure, likely map[string]logic.Category, err error) {
	if sure, err = b.sureIdeas("item", false); err != nil {
		return nil, nil, err
	}
	likely, err = b.sureIdeas("item", true)
	return sure, likely, err
}
