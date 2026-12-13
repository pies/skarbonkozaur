package logic

import (
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Source is why a payment got its category: shown so the user knows what to correct.
type Source string

const (
	SourceUser    Source = "USER"
	SourceRule    Source = "RULE"
	SourceKeyword Source = "KEYWORD"
	SourceMerch   Source = "MERCHANT"
	SourceMCC     Source = "MCC"
	SourceBank    Source = "BANK"
	SourceDefault Source = "DEFAULT"
	SourceOwn     Source = "OWN"
	SourceLearned Source = "LEARNED"
	SourceAI      Source = "AI"
)

// Categorizer picks a payment's category: what the user said about this payee first, then clear words in the description
// (cash machine, salary, own transfer), the known payee, the card's merchant code, the bank's own category, and finally
// income or "other".
type Categorizer struct {
	// Holders are the account holders: money to them only moves, and people with their surname are family.
	Holders *Holders
	// Learner: what the user's other answers say about a name.
	Learner *Learner
	// Rules: what the user said about a payee, by key.
	Rules map[string]Category
	// Ideas: what a model was sure of about a payee, by key.
	Ideas map[string]Category
}

// Categorize sorts a payment; text is the counterparty and description together.
func (c *Categorizer) Categorize(p Payee, text string, amount int64, mcc, bankCategory, counterparty string) (Category, Source) {
	if p.Key != "" {
		if r, ok := c.Rules[p.Key]; ok && r != "" {
			return r, SourceRule
		}
	}
	t := Key(text)
	t = strings.ReplaceAll(strings.ReplaceAll(t, "przelewu na telefon", ""), "przelew na telefon", "")
	if hasPhrase(t, "new transfer zus", "do zus") {
		return FeesTaxes, SourceKeyword
	}
	if k := p.Kind.Category(); k != "" {
		return k, SourceKeyword
	}
	if p.Kind == KindTransfer && c.Holders != nil {
		if c.Holders.IsHolder(counterparty) {
			return Transfers, SourceKeyword
		}
		if c.Holders.IsFamily(counterparty) {
			return Family, SourceKeyword
		}
	}
	if k := keyword(t, amount); k != "" {
		return k, SourceKeyword
	}
	// Money from a company is income, whoever it is, unless it gives something back.
	if amount > 0 && p.Kind == KindTransfer && strings.TrimSpace(counterparty) != "" && !hasPhrase(t, "zwrot", "refund", "reklamacja") {
		return Income, SourceDefault
	}
	if p.Known != "" {
		return p.Known, SourceMerch
	}
	// Not for transfers: two people sharing a first name have nothing else in common.
	if p.Kind == KindCard && c.Learner != nil {
		if s := c.Learner.Sure(p.Name); s != "" {
			return s, SourceLearned
		}
	}
	w := WordCategory(p.Name)
	if w == "" && p.Kind != KindCard {
		w = WordCategory(strings.ReplaceAll(Key(counterparty), "przelewu na telefon", ""))
		if w == "" {
			w = WordCategory(t)
		}
	}
	if w != "" {
		return w, SourceKeyword
	}
	if p.Key != "" {
		if i, ok := c.Ideas[p.Key]; ok && i != "" {
			return i, SourceAI
		}
	}
	if n, err := strconv.Atoi(mcc); err == nil {
		if m := ByMCC(n); m != "" {
			return m, SourceMCC
		}
	}
	if b := ByBankCategory(bankCategory); b != "" {
		return b, SourceBank
	}
	// A payment service that doesn't name the shop: bought online.
	if strings.HasPrefix(p.Key, "m:") && p.Known == "" {
		return Shopping, SourceDefault
	}
	// A shop giving money back isn't income.
	if amount > 0 && p.Kind == KindTransfer {
		return Income, SourceDefault
	}
	return Other, SourceDefault
}

func keyword(t string, amount int64) Category {
	switch {
	case amount > 0 && hasPhrase(t, "wynagrodzenie", "pensja", "wyplata wynagrodzenia", "premia", "zasilek", "800 plus", "800plus", "swiadczenie", "zwrot podatku", "odsetki", "odsetek", "cashback"):
		return Income
	case hasPhrase(t, "zabezpieczenie splaty"):
		return Insurance
	case hasPhrase(t, "zus", "urzad skarbowy", "mikrorachunek podatkowy", "podatek dochodowy", "przelew podatkowy", "pit 37", "pit 36"):
		return FeesTaxes
	case hasPhrase(t, "oplata za karte", "oplata za prowadzenie", "prowizja", "prow", "oplata za przelew", "oplata przelew", "oplata za sms", "odsetki", "odsetek", "rozl oproc", "kor ub", "fee"):
		return FeesTaxes
	}
	return ""
}

// ByMCC is the category of a card merchant category code (ISO 18245).
func ByMCC(code int) Category {
	switch code {
	case 5411, 5412, 5422, 5499, 5300:
		return Groceries
	case 5441:
		return "GROCERIES/SNACKS"
	case 5451:
		return "GROCERIES/DAIRY"
	case 5462:
		return "GROCERIES/BAKERY"
	case 5921:
		return "GROCERIES/ALCOHOL"
	case 5812:
		return "EATING_OUT/RESTAURANTS"
	case 5814:
		return "EATING_OUT/FAST_FOOD"
	case 5811, 5813:
		return EatingOut
	case 4121:
		return "TRANSPORT/TAXI"
	case 4111, 4112, 4131:
		return "TRANSPORT/PUBLIC"
	case 7523:
		return "TRANSPORT/PARKING"
	case 4789:
		return Transport
	case 5541, 5542:
		return "CAR/FUEL"
	case 5532, 5533, 7531, 7538:
		return "CAR/SERVICE"
	case 7542:
		return "CAR/WASH"
	case 4784:
		return "CAR/TOLLS"
	case 5511, 5521:
		return Car
	case 4900:
		return Housing
	case 4812, 4814, 4899:
		return Bills
	case 5815:
		return Entertain
	case 5816:
		return "ENTERTAINMENT/GAMES"
	case 5817, 5818, 5968:
		return Digital
	case 5912, 5122:
		return "HEALTH/MEDICINE"
	case 8021:
		return "HEALTH/DENTIST"
	case 8042, 8043:
		return "HEALTH/OPTICIAN"
	case 8071:
		return "HEALTH/TESTS"
	case 8011, 8031, 8041, 8049, 8050, 8062, 8099:
		return "HEALTH/DOCTORS"
	case 5977:
		return "PERSONAL_CARE/COSMETICS"
	case 7230, 7297, 7298:
		return PersonalCare
	case 5712, 5713, 5714, 5718, 5719:
		return "HOUSEHOLD/FURNITURE"
	case 5200, 5211, 5231, 5251:
		return "HOUSEHOLD/DIY"
	case 5261:
		return "HOUSEHOLD/GARDEN"
	case 5722:
		return "HOUSEHOLD/KITCHEN"
	case 5611, 5621, 5631, 5641, 5651, 5655, 5661, 5691, 5699:
		return "SHOPPING/CLOTHES"
	case 5732, 5734, 5946:
		return "SHOPPING/ELECTRONICS"
	case 5944:
		return "SHOPPING/JEWELLERY"
	case 5943:
		return "SHOPPING/OFFICE"
	case 5942:
		return "ENTERTAINMENT/BOOKS"
	case 5735:
		return "ENTERTAINMENT/MUSIC"
	case 5945:
		return "KIDS/TOYS"
	case 5940, 5941:
		return "ENTERTAINMENT/SPORT"
	case 5311, 5331, 5399, 5947, 5948, 5949, 5964, 5969, 5999:
		return Shopping
	case 7832:
		return "ENTERTAINMENT/CINEMA"
	case 7922:
		return "ENTERTAINMENT/EVENTS"
	case 7941, 7997:
		return "ENTERTAINMENT/SPORT"
	case 7991, 7996, 7998:
		return "ENTERTAINMENT/OUTINGS"
	case 7994:
		return "ENTERTAINMENT/GAMES"
	case 7841, 7911, 7929, 7932, 7933, 7999:
		return Entertain
	case 4511:
		return "TRAVEL/FLIGHTS"
	case 7011, 7012, 7033:
		return "TRAVEL/HOTELS"
	case 4411, 4582, 4722:
		return Travel
	case 5995:
		return "PETS/SUPPLIES"
	case 742:
		return "PETS/VET"
	case 8351:
		return "KIDS/SCHOOL"
	case 8220:
		return "EDUCATION/UNIVERSITY"
	case 8211, 8241, 8244, 8249, 8299:
		return Education
	case 8398, 8661:
		return "GIFTS/CHARITY"
	case 5992:
		return "GIFTS/FLOWERS"
	case 5960, 6300, 6381:
		return Insurance
	case 9311:
		return "FEES_TAXES/TAXES"
	case 9402:
		return "FEES_TAXES/POST"
	case 9211, 9222, 9399:
		return FeesTaxes
	case 6010, 6011:
		return Cash
	}
	switch {
	case code >= 3000 && code <= 3299:
		return "TRAVEL/FLIGHTS"
	case code >= 3300 && code <= 3999: // car hire, hotels
		return Travel
	}
	return ""
}

// ByBankCategory is the category of mBank's own categories in its CSV export.
func ByBankCategory(name string) Category {
	n := Key(name)
	has := func(s ...string) bool {
		for _, x := range s {
			if strings.Contains(n, x) {
				return true
			}
		}
		return false
	}
	switch {
	case n == "":
		return ""
	case has("zywnosc"):
		return Groceries
	case has("jedzenie poza domem", "restauracj"):
		return EatingOut
	case has("paliwo", "samochod", "eksploatacja"):
		return Car
	case has("transport", "taksowk", "komunikacja"):
		return Transport
	case has("czynsz", "energia", "media", "mieszkani"):
		return Housing
	case has("telefon", "internet", "tv"):
		return Bills
	case has("zdrowie", "apteka", "lekarz"):
		return Health
	case has("uroda", "kosmetyki"):
		return PersonalCare
	case has("odziez", "ubrania", "elektronika", "zakupy"):
		return Shopping
	case has("dom", "ogrod", "wyposazenie"):
		return HouseholdGoods
	case has("rozrywka", "kultura", "hobby", "sport"):
		return Entertain
	case has("podroze", "wyjazdy", "turystyka"):
		return Travel
	case has("dzieci"):
		return Kids
	case has("zwierzeta"):
		return Pets
	case has("edukacja"):
		return Education
	case has("prezenty", "darowizny"):
		return Gifts
	case has("ubezpieczeni"):
		return Insurance
	case has("oplaty", "podatki", "prowizje"):
		return FeesTaxes
	case has("gotowka", "bankomat"):
		return Cash
	case has("wplywy", "wynagrodzenie"):
		return Income
	case has("przelew wlasny", "oszczednosci"):
		return Transfers
	}
	return ""
}

// Holders are the account holders, from the names banks give the accounts ("JAN KOWALSKI", "FIRMA X JAN KOWALSKI").
type Holders struct {
	names    [][]string
	people   [][]string
	Surnames map[string]bool
}

func NewHolders(accountNames []string) *Holders {
	h := &Holders{Surnames: map[string]bool{}}
	seen := map[string]bool{}
	seenPerson := map[string]bool{}
	for _, a := range accountNames {
		w := Words(a)
		if len(w) < 2 || len(w[len(w)-1]) < 4 || hasDigit(w[len(w)-1]) {
			continue
		}
		if j := strings.Join(w, " "); !seen[j] {
			seen[j] = true
			h.names = append(h.names, w)
			h.Surnames[w[len(w)-1]] = true
		}
		p := w[len(w)-2:]
		if j := strings.Join(p, " "); !seenPerson[j] {
			seenPerson[j] = true
			h.people = append(h.people, p)
		}
	}
	return h
}

// IsHolder: name is one of the account holders.
func (h *Holders) IsHolder(name string) bool {
	words := Words(name)
	set := map[string]bool{}
	for _, w := range words {
		set[w] = true
	}
	for _, p := range h.people {
		if set[p[0]] && set[p[1]] {
			return true
		}
	}
	// Long company names are cut: "FIRMA X JAN KOW".
	if len(words) >= 3 {
		j := strings.Join(words, " ")
		for _, n := range h.names {
			if len(n) > 2 && strings.HasPrefix(strings.Join(n, " "), j) {
				return true
			}
		}
	}
	return false
}

// IsFamily: name has a holder's surname.
func (h *Holders) IsFamily(name string) bool {
	for _, w := range Words(name) {
		if h.Surnames[w] {
			return true
		}
	}
	return false
}

type wordEntry struct {
	words    []string
	prefix   bool
	category Category
}

// wordEntries are everyday words that tell a category (data/words.txt): "dental", "fryzjer", "czesne"; the longest first.
var wordEntries = sync.OnceValue(func() []wordEntry {
	var out []wordEntry
	var category Category
	for _, line := range strings.Split(file("words.txt"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			if c := CategoryOf(strings.TrimSpace(line[1:])); c != "" {
				category = c
			}
			continue
		}
		if category == "" {
			continue
		}
		for _, w := range strings.Split(line, ",") {
			if w = strings.TrimSpace(w); w == "" {
				continue
			}
			out = append(out, wordEntry{Words(strings.TrimSuffix(w, "*")), strings.HasSuffix(w, "*"), category})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].words) > len(out[j].words) })
	return out
})

