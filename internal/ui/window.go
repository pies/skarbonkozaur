// Package ui is the app's window.
package ui

import (
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"skarbonkozaur/internal/budget"
	"skarbonkozaur/internal/logic"
)

// Window is the only window.
type Window struct {
	*adw.ApplicationWindow
	b *budget.Budget

	toasts   *adw.ToastOverlay
	nav      *adw.NavigationView
	stack    *adw.ViewStack
	pages    map[string]*adw.Bin
	sortTab  *adw.ViewStackPage
	status   *gtk.Label
	spinner  *adw.Spinner
	last     *adw.Toast
	searches map[string]string // what each list is searched for
	sorts    map[string]sorted // and how it is sorted

	month     logic.Month         // shown on the month page
	person    string              // whose spending is shown; "" everyone's
	insight   budget.InsightQuery // shown on the insights page; no period until first shown
	unfolded  map[string]bool     // categories open on the month page
	filter    budget.Filter       // of the payments page
	skipped   map[string]bool     // payees skipped in sort-out, until the app closes
	working   string              // long work going on, for the status line
	bankNames []string            // banks that can be connected, fetched once
	bankPick  string              // the bank chosen in the list
	pending   glib.SourceHandle
}

// New makes the window.
func New(app *adw.Application, b *budget.Budget) *Window {
	w := &Window{ApplicationWindow: adw.NewApplicationWindow(&app.Application), b: b, pages: map[string]*adw.Bin{},
		searches: map[string]string{}, sorts: map[string]sorted{}, unfolded: map[string]bool{}, skipped: map[string]bool{},
		month: logic.Today().Month()}
	w.SetTitle("Skarbonkozaur")
	w.SetIconName("local.pies.Skarbonkozaur")
	w.SetDefaultSize(1200, 820)
	w.SetSizeRequest(640, 420)
	style()
	setTheme(b.Setting("theme"))

	w.stack = adw.NewViewStack()
	for _, p := range [][3]string{{"month", "Miesiąc", icon("piggy", "x-office-calendar-symbolic")}, {"insights", "Analiza", "utilities-system-monitor-symbolic"},
		{"payments", "Płatności", "view-list-symbolic"},
		{"recurring", "Cykliczne", "media-playlist-repeat-symbolic"}, {"receipts", "Paragony", icon("receipt", "x-office-document-symbolic")},
		{"sort", "Do posortowania", icon("tag", "edit-find-symbolic")}, {"banks", "Banki", icon("bank", "user-home-symbolic")}} {
		w.pages[p[0]] = adw.NewBin()
		page := w.stack.AddTitledWithIcon(w.pages[p[0]], p[0], p[1], p[2])
		if p[0] == "sort" {
			w.sortTab = page
		}
	}
	w.stack.SetVisibleChildName("month")
	w.stack.NotifyProperty("visible-child-name", w.refresh)
	tabs := w.switcher()
	head := adw.NewHeaderBar()
	head.SetTitleWidget(tabs)
	head.PackStart(iconButton("emblem-system-symbolic", "Ustawienia", w.settings))
	view := adw.NewToolbarView()
	view.AddTopBar(head)
	view.SetContent(w.stack)
	view.AddBottomBar(w.statusLine())
	bottom := adw.NewViewSwitcherBar()
	bottom.SetStack(w.stack)
	view.AddBottomBar(bottom)
	small := adw.NewBreakpoint(adw.BreakpointConditionParse("max-width: 900sp"))
	small.ConnectApply(func() { tabs.SetVisible(false); bottom.SetReveal(true) })
	small.ConnectUnapply(func() { tabs.SetVisible(true); bottom.SetReveal(false) })
	w.AddBreakpoint(small)

	w.nav = adw.NewNavigationView()
	w.nav.Add(adw.NewNavigationPageWithTag(view, "Skarbonkozaur", "home"))
	w.nav.ConnectPopped(func(*adw.NavigationPage) { w.refresh() })
	w.toasts = adw.NewToastOverlay()
	w.toasts.SetChild(w.branded(w.nav))
	w.SetContent(w.toasts)

	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(key, _ uint, state gdk.ModifierType) bool {
		if state&gdk.ControlMask != 0 && key == gdk.KEY_r {
			w.fetchNow()
			return true
		}
		return false
	})
	w.AddController(keys)

	b.Changed = func(what string) {
		glib.IdleAdd(func() {
			w.showStatus()
			switch {
			case what == "sync" || what == "log" || what == "status":
				// Progress is in the status line. The page follows when the fetch saves payments.
				return
			case w.stack.VisibleChildName() == "banks" && what != "banks":
				// The banks page shows nothing that payments change; building it again would close its lists.
				return
			}
			w.soon()
		})
	}
	w.refresh()
	w.showStatus()
	w.background("Porządkuję płatności", func() error { return b.Resort(false) })
	// After the start's own work (sorting payments again), so the fetch isn't skipped for it.
	glib.TimeoutAdd(1000, func() bool {
		if w.working != "" {
			return true
		}
		w.scheduled()
		return false
	})
	return w
}

