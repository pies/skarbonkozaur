package logic

import (
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Kind is what a payment is, as far as the bank's own wording says.
type Kind string

const (
	KindSavings       Kind = "SAVINGS"
	KindExchange      Kind = "EXCHANGE"
	KindCardRepayment Kind = "CARD_REPAYMENT"
	KindOwnTransfer   Kind = "OWN_TRANSFER"
	KindLoan          Kind = "LOAN"
	KindCash          Kind = "CASH"
	KindParking       Kind = "PARKING"
	// KindBlikShop is paid with a BLIK code at a till: the bank doesn't say where.
	KindBlikShop Kind = "BLIK_SHOP"
	// KindBlikRecurring is a BLIK subscription: the bank doesn't say whose.
	KindBlikRecurring Kind = "BLIK_RECURRING"
	KindCard          Kind = "CARD"
	KindTransfer      Kind = "TRANSFER"
)

// KindPayee is the payee shown for payments of a kind that has no other; "" for the rest.
func (k Kind) Payee() string {
	return map[Kind]string{KindSavings: "Oszczędności", KindExchange: "Wymiana walut", KindCardRepayment: "Spłata karty kredytowej",
		KindLoan: "Kredyt", KindCash: "Bankomat", KindParking: "Parking", KindBlikShop: "BLIK w sklepie", KindBlikRecurring: "Płatność cykliczna BLIK"}[k]
}

// Category is where payments of this kind go, whoever they are to; "" when the kind doesn't say.
func (k Kind) Category() Category {
	return map[Kind]Category{KindSavings: Savings, KindExchange: Transfers, KindCardRepayment: Transfers, KindOwnTransfer: Transfers,
		KindLoan: Loans, KindCash: Cash, KindParking: "TRANSPORT/PARKING"}[k]
}

// BankPaymentText is a payment's texts without the bank's own words: Party is the shop or the other person, Town where the
// shop is, if the bank says.
type BankPaymentText struct {
	Kind         Kind
	Party, Title string
	Town         string
}

var kinds = []struct {
	kind    Kind
	phrases []string
}{
	{KindSavings, []string{"przelew na twoje cele", "wyplata z celu", "autooszczedzanie", "autosaver", "otwarcie lokaty", "zamkniecie lokaty",
		"likwidacja lokaty", "przelew na cel", "wplata na cel", "przelew na konto oszczednosciowe", "z konta oszczednosciowego"}},
	{KindExchange, []string{"transakcja walut", "wymiana walut", "kantor"}},
	{KindCardRepayment, []string{"splata karty", "splata przelew wewnetrzny dziekujemy", "splata naleznosci dziekujemy", "credit card auto repayment",
		"splata czesci zadluzenia", "splata calosci zadluzenia"}},
	{KindLoan, []string{"kredyt splata raty", "splata raty kredytu", "loan payoff"}},
	{KindCash, []string{"wyplata z bankomatu", "wyplata gotowki", "wyplata atm", "wyplata w bankomacie", "bankomat", "bankomacie", "atm", "wplatomat",
		"wplata gotowki", "atm tx code", "cash in atm", "cash out"}},
	{KindParking, []string{"parking payment"}},
	{KindBlikShop, []string{"mobile payment pos no card tx code", "mobile payment pos tx code", "mobile payment pos return"}},
	{KindBlikRecurring, []string{"blik recurring payment"}},
	{KindOwnTransfer, []string{"przelew wlasny", "przelew na rachunek wlasny", "przelew miedzy rachunkami", "przelew srodkow wlasnych"}},
}

var (
	pkoColumns  = regexp.MustCompile(`^(.{25})(.{13})[A-Z]{3} PAYMENT$`)
	pkoGlued    = regexp.MustCompile(`^(.+?)(?:[A-Z]{2})? CARD-PAYMENT(?:-RETURN)?$`)
	mbankCard   = regexp.MustCompile(`(?i)^(.+?)\s+(?:BLIK\s+)?(?:ZAKUP (?:PRZY U[ŻZ]YCIU KARTY|E-COMMERCE|KART[ĄA])|TRANSAKCJA BLIK|P[ŁL]ATNO[ŚS][ĆC] BLIK|POS ZWROT|ZWROT ZAKUPU).*$`)
	mbankCSV    = regexp.MustCompile(`(?i)^(?:ZAKUP PRZY U[ŻZ]YCIU KARTY|ZAKUP E-COMMERCE|ZAKUP KART[ĄA]|P[ŁL]ATNO[ŚS][ĆC] KART[ĄA])(?: W KRAJU| ZA GRANIC[ĄA])?\s+(.+?)(?:\s*/\s*([^/]*))?$`)
	deferred    = regexp.MustCompile(`(?i)^sp[łl]ata (.+?)(?:, .*?)?\s*NR TRANSAKCJI:`)
	unknownTown = regexp.MustCompile(`^(\p{Lu}\p{Ll}{4,}(?:[ -]\p{L}+)?)\p{Lu}`)
	phoneStart  = regexp.MustCompile(`^[\d()+\- ]{7,}`)
	numbered    = regexp.MustCompile(`^1/(.+?)\s+2/.*$`)
	address     = regexp.MustCompile(`(?i)(?:,|\s)\s*(?:ul\.?|al\.?|os\.?|pl\.)\s.*$|\s\d{2}-\d{3}\s.*$`)
	httpPrefix  = regexp.MustCompile(`(?i)^https?://`)
)

// site: "HTTPS://WWW.SHOP.PL/EN" and "GATE.SHOP.CZ" are "SHOP"; what isn't an address stays.
func site(s string) string {
	host := httpPrefix.ReplaceAllString(strings.TrimSpace(s), "")
	host, _, _ = strings.Cut(host, "/")
	var parts []string
	for _, p := range strings.Split(host, ".") {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if strings.Contains(host, " ") || len(parts) < 2 || len(parts[len(parts)-1]) < 2 || len(parts[len(parts)-1]) > 4 {
		return strings.TrimSpace(s)
	}
	end := 1
	if len(parts) > 2 {
		switch strings.ToLower(parts[len(parts)-2]) {
		case "com", "net", "org", "edu", "gov", "co":
			end = 2
		}
	}
	return parts[len(parts)-1-end]
}

// ReadBankText takes a bank's payment texts apart. Enable Banking passes on what each bank writes:
//   - mBank: "SALON ROZA ZAKUP PRZY UŻYCIU KARTY W KRAJU", "1/Firm Ltd 2/Its address";
//   - mBank's CSV: "ZAKUP PRZY UŻYCIU KARTY SALON ROZA 12 /KRAKOW";
//   - PKO: "ELBLAGZABKA Z5389 K.1PL CARD-PAYMENT" (town, shop and country in one), or the same in
//     columns: "Dom Lekow 01             Elblag       POL PAYMENT";
//   - PKO, paying back a deferred online payment: "SPŁATA HTTPS://SHOP.PL/, ...NR TRANSAKCJI:...".
func ReadBankText(counterparty, description string) BankPaymentText {
	d := strings.TrimSpace(description)
	words := " " + Key(d) + " "
	named := strings.TrimSpace(counterparty)
	if m := numbered.FindStringSubmatch(named); m != nil {
		named = m[1]
	}
	named = strings.TrimSpace(address.ReplaceAllString(named, ""))
	if named == "" {
		if m := deferred.FindStringSubmatch(d); m != nil {
			return BankPaymentText{Kind: KindCard, Party: site(m[1])}
		}
	}
	for _, k := range kinds {
		for _, p := range k.phrases {
			if strings.Contains(words, " "+p+" ") {
				return BankPaymentText{Kind: k.kind, Party: named, Title: d}
			}
		}
	}
	if named == "" {
		if m := pkoColumns.FindStringSubmatch(d); m != nil {
			shop, _ := withoutTown(strings.TrimSpace(m[1]), false)
			t := strings.TrimSpace(m[2])
			if n, ok := townNames()[Key(t)]; ok {
				t = n
			}
			return BankPaymentText{Kind: KindCard, Party: shop, Town: t}
		}
		if m := pkoGlued.FindStringSubmatch(d); m != nil {
			shop, town := withoutTown(strings.TrimSpace(phoneStart.ReplaceAllString(m[1], "")), true)
			return BankPaymentText{Kind: KindCard, Party: shop, Town: town}
		}
		if m := mbankCSV.FindStringSubmatch(d); m != nil {
			t := strings.TrimSpace(m[2])
			if n, ok := townNames()[Key(t)]; ok {
				t = n
			}
			return BankPaymentText{Kind: KindCard, Party: strings.TrimSpace(m[1]), Town: t}
		}
		if m := mbankCard.FindStringSubmatch(d); m != nil {
			_, town := withoutTown(m[1], false)
			return BankPaymentText{Kind: KindCard, Party: m[1], Town: town}
		}
	}
	return BankPaymentText{Kind: KindTransfer, Party: named, Title: d}
}

// CityIn is a known town named anywhere in text (as a whole word, up to two words: "NOWY SACZ"), and text with it taken
// out: "LIDL KRAKOW" is "lidl", near Kraków. The town is "" when none is found.
func CityIn(text string) (rest, town string) {
	w := Words(text)
	for size := min(2, len(w)); size >= 1; size-- {
		for i := 0; i+size <= len(w); i++ {
			if t, ok := townNames()[strings.Join(w[i:i+size], " ")]; ok {
				return strings.Join(append(append([]string{}, w[:i]...), w[i+size:]...), " "), t
			}
		}
	}
	return text, ""
}

// townNames are town names as they are written, by their key.
var townNames = sync.OnceValue(func() map[string]string {
	out := map[string]string{}
	for _, t := range listFile(file("towns.txt")) {
		out[Key(t)] = t
	}
	return out
})

// towns are the town keys, longest first.
var towns = sync.OnceValue(func() []string {
	var out []string
	for k := range townNames() {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) > len(out[j])
		}
		return out[i] < out[j]
	})
	return out
})