// WordCategory: longer phrases win, then the word that comes first.
func WordCategory(text string) Category {
	if all := WordCategories(text); len(all) > 0 {
		return all[0]
	}
	return ""
}

// WordCategories is every category a word in text points to, the best first.
func WordCategories(text string) []Category {
	words := Words(text)
	type hit struct {
		e  wordEntry
		at int
	}
	var hits []hit
	for _, e := range wordEntries() {
		for i := 0; i+len(e.words) <= len(words); i++ {
			ok := true
			for k, w := range e.words {
				if e.prefix && k == len(e.words)-1 {
					ok = strings.HasPrefix(words[i+k], w)
				} else {
					ok = words[i+k] == w
				}
				if !ok {
					break
				}
			}
			if ok {
				hits = append(hits, hit{e, i})
				break
			}
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if len(hits[i].e.words) != len(hits[j].e.words) {
			return len(hits[i].e.words) > len(hits[j].e.words)
		}
		return hits[i].at < hits[j].at
	})
	var out []Category
	seen := map[Category]bool{}
	for _, h := range hits {
		if !seen[h.e.category] {
			seen[h.e.category] = true
			out = append(out, h.e.category)
		}
	}
	return out
}

// Taught is one thing the user put in a category: Subject is which one, Words what it's called.
type Taught struct {
	Subject, Words string
	Category       Category
}

