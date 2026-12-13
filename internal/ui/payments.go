package ui

import (
	"cmp"
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"skarbonkozaur/internal/budget"
	"skarbonkozaur/internal/logic"
)

var sourceLabel = map[logic.Source]string{logic.SourceUser: "tak powiedziałeś", logic.SourceRule: "twoja reguła dla tego odbiorcy",
	logic.SourceKeyword: "słowa w opisie", logic.SourceMerch: "znany sklep lub firma", logic.SourceMCC: "kod branży z karty",
	logic.SourceBank: "kategoria banku", logic.SourceDefault: "nie wiadomo", logic.SourceOwn: "przelew między twoimi kontami",
	logic.SourceLearned: "z twoich wcześniejszych odpowiedzi", logic.SourceAI: "podpowiedź AI"}

// paymentsOf shows the payments that match f.
func (w *Window) paymentsOf(f budget.Filter) {
	w.filter = f
	w.searches["payments"] = ""
	w.show("payments")
}

// paymentsPage is every payment, or those the filter picks, in a table.
func (w *Window) paymentsPage() gtk.Widgetter {
	f := w.filter
	rows, err := w.b.Rows(f)
	if err != nil {
		return empty("dialog-error-symbolic", "Nie udało się odczytać płatności", err.Error())
	}
	t := w.newTable("payments", len(rows), []col{
		{"Data", func(i int) gtk.Widgetter {
			l := text(day(rows[i].Date), "numeric")
			if rows[i].Pending {
				return hbox(6, l, tag("oczekuje", "yellow"))
			}
			return l
		}, func(a, b int) int { return cmp.Compare(rows[a].Day, rows[b].Day) }, false},
		{"Komu / od kogo", func(i int) gtk.Widgetter {
			r := rows[i]
			name := r.Payee
			if name == "" {
				name = r.Counterparty
			}
			under := r.Note
			if under == "" {
				under = strings.TrimSpace(r.Description)
			}
			return two(name, under)
		}, func(a, b int) int { return polish(rows[a].Payee, rows[b].Payee) }, true},
		{"Kategoria", func(i int) gtk.Widgetter {
			return catTag(rows[i].Cat.Label, rows[i].Cat.Path, rows[i].Sure, rows[i].Cat.Spending)
		}, func(a, b int) int { return polish(rows[a].Cat.Path, rows[b].Cat.Path) }, false},
		{"Konto", func(i int) gtk.Widgetter {
			s := rows[i].AccountLabel
			if rows[i].Payer != "" && !strings.Contains(s, rows[i].Payer) {
				s += " · " + rows[i].Payer
			}
			return text(s, "dim-label")
		}, func(a, b int) int { return polish(rows[a].AccountLabel, rows[b].AccountLabel) }, false},
		{"Kwota", func(i int) gtk.Widgetter {
			r := rows[i]
			l := number(signed(r.Amount, r.Currency))
			if r.Amount > 0 {
				l.AddCSSClass("positive")
			}
			if r.Currency != "PLN" {
				box := vbox(2, l, number(money(r.PLN), "dim-label", "caption"))
				box.SetVAlign(gtk.AlignCenter)
				return box
			}
			return l
		}, func(a, b int) int { return cmp.Compare(rows[a].PLN, rows[b].PLN) }, false},
	}, func(i int) { w.openPayment(rows[i].ID) })
	t.match = func(i int, s string) bool {
		r := rows[i]
		return strings.Contains(logic.Key(r.Payee+" "+r.Counterparty+" "+r.Description+" "+r.Note+" "+r.Cat.Path), logic.Key(s))
	}
	var total int64
	for _, r := range rows {
		total += r.PLN
	}
	head := vbox(10, w.filterBar(), text(payments(len(rows))+", razem "+signed(total, "PLN"), "dim-label"))
	return column(wide, t.page(head, "Szukaj w płatnościach", "Brak płatności."))
}

