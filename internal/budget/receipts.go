package budget

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"skarbonkozaur/internal/grocery"
	"skarbonkozaur/internal/logic"
	"skarbonkozaur/internal/receipt"
)

// Receipt is a saved receipt: from a shop's app, an e-mail or a photo.
type Receipt struct {
	ID       int64
	Shop     string
	Day      logic.Day
	Total    int64
	Payment  string // "" until the payment is found
	Text     string
	External string
	Photo    string // a copy of the photo, in the data dir
	Items    []Item
}

// Source is where it came from: "Lidl" (its app), "E-mail", "Zdjęcie".
func (r Receipt) Source() string {
	kind, _, _ := strings.Cut(r.External, ":")
	switch kind {
	case "mail":
		return "E-mail"
	case "photo", "":
		return "Zdjęcie"
	}
	if a, ok := receipt.AccountOf(strings.ToUpper(kind)); ok {
		return a.App.Shop()
	}
	return kind
}

// Item is a line of a receipt.
type Item struct {
	ID       int64
	Receipt  int64
	Name     string
	Amount   int64
	Section  grocery.Section
	Category logic.Category // where it goes: the user's or the section's; "" when nothing says
	Sure     bool           // the user put it there, or the section says
}

// itemKey is what a product is known by: its name's words.
func itemKey(name string) string { return logic.Key(grocery.Spaced(name)) }

type itemRule struct {
	section  grocery.Section
	category logic.Category
}

// placer says where a product belongs, by its name on the receipt: where the user put it, its shop section, what was
// learned from the user's other answers, and the words in it.
func (b *Budget) placer() (func(name string) (grocery.Section, logic.Category, bool), error) {
	rules := map[string]itemRule{}
	rows, err := b.db.Query("SELECT key, section, category FROM item_rule")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k, s, c string
		if err := rows.Scan(&k, &s, &c); err != nil {
			rows.Close()
			return nil, err
		}
		rules[k] = itemRule{grocery.SectionOf(s), logic.CategoryOf(c)}
	}
	rows.Close()
	taught, err := b.taught("item")
	if err != nil {
		return nil, err
	}
	learner := logic.NewLearner(taught)
	sureIdea, _, err := b.itemIdeas()
	if err != nil {
		return nil, err
	}
	return func(name string) (grocery.Section, logic.Category, bool) {
		if r, ok := rules[itemKey(name)]; ok {
			return r.section, r.category, true
		}
		s := grocery.Of(name)
		if c := s.Category(); c != "" {
			return s, c, true
		}
		spaced := grocery.Spaced(name)
		if c := learner.Sure(spaced); c != "" {
			return s, c, true
		}
		if c := sureIdea[itemKey(name)]; c != "" {
			return s, c, true
		}
		return s, logic.WordCategory(spaced), false
	}, nil
}

// taught is what the user said about things of a kind ("item").
func (b *Budget) taught(about string) ([]logic.Taught, error) {
	rows, err := b.db.Query("SELECT subject, words, value FROM answer WHERE field = 'category' AND undone = 0 AND about = ? AND value IS NOT NULL ORDER BY id", about)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []logic.Taught
	for rows.Next() {
		var subject, words, value string
		if err := rows.Scan(&subject, &words, &value); err != nil {
			return nil, err
		}
		if c := logic.CategoryOf(value); c != "" {
			out = append(out, logic.Taught{Subject: about + ":" + subject, Words: words, Category: c})
		}
	}
	return out, rows.Err()
}

// SaveReceipt keeps a receipt, its lines placed in categories, and links it to its payment. False when it was saved
// before (the same external id).
func (b *Budget) SaveReceipt(shop string, day logic.Day, total int64, lines []receipt.Line, text, external, photo string) (int64, bool, error) {
	id, added, err := b.saveReceipt(shop, day, total, lines, text, external, photo)
	if err != nil || !added {
		return id, added, err
	}
	if err := b.MatchReceipts(); err != nil {
		return id, true, err
	}
	b.changed("receipts")
	return id, true, nil
}

