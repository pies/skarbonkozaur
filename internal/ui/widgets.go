package ui

import (
	"context"
	"html"
	"os"
	"slices"
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"skarbonkozaur/internal/logic"
)

func button(label string, f func(), classes ...string) *gtk.Button {
	b := gtk.NewButtonWithLabel(label)
	b.SetVAlign(gtk.AlignCenter)
	for _, c := range classes {
		b.AddCSSClass(c)
	}
	if f != nil {
		b.ConnectClicked(f)
	}
	return b
}

func iconButton(icon, tip string, f func()) *gtk.Button {
	b := gtk.NewButtonFromIconName(icon)
	b.SetTooltipText(tip)
	b.SetVAlign(gtk.AlignCenter)
	b.AddCSSClass("flat")
	if f != nil {
		b.ConnectClicked(f)
	}
	return b
}

func row(title, subtitle string) *adw.ActionRow {
	r := adw.NewActionRow()
	r.SetUseMarkup(false)
	r.SetTitle(title)
	r.SetSubtitle(subtitle)
	return r
}

// property is a row with a value under a small name: the value is what matters.
func property(name, value string) *adw.ActionRow {
	r := row(name, value)
	r.AddCSSClass("property")
	r.SetSubtitleSelectable(true)
	return r
}

// link is a row to click.
func link(title, subtitle string, f func()) *adw.ActionRow {
	r := row(title, subtitle)
	r.SetActivatable(true)
	r.ConnectActivated(f)
	r.AddSuffix(gtk.NewImageFromIconName("go-next-symbolic"))
	return r
}

func group(title string) *adw.PreferencesGroup {
	g := adw.NewPreferencesGroup()
	g.SetTitle(html.EscapeString(title))
	return g
}

func choice(title string, labels []string, selected int, f func(int)) *adw.ComboRow {
	c := adw.NewComboRow()
	c.SetTitle(title)
	c.SetModel(gtk.NewStringList(labels))
	c.SetSelected(uint(max(selected, 0)))
	c.NotifyProperty("selected", func() { f(int(c.Selected())) })
	return c
}

// wide is for pages: they fill the window, except on a very large screen.
const wide = 1400

// column puts widgets under each other, up to a width, in a scrolled window.
func column(width int, children ...gtk.Widgetter) *gtk.ScrolledWindow {
	box := gtk.NewBox(gtk.OrientationVertical, 24)
	for _, c := range children {
		if c != nil {
			box.Append(c)
		}
	}
	clamp := adw.NewClamp()
	clamp.SetMaximumSize(width)
	clamp.SetTighteningThreshold(width)
	clamp.SetChild(box)
	clamp.SetMarginTop(18)
	clamp.SetMarginBottom(40)
	clamp.SetMarginStart(12)
	clamp.SetMarginEnd(12)
	s := gtk.NewScrolledWindow()
	s.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	s.SetVExpand(true)
	s.SetChild(clamp)
	return s
}

func hbox(spacing int, children ...gtk.Widgetter) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, spacing)
	for _, c := range children {
		if c != nil {
			b.Append(c)
		}
	}
	return b
}

func vbox(spacing int, children ...gtk.Widgetter) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationVertical, spacing)
	for _, c := range children {
		if c != nil {
			b.Append(c)
		}
	}
	return b
}

// text is a label, cut with "…" if it is too long.
func text(s string, classes ...string) *gtk.Label {
	l := gtk.NewLabel(s)
	l.SetXAlign(0)
	l.SetEllipsize(pango.EllipsizeEnd)
	for _, c := range classes {
		l.AddCSSClass(c)
	}
	return l
}

// wrapped is a label that wraps instead.
func wrapped(s string, classes ...string) *gtk.Label {
	l := gtk.NewLabel(s)
	l.SetXAlign(0)
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapWordChar)
	for _, c := range classes {
		l.AddCSSClass(c)
	}
	return l
}

// number is an amount, on the right.
func number(s string, classes ...string) *gtk.Label {
	l := text(s, append([]string{"numeric"}, classes...)...)
	l.SetXAlign(1)
	return l
}

// two is a line with another, smaller one under it.
func two(top, under string) gtk.Widgetter {
	box := gtk.NewBox(gtk.OrientationVertical, 2)
	box.Append(text(top, "main"))
	if under != "" {
		box.Append(text(under, "dim-label", "caption"))
	}
	box.SetVAlign(gtk.AlignCenter)
	box.SetMarginTop(4)
	box.SetMarginBottom(4)
	return box
}

// tag is a small rounded label: a category, or a mark such as "drożej".
func tag(s string, classes ...string) *gtk.Label {
	l := gtk.NewLabel(s)
	l.AddCSSClass("tag")
	for _, c := range classes {
		l.AddCSSClass(c)
	}
	l.SetVAlign(gtk.AlignCenter)
	l.SetEllipsize(pango.EllipsizeEnd)
	return l
}

// catTag shows a category; unsure ones are yellow, money that only moves is grey.
func catTag(label, path string, sure, spending bool) *gtk.Label {
	t := tag(label)
	t.SetTooltipText(path)
	switch {
	case !sure:
		t.AddCSSClass("yellow")
	case !spending:
		t.AddCSSClass("grey")
	}
	t.SetHAlign(gtk.AlignStart)
	return t
}

func money(minor int64) string { return logic.FormatMoney(minor, "PLN", false, true) }
func moneyIn(minor int64, currency string) string {
	return logic.FormatMoney(minor, currency, false, true)
}
func signed(minor int64, currency string) string {
	return logic.FormatMoney(minor, currency, true, true)
}
func round(minor int64) string { return logic.FormatMoney(minor, "PLN", false, false) }