// filterBar shows what the payments are filtered by, each with a way to drop it, and ways to add more.
func (w *Window) filterBar() gtk.Widgetter {
	f := &w.filter
	bar := hbox(8)
	chip := func(label string, drop func()) {
		b := gtk.NewButton()
		content := adw.NewButtonContent()
		content.SetLabel(label)
		content.SetIconName("window-close-symbolic")
		b.SetChild(content)
		b.AddCSSClass("pill")
		b.AddCSSClass("small")
		b.SetTooltipText("Usuń ten filtr")
		b.ConnectClicked(func() { drop(); w.refresh() })
		bar.Append(b)
	}
	if d, ok := logic.ParseDay(f.Day); ok {
		chip(budget.DayTitle(d), func() { f.Day = "" })
	} else if m, ok := logic.ParseMonth(f.Month); ok {
		chip(monthTitle(m), func() { f.Month = "" })
	} else if f.Year > 0 {
		chip(itoa(f.Year), func() { f.Year = 0 })
	}
	if f.Spent {
		chip("Tylko wydatki", func() { f.Spent = false })
	}
	if f.Category != "" {
		chip(logic.Category(f.Category).PathLabel(true), func() { f.Category = "" })
	}
	if f.PayeeKey != "" {
		name := f.PayeeKey
		if rows, _ := w.b.Rows(budget.Filter{PayeeKey: f.PayeeKey}); len(rows) > 0 {
			name = rows[0].Payee
		}
		chip(name, func() { f.PayeeKey = "" })
	}
	if f.Account != "" {
		name := f.Account
		if as, _ := w.b.Accounts(); as != nil {
			for _, a := range as {
				if a.UID == f.Account {
					name = a.Label
				}
			}
		}
		chip(name, func() { f.Account = "" })
	}
	if f.Person != "" {
		people, _ := w.b.People()
		for _, p := range people {
			if p.Key == f.Person {
				chip(p.Name, func() { f.Person = "" })
			}
		}
	}
	if f.Unsure {
		chip("Tylko bez pewnej kategorii", func() { f.Unsure = false })
	}
	add := gtk.NewMenuButton()
	label := adw.NewButtonContent()
	label.SetLabel("Filtruj")
	label.SetIconName("list-add-symbolic")
	add.SetChild(label)
	add.AddCSSClass("pill")
	add.AddCSSClass("small")
	pop := gtk.NewPopover()
	menu := vbox(4)
	item := func(label string, f func()) {
		b := button(label, func() { pop.Popdown(); f() }, "flat")
		b.SetHAlign(gtk.AlignFill)
		b.Child().(*gtk.Label).SetXAlign(0)
		menu.Append(b)
	}
	item("Miesiąc…", w.chooseMonth)
	item("Kategoria…", func() {
		w.pickCategory("Pokaż kategorię", func(c budget.CategoryInfo) { f.Category = c.ID; w.refresh() })
	})
	item("Konto…", w.chooseAccount)
	item("Tylko bez pewnej kategorii", func() { f.Unsure = true; w.refresh() })
	pop.SetChild(menu)
	add.SetPopover(pop)
	bar.Append(add)
	return bar
}

func (w *Window) chooseMonth() {
	now := logic.Today().Month()
	var labels []string
	for m := now; m > now-36; m-- {
		labels = append(labels, monthTitle(m))
	}
	drop := gtk.NewDropDownFromStrings(labels)
	a := adw.NewAlertDialog("Który miesiąc?", "")
	a.SetExtraChild(drop)
	a.AddResponse("no", "Anuluj")
	a.AddResponse("yes", "Pokaż")
	a.SetResponseAppearance("yes", adw.ResponseSuggested)
	a.ConnectResponse(func(r string) {
		if r == "yes" {
			w.filter.Month, w.filter.Day, w.filter.Year = (now - logic.Month(drop.Selected())).String(), "", 0
			w.refresh()
		}
	})
	a.Present(w)
}

func (w *Window) chooseAccount() {
	as, err := w.b.Accounts()
	if w.fail("Nie udało się odczytać kont", err) || len(as) == 0 {
		return
	}
	var labels []string
	for _, a := range as {
		labels = append(labels, a.Label)
	}
	drop := gtk.NewDropDownFromStrings(labels)
	a := adw.NewAlertDialog("Które konto?", "")
	a.SetExtraChild(drop)
	a.AddResponse("no", "Anuluj")
	a.AddResponse("yes", "Pokaż")
	a.SetResponseAppearance("yes", adw.ResponseSuggested)
	a.ConnectResponse(func(r string) {
		if r == "yes" {
			w.filter.Account = as[drop.Selected()].UID
			w.refresh()
		}
	})
	a.Present(w)
}

