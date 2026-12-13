// Package receipt reads receipts: printed ones from a photo's text, and e-receipts from shops' apps and e-mails.
package receipt

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"skarbonkozaur/internal/bank"
	"skarbonkozaur/internal/logic"
)

// Line is one line of a receipt: what was bought and what it cost, in grosze.
type Line struct {
	Name   string
	Amount int64
}

// Parsed is what was read from a receipt.
type Parsed struct {
	Shop  string
	Day   logic.Day // 0: not found
	Total int64     // -1: not found
	Lines []Line
}

// Missing is what the lines don't explain of the total (0 when they add up).
func (p Parsed) Missing() int64 {
	var sum int64
	for _, l := range p.Lines {
		sum += l.Amount
	}
	if p.Total < 0 {
		return 0
	}
	return p.Total - sum
}

// Box is a piece of recognised text and where it is on the picture.
type Box struct {
	Text                     string
	Left, Top, Right, Bottom int
}

// Rows puts recognised pieces back into rows. Text recognition gives a receipt's names and prices as separate
// columns: pieces whose middles are close in height are one row, read left to right.
func Rows(boxes []Box) []string {
	if len(boxes) == 0 {
		return nil
	}
	heights := make([]int, len(boxes))
	for i, b := range boxes {
		heights[i] = b.Bottom - b.Top
	}
	sort.Ints(heights)
	height := max(heights[len(heights)/2], 1)
	sorted := append([]Box(nil), boxes...)
	mid := func(b Box) int { return (b.Top + b.Bottom) / 2 }
	sort.SliceStable(sorted, func(i, j int) bool { return mid(sorted[i]) < mid(sorted[j]) })
	var rows [][]Box
	for _, b := range sorted {
		if n := len(rows); n > 0 {
			sum := 0
			for _, x := range rows[n-1] {
				sum += mid(x)
			}
			if math.Abs(float64(mid(b)-sum/len(rows[n-1]))) <= float64(height)*0.6 {
				rows[n-1] = append(rows[n-1], b)
				continue
			}
		}
		rows = append(rows, []Box{b})
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		sort.SliceStable(r, func(a, b int) bool { return r[a].Left < r[b].Left })
		parts := make([]string, len(r))
		for j, b := range r {
			parts[j] = strings.TrimSpace(b.Text)
		}
		out[i] = strings.Join(parts, "  ")
	}
	return out
}

// Lidl's printed receipts drop a trailing zero: "40.6", "0.5".
const amount = `-?\d{1,5}[,.]\d{1,2}`

var (
	// "2 x3,49  6,98C", "1 * 3,49 3,49 C", "0,512 kg x 5,99 3,07 A", "2szt. x 3,49 = 6,98 C"
	qtyPrice = regexp.MustCompile(`(?i)(\d+(?:[,.]\d{1,3})?)\s*(?:szt\.?|kg|g|l|op\.?)?\s*[x×*]\s*(` + amount + `)\s*=?\s*(` + amount + `)\s*[A-G]?\s*$`)
	// A name, a price and the VAT letter: "CHLEB ŻYTNI   4,99 C"
	priced     = regexp.MustCompile(`^(.*?\pL.*?)\s+(` + amount + `)\s*[A-G]?\s*$`)
	discount   = regexp.MustCompile(`(?i)(rabat|upust|obni[zż]ka|promocja|kupon|zni[zż]ka|lidl plus|moja biedronka|opust)`)
	totalRe    = regexp.MustCompile(`(?i)^\s*(suma pln|do zap[lł]aty|razem|suma)\b([^\d-]*)(` + amount + `)`)
	lastAmount = regexp.MustCompile(`(` + amount + `)\s*[A-G]?\s*$`)
	anyAmount  = regexp.MustCompile(amount)
	deposit    = regexp.MustCompile(`(?i)kaucj`)
	backRe     = regexp.MustCompile(`(?i)opakowania zwrotne przyj`)
	section    = regexp.MustCompile(`(?i)opakowania zwrotne`)
	sumWord    = regexp.MustCompile(`(?i)suma`)
	endOfItems = regexp.MustCompile(`(?i)(sprzeda[zż] opodatk|suma ptu|suma pln|^\s*suma\b|razem|do zap[lł]aty|ptu [a-g]\b)`)
	startItems = regexp.MustCompile(`(?i)paragon\s+fiskalny`)
	notItems   = regexp.MustCompile(`(?i)(nip|kasa|kasjer|nr sys|nr wydr|paragon|fiskalny|sprzeda[zż]|ptu|got[oó]wka|karta|reszta|wydano|zap[lł]acono|p[lł]atno[sś][cć])`)
	dateRe     = regexp.MustCompile(`(\d{4}-\d{2}-\d{2}|\d{2}[.-]\d{2}[.-]\d{4})`)
	twoSpaces  = regexp.MustCompile(`\s{2,}`)
	vatLetter  = regexp.MustCompile(`\s+[A-G]$`)
	suma       = regexp.MustCompile(`(?i)^suma\s+ptu`)
)

func money(s string) (int64, bool) { return logic.ParseMoney(s) }

func hasLetter(s string) bool { return strings.IndexFunc(s, unicode.IsLetter) >= 0 }