func (b *Budget) saveReceipt(shop string, day logic.Day, total int64, lines []receipt.Line, text, external, photo string) (int64, bool, error) {
	place, err := b.placer()
	if err != nil {
		return 0, false, err
	}
	tx, err := b.db.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	var ext any
	if external != "" {
		ext = external
	}
	res, err := tx.Exec("INSERT OR IGNORE INTO receipt(shop, day, total, text, external_id, photo) VALUES(?, ?, ?, ?, ?, ?)", shop, int(day), total, text, ext, photo)
	if err != nil {
		return 0, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, false, nil
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, false, err
	}
	for _, l := range lines {
		s, c, sure := place(l.Name)
		if !sure {
			c = ""
		}
		if _, err := tx.Exec("INSERT INTO receipt_item(receipt, name, amount, section, category) VALUES(?, ?, ?, ?, ?)", id, l.Name, l.Amount, string(s), string(c)); err != nil {
			return 0, false, err
		}
	}
	return id, true, tx.Commit()
}

func scanReceipts(rows *sql.Rows, err error) ([]Receipt, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Receipt
	for rows.Next() {
		var r Receipt
		var day int
		var payment, ext sql.NullString
		if err := rows.Scan(&r.ID, &r.Shop, &day, &r.Total, &payment, &r.Text, &ext, &r.Photo); err != nil {
			return nil, err
		}
		r.Day, r.Payment, r.External = logic.Day(day), payment.String, ext.String
		out = append(out, r)
	}
	return out, rows.Err()
}

const receiptColumns = "id, shop, day, total, payment, text, external_id, photo"

// Receipts are the saved receipts, newest first, without mails no payment was found for (yet): those may not be
// purchases at all.
func (b *Budget) Receipts() ([]Receipt, error) {
	rs, err := scanReceipts(b.db.Query("SELECT " + receiptColumns + " FROM receipt WHERE payment IS NOT NULL OR external_id IS NULL OR external_id NOT LIKE 'mail:%' ORDER BY day DESC, id DESC"))
	if err != nil {
		return nil, err
	}
	items, err := b.items("")
	if err != nil {
		return nil, err
	}
	for i := range rs {
		rs[i].Items = items[rs[i].ID]
	}
	return rs, nil
}

// Receipt is a saved receipt with its items.
func (b *Budget) Receipt(id int64) (Receipt, error) {
	rs, err := scanReceipts(b.db.Query("SELECT "+receiptColumns+" FROM receipt WHERE id = ?", id))
	if err != nil {
		return Receipt{}, err
	}
	if len(rs) == 0 {
		return Receipt{}, sql.ErrNoRows
	}
	items, err := b.items("WHERE receipt = ?", id)
	rs[0].Items = items[id]
	return rs[0], err
}

// ReceiptOf is the receipt a payment was paid for; false when none is known.
func (b *Budget) ReceiptOf(paymentID string) (Receipt, bool, error) {
	var id int64
	err := b.db.QueryRow("SELECT id FROM receipt WHERE payment = ? ORDER BY id LIMIT 1", paymentID).Scan(&id)
	if err == sql.ErrNoRows {
		return Receipt{}, false, nil
	}
	if err != nil {
		return Receipt{}, false, err
	}
	r, err := b.Receipt(id)
	return r, err == nil, err
}

