package budget

import (
	"sort"
	"strings"

	"skarbonkozaur/internal/logic"
)

// Insights: spending over a day, month or year, grouped by category, seller or account, with saved views.

// Periods and groupings of Insights.
const (
	PeriodDay   = "day"
	PeriodMonth = "month"
	PeriodYear  = "year"

	GroupCategory = "category"
	GroupSeller   = "seller"
	GroupAccount  = "account"
)

// InsightQuery is what Insights shows: the period around Day, grouped by Group, of everyone or one Person.
type InsightQuery struct {
	Name   string // a saved view's name
	Period string
	Group  string
	Person string
	Day    logic.Day
}

// InsightBar is a month of the year or a day of the month.
type InsightBar struct {
	Label string // "sty", "1"
	Hint  string // "styczeń 2026", "3 grudnia 2026"
	Spent int64
	Day   logic.Day // its first day
}

// InsightRank is a category, seller or account and what it was spent on; Filter lists its payments.
type InsightRank struct {
	Label  string
	Amount int64
	Filter Filter
}

// InsightView is the period's spending.
type InsightView struct {
	First, Last logic.Day
	Total       int64
	PerMonth    int64 // for a year: the average month with spending
	Bars        []InsightBar
	Ranks       []InsightRank
	Payments    int
}

var monthNames = []string{"styczeń", "luty", "marzec", "kwiecień", "maj", "czerwiec", "lipiec", "sierpień", "wrzesień", "październik", "listopad", "grudzień"}
var monthsOf = []string{"stycznia", "lutego", "marca", "kwietnia", "maja", "czerwca", "lipca", "sierpnia", "września", "października", "listopada", "grudnia"}

// DayTitle is "3 grudnia 2026".
func DayTitle(d logic.Day) string {
	m := d.Month()
	return itoa(d.DayOfMonth()) + " " + monthsOf[m.Num()-1] + " " + itoa(m.Year())
}

// Span is the first and last day of the period around d.
func Span(period string, d logic.Day) (logic.Day, logic.Day) {
	m := d.Month()
	switch period {
	case PeriodDay:
		return d, d
	case PeriodYear:
		first := m - logic.Month(m.Num()-1)
		return first.First(), (first + 11).Last()
	}
	return m.First(), m.Last()
}

type spend struct {
	day      logic.Day
	amount   int64
	category logic.Category
	payeeKey string
	payee    string
	account  string
	label    string
}