// Learner learns from where the user put things. Each word of a name counts for the categories of the things with that
// word; only the first letters are compared, since Polish endings change. The last answer about a thing is the one that counts.
type Learner struct {
	byWord map[string]map[Category]int
	// Usual: what the user picks most, the most first; one or two answers say little.
	Usual []Category
}

func NewLearner(answers []Taught) *Learner {
	latest := map[string]Taught{}
	for _, a := range answers {
		latest[a.Subject] = a
	}
	l := &Learner{byWord: map[string]map[Category]int{}}
	count := map[Category]int{}
	for _, a := range latest {
		count[a.Category]++
		for _, w := range learnWords(a.Words) {
			if l.byWord[w] == nil {
				l.byWord[w] = map[Category]int{}
			}
			l.byWord[w][a.Category]++
		}
	}
	for c, n := range count {
		if n >= 3 {
			l.Usual = append(l.Usual, c)
		}
	}
	sort.Slice(l.Usual, func(i, j int) bool {
		if count[l.Usual[i]] != count[l.Usual[j]] {
			return count[l.Usual[i]] > count[l.Usual[j]]
		}
		return l.Usual[i] < l.Usual[j]
	})
	return l
}

// Rank is the categories of things with words in common with name, the likeliest first.
func (l *Learner) Rank(name string) []Category {
	score := map[Category]float64{}
	for _, w := range learnWords(name) {
		of := l.byWord[w]
		all := 0
		for _, n := range of {
			all += n
		}
		for c, n := range of {
			score[c] += float64(n) / float64(all+1)
		}
	}
	var out []Category
	for c := range score {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if score[out[i]] != score[out[j]] {
			return score[out[i]] > score[out[j]]
		}
		return out[i] < out[j]
	})
	return out
}

