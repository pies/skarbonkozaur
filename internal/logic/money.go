package logic

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Amounts are kept as int64 in minor units (grosze): 12,34 zł = 1234.

var number = regexp.MustCompile(`[-+]?\s?\d[\d .,'\x{00A0}]*`)

// ParseMoney reads the first amount in s: "-1 234,56", "1234.5", "-45,67 PLN" are minor units.
func ParseMoney(s string) (int64, bool) {
	s = strings.NewReplacer("−", "-", "–", "-").Replace(s)
	m := number.FindString(s)
	if m == "" {
		return 0, false
	}
	t := strings.TrimRight(strings.Map(func(r rune) rune {
		if r == ' ' || r == '\'' || r == ' ' || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, m), ".,")
	negative := strings.HasPrefix(t, "-")
	t = strings.TrimLeft(t, "-+")
	// The last separator followed by one or two digits is the decimal point; others group thousands.
	sep := strings.LastIndexAny(t, ".,")
	whole, frac := t, ""
	if sep >= 0 && len(t)-sep-1 >= 1 && len(t)-sep-1 <= 2 {
		whole, frac = t[:sep], t[sep+1:]
	}
	digits := strings.Map(func(r rune) rune {
		if unicode.IsDigit(r) {
			return r
		}
		return -1
	}, whole)
	if digits == "" {
		digits = "0"
	}
	w, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return 0, false
	}
	f, _ := strconv.ParseInt((frac + "00")[:2], 10, 64)
	v := w*100 + f
	if negative {
		v = -v
	}
	return v, true
}

// FormatMoney is "1 234,56 zł", with "−" for negative amounts and "+" for positive ones if signed.
func FormatMoney(minor int64, currency string, signed, decimals bool) string {
	a := abs(minor)
	whole := a / 100
	if !decimals {
		whole = (a + 50) / 100
	}
	ws := strconv.FormatInt(whole, 10)
	var b strings.Builder
	for i, r := range ws {
		if i > 0 && (len(ws)-i)%3 == 0 {
			b.WriteRune(' ')
		}
		b.WriteRune(r)
	}
	body := b.String()
	if decimals {
		body += fmt.Sprintf(",%02d", a%100)
	}
	sign := ""
	if minor < 0 {
		sign = "−"
	} else if signed && minor > 0 {
		sign = "+"
	}
	if currency == "" || currency == "PLN" {
		currency = "zł"
	}
	return sign + body + " " + currency
}

// Exchange is one side of a currency exchange.
type Exchange struct {
	Day      Day
	Amount   int64
	Currency string
}

type rate struct {
	day  Day
	rate float64
}

// Rates turns foreign money into złoty, for totals. It uses the rates of the user's own exchanges (a foreign amount out
// and złoty in on the same day), the nearest one in time; otherwise a rough fixed rate.
type Rates struct{ own map[string][]rate }

var roughRates = map[string]float64{"EUR": 4.25, "USD": 3.65, "GBP": 4.9, "CHF": 4.55, "CZK": 0.17, "NOK": 0.36, "SEK": 0.39, "DKK": 0.57, "TRY": 0.09, "HUF": 0.011}

func NewRates(exchanges []Exchange) *Rates {
	byDay := map[Day][]Exchange{}
	for _, e := range exchanges {
		byDay[e.Day] = append(byDay[e.Day], e)
	}
	r := &Rates{own: map[string][]rate{}}
	for day, list := range byDay {
		// Only days with a single exchange: otherwise it isn't clear which sides belong together.
		var pln, other []Exchange
		for _, e := range list {
			if e.Currency == "PLN" {
				pln = append(pln, e)
			} else {
				other = append(other, e)
			}
		}
		if len(pln) != 1 || len(other) != 1 || abs(other[0].Amount) < 1000 || (pln[0].Amount > 0) == (other[0].Amount > 0) {
			continue
		}
		r.own[other[0].Currency] = append(r.own[other[0].Currency], rate{day, float64(abs(pln[0].Amount)) / float64(abs(other[0].Amount))})
	}
	return r
}