func abs(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

// Parse reads a Polish till receipt ("PARAGON FISKALNY"), on paper or in the Lidl Plus / Biedronka apps. Item rows
// look like "MLEKO UHT 3,2% 1L   2 x3,49   6,98C" or "Mleko 3,2% 1l  1 * 3,49  3,49 C", sometimes with the quantity on a
// row of its own under the name; discounts follow their item ("Rabat -1,00"); the total is "SUMA PLN 45,67".
func Parse(rows []string) Parsed {
	p := Parsed{Shop: ShopOf(rows), Total: -1}
	start := 0
	for i, r := range rows {
		if startItems.MatchString(r) {
			start = i + 1
			break
		}
	}
	end := len(rows)
	for i := start; i < len(rows); i++ {
		if endOfItems.MatchString(rows[i]) {
			end = i
			break
		}
	}
	var items []Line
	pending := ""
	for _, row := range rows[start:end] {
		r := strings.TrimSpace(row)
		if r == "" {
			continue
		}
		// A discount lowers the item above: a discount word, or a negative amount ("2-sztuk -14,64").
		negative := false
		if m := lastAmount.FindStringSubmatch(r); m != nil && strings.HasPrefix(m[1], "-") {
			negative = true
		}
		if discount.MatchString(r) || negative {
			all := anyAmount.FindAllString(r, -1)
			if len(all) > 0 && len(items) > 0 {
				if a, ok := money(all[len(all)-1]); ok {
					items[len(items)-1].Amount -= abs(a)
				}
			}
			continue
		}
		if loc := qtyPrice.FindStringSubmatchIndex(r); loc != nil {
			name := strings.TrimRight(strings.TrimSpace(r[:loc[0]]), "- ")
			if name == "" {
				name = pending
			}
			if a, ok := money(r[loc[6]:loc[7]]); ok && hasLetter(name) {
				items = append(items, Line{tidy(name), a})
			}
			pending = ""
			continue
		}
		if m := priced.FindStringSubmatch(r); m != nil && !notItems.MatchString(m[1]) {
			if a, ok := money(m[2]); ok {
				items = append(items, Line{tidy(m[1]), a})
				pending = ""
				continue
			}
		}
		// A name with its quantity and price on the next row.
		if hasLetter(r) && !notItems.MatchString(r) {
			pending = r
		}
	}
	// Bottle deposits count towards the total.
	back, inSection := false, false
	for _, row := range rows[end:] {
		if section.MatchString(row) {
			inSection = !sumWord.MatchString(row)
			back = backRe.MatchString(row)
			continue
		}
		if !inSection && !deposit.MatchString(row) {
			continue
		}
		var a int64
		var ok bool
		name := row
		if loc := qtyPrice.FindStringSubmatchIndex(row); loc != nil {
			a, ok = money(row[loc[6]:loc[7]])
			name = row[:loc[0]]
		} else if m := lastAmount.FindStringSubmatch(row); m != nil {
			a, ok = money(m[1])
			name = lastAmount.ReplaceAllString(row, "")
		}
		if !ok {
			continue
		}
		name = tidy(name)
		if strings.TrimSpace(name) == "" {
			name = "Kaucja"
		}
		if back {
			a = -abs(a)
		} else {
			a = abs(a)
		}
		items = append(items, Line{name, a})
	}
	// The amount paid: "do zapłaty" or "suma PLN"; else the last "razem" (Lidl prints one before the deposits and one
	// after); "suma" alone last (Lidl's "Suma" is the VAT total).
	type found struct{ word, amount string }
	var totals []found
	for _, r := range rows[start:] {
		if suma.MatchString(strings.TrimSpace(r)) {
			continue
		}
		if m := totalRe.FindStringSubmatch(r); m != nil {
			totals = append(totals, found{strings.ToLower(m[1]), m[3]})
		}
	}
	pick := ""
	for _, t := range totals {
		if !strings.HasPrefix(t.word, "raz") && t.word != "suma" {
			pick = t.amount
			break
		}
	}
	if pick == "" {
		for _, t := range totals {
			if strings.HasPrefix(t.word, "raz") {
				pick = t.amount
			}
		}
	}
	if pick == "" && len(totals) > 0 {
		pick = totals[0].amount
	}
	if a, ok := money(pick); ok {
		p.Total = a
	}
	for _, r := range rows {
		if m := dateRe.FindString(r); m != "" {
			if d, ok := bank.ParseDate(m); ok {
				p.Day = d
				break
			}
		}
	}
	for _, l := range items {
		if l.Amount != 0 {
			p.Lines = append(p.Lines, l)
		}
	}
	return p
}

// tidy is a name without extra spaces or the VAT letter Biedronka prints after it ("MLEKO 1L  C").
func tidy(name string) string {
	s := strings.TrimSpace(twoSpaces.ReplaceAllString(name, " "))
	s = vatLetter.ReplaceAllString(s, "")
	return strings.TrimRight(s, ". ")
}

var chains = [][2]string{{"biedronka", "Biedronka"}, {"jeronimo martins", "Biedronka"}, {"lidl", "Lidl"}, {"kaufland", "Kaufland"},
	{"auchan", "Auchan"}, {"carrefour", "Carrefour"}, {"netto", "Netto"}, {"aldi", "Aldi"}, {"dino", "Dino"}, {"zabka", "Żabka"},
	{"stokrotka", "Stokrotka"}, {"rossmann", "Rossmann"}, {"hebe", "Hebe"}, {"lewiatan", "Lewiatan"}, {"polomarket", "Polomarket"},
	{"intermarche", "Intermarché"}, {"leclerc", "E.Leclerc"}, {"pepco", "Pepco"}}

// ShopOf is the shop: a chain named near the top, else the first row with letters.
func ShopOf(rows []string) string {
	top := " " + logic.Key(strings.Join(rows[:min(8, len(rows))], " ")) + " "
	for _, c := range chains {
		if strings.Contains(top, " "+c[0]+" ") {
			return c[1]
		}
	}
	for _, r := range rows {
		n := 0
		for _, c := range r {
			if unicode.IsLetter(c) {
				n++
			}
		}
		if n >= 3 {
			r = strings.TrimSpace(r)
			if len([]rune(r)) > 40 {
				r = string([]rune(r)[:40])
			}
			return r
		}
	}
	return ""
}