// openPayment is the page of one payment: its category, the payee's real name, a note and who paid.
func (w *Window) openPayment(id string) {
	page := adw.NewNavigationPage(adw.NewBin(), "Płatność")
	content := adw.NewBin()
	var draw func()
	draw = func() {
		p, err := w.b.Payment(id)
		if err != nil {
			w.nav.Pop()
			return
		}
		rows, _ := w.b.Rows(budget.Filter{PayeeKey: p.PayeeKey, Query: ""})
		var r budget.Row
		for _, x := range rows {
			if x.ID == id {
				r = x
			}
		}
		if r.ID == "" { // a payment without a payee
			all, _ := w.b.Rows(budget.Filter{})
			for _, x := range all {
				if x.ID == id {
					r = x
				}
			}
		}
		name := r.Payee
		if name == "" {
			name = r.Counterparty
		}
		page.SetTitle(name)

		amount := text(signed(r.Amount, r.Currency), "title-1", "numeric")
		if r.Amount > 0 {
			amount.AddCSSClass("positive")
		}
		info := r.AccountLabel + " · " + day(r.Date)
		if r.Currency != "PLN" {
			info += " · " + money(r.PLN)
		}
		top := vbox(4, text(name, "title-2"), amount, text(info, "dim-label"))

		cat := group("Kategoria")
		now := row(r.Cat.Path, sourceLabel[r.Source])
		now.AddPrefix(catTag(r.Cat.Label, r.Cat.Path, r.Sure, r.Cat.Spending))
		cat.Add(now)
		forPayee := r.PayeeKey != ""
		set := func(c budget.CategoryInfo) {
			n, err := w.b.SetCategory(id, logic.Category(c.ID), forPayee)
			if w.fail("Nie udało się zapisać", err) {
				return
			}
			msg := "Zapisano: " + c.Label
			if n > 0 {
				msg += ". Rozpoznano też " + itoa(n) + " " + plural(n, "innego odbiorcę", "innych odbiorców", "innych odbiorców")
			}
			w.toast(msg)
			draw()
		}
		guesses, _ := w.b.Guesses(id)
		choices := gtk.NewFlowBox()
		choices.SetSelectionMode(gtk.SelectionNone)
		choices.SetColumnSpacing(6)
		choices.SetRowSpacing(6)
		for _, g := range guesses {
			if g.ID == r.Cat.ID {
				continue
			}
			choices.Append(button(g.Label, func() { set(g) }, "guess"))
		}
		choices.Append(button("Inna…", func() { w.pickCategory("Kategoria", set) }, "guess", "flat"))
		choices.SetMarginTop(10)
		cat.Add(choices)
		if r.PayeeKey != "" {
			s := adw.NewSwitchRow()
			s.SetTitle("Też inne płatności do " + name)
			s.SetSubtitle("Także te, które przyjdą. Płatności posortowane osobno zostają.")
			s.SetActive(true)
			s.NotifyProperty("active", func() { forPayee = s.Active() })
			cat.Add(s)
		}

		payee := group("Odbiorca")
		if r.PayeeKey != "" {
			e := adw.NewEntryRow()
			e.SetTitle("Prawdziwa nazwa (gdy bank podaje bzdury, np. A406 to Action)")
			e.SetText(r.Payee)
			e.SetShowApplyButton(true)
			e.ConnectApply(func() {
				if _, err := w.b.SetPayeeName(r.PayeeKey, r.Payee, e.Text()); !w.fail("Nie udało się zapisać", err) {
					w.toast("Zapisano nazwę")
					draw()
				}
			})
			payee.Add(e)
			payee.Add(link("Wszystkie płatności do "+name, "", func() { w.paymentsOf(budget.Filter{PayeeKey: r.PayeeKey}) }))
		}
		note := adw.NewEntryRow()
		note.SetTitle("Co to było (notatka)")
		note.SetText(r.Note)
		note.SetShowApplyButton(true)
		note.ConnectApply(func() {
			if !w.fail("Nie udało się zapisać", w.b.SetNote(id, note.Text())) {
				w.toast("Zapisano notatkę")
			}
		})
		payee.Add(note)
		if people, _ := w.b.People(); len(people) > 1 {
			labels := []string{"Z konta (" + cmp.Or(r.Payer, "nie wiadomo") + ")"}
			at := 0
			for i, x := range people {
				labels = append(labels, x.Name)
				if x.Key == r.Person {
					at = i + 1
				}
			}
			payee.Add(choice("Kto zapłacił", labels, at, func(i int) {
				key := ""
				if i > 0 {
					key = people[i-1].Key
				}
				w.fail("Nie udało się zapisać", w.b.SetPayer(id, key))
			}))
		}

		bank := group("Co podał bank")
		lines := []string{}
		for _, s := range []string{r.Counterparty, r.Description} {
			if strings.TrimSpace(s) != "" {
				lines = append(lines, s)
			}
		}
		if r.MCC != "" {
			lines = append(lines, "Kod branży (MCC): "+r.MCC)
		}
		if r.BankCategory != "" {
			lines = append(lines, "Kategoria banku: "+r.BankCategory)
		}
		if r.OtherAccount != "" {
			lines = append(lines, "Konto drugiej strony: "+r.OtherAccount)
		}
		l := wrapped(strings.Join(lines, "\n"), "description")
		l.SetSelectable(true)
		l.AddCSSClass("card")
		l.SetMarginTop(4)
		box := vbox(0, l)
		l.SetMarginStart(0)
		bank.Add(box)
		parts := []gtk.Widgetter{top, cat}
		if g := w.receiptGroup(p); g != nil {
			parts = append(parts, g)
		}
		content.SetChild(column(760, append(parts, payee, bank)...))
	}
	draw()
	view := adw.NewToolbarView()
	view.AddTopBar(adw.NewHeaderBar())
	view.SetContent(content)
	page.SetChild(view)
	w.nav.Push(page)
}