// withoutTown: glued means the text starts with the town, cut to 13 letters, with the shop's name right after it.
func withoutTown(text string, glued bool) (string, string) {
	s := text
	found := ""
	if glued {
		p := plain(s)
		whole := ""
		for _, t := range towns() {
			tt := take(t, 13)
			if strings.HasPrefix(p, tt) && len([]rune(p)) > len([]rune(tt))+1 {
				whole = t
				break
			}
		}
		switch {
		case whole != "":
			found = townNames()[whole]
			s = strings.TrimSpace(string([]rune(s)[len([]rune(take(whole, 13))):]))
		default:
			if k := knownAfterTown(s); k != "" {
				s = k
			} else if m := unknownTown.FindStringSubmatchIndex(s); m != nil {
				s = strings.TrimSpace(s[m[3]:])
			}
		}
	}
	rest := []rune(plain(s))
	for _, t := range towns() {
		tr := []rune(t)
		if len(rest) > len(tr) && rest[len(rest)-len(tr)-1] == ' ' && string(rest[len(rest)-len(tr):]) == t {
			r := []rune(s)
			if found == "" {
				found = townNames()[t]
			}
			return strings.TrimSpace(string(r[:len(r)-len(tr)-1])), found
		}
	}
	return s, found
}

// knownAfterTown: a small town not on the list: "KOSZWALYMOL SF812" ends its first word (or second, "NOWE POLEAMREST")
// with a known name.
func knownAfterTown(s string) string {
	words := strings.Split(s, " ")
	for w := 0; w <= min(1, len(words)-1); w++ {
		r := []rune(words[w])
		for i := 4; i <= len(r)-3; i++ {
			rest := string(r[i:])
			if KnownMerchant(rest) != nil || len(r)-i >= 5 && WordCategory(rest) != "" {
				return strings.Join(append([]string{rest}, words[w+1:]...), " ")
			}
		}
	}
	return ""
}

func take(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// plain is lower case without Polish letters, one character for each.
func plain(s string) string {
	const polish, latin = "ąćęłńóśźż", "acelnoszz"
	pr := []rune(polish)
	return strings.Map(func(r rune) rune {
		for i, p := range pr {
			if r == p {
				return rune(latin[i])
			}
		}
		return r
	}, strings.ToLower(s))
}
