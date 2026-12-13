package logic

import (
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Payee is who a payment went to (or came from): Key groups payments to the same payee, Name is shown, Known is the
// category of a known business.
type Payee struct {
	Key, Name string
	Known     Category
	Kind      Kind
}

// Merchant is a business from data/merchants.txt. Category: where its payments go when nothing says more; Others: what
// else it sells. Period: how often it is paid, for subscriptions known to have one.
type Merchant struct {
	Name         string
	Category     Category
	Others       []Category
	Subscription bool
	Period       Period
}

func (m *Merchant) Key() string { return "m:" + Key(m.Name) }

type form struct {
	words []string
	m     *Merchant
}

type merchantIndex struct {
	byFirst map[string][]form
	whole   map[string]*Merchant
	byKey   map[string]*Merchant
}

var merchants = sync.OnceValue(func() *merchantIndex {
	idx := &merchantIndex{byFirst: map[string][]form{}, whole: map[string]*Merchant{}, byKey: map[string]*Merchant{}}
	var category Category
	for _, raw := range strings.Split(file("merchants.txt"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			if c := CategoryOf(strings.TrimSpace(line[1:])); c != "" {
				category = c
			}
			continue
		}
		if category == "" {
			continue
		}
		var names, marks []string
		for _, p := range strings.Split(line, ",") {
			if p = strings.TrimSpace(p); p == "" {
				continue
			}
			if strings.HasPrefix(p, "@") || strings.HasPrefix(p, "+") {
				marks = append(marks, p)
			} else {
				names = append(names, p)
			}
		}
		if len(names) == 0 {
			continue
		}
		m := &Merchant{Name: strings.TrimPrefix(names[0], "="), Category: category}
		for _, k := range marks {
			if strings.HasPrefix(k, "+") {
				if c := CategoryOf(k[1:]); c != "" {
					m.Others = append(m.Others, c)
				}
				continue
			}
			if p := PeriodNamed(strings.ToUpper(k[1:])); p != NoPeriod {
				m.Period = p
				m.Subscription = true
			}
			if k == "@subscription" {
				m.Subscription = true
			}
		}
		idx.byKey[m.Key()] = m
		for _, n := range names {
			// "=House": only when that is the whole name ("Steak House" is another place).
			if strings.HasPrefix(n, "=") {
				idx.whole[Key(n)] = m
				continue
			}
			if w := Words(n); len(w) > 0 {
				idx.byFirst[w[0]] = append(idx.byFirst[w[0]], form{w, m})
			}
		}
	}
	for k, fs := range idx.byFirst {
		sort.SliceStable(fs, func(i, j int) bool { return len(fs[i].words) > len(fs[j].words) })
		idx.byFirst[k] = fs
	}
	return idx
})

// Business is the known business with this payee key.
func Business(key string) *Merchant { return merchants().byKey[key] }

// Sells is everything a known business sells, the main thing first.
func Sells(key string) []Category {
	m := Business(key)
	if m == nil {
		return nil
	}
	return append([]Category{m.Category}, m.Others...)
}

// KnownMerchant is the first known payee named in text, longest name first at each word; a payment service ("PayU")
// only when no business is.
func KnownMerchant(text string) *Merchant {
	words := Words(text)
	idx := merchants()
	var noDigits []string
	for _, w := range words {
		if !hasDigit(w) {
			noDigits = append(noDigits, w)
		}
	}
	if m := idx.whole[strings.Join(noDigits, " ")]; m != nil {
		return m
	}
	var service *Merchant
	for i := range words {
		for _, f := range idx.byFirst[words[i]] {
			if i+len(f.words) > len(words) || !equalAt(words, i, f.words) {
				continue
			}
			if f.m.Category != Other {
				return f.m
			}
			if service == nil {
				service = f.m
			}
			break
		}
	}
	return service
}

func equalAt(words []string, i int, f []string) bool {
	for k, w := range f {
		if words[i+k] != w {
			return false
		}
	}
	return true
}

// SearchMerchants are known businesses with a name starting with text, the shortest first.
func SearchMerchants(text string) []*Merchant {
	q := Key(text)
	if len(q) < 2 {
		return nil
	}
	var out []*Merchant
	for _, m := range merchants().byKey {
		if strings.HasPrefix(Key(m.Name), q) {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return len(out[i].Name) < len(out[j].Name) || len(out[i].Name) == len(out[j].Name) && out[i].Name < out[j].Name
	})
	return out
}

// Services are payment services ("PayU"): a payment to one doesn't say which shop it was for.
var Services = func() map[string]bool {
	out := map[string]bool{}
	for _, s := range []string{"PayU", "GoPay", "Przelewy24", "Autopay", "Tpay", "PayPal", "Paynow"} {
		out["m:"+Key(s)] = true
	}
	return out
}()

// Said is what the user said about payees, which changes how payments are read.
type Said struct {
	// Names: what the user calls payees the bank names badly ("A406" is Action), by the key made from the bank's text.
	Names map[string]string
	// Merged: payees the user said are one (the same person under two names), a key to the one it is part of.
	Merged map[string]string
	// Phones: who has which number (PhoneKey), from phone transfers where the bank gave the name.
	Phones map[string]Payee
}

// Payee of a payment: a known one, or one made from the clearest words. counterparty is the other side's name when the
// bank gives one; description is the payment title and details.
func (s *Said) Payee(counterparty, description string) Payee {
	p := readPayee(counterparty, description)
	if s == nil {
		return p
	}
	if q, ok := s.Phones[p.Key]; ok {
		p = Payee{Key: q.Key, Name: q.Name, Known: q.Known, Kind: q.Kind}
	}
	if k, ok := s.Merged[p.Key]; ok {
		p.Key = k
	}
	name, ok := s.Names[p.Key]
	if !ok {
		return p
	}
	m := KnownMerchant(name)
	if m == nil {
		p.Name = name
		return p
	}
	known := m.Category
	if known == Other {
		known = ""
	}
	return Payee{Key: m.Key(), Name: m.Name, Known: known, Kind: p.Kind}
}

var (
	unnamedPhone = regexp.MustCompile(`(?i)^odbiorca przelewu na tel`)
	phoneNumber  = regexp.MustCompile(`\bDO: ?(\d{3})[\d*]+(\d{3})(?:\D|$)`)
)

// PhoneKey is the payee a phone transfer without a name goes to, by what PKO shows of the number: "DO: 486*****151".
func PhoneKey(description string) string {
	m := phoneNumber.FindStringSubmatch(description)
	if m == nil {
		return ""
	}
	return "phone:" + m[1] + m[2]
}

// Named is a payment with a name, for PhonesOf.
type Named struct{ Key, Name, Description string }

// PhonesOf finds who has which phone number. A number seen with two names says nothing.
func PhonesOf(named []Named) map[string]Payee {
	seen := map[string]map[string]string{}
	for _, n := range named {
		if n.Key == "" || strings.HasPrefix(n.Key, "phone:") {
			continue
		}
		if k := PhoneKey(n.Description); k != "" {
			if seen[k] == nil {
				seen[k] = map[string]string{}
			}
			seen[k][n.Key] = n.Name
		}
	}
	out := map[string]Payee{}
	for k, of := range seen {
		if len(of) == 1 {
			for key, name := range of {
				out[k] = Payee{Key: key, Name: name, Kind: KindTransfer}
			}
		}
	}
	return out
}

// Phrases banks add around the payee, as keys, the longest first.
var noise = func() [][]string {
	var out [][]string
	for _, p := range []string{
		"zakup przy uzyciu karty w kraju", "zakup przy uzyciu karty za granica", "zakup przy uzyciu karty", "przelew srodkow", "blik p2p wychodzacy", "blik p2p przychodzacy",
		"card payment", "transfer express elixir", "standing order", "direct debit", "platnosc karta", "transakcja karta", "transakcja bezgotowkowa", "zakup", "platnosc web blik",
		"platnosc blik", "blik", "przelew na telefon", "przelew wychodzacy", "przelew przychodzacy", "przelew zewnetrzny",
		"przelew wewnetrzny", "przelew natychmiastowy", "przelew express elixir", "przelew", "zlecenie stale",
		"polecenie zaplaty", "obciazenie", "uznanie", "tytul", "lokalizacja", "adres", "miasto", "kraj", "polska", "poland",
		"nazwa odbiorcy", "nazwa nadawcy", "dane odbiorcy", "dane nadawcy", "rachunek odbiorcy", "rachunek nadawcy",
		"numer karty", "oryginalna kwota operacji", "data wykonania operacji", "data i czas operacji", "numer telefonu",
		"referencje wlasne zleceniodawcy", "operacja", "platnosc", "internet", "www", "sp z o o", "spolka z o o",
		"sp k", "s a", "sa", "pl", "com", "eu", "pln", "eur", "usd",
	} {
		out = append(out, strings.Split(p, " "))
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}()

// PKO's "Lokalizacja: Adres: SKLEP ABC Miasto: WARSZAWA": the name runs up to the next label.
var (
	labelStart = regexp.MustCompile(`(?i)(adres|nazwa odbiorcy|nazwa nadawcy|dane odbiorcy|dane nadawcy|odbiorca|nadawca)\s*:\s*`)
	labelNext  = regexp.MustCompile(`(?i)\s+(?:miasto|kraj|tytu[lł]|lokalizacja|adres|nazwa \pL+|dane \pL+|rachunek \pL+|data[\pL ]*|numer[\pL ]*|oryginalna[\pL ]*|referencje[\pL ]*)\s*:`)
	company    = regexp.MustCompile(`(?i)\b(sp[oó][lł]ka|sp\.? ?z|s\.a|s\.c|firma|fundacja|stowarzyszenie|centrum|przedsi[eę]biorstwo|zak[lł]ad|gabinet|klinika|hotel|biuro|sklep|f\.?h\.?u|p\.?h\.?u)\b`)
	toPhone    = regexp.MustCompile(`(?i)\bP2P\b|\bC2C\b|przelew\w* na telefon`)
)

func labelled(title string) string {
	m := labelStart.FindStringIndex(title)
	if m == nil {
		return ""
	}
	rest := title[m[1]:]
	if n := labelNext.FindStringIndex(rest); n != nil {
		rest = rest[:n[0]]
	}
	return rest
}

func readPayee(counterparty, description string) Payee {
	t := ReadBankText(counterparty, description)
	if unnamedPhone.MatchString(t.Party) {
		if k := PhoneKey(description); k != "" {
			return Payee{Key: k, Name: "Tel. " + k[6:9] + "…" + k[len(k)-3:], Kind: t.Kind}
		}
	}
	if t.Kind.Payee() != "" && (t.Party == "" || t.Kind != KindSavings) {
		return Payee{Key: "k:" + string(t.Kind), Name: t.Kind.Payee(), Known: t.Kind.Category(), Kind: t.Kind}
	}
	// The name says more than the title: a transfer to a person "for Lidl" isn't a payment to Lidl,
	// but a payment service ("PayU", "BLIK") names the shop only in the title.
	named := KnownMerchant(t.Party)
	merchant := named
	if named == nil || named.Category == Other {
		var inTitle *Merchant
		if t.Party == "" || named != nil {
			inTitle = KnownMerchant(t.Title)
		}
		if inTitle != nil {
			merchant = inTitle
		}
	}
	if merchant != nil {
		known := merchant.Category
		if known == Other {
			known = ""
		}
		return Payee{Key: merchant.Key(), Name: merchant.Name, Known: known, Kind: t.Kind}
	}
	source := t.Party
	if strings.TrimSpace(source) == "" {
		if l := labelled(t.Title); l != "" {
			source = l
		} else {
			source = t.Title
		}
	}
	all := clean(source)
	if len(all) == 0 && t.Kind != KindCard {
		all = clean(description)
	}
	// "Salon Roza Sp": what is left of a cut "sp. z o.o.".
	words := all
	for len(words) > 0 && companyForms[words[len(words)-1]] {
		words = words[:len(words)-1]
	}
	if len(words) == 0 {
		words = all
	}
	if len(words) > 3 {
		words = words[:3]
	}
	// Only a shop's number: "A406".
	if len(words) == 0 {
		key := ""
		if t.Kind == KindCard {
			key = Key(source)
		}
		return Payee{Key: key, Name: take(strings.TrimSpace(source), 40), Kind: t.Kind}
	}
	// Banks write a person both ways round: "KOWALSKA ANNA" is "Anna Kowalska".
	if t.Kind == KindTransfer && len(words) == 2 && strings.TrimSpace(t.Party) != "" && IsFirstName(words[1]) && !IsFirstName(words[0]) && !company.MatchString(t.Party) {
		words = []string{words[1], words[0]}
	}
	key := strings.Join(words, " ")
	return Payee{Key: key, Name: Titled(key), Kind: t.Kind}
}

// SearchName is the payee's name as far as the bank gives it, to look it up; "" when there is none.
func SearchName(counterparty, description string) string {
	return strings.Join(clean(ReadBankText(counterparty, description).Party), " ")
}

// IsBusiness is certainly a shop or company: only these names are looked up online, or sent to Claude, without being asked to.
func IsBusiness(counterparty, description string) bool {
	t := ReadBankText(counterparty, description)
	return t.Kind == KindCard && t.Party != "" || company.MatchString(counterparty)
}

var firstNames = sync.OnceValue(func() map[string]bool {
	out := map[string]bool{}
	for _, n := range listFile(file("first_names.txt")) {
		out[n] = true
	}
	return out
})

func IsFirstName(word string) bool { return firstNames()[Key(word)] }

// Sides are a payment's other side's name and description.
type Sides struct{ Party, Text string }

// IsPerson is probably a private person, from all of a payee's payments: for showing people apart from businesses. A
// guess, so it doesn't decide what may be sent out: IsBusiness does.
func IsPerson(payments []Sides) bool {
	for _, p := range payments {
		if IsBusiness(p.Party, p.Text) || ReadBankText(p.Party, p.Text).Kind.Payee() != "" {
			return false
		}
	}
	// Phone transfers go to people, under whatever name they have in the contacts.
	for _, p := range payments {
		if toPhone.MatchString(p.Party + " " + p.Text) {
			return true
		}
	}
	for _, p := range payments {
		for _, w := range Words(p.Party) {
			if firstNames()[w] {
				return true
			}
		}
	}
	return false
}

var companyForms = map[string]bool{"sp": true, "spolka": true, "akcyjna": true, "jawna": true, "komandytowa": true, "cywilna": true, "z": true, "o": true}

// shortWords are one-letter Polish words kept inside a name ("Piekarnia u Janka").
var shortWords = map[string]bool{"u": true, "w": true, "z": true, "i": true, "o": true, "a": true, "na": true}

// clean keeps meaningful words: no bank phrases, no numbers or codes, nothing after "/" (the town on mBank).
func clean(text string) []string {
	before, _, _ := strings.Cut(text, " /")
	before, _, _ = strings.Cut(before, "/ ")
	words := Words(before)
	var out []string
	for i := 0; i < len(words); {
		skipped := false
		for _, p := range noise {
			if i+len(p) <= len(words) && equalAt(words, i, p) {
				i += len(p)
				skipped = true
				break
			}
		}
		if skipped {
			continue
		}
		w := words[i]
		if (len([]rune(w)) >= 2 || shortWords[w] && len(out) > 0) && !hasDigit(w) {
			out = append(out, w)
		}
		i++
	}
	return out
}
