package ui

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"skarbonkozaur/internal/budget"
	"skarbonkozaur/internal/logic"
)

// settings is the look, the monthly budgets and the user's own categories.
func (w *Window) settings() {
	look := group("Wygląd")
	at := 0
	for i, t := range themes {
		if t == w.b.Setting("theme") {
			at = i
		}
	}
	look.Add(choice("Motyw", []string{"Jak w systemie", "Jasny", "Ciemny"}, at, func(i int) {
		setTheme(themes[i])
		w.b.SaveSetting("theme", themes[i])
	}))

	look.Add(w.browserChoice())

	budgets := group("Budżety miesięczne")
	budgets.SetDescription("Ile chcesz wydawać miesięcznie na kategorię. Puste: bez budżetu.")
	have, _ := w.b.BudgetList()
	cats, _ := w.b.Categories()
	own := group("Twoje kategorie")
	nOwn := 0
	for _, c := range cats {
		c := c
		if c.Spending && c.Depth == 0 {
			e := adw.NewEntryRow()
			e.SetTitle(c.Label)
			e.SetInputPurpose(gtk.InputPurposeNumber)
			if v := have[c.ID]; v > 0 {
				e.SetText(round(v))
			}
			e.SetShowApplyButton(true)
			e.ConnectApply(func() {
				v, ok := int64(0), true
				if e.Text() != "" {
					v, ok = logic.ParseMoney(e.Text())
				}
				if !ok {
					w.toast("To nie jest kwota")
					return
				}
				if v < 0 {
					v = -v
				}
				w.fail("Nie udało się zapisać", w.b.SetBudget(logic.Category(c.ID), v))
			})
			budgets.Add(e)
		}
		if c.Own {
			r := row(c.Label, c.Path)
			r.AddSuffix(iconButton("user-trash-symbolic", "Usuń", func() {
				w.ask("Usunąć „"+c.Label+"”?", "Płatności z tej kategorii przejdą do kategorii wyżej.", "Usuń", func() {
					w.fail("Nie udało się usunąć", w.b.RemoveCategory(logic.Category(c.ID)))
				})
			}))
			own.Add(r)
			nOwn++
		}
	}
	own.SetHeaderSuffix(button("Dodaj…", func() {
		w.pickCategory("Nowa kategoria", func(budget.CategoryInfo) {})
	}, "flat"))
	if nOwn == 0 {
		own.SetDescription("Nie masz jeszcze własnych kategorii. Utworzysz je, wpisując nową nazwę przy wyborze kategorii.")
	}
	w.dialog("Ustawienia", 640, look, budgets, own)
}
