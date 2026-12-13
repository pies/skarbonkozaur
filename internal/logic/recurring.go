package logic

import (
	"math"
	"sort"
	"strings"
)

// Period is how often a payment repeats.
type Period string

const (
	NoPeriod  Period = ""
	Weekly    Period = "WEEKLY"
	Monthly   Period = "MONTHLY"
	Quarterly Period = "QUARTERLY"
	Yearly    Period = "YEARLY"
)

var periods = []Period{Weekly, Monthly, Quarterly, Yearly}

func PeriodNamed(s string) Period {
	for _, p := range periods {
		if string(p) == strings.ToUpper(s) {
			return p
		}
	}
	return NoPeriod
}

// Days is the typical gap.
func (p Period) Days() float64 {
	return map[Period]float64{Weekly: 7, Monthly: 30.44, Quarterly: 91.3, Yearly: 365.25}[p]
}

// Slack is how far off a payment may be, in days.
func (p Period) Slack() int {
	return map[Period]int{Weekly: 2, Monthly: 5, Quarterly: 12, Yearly: 20}[p]
}

func (p Period) PerMonth() float64 {
	return map[Period]float64{Weekly: 30.44 / 7, Monthly: 1, Quarterly: 1.0 / 3, Yearly: 1.0 / 12}[p]
}

func (p Period) after(d Day) Day {
	switch p {
	case Weekly:
		return d + 7
	case Monthly:
		return d.AddMonths(1)
	case Quarterly:
		return d.AddMonths(3)
	}
	return d.AddMonths(12)
}

// Payment is one payment as recurring detection sees it. Spending is negative.
type Payment struct {
	PayeeKey, Payee string
	Day             Day
	Amount          int64
	Category        Category
}

// Recurring is a payment that repeats. Amount is the latest one; Usual is the median.
type Recurring struct {
	PayeeKey, Payee string
	Category        Category
	Period          Period
	Amount, Usual   int64
	Count           int
	Last, Next      Day
	// Steady: nearly the same amount each time; only then is a higher one a price rise.
	Steady bool
}

// Missed: the next payment is overdue by more than the period's slack.
func (r Recurring) Missed(today Day) bool { return int(today-r.Next) > r.Period.Slack() }

// PriceUp: the last payment was over 5% more than the usual one.
func (r Recurring) PriceUp() bool { return r.Steady && abs(r.Amount) > abs(r.Usual)*105/100 }

// About: whether amount is this one's, among the payee's others.
func (r Recurring) About(amount int64) bool { return abs(amount-r.Usual) <= abs(r.Usual)/5 }

// Monthly is what it costs in an average month (negative for spending).
func (r Recurring) Monthly() int64 { return int64(math.Round(float64(r.Usual) * r.Period.PerMonth())) }

// visited are places people just go to: a visit a month, for different sums, isn't a bill.
var visited = map[Category]bool{Groceries: true, EatingOut: true, Cash: true, Shopping: true, Travel: true, Entertain: true, Transport: true}