// soon builds the page again, once, after a burst of changes.
func (w *Window) soon() {
	if w.pending != 0 {
		return
	}
	w.pending = glib.TimeoutAdd(200, func() bool {
		w.pending = 0
		w.refresh()
		return false
	})
}

// refresh builds the visible page again.
func (w *Window) refresh() {
	name := w.stack.VisibleChildName()
	bin := w.pages[name]
	if bin == nil {
		return
	}
	switch name {
	case "month":
		bin.SetChild(w.monthPage())
	case "insights":
		bin.SetChild(w.insightsPage())
	case "payments":
		bin.SetChild(w.paymentsPage())
	case "recurring":
		bin.SetChild(w.recurringPage())
	case "receipts":
		bin.SetChild(w.receiptsPage())
	case "sort":
		bin.SetChild(w.sortPage())
	case "banks":
		bin.SetChild(w.banksPage())
	}
	w.countUnsorted()
}

// show goes to a tab.
func (w *Window) show(name string) {
	w.nav.PopToTag("home")
	if w.stack.VisibleChildName() == name {
		w.refresh()
		return
	}
	w.stack.SetVisibleChildName(name)
}

func (w *Window) countUnsorted() {
	s, err := w.b.SortOut()
	if err != nil {
		return
	}
	n := 0
	for _, u := range s.ToSort {
		if !w.skipped[u.Key+"|"+u.First] {
			n++
		}
	}
	w.sortTab.SetBadgeNumber(uint(n))
	w.sortTab.SetNeedsAttention(n > 0)
}

// switcher is the row of tabs in the header.
func (w *Window) switcher() *gtk.Box {
	box := gtk.NewBox(gtk.OrientationHorizontal, 4)
	box.AddCSSClass("tabs")
	var all []*gtk.ToggleButton
	pages := w.stack.Pages()
	for i := uint(0); i < pages.NItems(); i++ {
		page := pages.Item(i).Cast().(*adw.ViewStackPage)
		content := adw.NewButtonContent()
		content.SetIconName(page.IconName())
		content.SetLabel(page.Title())
		b := gtk.NewToggleButton()
		b.AddCSSClass("flat")
		if page.Name() != "sort" {
			b.SetChild(content)
		} else {
			badge := gtk.NewLabel("")
			badge.AddCSSClass("count")
			over := gtk.NewOverlay()
			over.SetChild(content)
			badge.SetHAlign(gtk.AlignEnd)
			badge.SetVAlign(gtk.AlignStart)
			over.AddOverlay(badge)
			b.SetChild(over)
			page.NotifyProperty("badge-number", func() {
				badge.SetText(itoa(int(page.BadgeNumber())))
				badge.SetVisible(page.BadgeNumber() > 0)
			})
			badge.SetText(itoa(int(page.BadgeNumber())))
			badge.SetVisible(page.BadgeNumber() > 0)
		}
		if len(all) > 0 {
			b.SetGroup(all[0])
		}
		name := page.Name()
		b.SetActive(w.stack.VisibleChildName() == name)
		b.ConnectToggled(func() {
			if b.Active() {
				w.stack.SetVisibleChildName(name)
			}
		})
		all = append(all, b)
		box.Append(b)
	}
	w.stack.NotifyProperty("visible-child-name", func() {
		for i, b := range all {
			if page := pages.Item(uint(i)).Cast().(*adw.ViewStackPage); page.Name() == w.stack.VisibleChildName() && !b.Active() {
				b.SetActive(true)
			}
		}
	})
	return box
}

