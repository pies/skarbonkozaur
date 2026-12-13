package ui

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"skarbonkozaur/internal/budget"
	"skarbonkozaur/internal/logic"
)

var periodNames = []string{budget.PeriodDay, budget.PeriodMonth, budget.PeriodYear}
var groupNames = []string{budget.GroupCategory, budget.GroupSeller, budget.GroupAccount}

// insightsPage is spending over a day, month or year (any one, browsed), grouped by category, seller or account. Views
// are saved by name. Each row and bar opens its payments.
func (w *Window) insightsPage() gtk.Widgetter {
	views, chosen := w.b.InsightViews()
	if w.insight.Period == "" {
		w.insight = views[chosen]
		w.insight.Day = logic.Today()
	}
	q := w.insight
	v, err := w.b.Insights(q)
	if err != nil {
		return empty("dialog-error-symbolic", "Nie udało się odczytać płatności", err.Error())
	}

	// Saved views, and saving this one.
	names := make([]string, len(views))
	for i, x := range views {
		names[i] = x.Name
	}
	pickView := gtk.NewDropDownFromStrings(names)
	pickView.SetSelected(uint(chosen))
	pickView.SetVAlign(gtk.AlignCenter)
	pickView.SetTooltipText("Zapisane widoki")
	pickView.NotifyProperty("selected", func() {
		i := int(pickView.Selected())
		if i == chosen || i >= len(views) {
			return
		}
		day := w.insight.Day
		w.insight = views[i]
		w.insight.Day = day
		w.fail("Nie udało się zapisać", w.b.SaveInsightViews(views, i))
		w.soon()
	})
	same := views[chosen].Period == q.Period && views[chosen].Group == q.Group && views[chosen].Person == q.Person
	save := button("Zapisz", func() {
		views[chosen].Period, views[chosen].Group, views[chosen].Person = q.Period, q.Group, q.Person
		if !w.fail("Nie udało się zapisać", w.b.SaveInsightViews(views, chosen)) {
			w.toast("Zapisano widok „" + views[chosen].Name + "”")
			w.refresh()
		}
	}, "flat")
	save.SetTooltipText("Zapisz zmiany w tym widoku")
	save.SetVisible(!same)
	saveNew := iconButton("list-add-symbolic", "Zapisz jako nowy widok", func() { w.newView(views) })
	remove := iconButton("user-trash-symbolic", "Usuń ten widok", func() {
		w.ask("Usunąć widok „"+views[chosen].Name+"”?", "", "Usuń", func() {
			rest := append(append([]budget.InsightQuery{}, views[:chosen]...), views[chosen+1:]...)
			w.fail("Nie udało się zapisać", w.b.SaveInsightViews(rest, 0))
			w.insight.Period = ""
			w.refresh()
		})
	})
	remove.SetSensitive(len(views) > 1)

	period := segmented([]string{"Dzień", "Miesiąc", "Rok"}, indexOf(periodNames, q.Period), func(i int) {
		w.insight.Period = periodNames[i]
		w.refresh()
	})
	grouping := segmented([]string{"Kategorie", "Sprzedawcy", "Konta"}, indexOf(groupNames, q.Group), func(i int) {
		w.insight.Group = groupNames[i]
		w.refresh()
	})
	tools := hbox(10, pickView, save, saveNew, remove)
	sp := gtk.NewBox(gtk.OrientationHorizontal, 0)
	sp.SetHExpand(true)
	tools.Append(sp)
	tools.Append(period)
	tools.Append(grouping)
	if p := w.insightPerson(); p != nil {
		tools.Append(p)
	}

	// Browsing the period.
	today := logic.Today()
	step := func(n int) {
		d := w.insight.Day
		switch q.Period {
		case budget.PeriodDay:
			d += logic.Day(n)
		case budget.PeriodYear:
			d = d.AddMonths(12 * n)
		default:
			d = d.AddMonths(n)
		}
		w.insight.Day = min(d, today)
		w.refresh()
	}
	title := gtk.NewLabel(periodTitle(q.Period, v.First))
	title.AddCSSClass("title-2")
	title.SetWidthChars(18)
	back := iconButton("go-previous-symbolic", "Wcześniej", func() { step(-1) })
	next := iconButton("go-next-symbolic", "Później", func() { step(1) })
	next.SetSensitive(v.Last < today)
	nav := hbox(6, back, title, next)
	if today < v.First || today > v.Last {
		nav.Append(button("Teraz", func() { w.insight.Day = today; w.refresh() }, "flat"))
	}

	cards := []gtk.Widgetter{stat("Wydano", round(v.Total), payments(v.Payments), "")}
	if q.Period == budget.PeriodYear {
		cards = append(cards, stat("Średnio miesięcznie", round(v.PerMonth), "w miesiącach z wydatkami", ""))
	}
	if len(v.Ranks) > 0 {
		cards = append(cards, stat("Najwięcej", v.Ranks[0].Label, round(v.Ranks[0].Amount), ""))
	}
	parts := []gtk.Widgetter{tools, nav, stats(cards...)}

	if len(v.Bars) > 0 {
		var bars []chartBar
		for i, b := range v.Bars {
			label := b.Label
			if q.Period == budget.PeriodMonth && i%5 != 0 {
				label = ""
			}
			bars = append(bars, chartBar{label, b.Hint + ": wydano " + round(b.Spent), b.Spent})
		}
		parts = append(parts, barChart(bars, -1, func(i int) {
			// A month of the year opens that month; a day of the month opens that day.
			w.insight.Day = v.Bars[i].Day
			if q.Period == budget.PeriodYear {
				w.insight.Period = budget.PeriodMonth
			} else {
				w.insight.Period = budget.PeriodDay
			}
			w.refresh()
		}))
	}

	g := group(map[string]string{budget.GroupSeller: "Sprzedawcy", budget.GroupAccount: "Konta"}[q.Group])
	if g.Title() == "" {
		g.SetTitle("Kategorie")
	}
	if len(v.Ranks) == 0 {
		g.SetDescription("W tym czasie nic nie wydano.")
	}
	for _, r := range v.Ranks {
		bar := gtk.NewLevelBar()
		bar.SetSizeRequest(160, -1)
		bar.SetVAlign(gtk.AlignCenter)
		bar.AddCSSClass("share")
		if v.Total > 0 {
			bar.SetValue(min(1, float64(r.Amount)/float64(v.Total)))
		}
		amount := number(round(r.Amount))
		amount.SetWidthChars(11)
		amount.SetXAlign(1)
		x := row(r.Label, "")
		x.AddSuffix(hbox(12, bar, amount))
		x.AddSuffix(gtk.NewImageFromIconName("go-next-symbolic"))
		x.SetActivatable(true)
		f := r.Filter
		x.ConnectActivated(func() { w.paymentsOf(f) })
		g.Add(x)
	}
	parts = append(parts, g)
	return column(wide, parts...)
}