// DetectRecurring finds payments that repeat: one to the same payee every week, month or year, whatever the amounts. A
// payee paid more often is split by amount, so two subscriptions at the same company are found separately, each at a
// steady gap. A subscription whose period is known beforehand (known) is listed from its first payment.
func DetectRecurring(payments []Payment, today Day, known func(payeeKey string) Period) []Recurring {
	byPayee := map[string][]Payment{}
	var keys []string
	for _, p := range payments {
		if p.Amount < 0 && p.PayeeKey != "" && p.Category.Spending() {
			if byPayee[p.PayeeKey] == nil {
				keys = append(keys, p.PayeeKey)
			}
			byPayee[p.PayeeKey] = append(byPayee[p.PayeeKey], p)
		}
	}
	var out []Recurring
	since := today.AddMonths(-15)
	for _, key := range keys {
		group := byPayee[key]
		sort.SliceStable(group, func(i, j int) bool { return group[i].Day < group[j].Day })
		var lately []Payment
		for _, p := range group {
			if p.Day >= since {
				lately = append(lately, p)
			}
		}
		place := group[len(group)-1].Category.Root()
		if !visited[place] {
			r := eachMonth(lately)
			if r == nil {
				r = eachWeek(lately)
			}
			if r == nil {
				if y := eachYear(group); y != nil && (place != Other || similar(group, 0.25)) {
					r = y
				}
			}
			if r != nil {
				out = append(out, *r)
				continue
			}
		}
		var found []Recurring
		for _, c := range clusters(lately) {
			if r := series(c); r != nil {
				found = append(found, *r)
			}
		}
		if len(found) == 0 {
			// A payee paid irregular amounts on a steady schedule (a bill) is found from all its payments.
			if r := series(lately); r != nil {
				found = append(found, *r)
			} else if known != nil {
				if p := known(key); p != NoPeriod {
					if r := expected(group, p); r != nil {
						found = append(found, *r)
					}
				}
			}
		}
		out = append(out, found...)
	}
	// A stopped subscription is still listed until a full period past its next date. Under 1 zł isn't worth listing.
	var kept []Recurring
	for _, r := range out {
		if abs(r.Usual) >= 100 && int(today-r.Next) <= int(r.Period.Days())+r.Period.Slack() {
			kept = append(kept, r)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].Next < kept[j].Next })
	return kept
}

// clusters are groups of payments within 20% of each other's amount.
func clusters(payments []Payment) [][]Payment {
	sorted := append([]Payment{}, payments...)
	sort.SliceStable(sorted, func(i, j int) bool { return abs(sorted[i].Amount) < abs(sorted[j].Amount) })
	var out [][]Payment
	for _, p := range sorted {
		if n := len(out); n > 0 {
			base := abs(median(amounts(out[n-1])))
			if float64(abs(p.Amount)) <= float64(base)*1.2 {
				out[n-1] = append(out[n-1], p)
				continue
			}
		}
		out = append(out, []Payment{p})
	}
	return out
}

// days keeps one payment a day, by date: the biggest, as a small one beside it is a fee or the rest of the same purchase.
func days(payments []Payment) []Payment {
	s := append([]Payment{}, payments...)
	sort.SliceStable(s, func(i, j int) bool {
		if s[i].Day != s[j].Day {
			return s[i].Day < s[j].Day
		}
		return s[i].Amount < s[j].Amount
	})
	var out []Payment
	for _, p := range s {
		if len(out) == 0 || out[len(out)-1].Day != p.Day {
			out = append(out, p)
		}
	}
	return out
}

func gaps(ps []Payment) []int {
	var out []int
	for i := 1; i < len(ps); i++ {
		out = append(out, int(ps[i].Day-ps[i-1].Day))
	}
	return out
}

func series(payments []Payment) *Recurring {
	ps := days(payments)
	if len(ps) < 2 {
		return nil
	}
	g := gaps(ps)
	period := NoPeriod
	for _, p := range periods {
		if fits(g, p) {
			period = p
			break
		}
	}
	if period == NoPeriod {
		if r := eachMonth(ps); r != nil && similar(ps, 0.02) {
			return r
		}
		return nil
	}
	// Yearly payments repeat rarely: two are enough. Others need three.
	if period != Yearly && len(ps) < 3 {
		return nil
	}
	usual := median(amounts(ps))
	in := 0
	for _, p := range ps {
		if float64(abs(p.Amount-usual)) <= float64(abs(usual))*0.25 {
			in++
		}
	}
	if float64(in) < float64(len(ps))*0.7 {
		return nil
	}
	last := ps[len(ps)-1]
	return &Recurring{last.PayeeKey, last.Payee, last.Category, period, last.Amount, usual, len(ps), last.Day, period.after(last.Day), true}
}