// statusLine says what the app is doing, or what it did last. A click shows the log.
func (w *Window) statusLine() gtk.Widgetter {
	w.status = text("", "dim-label", "caption")
	w.status.SetHExpand(true)
	w.spinner = adw.NewSpinner()
	w.spinner.SetVisible(false)
	box := hbox(8, w.spinner, w.status)
	box.AddCSSClass("status")
	click := gtk.NewGestureClick()
	click.ConnectReleased(func(int, float64, float64) { w.showLog() })
	box.AddController(click)
	box.SetCursorFromName("pointer")
	box.SetTooltipText("Pokaż dziennik")
	return box
}

func (w *Window) showStatus() {
	say := "Wszystko gotowe"
	busy := w.working != ""
	if busy {
		say = w.working + "…"
	}
	for _, p := range w.b.Syncing() {
		if p.Running {
			busy = true
			say = p.Bank + ": konto " + itoa(p.AccountsDone+1) + " z " + itoa(p.Accounts) + ", pobrano " + itoa(p.Received) + ", nowych " + itoa(p.Added)
		}
	}
	if !busy {
		if l, _ := w.b.LogLines(); len(l) > 0 {
			say = time.Unix(l[0].At, 0).Format("15:04") + " · " + l[0].Text
		}
	}
	w.status.SetText(say)
	w.spinner.SetVisible(busy)
}

// background does long work, shown in the status line.
func (w *Window) background(what string, work func() error) {
	if w.working != "" {
		return
	}
	w.working = what
	w.showStatus()
	later(func() (struct{}, error) { return struct{}{}, work() }, func(_ struct{}, err error) {
		w.working = ""
		if err != nil {
			w.b.Log("%s: %v", what, err)
		}
		w.showStatus()
		w.refresh()
	})
}

// scheduled fetches everything when the app starts, if the last fetch was more than a day ago. Otherwise the app
// fetches only when asked (Ctrl+R).
func (w *Window) scheduled() bool {
	if w.working == "" && w.b.DueSync(time.Now()) {
		w.background("Pobieram z banków, sklepów i poczty", func() error {
			_, err := w.b.SyncAll(false)
			return err
		})
	} else {
		// Businesses not tried yet (Claude was set up since, say) are recognised now, not at the next fetch.
		w.background("Rozpoznaję firmy", func() error {
			_, err := w.b.Recognise()
			return err
		})
	}
	return false
}

// fetchNow fetches from every bank, shop app and the mailbox now. It tells the banks the user is here, so it doesn't count
// against their limit.
func (w *Window) fetchNow() {
	w.background("Pobieram z banków, sklepów i poczty", func() error {
		r, err := w.b.SyncAll(true)
		if err == nil && len(r.NeedConsent) > 0 {
			glib.IdleAdd(func() { w.toast("Zaloguj się ponownie do: " + join(r.NeedConsent)) })
		}
		return err
	})
}

func join(s []string) string {
	out := ""
	for i, x := range s {
		if i > 0 {
			out += ", "
		}
		out += x
	}
	return out
}

