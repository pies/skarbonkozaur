package logic

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Person is one person of the household. Key is their name's words, sorted (so "KOWALSKI JAN" is "Jan Kowalski").
type Person struct{ Key, Name string }

// PersonOf: banks name their own customer on each payment and on each account. A name of exactly two words is one person;
// a joint ("JAN I ANNA KOWALSCY") or company name is nobody in particular.
func PersonOf(name string) (Person, bool) {
	f := strings.Fields(name)
	if len(f) != 2 {
		return Person{}, false
	}
	for _, w := range f {
		k := Key(w)
		if len([]rune(k)) < 2 || hasDigit(k) {
			return Person{}, false
		}
	}
	return NamedPerson(name), true
}

var wordStart = regexp.MustCompile(`(^|[\s-]+)(\pL)`)

// NamedPerson is the person with this name, known to be one person's.
func NamedPerson(name string) Person {
	w := Words(name)
	sort.Strings(w)
	n := wordStart.ReplaceAllStringFunc(strings.ToLower(strings.TrimSpace(name)), strings.ToUpper)
	return Person{strings.Join(w, " "), n}
}

var genderEnding = regexp.MustCompile(`(sk|ck|dzk)[ia]$`)

// stem is a surname without its gender ending: Kowalski and Kowalska are one family.
func stem(w string) string {
	if genderEnding.MatchString(w) {
		return w[:len(w)-1]
	}
	return w
}

// HouseholdPeople is everyone the accounts and payments name, with short labels: the first name where the household
// shares a surname.
func HouseholdPeople(names []string, others []Person) []Person {
	var people []Person
	seen := map[string]bool{}
	add := func(p Person) {
		if !seen[p.Key] {
			seen[p.Key] = true
			people = append(people, p)
		}
	}
	for _, n := range names {
		if p, ok := PersonOf(n); ok {
			add(p)
		}
	}
	for _, p := range others {
		add(p)
	}
	count := map[string]int{}
	for _, p := range people {
		for _, w := range strings.Split(p.Key, " ") {
			count[stem(w)]++
		}
	}
	out := make([]Person, len(people))
	for i, p := range people {
		words := strings.FieldsFunc(p.Name, func(r rune) bool { return r == ' ' || r == '-' })
		var own []string
		for _, w := range words {
			if count[stem(Key(w))] <= 1 {
				own = append(own, w)
			}
		}
		out[i] = p
		// Of "Anna Nowak-Kowalska", married to a Kowalski, "Anna" is left.
		if len(own) < len(words) {
			if len(own) == 1 {
				out[i].Name = own[0]
			} else {
				for _, w := range own {
					if IsFirstName(w) {
						out[i].Name = w
						break
					}
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// AccountLabel is an account in a few words: "mBank …8119 · Jan", or the start of a company's name instead of who pays
// from it. Banks that don't name an account's holder give its number as the name.
func AccountLabel(bank, name, iban, currency, payer string) string {
	number := ""
	if len(iban) >= 4 {
		number = iban[len(iban)-4:]
	} else if strings.HasPrefix(name, "…") {
		number = strings.TrimPrefix(name, "…")
	}
	s := bank
	if number != "" {
		s += " …" + number
	}
	if currency != "PLN" && currency != "" {
		s += " " + currency
	}
	who := payer
	n := strings.TrimSpace(name)
	if _, person := PersonOf(n); !person && strings.IndexFunc(n, unicode.IsLetter) >= 0 && n != "CSV" && !strings.HasPrefix(n, "…") {
		c := Capitalised(strings.ToLower(n))
		if r := []rune(c); len(r) > 26 {
			c = strings.TrimRight(string(r[:25]), " ") + "…"
		}
		who = c
	}
	if who != "" {
		s += " · " + who
	}
	return s
}

// Holding is an account as Household sees it.
type Holding struct{ ID, Bank, Name string }

// Household says who uses which account. Accounts can be shared, with each person mostly using one bank: that is what the
// user says (chosen: bank to name), or a guess. A bank that doesn't name its accounts' holders is guessed to be the one used
// by the relative whose money the user said is shared too: the first of sharing.
type Household struct {
	byID  map[string]Holding
	named map[string][]Holding
	usual map[string]Person
	full  map[string]string
	// People: with short names.
	People []Person
}

func NewHousehold(accounts []Holding, ownParties []string, sharing []string, chosen map[string]string) *Household {
	h := &Household{byID: map[string]Holding{}, named: map[string][]Holding{}, usual: map[string]Person{}, full: map[string]string{}}
	var partner *Person
	if len(sharing) > 0 {
		p := NamedPerson(sharing[0])
		partner = &p
	}
	var banks []string
	for _, a := range accounts {
		h.byID[a.ID] = a
		if _, ok := PersonOf(a.Name); ok {
			h.named[a.Bank] = append(h.named[a.Bank], a)
		}
		if !contains(banks, a.Bank) {
			banks = append(banks, a.Bank)
		}
	}
	for _, b := range banks {
		if c, ok := chosen[b]; ok {
			h.usual[b] = NamedPerson(c)
		} else if partner != nil && len(h.named[b]) == 0 {
			h.usual[b] = *partner
		}
	}
	var names []string
	var others []Person
	for _, a := range accounts {
		names = append(names, a.Name)
	}
	names = append(names, ownParties...)
	if partner != nil {
		others = append(others, *partner)
	}
	for _, b := range banks {
		if p, ok := h.usual[b]; ok {
			others = append(others, p)
		}
	}
	h.People = HouseholdPeople(names, others)
	for _, n := range names {
		if p, ok := PersonOf(n); ok {
			h.full[p.Key] = p.Name
		}
	}
	for _, p := range others {
		h.full[p.Key] = p.Name
	}
	return h
}

// FullName is the whole name of someone in People.
func (h *Household) FullName(p Person) string {
	if n, ok := h.full[p.Key]; ok {
		return n
	}
	return p.Name
}

// UserOf is who mostly uses bank, a Person key.
func (h *Household) UserOf(bank string) string {
	if p, ok := h.usual[bank]; ok {
		return p.Key
	}
	var keys []string
	for _, a := range h.named[bank] {
		if p, ok := PersonOf(a.Name); ok && !contains(keys, p.Key) {
			keys = append(keys, p.Key)
		}
	}
	if len(keys) == 1 {
		return keys[0]
	}
	return ""
}

// Payer is who paid: set by hand, else who uses the bank, else the payment's own side, else the account's holder.
func (h *Household) Payer(set, ownParty, account string) string {
	if set != "" {
		return set
	}
	a, ok := h.byID[account]
	if ok {
		if p, ok := h.usual[a.Bank]; ok {
			return p.Key
		}
	}
	if p, ok := PersonOf(ownParty); ok {
		return p.Key
	}
	if ok {
		if p, ok := PersonOf(a.Name); ok {
			return p.Key
		}
		return h.UserOf(a.Bank)
	}
	return ""
}

var childSigns = regexp.MustCompile(`(?i)\bkieszonkow|\breprez|\bkont[ao] dzieck`)

// ChildrenOf finds the household's children, whose own accounts the app can't see: what goes to them is spent, as pocket
// money, and what comes back only moves. Of payments to and from relatives, the payee keys that are children.
func ChildrenOf(payments []Named) map[string]bool {
	out := map[string]bool{}
	for _, p := range payments {
		if childSigns.MatchString(p.Name + " " + p.Description) {
			out[p.Key] = true
		}
	}
	return out
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}