// eachMonth: one payment in nearly every month, on any day: taxes, a bill paid by hand. Without a steady day it's due by
// the latest one it was lately paid on.
func eachMonth(payments []Payment) *Recurring {
	ps := days(payments)
	if len(ps) < 4 {
		return nil
	}
	months := map[Month]bool{}
	for _, p := range ps {
		months[p.Day.Month()] = true
	}
	first, last := ps[0].Day.Month(), ps[len(ps)-1].Day.Month()
	span := int(last-first) + 1
	if len(months) < len(ps) || float64(len(ps)) < float64(span)*0.75 {
		return nil
	}
	var next Day
	if fits(gaps(ps), Monthly) {
		next = Monthly.after(ps[len(ps)-1].Day)
	} else {
		latest := 0
		for _, p := range ps[max(0, len(ps)-6):] {
			latest = max(latest, p.Day.DayOfMonth())
		}
		m := last + 1
		next = m.First() + Day(min(latest, m.Length())-1)
	}
	return recurring(ps, Monthly, next)
}

// eachWeek: one payment a week, on the same day of the week.
func eachWeek(payments []Payment) *Recurring {
	ps := days(payments)
	if len(ps) < 4 || !fits(gaps(ps), Weekly) {
		return nil
	}
	count := map[int]int{}
	top := 0
	for _, p := range ps {
		count[int(p.Day.Weekday())]++
		top = max(top, count[int(p.Day.Weekday())])
	}
	if float64(top) < float64(len(ps))*0.75 {
		return nil
	}
	return recurring(ps, Weekly, Weekly.after(ps[len(ps)-1].Day))
}

// eachYear: one payment a year, around the same time.
func eachYear(payments []Payment) *Recurring {
	ps := days(payments)
	if len(ps) < 2 {
		return nil
	}
	for _, g := range gaps(ps) {
		if math.Abs(float64(g)-Yearly.Days()) > float64(Yearly.Slack()) {
			return nil
		}
	}
	return recurring(ps, Yearly, Yearly.after(ps[len(ps)-1].Day))
}

func recurring(ps []Payment, p Period, next Day) *Recurring {
	last := ps[len(ps)-1]
	return &Recurring{last.PayeeKey, last.Payee, last.Category, p, last.Amount, median(amounts(ps)), len(ps), last.Day, next, similar(ps, 0.25)}
}

func similar(ps []Payment, within float64) bool {
	m := median(amounts(ps))
	n := 0
	for _, p := range ps {
		if float64(abs(p.Amount-m)) <= float64(abs(m))*within {
			n++
		}
	}
	return float64(n) >= float64(len(ps))*0.7
}

// expected is a known subscription's next payment, from its latest one; nil if it was paid more often than p.
func expected(payments []Payment, p Period) *Recurring {
	ps := days(payments)
	for _, g := range gaps(ps) {
		if float64(g) < p.Days()-float64(p.Slack()) {
			return nil
		}
	}
	last := ps[len(ps)-1]
	return &Recurring{last.PayeeKey, last.Payee, last.Category, p, last.Amount, last.Amount, len(ps), last.Day, p.after(last.Day), true}
}

// fits: most gaps are the period's length, allowing for its slack and for one skipped payment.
func fits(g []int, p Period) bool {
	ok, exact := 0, 0
	for _, x := range g {
		d := math.Abs(float64(x) - p.Days())
		if d <= float64(p.Slack()) {
			exact++
		}
		if d <= float64(p.Slack()) || math.Abs(float64(x)-2*p.Days()) <= float64(p.Slack())*1.5 {
			ok++
		}
	}
	return exact >= 1 && float64(ok) >= float64(len(g))*0.75
}

func amounts(ps []Payment) []int64 {
	out := make([]int64, len(ps))
	for i, p := range ps {
		out[i] = p.Amount
	}
	return out
}

func median(xs []int64) int64 {
	s := append([]int64{}, xs...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}

func abs(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}