func periodTitle(period string, first logic.Day) string {
	switch period {
	case budget.PeriodDay:
		return budget.DayTitle(first)
	case budget.PeriodYear:
		return itoa(first.Month().Year())
	}
	return monthTitle(first.Month())
}

// insightPerson picks whose spending Insights shows, when the household has more than one person.
func (w *Window) insightPerson() gtk.Widgetter {
	people, err := w.b.People()
	if err != nil || len(people) < 2 {
		return nil
	}
	names := []string{"Wszyscy"}
	at := 0
	for i, p := range people {
		names = append(names, p.Name)
		if p.Key == w.insight.Person {
			at = i + 1
		}
	}
	d := gtk.NewDropDownFromStrings(names)
	d.SetSelected(uint(at))
	d.SetVAlign(gtk.AlignCenter)
	d.NotifyProperty("selected", func() {
		if i := int(d.Selected()); i == 0 {
			w.insight.Person = ""
		} else {
			w.insight.Person = people[i-1].Key
		}
		w.soon()
	})
	return d
}

// newView saves what is shown as a new view, named by the user.
func (w *Window) newView(views []budget.InsightQuery) {
	g := group("")
	name := adw.NewEntryRow()
	name.SetTitle("Nazwa widoku")
	g.Add(name)
	var d *adw.Dialog
	ok := button("Zapisz", func() {
		n := name.Text()
		if n == "" {
			return
		}
		q := w.insight
		q.Name = n
		all := append(views, q)
		if !w.fail("Nie udało się zapisać", w.b.SaveInsightViews(all, len(all)-1)) {
			d.Close()
			w.refresh()
		}
	}, "suggested-action", "pill")
	ok.SetHAlign(gtk.AlignCenter)
	name.ConnectEntryActivated(func() { ok.Activate() })
	d = w.dialog("Nowy widok", 420, g, ok)
	d.SetContentHeight(-1)
}

// segmented is a row of joined toggle buttons, one chosen.
func segmented(labels []string, at int, pick func(i int)) gtk.Widgetter {
	box := gtk.NewBox(gtk.OrientationHorizontal, 0)
	box.AddCSSClass("linked")
	box.SetVAlign(gtk.AlignCenter)
	var first *gtk.ToggleButton
	for i, l := range labels {
		b := gtk.NewToggleButtonWithLabel(l)
		if first == nil {
			first = b
		} else {
			b.SetGroup(first)
		}
		b.SetActive(i == at)
		b.ConnectToggled(func() {
			if b.Active() && i != at {
				pick(i)
			}
		})
		box.Append(b)
	}
	return box
}

func indexOf(xs []string, x string) int {
	for i, v := range xs {
		if v == x {
			return i
		}
	}
	return 0
}
