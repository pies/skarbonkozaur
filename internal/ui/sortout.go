package ui

import (
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"skarbonkozaur/internal/budget"
	"skarbonkozaur/internal/logic"
)

// sortPage shows the payees the app isn't sure of, one at a time, the most money first. Each can be sorted, skipped
// for now, or put aside for good (a small BLIK payment to a number nobody knows); those wait in their own list.
func (w *Window) sortPage() gtk.Widgetter {
	s, err := w.b.SortOut()
	if err != nil {
		return empty("dialog-error-symbolic", "Nie udało się odczytać płatności", err.Error())
	}
	var todo []budget.Unsorted
	skipped := 0
	for _, u := range s.ToSort {
		if w.skipped[u.Key+"|"+u.First] {
			skipped++
		} else {
			todo = append(todo, u)
		}
	}
	var parts []gtk.Widgetter
	if len(todo) == 0 {
		var again []gtk.Widgetter
		if skipped > 0 {
			again = append(again, button("Pokaż pominięte ("+itoa(skipped)+")", func() {
				w.skipped = map[string]bool{}
				w.refresh()
			}, "pill"))
		}
		parts = append(parts, empty(icon("piggy", "emblem-ok-symbolic"), "Wszystko posortowane",
			"Każda płatność ma kategorię. Nowe, których Skarbonkozaur nie rozpozna, pojawią się tutaj.", again...))
	} else {
		parts = append(parts, w.sortCard(todo[0], len(todo)))
	}
	if len(s.Ignored) > 0 {
		g := group("Odłożone na zawsze")
		g.SetDescription("Tych odbiorców nie pokazuję do sortowania. Możesz do nich wrócić, kiedy zechcesz.")
		for _, u := range s.Ignored {
			u := u
			r := row(cmpName(u), payments(u.Count)+" · "+money(-u.Total))
			r.AddSuffix(button("Przywróć", func() {
				w.fail("Nie udało się zapisać", w.b.SetIgnored(u.Key, u.First, u.Name, false))
			}, "flat"))
			if u.Key != "" {
				r.SetActivatable(true)
				r.ConnectActivated(func() { w.paymentsOf(budget.Filter{PayeeKey: u.Key}) })
			}
			g.Add(r)
		}
		parts = append(parts, g)
	}
	return column(860, parts...)
}

func cmpName(u budget.Unsorted) string {
	if u.Name != "" {
		return u.Name
	}
	return "Bez nazwy"
}

