package ui

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"skarbonkozaur/internal/budget"
	"skarbonkozaur/internal/logic"
)

// monthPage is a month's spending: the totals, the last year's months, what it went on and what is still to pay.
func (w *Window) monthPage() gtk.Widgetter {
	v, err := w.b.Month(w.month.String(), w.person)
	if err != nil {
		return empty("dialog-error-symbolic", "Nie udało się odczytać płatności", err.Error())
	}
	bars, err := w.b.LastMonths(w.month.String(), 12, w.person)
	if err != nil {
		return empty("dialog-error-symbolic", "Nie udało się odczytać płatności", err.Error())
	}
	accounts, _ := w.b.Accounts()
	if len(accounts) == 0 {
		return empty(icon("piggy", "x-office-calendar-symbolic"), "Witaj w Skarbonkozaurze",
			"Połącz bank albo zaimportuj wyciąg CSV, a Skarbonkozaur sam posortuje płatności, znajdzie te cykliczne i podliczy miesiące.",
			button("Połącz bank", func() { w.show("banks") }, "suggested-action", "pill"))
	}
	now := logic.Today().Month()
	back := iconButton("go-previous-symbolic", "Poprzedni miesiąc", func() { w.month--; w.refresh() })
	next := iconButton("go-next-symbolic", "Następny miesiąc", func() { w.month++; w.refresh() })
	next.SetSensitive(w.month < now)
	title := gtk.NewLabel(monthTitle(w.month))
	title.AddCSSClass("title-2")
	title.SetWidthChars(18)
	top := hbox(6, back, title, next)
	if w.month != now {
		top.Append(button("Ten miesiąc", func() { w.month = now; w.refresh() }, "flat"))
	}
	spacer := gtk.NewBox(gtk.OrientationHorizontal, 0)
	spacer.SetHExpand(true)
	top.Append(spacer)
	if p := w.personChoice(); p != nil {
		top.Append(p)
	}

	cards := gtk.NewBox(gtk.OrientationHorizontal, 12)
	cards.SetHomogeneous(true)
	cards.Append(stat("Wydano", round(v.Spent), "", ""))
	cards.Append(stat("Wpływy", round(v.Income), "", "positive"))
	if v.HasBudget {
		c := ""
		if v.BudgetLeft < 0 {
			c = "error"
		}
		cards.Append(stat("Zostało w budżecie", round(v.BudgetLeft), "", c))
	}
	if len(v.Upcoming) > 0 {
		cards.Append(stat("Jeszcze do zapłaty", round(v.UpcomingTotal), itoa(len(v.Upcoming))+" "+plural(len(v.Upcoming), "płatność cykliczna", "płatności cykliczne", "płatności cyklicznych"), ""))
	}

	var parts []gtk.Widgetter
	parts = append(parts, top, cards)
	if v.Unsure > 0 {
		g := group("")
		r := row(payments(v.Unsure)+" w tym miesiącu czeka na kategorię", round(v.UnsureAmount)+" · reszta jest posortowana")
		r.AddPrefix(gtk.NewImageFromIconName(icon("tag", "edit-find-symbolic")))
		r.AddSuffix(button("Posortuj", func() { w.show("sort") }, "suggested-action"))
		g.Add(r)
		parts = append(parts, g)
	}
	parts = append(parts, monthsChart(bars, w.month.String(), func(m string) {
		if x, ok := logic.ParseMonth(m); ok {
			w.month = x
			w.refresh()
		}
	}))
	cats := group("Na co")
	if len(v.Categories) == 0 {
		cats.SetDescription("W tym miesiącu nic nie wydano.")
	}
	for _, c := range v.Categories {
		cats.Add(w.categoryRow(c, v.Spent))
	}
	parts = append(parts, cats)
	if len(v.Upcoming) > 0 {
		g := group("Jeszcze w tym miesiącu")
		for _, u := range v.Upcoming {
			r := row(u.Payee, day(u.Next)+" · "+u.Cat.Label)
			r.AddSuffix(number(money(u.Usual)))
			r.SetActivatable(true)
			key := u.PayeeKey
			r.ConnectActivated(func() { w.paymentsOf(budget.Filter{PayeeKey: key}) })
			g.Add(r)
		}
		parts = append(parts, g)
	}
	return column(wide, parts...)
}

