package ui

import (
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"skarbonkozaur/internal/budget"
	"skarbonkozaur/internal/logic"
)

// pickCategory asks for a category, from the whole tree, with a search. A name that isn't there makes a new one.
func (w *Window) pickCategory(title string, pick func(c budget.CategoryInfo)) {
	all, err := w.b.Categories()
	if w.fail("Nie udało się odczytać kategorii", err) {
		return
	}
	d := adw.NewDialog()
	d.SetTitle(title)
	d.SetContentWidth(520)
	d.SetContentHeight(620)
	search := gtk.NewSearchEntry()
	search.SetPlaceholderText("Szukaj albo wpisz nową kategorię")
	list := gtk.NewListBox()
	list.AddCSSClass("boxed-list")
	list.SetSelectionMode(gtk.SelectionNone)
	chosen := func(c budget.CategoryInfo) {
		d.Close()
		pick(c)
	}
	draw := func() {
		for c := list.FirstChild(); c != nil; c = list.FirstChild() {
			list.Remove(c)
		}
		q := logic.Key(search.Text())
		exact := false
		n := 0
		for _, c := range all {
			if q != "" && !strings.Contains(logic.Key(c.Path), q) {
				continue
			}
			if logic.Key(c.Label) == q {
				exact = true
			}
			title := c.Label
			if q != "" {
				title = c.Path
			}
			r := row(title, "")
			if q == "" {
				r.SetMarginStart(c.Depth * 22)
				if c.Depth == 0 {
					r.AddCSSClass("heading")
				}
			}
			r.SetActivatable(true)
			r.ConnectActivated(func() { chosen(c) })
			list.Append(r)
			n++
		}
		if q != "" && !exact {
			name := strings.TrimSpace(search.Text())
			r := row("Nowa kategoria „"+name+"”", "Wybierzesz, pod którą kategorią ma być")
			r.AddPrefix(gtk.NewImageFromIconName("list-add-symbolic"))
			r.SetActivatable(true)
			r.ConnectActivated(func() { w.newCategory(name, all, func(c budget.CategoryInfo) { chosen(c) }) })
			list.Append(r)
		}
	}
	search.ConnectSearchChanged(draw)
	search.ConnectActivate(func() {
		if r, ok := list.RowAtIndex(0).Cast().(*adw.ActionRow); ok && r != nil {
			r.Activate()
		}
	})
	draw()
	box := vbox(12, search, list)
	view := adw.NewToolbarView()
	view.AddTopBar(adw.NewHeaderBar())
	view.SetContent(column(520, box))
	d.SetChild(view)
	d.SetFocus(search)
	d.Present(w)
}

// newCategory asks where a new category goes, and makes it.
func (w *Window) newCategory(name string, all []budget.CategoryInfo, made func(budget.CategoryInfo)) {
	labels := []string{"Na samej górze"}
	ids := []string{""}
	for _, c := range all {
		if c.Depth <= 2 && c.Spending {
			labels = append(labels, strings.Repeat("   ", c.Depth)+c.Label)
			ids = append(ids, c.ID)
		}
	}
	at := 0
	// Under the first category the name points to, if any.
	if guess := logic.WordCategory(name); guess != "" {
		for i, id := range ids {
			if id == string(guess) {
				at = i
			}
		}
	}
	drop := gtk.NewDropDownFromStrings(labels)
	drop.SetSelected(uint(at))
	drop.SetEnableSearch(true)
	a := adw.NewAlertDialog("Nowa kategoria „"+name+"”", "Pod którą kategorią ma być?")
	a.SetExtraChild(drop)
	a.AddResponse("no", "Anuluj")
	a.AddResponse("yes", "Utwórz")
	a.SetResponseAppearance("yes", adw.ResponseSuggested)
	a.SetCloseResponse("no")
	a.ConnectResponse(func(r string) {
		if r != "yes" {
			return
		}
		id, err := w.b.AddCategory(logic.Category(ids[drop.Selected()]), name)
		if w.fail("Nie udało się utworzyć kategorii", err) {
			return
		}
		c := id
		made(budget.CategoryInfo{ID: string(id), Label: c.Label(true), Path: c.PathLabel(true), Depth: c.Depth(), Spending: c.Spending(), Own: true})
	})
	a.Present(w)
}