func (w *Window) showLog() {
	lines, err := w.b.LogLines()
	if w.fail("Nie udało się odczytać dziennika", err) {
		return
	}
	g := group("")
	if len(lines) == 0 {
		g.SetDescription("Jeszcze nic się nie wydarzyło.")
	}
	for _, l := range lines {
		r := row(l.Text, time.Unix(l.At, 0).Format("2.01.2006 15:04"))
		r.SetTitleLines(0)
		g.Add(r)
	}
	w.dialog("Dziennik", 640, g)
}

// dialog shows groups in a dialog with a close button.
func (w *Window) dialog(title string, width int, groups ...gtk.Widgetter) *adw.Dialog {
	d := adw.NewDialog()
	d.SetTitle(title)
	d.SetContentWidth(width)
	d.SetContentHeight(640)
	view := adw.NewToolbarView()
	view.AddTopBar(adw.NewHeaderBar())
	view.SetContent(column(width, groups...))
	d.SetChild(view)
	d.Present(w)
	return d
}

var themes = []string{"", "light", "dark"}

func setTheme(name string) {
	scheme := adw.ColorSchemeDefault
	switch name {
	case "light":
		scheme = adw.ColorSchemeForceLight
	case "dark":
		scheme = adw.ColorSchemeForceDark
	}
	adw.StyleManagerGetDefault().SetColorScheme(scheme)
}

// pink is the app's accent: the piggy bank's.
var pink = [3]float64{0xd9 / 255.0, 0x4f / 255.0, 0x80 / 255.0}

func style() {
	p := gtk.NewCSSProvider()
	p.LoadFromString(`:root { --accent-bg-color: #d94f80; --accent-fg-color: #ffffff; --accent-color: #c2386a; }
@media (prefers-color-scheme: dark) { :root { --accent-color: #f28fb2; } }
.brand { margin: 0 10px 8px 0; -gtk-icon-filter: opacity(0.55); }
.brand:hover { -gtk-icon-filter: none; }
popover.says > contents { padding: 6px 12px; border-radius: 14px; }
box.tabs > button { padding: 4px 14px; }
label.count { font-size: 0.7em; font-weight: bold; min-width: 14px; padding: 0 4px; border-radius: 99px; background: var(--accent-bg-color); color: var(--accent-fg-color); margin: -4px -10px 0 0; }
box.status { padding: 4px 14px 4px 14px; border-top: 1px solid alpha(currentColor, 0.1); }
box.stat { padding: 14px 16px; }
box.stat label.big { font-size: 1.6em; font-weight: 800; }
box.chart { padding: 14px 16px 10px 12px; }
popover.chart-tip > contents { padding: 10px 12px; }
columnview.table { background: none; }
columnview.table > listview > row > cell { padding: 6px 10px; }
columnview.table > header > button { padding: 6px 10px; }
columnview.table label.main { font-size: 1.05em; }
label.tag { font-size: smaller; padding: 2px 10px; border-radius: 99px; background: alpha(var(--accent-bg-color), 0.15); color: var(--accent-color); }
label.tag.yellow { color: #9a6c00; background: alpha(#e5a50a, 0.2); }
label.tag.grey { color: alpha(currentColor, 0.65); background: alpha(currentColor, 0.1); }
label.tag.red { color: @error_color; background: alpha(@error_color, 0.15); }
label.positive { color: @success_color; font-weight: bold; }
levelbar.share block.filled { background: alpha(var(--accent-bg-color), 0.55); }
levelbar.budget block.filled { background: var(--accent-bg-color); }
levelbar.over block.filled { background: @error_color; }
levelbar block.empty { background: alpha(currentColor, 0.08); }
box.sortcard { padding: 20px 22px; }
label.description { font-family: monospace; font-size: 0.9em; }
flowboxchild { padding: 0; }
button.guess { border-radius: 99px; padding: 4px 14px; }`)
	gtk.StyleContextAddProviderForDisplay(gdk.DisplayGetDefault(), p, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
}