// Sure is the category to use without asking: a word that two or more different things share, all in the same category.
func (l *Learner) Sure(name string) Category {
	var found Category
	for _, w := range learnWords(name) {
		of := l.byWord[w]
		if len(of) != 1 {
			continue
		}
		for c, n := range of {
			if n < 2 {
				continue
			}
			if found != "" && found != c {
				return ""
			}
			found = c
		}
	}
	if found == Other {
		return ""
	}
	return found
}

func learnWords(name string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range Words(name) {
		if len([]rune(w)) < 4 || hasDigit(w) {
			continue
		}
		w = take(w, 6)
		if !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

// MaxGuesses is how many likely categories are offered when the app isn't sure.
const MaxGuesses = 4

// Sure: why the payment is where it is says enough, nothing to ask.
func Sure(c Category, s Source) bool {
	if c == Other {
		return false
	}
	switch s {
	case SourceUser, SourceRule, SourceKeyword, SourceMerch, SourceOwn, SourceAI:
		return true
	}
	return false
}

// GuessInput is what Guesses looks at.
type GuessInput struct {
	Text, Note, PayeeKey, PayeeName, MCC, BankCategory string
	// Before: where this payee's payments went before.
	Before []Category
	Ideas  []Category
	// Person: what others were paid for says nothing about a person.
	Person bool
}

// Guesses are the few categories a payment most likely belongs to, best first.
func (l *Learner) Guesses(in GuessInput) []Category {
	var likely []Category
	likely = append(likely, WordCategories(in.Note)...)
	likely = append(likely, mostFirst(in.Before)...)
	likely = append(likely, in.Ideas...)
	likely = append(likely, l.Rank(in.PayeeName)...)
	likely = append(likely, Sells(in.PayeeKey)...)
	likely = append(likely, WordCategories(in.PayeeName)...)
	likely = append(likely, WordCategories(in.Text)...)
	if n, err := strconv.Atoi(in.MCC); err == nil {
		likely = append(likely, ByMCC(n))
	}
	likely = append(likely, ByBankCategory(in.BankCategory))
	if !in.Person {
		likely = append(likely, l.Usual...)
	}
	var out []Category
	seen := map[Category]bool{}
	for _, c := range likely {
		if c == "" || c == Other || !c.Spending() || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
		if len(out) == MaxGuesses {
			break
		}
	}
	return out
}

func mostFirst(cs []Category) []Category {
	n := map[Category]int{}
	var out []Category
	for _, c := range cs {
		if n[c] == 0 {
			out = append(out, c)
		}
		n[c]++
	}
	sort.SliceStable(out, func(i, j int) bool { return n[out[i]] > n[out[j]] })
	return out
}
