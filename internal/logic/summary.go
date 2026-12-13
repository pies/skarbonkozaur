package logic

import "sort"

// CategoryTotal is spending in one category in a month, with everything under it (positive = spent; refunds lower it).
type CategoryTotal struct {
	Category Category
	Spent    int64
	// Budget is 0 when there is none.
	Budget   int64
	Children []CategoryTotal
}

// Direct is what was spent on this category itself, not on one under it.
func (c CategoryTotal) Direct() int64 {
	d := c.Spent
	for _, x := range c.Children {
		d -= x.Spent
	}
	return d
}

// Budgeted are the highest categories with a budget, here or below: a budget inside another isn't counted twice.
func (c CategoryTotal) Budgeted() []CategoryTotal {
	if c.Budget != 0 {
		return []CategoryTotal{c}
	}
	var out []CategoryTotal
	for _, x := range c.Children {
		out = append(out, x.Budgeted()...)
	}
	return out
}

type MonthSummary struct {
	Month         Month
	Income, Spent int64
	Categories    []CategoryTotal
	Upcoming      []Recurring
}

// Entry is a payment, or the part of one that went on its category, as the month summary sees it.
type Entry struct {
	Day      Day
	Amount   int64
	Category Category
}

func Summarize(m Month, entries []Entry, budgets map[Category]int64, recurring []Recurring, today Day) MonthSummary {
	spent := map[Category]int64{}
	var income int64
	for _, e := range entries {
		if e.Day.Month() != m {
			continue
		}
		if e.Category.Spending() {
			spent[e.Category] -= e.Amount
		} else if e.Category == Income {
			income += e.Amount
		}
	}
	cats := totals("", spent, budgets)
	var total int64
	for _, c := range cats {
		total += c.Spent
	}
	return MonthSummary{m, income, total, cats, Upcoming(recurring, m, today)}
}

func totals(parent Category, spent map[Category]int64, budgets map[Category]int64) []CategoryTotal {
	seen := map[Category]bool{}
	var out []CategoryTotal
	consider := func(c Category) {
		if !c.Spending() {
			return
		}
		for _, p := range c.Path() {
			if p.Parent() == parent && !seen[p] {
				seen[p] = true
				var s int64
				for k, v := range spent {
					if k.In(p) {
						s += v
					}
				}
				out = append(out, CategoryTotal{p, s, budgets[p], totals(p, spent, budgets)})
			}
		}
	}
	for c := range spent {
		consider(c)
	}
	for c := range budgets {
		consider(c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Spent != out[j].Spent {
			return out[i].Spent > out[j].Spent
		}
		return out[i].Category.Less(out[j].Category)
	})
	return out
}

// Upcoming are the recurring payments due in m and not paid yet (or a little late), by due date; none for a past month.
func Upcoming(recurring []Recurring, m Month, today Day) []Recurring {
	if m < today.Month() {
		return nil
	}
	var out []Recurring
	for _, r := range recurring {
		if r.Next >= m.First() && r.Next <= m.Last() && !r.Missed(today) {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Next < out[j].Next })
	return out
}