func (r *Rates) ToPLN(amount int64, currency string, day Day) int64 {
	if currency == "PLN" || currency == "" {
		return amount
	}
	x, best := 0.0, -1
	if r != nil {
		for _, o := range r.own[currency] {
			if d := int(math.Abs(float64(o.day - day))); best < 0 || d < best {
				best, x = d, o.rate
			}
		}
	}
	if best < 0 {
		x = roughRates[currency]
		if x == 0 {
			x = 1
		}
	}
	return int64(math.Round(float64(amount) * x))
}

// Move is a payment as OwnTransfers sees it.
type Move struct {
	ID, Account  string
	Day          Day
	Amount       int64
	Currency     string
	OtherAccount string
	Family       bool
}

// OwnTransfers finds transfers between the user's own connected accounts: money leaving one and arriving in another.
// Certain when the bank gives the other account's number (numbers are the connected accounts' IBANs); otherwise the same
// amount on the same day. Up to 3 days later only counts when both sides name the family, since equal round amounts are common.
func OwnTransfers(moves []Move, numbers []string) map[string]bool {
	own := map[string]bool{}
	for _, n := range numbers {
		if d := digitsOf(n); len(d) >= 20 {
			own[d] = true
		}
	}
	found := map[string]bool{}
	certain := map[string]bool{}
	for _, m := range moves {
		if m.OtherAccount != "" && own[digitsOf(m.OtherAccount)] {
			found[m.ID] = true
			certain[m.ID] = true
		}
	}
	type key struct {
		cur string
		amt int64
	}
	groups := map[key][]Move{}
	var order []key
	for _, m := range moves {
		if m.Amount == 0 {
			continue
		}
		k := key{m.Currency, abs(m.Amount)}
		if groups[k] == nil {
			order = append(order, k)
		}
		groups[k] = append(groups[k], m)
	}
	for _, k := range order {
		same := groups[k]
		var arrived, out []Move
		for _, m := range same {
			if m.Amount > 0 {
				arrived = append(arrived, m)
			} else {
				out = append(out, m)
			}
		}
		// The family's first: the same sum may have gone to someone else that day.
		sort.SliceStable(out, func(i, j int) bool {
			a, b := out[i], out[j]
			if certain[a.ID] != certain[b.ID] {
				return certain[a.ID]
			}
			if a.Family != b.Family {
				return a.Family
			}
			return a.Day < b.Day
		})
		for _, o := range out {
			best := -1
			for i, in := range arrived {
				d := int(in.Day - o.Day)
				if in.Account == o.Account {
					continue
				}
				if !(d == 0 || in.Family && o.Family && d >= -1 && d <= 3 || certain[o.ID] && d >= -1 && d <= 3) {
					continue
				}
				if best < 0 || absInt(d) < absInt(int(arrived[best].Day-o.Day)) {
					best = i
				}
			}
			if best < 0 {
				continue
			}
			found[o.ID] = true
			found[arrived[best].ID] = true
			arrived = append(arrived[:best], arrived[best+1:]...)
		}
	}
	return found
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func digitsOf(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// Part is the part of a payment that went on one category.
type Part struct {
	Category Category
	Amount   int64
}

// Line is a receipt line: its category, if known, and price.
type Line struct {
	Category Category
	Price    int64
}

// Split divides a payment of amount (negative) among the categories of what its receipt lists. What the receipt doesn't
// explain stays in main. The parts add up to amount.
func Split(amount int64, main Category, lines []Line) []Part {
	var total int64
	for _, l := range lines {
		total += l.Price
	}
	if amount >= 0 || !main.Spending() || total <= 0 {
		return []Part{{main, amount}}
	}
	// Part of a receipt can be paid another way (a voucher): then each line counts for less.
	share := math.Min(1, float64(abs(amount))/float64(total))
	sums := map[Category]int64{}
	var order []Category
	for _, l := range lines {
		c := l.Category
		if c == "" {
			c = main
		}
		if c == main {
			continue
		}
		if _, ok := sums[c]; !ok {
			order = append(order, c)
		}
		sums[c] += l.Price
	}
	var parts []Part
	var used int64
	for _, c := range order {
		if a := -int64(math.Round(float64(sums[c]) * share)); a != 0 {
			parts = append(parts, Part{c, a})
			used += a
		}
	}
	if rest := amount - used; rest != 0 || len(parts) == 0 {
		parts = append(parts, Part{main, rest})
	}
	return parts
}