// stat is a card with a name and a big number.
func stat(name, value, under, class string) gtk.Widgetter {
	n := text(name, "dim-label")
	big := text(value, "big", "numeric")
	if class != "" {
		big.AddCSSClass(class)
	}
	box := vbox(4, n, big)
	if under != "" {
		box.Append(text(under, "dim-label", "caption"))
	}
	box.AddCSSClass("card")
	box.AddCSSClass("stat")
	return box
}

// personChoice picks whose spending is shown, when the household has more than one person.
func (w *Window) personChoice() gtk.Widgetter {
	people, err := w.b.People()
	if err != nil || len(people) < 2 {
		return nil
	}
	names := []string{"Wszyscy"}
	at := 0
	for i, p := range people {
		names = append(names, p.Name)
		if p.Key == w.person {
			at = i + 1
		}
	}
	d := gtk.NewDropDownFromStrings(names)
	d.SetSelected(uint(at))
	d.SetVAlign(gtk.AlignCenter)
	d.NotifyProperty("selected", func() {
		if i := int(d.Selected()); i == 0 {
			w.person = ""
		} else {
			w.person = people[i-1].Key
		}
		w.refresh()
	})
	return d
}

// categoryRow is a category's spending, with a bar: of the budget when it has one, else of the month's spending.
// One with categories under it folds open.
func (w *Window) categoryRow(c budget.CategoryTotal, total int64) gtk.Widgetter {
	var kids []budget.CategoryTotal
	for _, k := range c.Children {
		if k.Spent != 0 || k.Budget != 0 {
			kids = append(kids, k)
		}
	}
	bar := gtk.NewLevelBar()
	bar.SetSizeRequest(160, -1)
	bar.SetVAlign(gtk.AlignCenter)
	bar.SetMaxValue(1)
	sub := ""
	if c.Budget > 0 {
		bar.SetValue(min(1, max(0, float64(c.Spent)/float64(c.Budget))))
		bar.AddCSSClass("budget")
		if c.Spent > c.Budget {
			bar.AddCSSClass("over")
			sub = "ponad budżet " + round(c.Budget) + " o " + round(c.Spent-c.Budget)
		} else {
			sub = "z budżetu " + round(c.Budget) + ", zostało " + round(c.Budget-c.Spent)
		}
	} else {
		if total > 0 {
			bar.SetValue(min(1, max(0, float64(c.Spent)/float64(total))))
		}
		bar.AddCSSClass("share")
	}
	amount := number(round(c.Spent))
	amount.SetWidthChars(11)
	amount.SetXAlign(1)
	show := func() { w.paymentsOf(budget.Filter{Month: w.month.String(), Category: c.Cat.ID, Person: w.person}) }
	if len(kids) == 0 {
		r := row(c.Cat.Label, sub)
		r.AddSuffix(hbox(12, bar, amount))
		r.AddSuffix(gtk.NewImageFromIconName("go-next-symbolic")) // where a row that folds has its arrow
		r.SetActivatable(true)
		r.ConnectActivated(show)
		return r
	}
	e := adw.NewExpanderRow()
	e.SetTitle(c.Cat.Label)
	e.SetSubtitle(sub)
	e.AddSuffix(hbox(12, bar, amount))
	e.SetExpanded(w.unfolded[c.Cat.ID])
	e.NotifyProperty("expanded", func() { w.unfolded[c.Cat.ID] = e.Expanded() })
	all := link("Wszystkie płatności: "+c.Cat.Label, "", show)
	for _, k := range kids {
		e.AddRow(w.categoryRow(k, total))
	}
	e.AddRow(all)
	return e
}