// sortCard is one payee to sort: what the bank said, guesses, and what to do with it.
func (w *Window) sortCard(u budget.Unsorted, left int) gtk.Widgetter {
	next := func() { w.refresh() }
	save := func(c budget.CategoryInfo) {
		var err error
		if u.Key != "" {
			err = w.b.SetPayeeCategory(u.Key, u.Name, logic.Category(c.ID))
		} else {
			_, err = w.b.SetCategory(u.First, logic.Category(c.ID), false)
		}
		if !w.fail("Nie udało się zapisać", err) {
			w.toast(cmpName(u) + ": " + c.Label)
			next()
		}
	}

	head := text(itoa(left)+" "+plural(left, "odbiorca czeka", "odbiorców czeka", "odbiorców czeka"), "dim-label")
	name := text(cmpName(u), "title-1")
	name.SetWrap(true)
	name.SetXAlign(0)
	facts := payments(u.Count) + " · razem " + money(-u.Total)
	if u.Town != "" {
		facts += " · " + u.Town
	}
	if len(u.Accounts) > 0 {
		facts += " · " + strings.Join(u.Accounts, ", ")
	}
	card := vbox(10, head, name, text(facts, "dim-label"))
	if len(u.Samples) > 0 {
		said := wrapped(strings.Join(u.Samples, "\n"), "description", "dim-label")
		said.SetSelectable(true)
		card.Append(said)
	}

	if u.Key != "" {
		who := gtk.NewBox(gtk.OrientationHorizontal, 0)
		who.AddCSSClass("linked")
		firm := gtk.NewToggleButtonWithLabel("Firma")
		person := gtk.NewToggleButtonWithLabel("Osoba")
		person.SetGroup(firm)
		firm.SetActive(!u.Person)
		person.SetActive(u.Person)
		person.ConnectToggled(func() {
			if person.Active() != u.Person {
				w.fail("Nie udało się zapisać", w.b.SetWho(u.Key, u.Name, person.Active()))
			}
		})
		who.Append(firm)
		who.Append(person)
		real := gtk.NewEntry()
		real.SetPlaceholderText("Prawdziwa nazwa, np. Action zamiast A406")
		real.SetHExpand(true)
		real.ConnectActivate(func() {
			if strings.TrimSpace(real.Text()) == "" {
				return
			}
			if _, err := w.b.SetPayeeName(u.Key, u.Name, real.Text()); !w.fail("Nie udało się zapisać", err) {
				w.toast("Zapisano nazwę")
				next()
			}
		})
		card.Append(hbox(10, who, real))
	}

	if u.What != "" {
		who := "Claude: "
		if u.From != "claude" {
			who = ""
		}
		said := wrapped(who+u.What, "dim-label")
		card.Append(said)
	}
	card.Append(text("Na co to było?", "heading"))
	guesses := gtk.NewFlowBox()
	guesses.SetSelectionMode(gtk.SelectionNone)
	guesses.SetColumnSpacing(6)
	guesses.SetRowSpacing(6)
	guesses.SetMaxChildrenPerLine(8)
	for i, g := range u.Guesses {
		g := g
		classes := []string{"guess"}
		if i == 0 {
			classes = append(classes, "suggested-action")
		}
		guesses.Append(button(g.Label, func() { save(g) }, classes...))
	}
	other := []string{"guess"}
	if len(u.Guesses) > 0 {
		other = append(other, "flat")
	}
	guesses.Append(button("Inna…", func() { w.pickCategory("Na co to było?", save) }, other...))
	card.Append(guesses)

	skip := button("Pomiń na razie", func() {
		w.skipped[u.Key+"|"+u.First] = true
		next()
	}, "flat")
	skip.SetTooltipText("Wróci, gdy znów otworzysz aplikację")
	ignore := button("Odłóż na zawsze", func() {
		if !w.fail("Nie udało się zapisać", w.b.SetIgnored(u.Key, u.First, u.Name, true)) {
			w.toast(cmpName(u) + " odłożony. Znajdziesz go niżej.")
		}
	}, "flat")
	ignore.SetTooltipText("Nie pokazuj więcej tego odbiorcy, np. drobnego BLIKA na nieznany numer")
	all := button("Zobacz płatności", func() {
		if u.Key != "" {
			w.paymentsOf(budget.Filter{PayeeKey: u.Key, Unsure: true})
		} else {
			w.openPayment(u.First)
		}
	}, "flat")
	bar := hbox(6, all)
	if w.b.HasAI() && !u.Asked {
		askB := button("Zapytaj Claude'a", nil, "flat")
		askB.SetTooltipText("Wysyła tylko nazwę, miasto i kod branży")
		askB.ConnectClicked(func() {
			askB.SetSensitive(false)
			askB.SetLabel("Pytam…")
			later(func() (budget.Idea, error) { return w.b.AskPayee(u) }, func(i budget.Idea, err error) {
				if w.fail("Claude nie odpowiedział", err) {
					askB.SetSensitive(true)
					askB.SetLabel("Zapytaj Claude'a")
					return
				}
				if i.What == "" && len(i.Options) == 0 {
					w.toast("Claude nie wie, co to jest")
				}
				w.refresh()
			})
		})
		bar.Append(askB)
	}
	sp := gtk.NewBox(gtk.OrientationHorizontal, 0)
	sp.SetHExpand(true)
	bar.Append(sp)
	bar.Append(ignore)
	bar.Append(skip)
	card.Append(bar)
	card.AddCSSClass("card")
	card.AddCSSClass("sortcard")
	return card
}
