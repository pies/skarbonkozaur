package ui

import (
	"cmp"
	"strconv"
	"strings"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// col is a column of a table. Its cells are made for a thing's index.
type col struct {
	title  string
	cell   func(i int) gtk.Widgetter
	order  func(a, b int) int // nil if the column does not sort
	expand bool
}

// table shows things in columns, which sort with a click on their heading. It shows the
// active things, or those in the archive, and those that match the search.
type table struct {
	w      *Window
	kind   string
	view   *gtk.ColumnView
	model  *gtk.SortListModel
	filter *gtk.CustomFilter
	at     map[uintptr]int      // a thing's item in the list: its index
	live   map[uintptr]liveCell // the cells shown now
	count  *gtk.Label           // when nothing is shown
	match  func(i int, search string) bool
	hidden func(i int) bool
	cols   []*gtk.ColumnViewColumn
}

type liveCell struct {
	i    int
	make func()
}

// sorted is how a table was sorted last: its column and the direction.
type sorted struct {
	col  int
	desc bool
}

// cellLike is a cell of a column view: a ColumnViewCell, or a ListItem in an older GTK.
type cellLike interface {
	Item() *coreglib.Object
	SetChild(gtk.Widgetter)
}

// newTable makes a table of n things. Open, if set, is for a click on a row.
func (w *Window) newTable(kind string, n int, cols []col, open func(i int)) *table {
	t := &table{w: w, kind: kind, at: map[uintptr]int{}, live: map[uintptr]liveCell{}}
	ids := make([]string, n)
	for i := range ids {
		ids[i] = strconv.Itoa(i)
	}
	list := gtk.NewStringList(ids)
	for i := range n {
		t.at[list.Item(uint(i)).Native()] = i
	}
	t.filter = gtk.NewCustomFilter(func(o *coreglib.Object) bool {
		i := t.at[o.Native()]
		if t.hidden != nil && t.hidden(i) {
			return false
		}
		s := strings.ToLower(t.w.searches[t.kind])
		return s == "" || t.match == nil || t.match(i, s)
	})
	filtered := gtk.NewFilterListModel(list, &t.filter.Filter)
	t.model = gtk.NewSortListModel(filtered, nil)
	t.view = gtk.NewColumnView(gtk.NewNoSelection(t.model))
	t.model.SetSorter(t.view.Sorter())
	t.view.SetShowRowSeparators(true)
	t.view.AddCSSClass("table")
	for _, c := range cols {
		f := gtk.NewSignalListItemFactory()
		f.ConnectBind(func(o *coreglib.Object) {
			cell := o.Cast().(cellLike)
			i := t.at[cell.Item().Native()]
			make := func() { cell.SetChild(c.cell(i)) }
			make()
			t.live[o.Native()] = liveCell{i, make}
		})
		f.ConnectUnbind(func(o *coreglib.Object) {
			delete(t.live, o.Native())
			o.Cast().(cellLike).SetChild(nil)
		})
		column := gtk.NewColumnViewColumn(c.title, &f.ListItemFactory)
		column.SetExpand(c.expand)
		column.SetResizable(c.title != "")
		if c.order != nil {
			s := gtk.NewCustomSorter(func(a, b unsafe.Pointer) int {
				return c.order(t.at[uintptr(a)], t.at[uintptr(b)])
			})
			column.SetSorter(&s.Sorter)
		}
		t.view.AppendColumn(column)
		t.cols = append(t.cols, column)
	}
	if s, ok := t.w.sorts[kind]; ok && s.col < len(t.cols) {
		dir := gtk.SortAscending
		if s.desc {
			dir = gtk.SortDescending
		}
		t.view.SortByColumn(t.cols[s.col], dir)
	}
	t.view.Sorter().ConnectChanged(func(gtk.SorterChange) {
		s, ok := t.view.Sorter().Cast().(*gtk.ColumnViewSorter)
		if !ok {
			return
		}
		at := s.PrimarySortColumn()
		for k, c := range t.cols {
			if at != nil && c.Native() == at.Native() {
				t.w.sorts[kind] = sorted{k, s.PrimarySortOrder() == gtk.SortDescending}
				return
			}
		}
		delete(t.w.sorts, kind)
	})
	if open != nil {
		t.view.SetSingleClickActivate(true)
		t.view.ConnectActivate(func(pos uint) {
			if o := t.model.Item(pos); o != nil {
				open(t.at[o.Native()])
			}
		})
	}
	return t
}

// redraw makes the cells of a thing again, where it is.
func (t *table) redraw(i int) {
	for _, c := range t.live {
		if c.i == i {
			c.make()
		}
	}
}

// show filters again, after the search or the archive changed.
func (t *table) show() {
	t.filter.Changed(gtk.FilterChangeDifferent)
	if t.count != nil {
		t.count.SetVisible(t.model.NItems() == 0)
	}
}

// page puts a table in a card under head, with a search if it has a placeholder.
func (t *table) page(head gtk.Widgetter, search string, none string) gtk.Widgetter {
	box := gtk.NewBox(gtk.OrientationVertical, 18)
	if head != nil {
		box.Append(head)
	}
	if search != "" {
		s := gtk.NewSearchEntry()
		s.SetPlaceholderText(search)
		s.SetText(t.w.searches[t.kind])
		s.ConnectSearchChanged(func() {
			t.w.searches[t.kind] = strings.TrimSpace(s.Text())
			t.show()
		})
		box.Append(s)
	}
	t.count = gtk.NewLabel(none)
	t.count.AddCSSClass("dim-label")
	t.count.SetMarginTop(24)
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetPropagateNaturalHeight(true)
	scroll.SetChild(t.view)
	scroll.AddCSSClass("card")
	scroll.AddCSSClass("table")
	box.Append(scroll)
	box.Append(t.count)
	t.show()
	return box
}

// buttons is a cell with buttons, on the right.
func buttons(bs ...gtk.Widgetter) gtk.Widgetter {
	box := gtk.NewBox(gtk.OrientationHorizontal, 4)
	box.SetHAlign(gtk.AlignEnd)
	for _, b := range bs {
		if b, ok := b.(*gtk.Button); ok {
			b.SetVAlign(gtk.AlignCenter)
			if b.Label() == "" {
				b.AddCSSClass("flat")
			}
		}
		box.Append(b)
	}
	return box
}

// polish orders texts as in a Polish dictionary, near enough: "ą" after "a", case aside.
func polish(a, b string) int {
	return strings.Compare(polishKey(a), polishKey(b))
}

var polishLetters = strings.NewReplacer("ą", "a~", "ć", "c~", "ę", "e~", "ł", "l~", "ń", "n~", "ó", "o~", "ś", "s~", "ź", "z~", "ż", "z~~")

func polishKey(s string) string {
	return polishLetters.Replace(strings.ToLower(strings.TrimSpace(s)))
}

// lastIfEmpty orders texts, the empty ones last.
func lastIfEmpty(a, b string) int {
	switch {
	case a == b:
		return 0
	case a == "":
		return 1
	case b == "":
		return -1
	}
	return cmp.Compare(a, b)
}