// Insights is the spending of the period q asks about.
func (b *Budget) Insights(q InsightQuery) (InsightView, error) {
	first, last := Span(q.Period, q.Day)
	v := InsightView{First: first, Last: last}
	f := Filter{Person: q.Person}
	if q.Period == PeriodYear {
		f.Year = first.Month().Year()
	} else {
		f.Month = first.Month().String()
	}
	rows, err := b.Rows(f)
	if err != nil {
		return v, err
	}
	splits, err := b.splits()
	if err != nil {
		return v, err
	}
	var spends []spend
	for _, r := range rows {
		if r.Day < first || r.Day > last {
			continue
		}
		parts := []logic.Part{{Category: r.Category, Amount: r.Amount}}
		if lines := splits[r.ID]; len(lines) > 0 && r.Amount != 0 {
			parts = logic.Split(r.Amount, r.Category, lines)
		}
		counted := false
		for _, p := range parts {
			if !p.Category.Spending() || p.Amount >= 0 {
				continue
			}
			pln := p.Amount
			if r.Amount != 0 {
				pln = r.PLN * p.Amount / r.Amount
			}
			payee := r.Payee
			if payee == "" {
				payee = r.Counterparty
			}
			spends = append(spends, spend{r.Day, -pln, p.Category.Root(), r.PayeeKey, payee, r.Account, r.AccountLabel})
			counted = true
		}
		if counted {
			v.Payments++
		}
	}
	for _, s := range spends {
		v.Total += s.amount
	}

	// Drilling in lists the payments of the month shown, or of the year.
	drill := func(f Filter) Filter {
		f.Person, f.Spent = q.Person, true
		switch q.Period {
		case PeriodYear:
			f.Year = first.Month().Year()
		case PeriodDay:
			f.Day = first.String()
		default:
			f.Month = first.Month().String()
		}
		return f
	}

	switch q.Period {
	case PeriodYear:
		active := 0
		for m := first.Month(); m <= last.Month(); m++ {
			bar := InsightBar{Label: string([]rune(monthNames[m.Num()-1])[:3]), Hint: monthNames[m.Num()-1] + " " + itoa(m.Year()), Day: m.First()}
			for _, s := range spends {
				if s.day.Month() == m {
					bar.Spent += s.amount
				}
			}
			if bar.Spent > 0 {
				active++
			}
			v.Bars = append(v.Bars, bar)
		}
		v.PerMonth = v.Total / int64(max(active, 1))
	case PeriodMonth:
		for d := first; d <= last; d++ {
			bar := InsightBar{Label: itoa(d.DayOfMonth()), Hint: DayTitle(d), Day: d}
			for _, s := range spends {
				if s.day == d {
					bar.Spent += s.amount
				}
			}
			v.Bars = append(v.Bars, bar)
		}
	}

	sums := map[string]*InsightRank{}
	var order []string
	add := func(key, label string, f Filter, amount int64) {
		r := sums[key]
		if r == nil {
			r = &InsightRank{Label: label, Filter: drill(f)}
			sums[key] = r
			order = append(order, key)
		}
		r.Amount += amount
	}
	for _, s := range spends {
		switch q.Group {
		case GroupSeller:
			key := s.payeeKey
			if key == "" {
				key = "name:" + logic.Key(s.payee)
			}
			add(key, s.payee, Filter{PayeeKey: s.payeeKey, Query: map[bool]string{true: s.payee}[s.payeeKey == ""]}, s.amount)
		case GroupAccount:
			add(s.account, s.label, Filter{Account: s.account}, s.amount)
		default:
			add(string(s.category), info(s.category).Label, Filter{Category: string(s.category)}, s.amount)
		}
	}
	for _, k := range order {
		v.Ranks = append(v.Ranks, *sums[k])
	}
	sort.SliceStable(v.Ranks, func(i, j int) bool { return v.Ranks[i].Amount > v.Ranks[j].Amount })
	limit := 12
	if q.Group == GroupSeller {
		limit = 25
	}
	if len(v.Ranks) > limit {
		v.Ranks = v.Ranks[:limit]
	}
	return v, nil
}

// InsightViews are the saved views and which is chosen. There is always one.
func (b *Budget) InsightViews() ([]InsightQuery, int) {
	var out []InsightQuery
	for _, line := range strings.Split(b.setting("insights.views"), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 4 {
			continue
		}
		q := InsightQuery{Name: f[0], Period: f[1], Group: f[2], Person: f[3]}
		if q.Name == "" {
			q.Name = "•"
		}
		out = append(out, q)
	}
	if len(out) == 0 {
		out = []InsightQuery{{Name: "Przegląd roku", Period: PeriodYear, Group: GroupCategory},
			{Name: "Sprzedawcy w miesiącu", Period: PeriodMonth, Group: GroupSeller}}
	}
	chosen := atoi(b.setting("insights.view"))
	if chosen >= len(out) {
		chosen = 0
	}
	return out, chosen
}

// SaveInsightViews keeps the saved views and which is chosen.
func (b *Budget) SaveInsightViews(views []InsightQuery, chosen int) error {
	var lines []string
	clean := strings.NewReplacer("\t", " ", "\n", " ")
	for _, v := range views {
		lines = append(lines, strings.Join([]string{clean.Replace(v.Name), v.Period, v.Group, v.Person}, "\t"))
	}
	if err := b.setSetting("insights.views", strings.Join(lines, "\n")); err != nil {
		return err
	}
	return b.setSetting("insights.view", itoa(chosen))
}