func (b *Budget) items(where string, args ...any) (map[int64][]Item, error) {
	rows, err := b.db.Query("SELECT id, receipt, name, amount, section, category FROM receipt_item "+where+" ORDER BY id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]Item{}
	for rows.Next() {
		var i Item
		var s, c string
		if err := rows.Scan(&i.ID, &i.Receipt, &i.Name, &i.Amount, &s, &c); err != nil {
			return nil, err
		}
		i.Section, i.Category, i.Sure = grocery.SectionOf(s), logic.CategoryOf(c), c != ""
		out[i.Receipt] = append(out[i.Receipt], i)
	}
	return out, rows.Err()
}

// DeleteReceipt forgets a receipt; its payment counts whole in its own category again.
func (b *Budget) DeleteReceipt(id int64) error {
	var photo string
	_ = b.db.QueryRow("SELECT photo FROM receipt WHERE id = ?", id).Scan(&photo)
	if _, err := b.db.Exec("DELETE FROM receipt WHERE id = ?", id); err != nil {
		return err
	}
	if photo != "" {
		if dir, err := DataDir(); err == nil {
			os.Remove(filepath.Join(dir, "receipts", filepath.Base(photo)))
		}
	}
	b.changed("receipts")
	b.changed("payments")
	return nil
}

// SetItemCategory puts a receipt's line, and every line with the same words on any receipt, in c.
func (b *Budget) SetItemCategory(itemID int64, c logic.Category) error {
	var name, section string
	if err := b.db.QueryRow("SELECT name, section FROM receipt_item WHERE id = ?", itemID).Scan(&name, &section); err != nil {
		return err
	}
	if err := b.keep(c); err != nil {
		return err
	}
	key := itemKey(name)
	if err := b.record("item", key, grocery.Spaced(name), "category", string(c)); err != nil {
		return err
	}
	if _, err := b.db.Exec("INSERT INTO item_rule(key, section, category) VALUES(?, ?, ?) ON CONFLICT(key) DO UPDATE SET category = excluded.category",
		key, section, string(c)); err != nil {
		return err
	}
	if err := b.placeItemsAgain(); err != nil {
		return err
	}
	b.changed("receipts")
	b.changed("payments")
	return nil
}

// placeItemsAgain puts every receipt's lines where the user said, or where the app now thinks.
func (b *Budget) placeItemsAgain() error {
	place, err := b.placer()
	if err != nil {
		return err
	}
	all, err := b.items("")
	if err != nil {
		return err
	}
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, items := range all {
		for _, i := range items {
			s, c, sure := place(i.Name)
			if !sure {
				c = ""
			}
			if s != i.Section || (sure && c != i.Category) || (!sure && i.Sure) {
				if _, err := tx.Exec("UPDATE receipt_item SET section = ?, category = ? WHERE id = ?", string(s), string(c), i.ID); err != nil {
					return err
				}
			}
		}
	}
	return tx.Commit()
}

// ItemGuesses are the few categories a receipt's line most likely belongs to.
func (b *Budget) ItemGuesses(itemID int64) ([]CategoryInfo, error) {
	var name string
	var shop string
	if err := b.db.QueryRow("SELECT i.name, r.shop FROM receipt_item i JOIN receipt r ON r.id = i.receipt WHERE i.id = ?", itemID).Scan(&name, &shop); err != nil {
		return nil, err
	}
	taught, err := b.taught("item")
	if err != nil {
		return nil, err
	}
	l := logic.NewLearner(taught)
	in := logic.GuessInput{Text: grocery.Spaced(name), PayeeName: grocery.Spaced(name)}
	if c := grocery.Of(name).Category(); c != "" {
		in.Before = []logic.Category{c}
	}
	// What Claude thought, then what the shop sells.
	if i, ok := b.IdeaOf("item", name); ok {
		in.Ideas = i.Options
	}
	if m := logic.KnownMerchant(shop); m != nil {
		in.Ideas = append(in.Ideas, logic.Sells(m.Key())...)
	}
	var out []CategoryInfo
	for _, c := range l.Guesses(in) {
		out = append(out, info(c))
	}
	return out, nil
}

// splits are the lines of the receipts linked to payments, by payment: they split a payment among categories.
func (b *Budget) splits() (map[string][]logic.Line, error) {
	rows, err := b.db.Query("SELECT r.payment, i.amount, i.category, i.section FROM receipt r JOIN receipt_item i ON i.receipt = r.id WHERE r.payment IS NOT NULL ORDER BY i.id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]logic.Line{}
	for rows.Next() {
		var p, c, s string
		var amount int64
		if err := rows.Scan(&p, &amount, &c, &s); err != nil {
			return nil, err
		}
		cat := logic.CategoryOf(c)
		if cat == "" {
			cat = grocery.SectionOf(s).Category()
		}
		out[p] = append(out[p], logic.Line{Category: cat, Price: amount})
	}
	return out, rows.Err()
}

// Parts is how a payment's amount was spent: by its receipt's lines when it has one.
func (b *Budget) Parts(p Payment) ([]logic.Part, error) {
	s, err := b.splits()
	if err != nil {
		return nil, err
	}
	return logic.Split(p.Amount, p.Category, s[p.ID]), nil
}

// ---- Matching receipts to payments ----

func isMail(r Receipt) bool { return strings.HasPrefix(r.External, "mail:") }

// nameless are payees that only say how it was paid; the shop comes from a receipt or mail.
func nameless(key string) bool {
	return logic.Services[key] || key == "k:"+string(logic.KindBlikShop) || key == "k:"+string(logic.KindBlikRecurring)
}

// MatchReceipts links receipts to their payments: the amount paid by card or BLIK, that day or up to 3 days later (5 for
// mails). The payment is to that shop, or one whose shop the bank doesn't say (BLIK, a payment service).
func (b *Budget) MatchReceipts() error {
	b.adding.Lock()
	defer b.adding.Unlock()
	taken := map[string]bool{}
	ids, err := b.strings("SELECT payment FROM receipt WHERE payment IS NOT NULL")
	if err != nil {
		return err
	}
	for _, id := range ids {
		taken[id] = true
	}
	unmatched, err := scanReceipts(b.db.Query("SELECT " + receiptColumns + " FROM receipt WHERE payment IS NULL"))
	if err != nil {
		return err
	}
	// Payment services' mails first: the code in them says for certain which payment it is.
	service := func(r Receipt) bool { return isMail(r) && receipt.FromService(r.Text) }
	sort.SliceStable(unmatched, func(i, j int) bool { return service(unmatched[i]) && !service(unmatched[j]) })
	linked := map[int64]bool{}
	for _, r := range unmatched {
		if linked[r.ID] {
			continue
		}
		paid, ok := receipt.PaidFromAccount(r.Text)
		if !ok {
			paid = r.Total
		}
		if paid <= 0 {
			continue // in cash or with vouchers
		}
		shop := logic.Key(r.Shop)
		own := ""
		if m := logic.KnownMerchant(r.Shop); m != nil {
			own = m.Key()
		}
		mail, svc := isMail(r), service(r)
		late := logic.Day(3)
		if mail {
			late = 5
		}
		candidates, err := b.payments("amount = ? AND day BETWEEN ? AND ?", -paid, int(r.Day-1), int(r.Day+late))
		if err != nil {
			return err
		}
		var best *Payment
		score := func(p Payment) (int, int64) {
			named := 1
			if shop != "" && strings.Contains(logic.Key(p.Payee+" "+p.Description), shop) {
				named = 0
			}
			return named, abs(int64(p.Day - r.Day))
		}
		for i, p := range candidates {
			if taken[p.ID] {
				continue
			}
			code := ""
			if svc {
				code = receipt.PayCode(p.Description)
			}
			var fits bool
			switch {
			case code != "":
				fits = strings.Contains(strings.ToUpper(r.Text), code)
			case mail:
				fits = p.PayeeKey == own || shop != "" && strings.Contains(logic.Key(p.Payee+" "+p.Counterparty+" "+p.Description), shop) ||
					nameless(p.PayeeKey) || p.PayeeKey == ""
			default:
				fits = own == "" || !strings.HasPrefix(p.PayeeKey, "m:") || p.PayeeKey == own || logic.Services[p.PayeeKey]
			}
			if !fits {
				continue
			}
			if best == nil {
				best = &candidates[i]
				continue
			}
			n1, d1 := score(p)
			n2, d2 := score(*best)
			if n1 < n2 || n1 == n2 && d1 < d2 {
				best = &candidates[i]
			}
		}
		if best == nil {
			continue
		}
		from := r
		if svc {
			// The shop's own mail about the same purchase says more, and names it better: "Woblink", not "Ecom Group".
			var same []Receipt
			shops := map[string]bool{}
			for _, m := range unmatched {
				if isMail(m) && !service(m) && !linked[m.ID] && m.Total == r.Total && abs(int64(m.Day-r.Day)) <= 1 {
					same = append(same, m)
					shops[m.Shop] = true
				}
			}
			if len(shops) == 1 {
				from = same[0]
			}
		}
		linked[from.ID] = true
		taken[best.ID] = true
		if _, err := b.db.Exec("UPDATE receipt SET payment = ? WHERE id = ?", best.ID, from.ID); err != nil {
			return err
		}
	}
	return b.nameFromReceipts()
}

// nameFromReceipts: payments where the bank doesn't say which shop it was (a BLIK code at the till, a payment service
// such as PayU) get it from their receipt or mail.
func (b *Budget) nameFromReceipts() error {
	rs, err := scanReceipts(b.db.Query("SELECT " + receiptColumns + " FROM receipt WHERE payment IS NOT NULL"))
	if err != nil {
		return err
	}
	rules, err := b.rules()
	if err != nil {
		return err
	}
	for _, r := range rs {
		p, err := b.Payment(r.Payment)
		if err != nil || !nameless(p.PayeeKey) {
			continue
		}
		var key, name string
		var category logic.Category
		if m := logic.KnownMerchant(r.Shop); m != nil && !logic.Services[m.Key()] {
			key, name, category = m.Key(), m.Name, m.Category
		} else if isMail(r) {
			key, name = "s:"+logic.Key(r.Shop), r.Shop
		} else {
			continue
		}
		if key == p.PayeeKey || key == "s:" {
			continue
		}
		c, source := p.Category, p.Source
		switch {
		case p.Source == logic.SourceUser:
		case rules[key] != "":
			c, source = rules[key], logic.SourceRule
		case category != "" && category != logic.Other:
			c, source = category, logic.SourceMerch
		}
		if _, err := b.db.Exec("UPDATE payment SET payee_key = ?, payee = ?, category = ?, category_source = ? WHERE id = ?",
			key, name, string(c), string(source), p.ID); err != nil {
			return err
		}
	}
	return nil
}

// ---- Photos ----

// ImportPhoto reads a receipt from a photo or screenshot (name, its file's contents): its text, shop, day, lines and
// total. The photo is kept with it. False when it was imported before.
func (b *Budget) ImportPhoto(name string, data []byte) (int64, bool, error) {
	sum := sha256.Sum256(data)
	h := hex.EncodeToString(sum[:10])
	dir, err := DataDir()
	if err != nil {
		return 0, false, err
	}
	keep := filepath.Join(dir, "receipts", h+strings.ToLower(filepath.Ext(name)))
	if err := os.MkdirAll(filepath.Dir(keep), 0o700); err != nil {
		return 0, false, err
	}
	if err := os.WriteFile(keep, data, 0o600); err != nil {
		return 0, false, err
	}
	saved := false
	defer func() {
		if !saved {
			var n int
			_ = b.db.QueryRow("SELECT COUNT(*) FROM receipt WHERE photo = ?", filepath.Base(keep)).Scan(&n)
			if n == 0 {
				os.Remove(keep)
			}
		}
	}()
	rows, err := receipt.Read(keep)
	if err != nil {
		return 0, false, err
	}
	p := receipt.Parse(rows)
	if len(p.Lines) == 0 && p.Total < 0 {
		return 0, false, fmt.Errorf("na zdjęciu nie widać paragonu")
	}
	shop := p.Shop
	if shop == "" {
		shop = "Paragon"
	}
	day := p.Day
	if day == 0 {
		day = logic.Today()
	}
	total := p.Total
	if total < 0 {
		total = 0
		for _, l := range p.Lines {
			total += l.Amount
		}
	}
	id, added, err := b.SaveReceipt(shop, day, total, p.Lines, strings.Join(rows, "\n"), "photo:"+h, filepath.Base(keep))
	saved = added
	if err == nil && added {
		b.Log("Paragon ze zdjęcia: %s, %s", shop, logic.FormatMoney(total, "PLN", false, true))
	}
	return id, added, err
}

// PhotoPath is where a receipt's photo is kept.
func PhotoPath(name string) string {
	dir, _ := DataDir()
	return filepath.Join(dir, "receipts", filepath.Base(name))
}