var monthNames = []string{"styczeń", "luty", "marzec", "kwiecień", "maj", "czerwiec", "lipiec", "sierpień", "wrzesień", "październik", "listopad", "grudzień"}
var monthShort = []string{"sty", "lut", "mar", "kwi", "maj", "cze", "lip", "sie", "wrz", "paź", "lis", "gru"}

func monthTitle(m logic.Month) string { return monthNames[m.Num()-1] + " " + itoa(m.Year()) }

// day is "3 lis 2026".
func day(iso string) string {
	d, ok := logic.ParseDay(iso)
	if !ok {
		return iso
	}
	t := d.Time()
	return itoa(t.Day()) + " " + monthShort[t.Month()-1] + " " + itoa(t.Year())
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

func plural(n int, one, few, many string) string {
	if n == 1 {
		return one
	}
	d, t := n%10, n%100
	if d >= 2 && d <= 4 && (t < 12 || t > 14) {
		return few
	}
	return many
}

func payments(n int) string {
	return itoa(n) + " " + plural(n, "płatność", "płatności", "płatności")
}

// empty is the page shown when there is nothing to show.
func empty(icon, title, description string, buttons ...gtk.Widgetter) gtk.Widgetter {
	s := adw.NewStatusPage()
	s.SetIconName(icon)
	s.SetTitle(title)
	s.SetDescription(description)
	if len(buttons) > 0 {
		b := hbox(12, buttons...)
		b.SetHAlign(gtk.AlignCenter)
		s.SetChild(b)
	}
	return s
}

func (w *Window) toast(s string) {
	if w.last != nil {
		w.last.Dismiss()
	}
	t := adw.NewToast(html.EscapeString(s))
	w.last = t
	w.toasts.AddToast(t)
}

// fail shows an error, unless there is none. It returns if there was one.
func (w *Window) fail(title string, err error) bool {
	if err == nil {
		return false
	}
	d := adw.NewAlertDialog(title, err.Error())
	d.AddResponse("ok", "OK")
	d.Present(w)
	return true
}

// ask is only for what can't be undone. Its button is red.
func (w *Window) ask(title, body, action string, f func()) {
	d := adw.NewAlertDialog(title, body)
	d.AddResponse("no", "Anuluj")
	d.AddResponse("yes", action)
	d.SetResponseAppearance("yes", adw.ResponseDestructive)
	d.SetCloseResponse("no")
	d.ConnectResponse(func(r string) {
		if r == "yes" {
			f()
		}
	})
	d.Present(w)
}

// later does work in the background, then done in the window.
func later[T any](work func() (T, error), done func(T, error)) {
	go func() {
		v, err := work()
		glib.IdleAdd(func() { done(v, err) })
	}()
}

// launch opens a web address in the browser chosen in the app (Banki), or else the system's default one.
func (w *Window) launch(uri string) {
	if id := w.b.Setting("browser"); id != "" {
		for _, a := range browsers() {
			if a.ID() == id {
				w.fail("Nie udało się otworzyć", a.LaunchURIs([]string{uri}, nil))
				return
			}
		}
	}
	w.fail("Nie udało się otworzyć", gio.AppInfoLaunchDefaultForURI(uri, nil))
}

// browsers are the installed apps that open web addresses, by name.
func browsers() []*gio.AppInfo {
	all := gio.AppInfoGetAllForType("x-scheme-handler/https")
	slices.SortFunc(all, func(a, b *gio.AppInfo) int { return polish(a.DisplayName(), b.DisplayName()) })
	return all
}

// browserChoice picks the browser web addresses open in: the system's default, or one of the installed ones.
func (w *Window) browserChoice() *adw.ComboRow {
	all := browsers()
	labels := []string{"Domyślna"}
	if d := gio.AppInfoGetDefaultForURIScheme("https"); d != nil {
		labels[0] += " (" + d.DisplayName() + ")"
	}
	at := 0
	seen := map[string]int{}
	for _, a := range all {
		seen[a.DisplayName()]++
	}
	for i, a := range all {
		name := a.DisplayName()
		if seen[name] > 1 { // installed twice, e.g. as a Flatpak too
			name += " (" + strings.TrimSuffix(a.ID(), ".desktop") + ")"
		}
		labels = append(labels, name)
		if a.ID() == w.b.Setting("browser") {
			at = i + 1
		}
	}
	r := choice("Otwieraj w przeglądarce", labels, at, func(i int) {
		id := ""
		if i > 0 {
			id = all[i-1].ID()
		}
		w.fail("Nie udało się zapisać", w.b.SaveSetting("browser", id))
	})
	r.SetSubtitle("Tu logujesz się do banku")
	return r
}

func (w *Window) readFile(title, pattern string, f func(name string, data []byte)) {
	d := gtk.NewFileDialog()
	d.SetTitle(title)
	if pattern != "" {
		filter := gtk.NewFileFilter()
		filter.AddPattern(pattern)
		filter.AddPattern(strings.ToUpper(pattern))
		filters := gio.NewListStore(gtk.GTypeFileFilter)
		filters.Append(filter.Object)
		d.SetFilters(filters)
	}
	d.Open(context.Background(), &w.ApplicationWindow.Window, func(res gio.AsyncResulter) {
		file, err := d.OpenFinish(res)
		if err != nil || file == nil {
			return
		}
		data, err := os.ReadFile(file.Path())
		if !w.fail("Nie udało się otworzyć pliku", err) {
			f(file.Path(), data)
		}
	})
}

// clear removes every child of a box.
func clear(b *gtk.Box) {
	for c := b.FirstChild(); c != nil; c = b.FirstChild() {
		b.Remove(c)
	}
}
