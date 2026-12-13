package ui

import (
	"strings"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"skarbonkozaur/internal/budget"
	"skarbonkozaur/internal/grocery"
	"skarbonkozaur/internal/logic"
	"skarbonkozaur/internal/receipt"
)

var sectionLabel = map[grocery.Section]string{
	grocery.Produce: "Owoce i warzywa", grocery.Bakery: "Pieczywo", grocery.Meat: "Mięso", grocery.Fish: "Ryby", grocery.Dairy: "Nabiał",
	grocery.Chilled: "Chłodnia", grocery.Frozen: "Mrożonki", grocery.Pantry: "Spiżarnia", grocery.Spices: "Przyprawy",
	grocery.Breakfast: "Śniadanie", grocery.Snacks: "Przekąski", grocery.Drinks: "Napoje", grocery.Alcohol: "Alkohol",
	grocery.Household: "Chemia", grocery.Personal: "Kosmetyki", grocery.Health: "Zdrowie", grocery.Baby: "Dla dziecka",
	grocery.Pets: "Zwierzęta", grocery.Home: "Dom", grocery.DIY: "Majsterkowanie", grocery.Garden: "Ogród",
	grocery.Electronics: "Elektronika", grocery.Office: "Biuro", grocery.Clothes: "Ubrania", grocery.Toys: "Zabawki",
	grocery.Auto: "Samochód", grocery.Other: "Inne",
}

// receiptsPage is the receipts from shops' apps, e-mails and photos.
func (w *Window) receiptsPage() gtk.Widgetter {
	all, err := w.b.Receipts()
	if err != nil {
		return empty("dialog-error-symbolic", "Nie udało się odczytać paragonów", err.Error())
	}
	add := button("Dodaj zdjęcie paragonu", w.addPhoto, "pill", "suggested-action")
	shops := button("Sklepy i poczta", w.shopsDialog, "pill")
	if len(all) == 0 {
		return empty(icon("receipt", "x-office-document-symbolic"), "Nie ma jeszcze paragonów",
			"Połącz aplikacje sklepów (Lidl Plus, Moja Biedronka, Kaufland, E.Leclerc, Allegro) albo pocztę, albo dodaj zdjęcie "+
				"lub zrzut ekranu paragonu. Paragon rozdziela płatność na kategorie tego, co kupiono.", add, shops)
	}
	var matched, items int
	var month int64
	this := logic.Today().Month()
	for _, r := range all {
		if r.Payment != "" {
			matched++
		}
		items += len(r.Items)
		if r.Day.Month() == this {
			month += r.Total
		}
	}
	head := stats(stat("Paragony", itoa(len(all)), itoa(matched)+" z płatnością", ""),
		stat("Pozycje", itoa(items), "rozdzielone na kategorie", ""),
		stat("W tym miesiącu", round(month), "z paragonów", ""))
	box := vbox(24, head, buttons(add, shops))
	var g *adw.PreferencesGroup
	var shown logic.Month = -1
	for i, r := range all {
		if i == 400 {
			box.Append(text("Starsze paragony nie są tu pokazane.", "dim-label"))
			break
		}
		if m := r.Day.Month(); m != shown {
			shown = m
			g = group(monthTitle(m))
			box.Append(g)
		}
		x := adw.NewActionRow()
		x.SetTitle(r.Shop)
		under := day(r.Day.String()) + " · " + r.Source()
		if n := len(r.Items); n > 0 {
			under += " · " + itoa(n) + " " + plural(n, "pozycja", "pozycje", "pozycji")
		}
		x.SetSubtitle(under)
		if r.Payment == "" {
			x.AddSuffix(tag("bez płatności", "grey"))
		}
		x.AddSuffix(number(money(r.Total)))
		x.AddSuffix(gtk.NewImageFromIconName("go-next-symbolic"))
		x.SetActivatable(true)
		id := r.ID
		x.ConnectActivated(func() { w.openReceipt(id) })
		g.Add(x)
	}
	return column(900, box)
}

func (w *Window) addPhoto() {
	w.readFile("Zdjęcie paragonu", "", func(name string, data []byte) {
		w.background("Czytam paragon", func() error {
			id, added, err := w.b.ImportPhoto(name, data)
			if err == nil {
				glib.IdleAdd(func() {
					if !added {
						w.toast("Ten paragon już jest")
					}
					w.openReceipt(id)
				})
			}
			return err
		})
	})
}

// openReceipt shows a receipt: what was bought, in which categories, and its payment.
func (w *Window) openReceipt(id int64) {
	page := adw.NewNavigationPage(adw.NewBin(), "Paragon")
	content := adw.NewBin()
	var draw func()
	draw = func() {
		r, err := w.b.Receipt(id)
		if err != nil {
			w.nav.Pop()
			return
		}
		page.SetTitle(r.Shop)
		top := vbox(4, text(r.Shop, "title-2"), text(money(r.Total), "title-1", "numeric"),
			text(day(r.Day.String())+" · "+r.Source(), "dim-label"))
		groups := []gtk.Widgetter{top}

		paid := group("Płatność")
		if r.Payment != "" {
			if p, err := w.b.Payment(r.Payment); err == nil {
				name := p.Payee
				if name == "" {
					name = p.Counterparty
				}
				paid.Add(link(name, day(p.Day.String())+" · "+signed(p.Amount, p.Currency), func() { w.openPayment(p.ID) }))
			}
		} else {
			paid.SetDescription("Nie znaleziono jeszcze płatności za ten paragon: tej samej kwoty, w dniu zakupu lub do kilku dni później. " +
				"Gdy przyjdzie z banku, połączy się sama.")
		}
		groups = append(groups, paid)

		if len(r.Items) > 0 {
			items := group("Co kupiono")
			items.SetDescription("Kliknij pozycję, żeby zmienić jej kategorię. Zapamiętam to dla tego produktu na wszystkich paragonach.")
			for _, it := range r.Items {
				x := adw.NewActionRow()
				x.SetTitle(it.Name)
				// The category after the name, so the names line up.
				if it.Category != "" {
					c := infoOf(w, it.Category)
					x.SetSubtitle(c.Path)
					x.AddSuffix(catTag(c.Label, c.Path, it.Sure, true))
				} else {
					x.SetSubtitle(sectionLabel[it.Section] + " · nie wiadomo, gdzie to liczyć")
					x.AddSuffix(tag("wybierz kategorię", "yellow"))
				}
				amount := number(money(it.Amount))
				amount.SetWidthChars(10)
				amount.SetXAlign(1)
				x.AddSuffix(amount)
				x.SetActivatable(true)
				itemID := it.ID
				x.ConnectActivated(func() {
					w.pickItem(itemID, it.Name, func() { draw() })
				})
				items.Add(x)
			}
			groups = append(groups, items)
		}
		if r.Photo != "" {
			pic := gtk.NewPictureForFilename(budget.PhotoPath(r.Photo))
			pic.SetCanShrink(true)
			pic.SetContentFit(gtk.ContentFitContain)
			pic.SetSizeRequest(-1, 520)
			pg := group("Zdjęcie")
			pg.Add(pic)
			groups = append(groups, pg)
		}
		if len(r.Items) == 0 && r.Text != "" && !strings.HasPrefix(r.Text, "{") && !strings.HasPrefix(r.Text, "[") {
			read := group("Co odczytano")
			l := wrapped(r.Text, "description")
			l.SetSelectable(true)
			l.AddCSSClass("card")
			read.Add(l)
			groups = append(groups, read)
		}
		del := button("Usuń paragon", func() {
			w.ask("Usunąć paragon?", "Płatność za niego wróci w całości do swojej kategorii.", "Usuń", func() {
				if !w.fail("Nie udało się usunąć", w.b.DeleteReceipt(id)) {
					w.nav.Pop()
				}
			})
		}, "destructive-action", "pill")
		del.SetHAlign(gtk.AlignCenter)
		groups = append(groups, del)
		content.SetChild(column(760, groups...))
	}
	draw()
	view := adw.NewToolbarView()
	view.AddTopBar(adw.NewHeaderBar())
	view.SetContent(content)
	page.SetChild(view)
	w.nav.Push(page)
}

// pickItem asks where a receipt's line goes: the likeliest categories, or any other.
func (w *Window) pickItem(itemID int64, name string, done func()) {
	set := func(c budget.CategoryInfo) {
		if !w.fail("Nie udało się zapisać", w.b.SetItemCategory(itemID, logic.Category(c.ID))) {
			w.toast(name + ": " + c.Label)
			done()
		}
	}
	guesses, _ := w.b.ItemGuesses(itemID)
	if len(guesses) == 0 {
		w.pickCategory(name, set)
		return
	}
	g := group(name)
	var d *adw.Dialog
	for _, c := range guesses {
		c := c
		g.Add(link(c.Label, c.Path, func() { d.Close(); set(c) }))
	}
	g.Add(link("Inna…", "", func() { d.Close(); w.pickCategory(name, set) }))
	d = w.dialog("Kategoria", 480, g)
	d.SetContentHeight(420)
}

func infoOf(w *Window, c logic.Category) budget.CategoryInfo {
	all, _ := w.b.Categories()
	for _, x := range all {
		if x.ID == string(c) {
			return x
		}
	}
	return budget.CategoryInfo{ID: string(c), Label: string(c), Path: string(c)}
}

// receiptGroup is a payment's receipt and how it splits the payment, for the payment's page.
func (w *Window) receiptGroup(p budget.Payment) gtk.Widgetter {
	r, ok, err := w.b.ReceiptOf(p.ID)
	if err != nil || !ok {
		return nil
	}
	g := group("Paragon")
	under := day(r.Day.String()) + " · " + r.Source()
	if n := len(r.Items); n > 0 {
		under += " · " + itoa(n) + " " + plural(n, "pozycja", "pozycje", "pozycji")
	}
	g.Add(link(r.Shop, under, func() { w.openReceipt(r.ID) }))
	parts, _ := w.b.Parts(p)
	if len(parts) > 1 {
		g.SetDescription("Płatność liczy się w kategoriach tego, co kupiono.")
		for _, part := range parts {
			c := infoOf(w, part.Category)
			x := row(c.Path, "")
			x.AddSuffix(number(signed(part.Amount, p.Currency)))
			g.Add(x)
		}
	}
	return g
}

// ---- Shops and mail ----

func ago(unix int64) string {
	if unix == 0 {
		return "jeszcze nie pobrano"
	}
	t := time.Unix(unix, 0)
	if logic.DayOf(t) == logic.Today() {
		return "pobrano dziś o " + t.Format("15:04")
	}
	return "pobrano " + t.Format("2.01.2006 15:04")
}

// shopsDialog connects shops' apps and the mailbox.
func (w *Window) shopsDialog() {
	box := vbox(24)
	var d *adw.Dialog
	var draw func()
	draw = func() {
		clear(box)
		shops := group("Aplikacje sklepów")
		shops.SetDescription("Paragony z aplikacji sklepów, z każdą pozycją. Każdy sklep może mieć dwa konta, np. dla dwóch osób.")
		for _, a := range receipt.Accounts {
			first := receipt.Account{App: a.App}
			if a.Second && !w.b.ShopConnected(first) {
				continue
			}
			a := a
			x := adw.NewActionRow()
			x.SetTitle(a.Label())
			if w.b.ShopConnected(a) {
				s := w.b.ShopStatusOf(a)
				under := ago(s.LastSync)
				if s.LastError != "" {
					under = "Błąd: " + s.LastError
				}
				x.SetSubtitle(under)
				fetch := iconButton("view-refresh-symbolic", "Pobierz teraz", func() { w.fetchShop(a) })
				fetch.SetVAlign(gtk.AlignCenter)
				x.AddSuffix(fetch)
				off := button("Odłącz", func() {
					w.ask("Odłączyć "+a.Label()+"?", "Pobrane paragony zostaną.", "Odłącz", func() { w.b.DisconnectShop(a); draw() })
				}, "flat")
				off.SetVAlign(gtk.AlignCenter)
				x.AddSuffix(off)
			} else {
				if a.Second {
					x.SetSubtitle("Drugie konto")
				}
				on := button("Połącz", func() { w.connectShop(a, d, draw) }, "flat")
				on.SetVAlign(gtk.AlignCenter)
				x.AddSuffix(on)
			}
			shops.Add(x)
		}
		box.Append(shops)

		mail := group("Poczta")
		mail.SetDescription("Potwierdzenia zakupów z e-maili mówią, w jakim sklepie była płatność przez BLIK, PayU czy Przelewy24. " +
			"Czytane są tylko e-maile o zakupach, na tym komputerze.")
		if addr := w.b.MailAddress(); addr != "" {
			s := w.b.MailStatus()
			x := row(addr, ago(s.LastSync))
			if s.LastError != "" {
				x.SetSubtitle("Błąd: " + s.LastError)
			}
			fetch := iconButton("view-refresh-symbolic", "Pobierz teraz", func() {
				w.background("Czytam pocztę", func() error { _, err := w.b.FetchMail(); return err })
			})
			fetch.SetVAlign(gtk.AlignCenter)
			x.AddSuffix(fetch)
			off := button("Odłącz", func() {
				w.ask("Odłączyć pocztę?", "Odczytane zakupy zostaną.", "Odłącz", func() { w.b.DisconnectMail(); draw() })
			}, "flat")
			off.SetVAlign(gtk.AlignCenter)
			x.AddSuffix(off)
			mail.Add(x)
		} else {
			mail.Add(link("Połącz pocztę", "Gmail, Outlook, WP, Onet, Interia, o2: hasło do aplikacji", func() { w.connectMail(draw) }))
		}
		box.Append(mail)
	}
	draw()
	d = w.dialog("Sklepy i poczta", 640, box)
}

func (w *Window) fetchShop(a receipt.Account) {
	w.background("Pobieram paragony: "+a.Label(), func() error {
		_, err := w.b.FetchReceipts(a)
		return err
	})
}

// connectShop logs in to a shop: on its login page (the reply comes back to the app), with a card number and password,
// or with the session of its website in Firefox.
func (w *Window) connectShop(a receipt.Account, d *adw.Dialog, draw func()) {
	switch {
	case budget.UsesForm(a.App):
		w.shopForm(a, draw)
	case budget.UsesCookie(a.App):
		w.shopCookie(a, draw)
	default:
		u, err := w.b.ShopLoginURL(a)
		if w.fail("Nie udało się zacząć logowania", err) {
			return
		}
		w.launch(u)
		w.toast("Zaloguj się w przeglądarce. Potem pozwól jej otworzyć Skarbonkozaura.")
	}
}

// FinishShopLogin finishes a shop's login with its reply (the shop app's address it was sent to).
func (w *Window) FinishShopLogin(reply string) {
	w.Present()
	later(func() (receipt.Account, error) { return w.b.FinishShopLogin(reply) }, func(a receipt.Account, err error) {
		if w.fail("Nie udało się zalogować", err) {
			return
		}
		w.toast("Połączono: " + a.Label())
		w.fetchShop(a)
	})
}

func (w *Window) shopForm(a receipt.Account, draw func()) {
	if !budget.HasLeclercCert() {
		dir, _ := budget.DataDir()
		w.fail("Brak certyfikatu E.Leclerc", errText("Serwer E.Leclerc wpuszcza tylko jego aplikację. Zapisz jej certyfikat jako leclerc.pem "+
			"(i certyfikaty serwera jako leclerc-pins.pem) w "+dir+"."))
		return
	}
	g := group(a.Label())
	g.SetDescription("Numer karty E.Leclerc (albo e-mail) i hasło z aplikacji. Hasło jest w pęku kluczy.")
	login := adw.NewEntryRow()
	login.SetTitle("Numer karty lub e-mail")
	pass := adw.NewPasswordEntryRow()
	pass.SetTitle("Hasło")
	g.Add(login)
	g.Add(pass)
	var d *adw.Dialog
	ok := button("Połącz", func() {
		l, p := login.Text(), pass.Text()
		later(func() (struct{}, error) { return struct{}{}, w.b.LoginShopForm(a, l, p) }, func(_ struct{}, err error) {
			if w.fail("Nie udało się zalogować", err) {
				return
			}
			d.Close()
			draw()
			w.fetchShop(a)
		})
	}, "suggested-action", "pill")
	ok.SetHAlign(gtk.AlignCenter)
	d = w.dialog("Połącz "+a.Label(), 480, g, ok)
	d.SetContentHeight(360)
}

// shopCookie: Allegro has no login for apps. The user signs in on allegro.pl in Firefox, and its session is read from
// there; or pasted.
func (w *Window) shopCookie(a receipt.Account, draw func()) {
	try := func(cookie string, d *adw.Dialog) {
		later(func() (struct{}, error) { return struct{}{}, w.b.LoginShopCookie(a, cookie) }, func(_ struct{}, err error) {
			if w.fail("Nie udało się połączyć", err) {
				return
			}
			if d != nil {
				d.Close()
			}
			draw()
			w.fetchShop(a)
		})
	}
	if c := budget.FirefoxCookie("allegro.pl", "QXLSESSID"); c != "" && !a.Second {
		try(c, nil)
		return
	}
	g := group(a.Label())
	g.SetDescription("Allegro nie ma logowania dla aplikacji. Zaloguj się na allegro.pl w Firefoksie i kliknij „Połącz”, " +
		"albo wklej wartość ciasteczka QXLSESSID z innej przeglądarki.")
	g.Add(link("Otwórz allegro.pl", "", func() { w.launch("https://allegro.pl/moje-allegro/zakupy/kupione") }))
	paste := adw.NewPasswordEntryRow()
	paste.SetTitle("QXLSESSID (niekoniecznie)")
	g.Add(paste)
	var d *adw.Dialog
	ok := button("Połącz", func() {
		c := strings.TrimSpace(paste.Text())
		if c == "" {
			c = budget.FirefoxCookie("allegro.pl", "QXLSESSID")
		}
		if c == "" {
			w.toast("Nie widzę sesji Allegro w Firefoksie")
			return
		}
		try(c, d)
	}, "suggested-action", "pill")
	ok.SetHAlign(gtk.AlignCenter)
	d = w.dialog("Połącz "+a.Label(), 520, g, ok)
	d.SetContentHeight(380)
}

func (w *Window) connectMail(draw func()) {
	g := group("Poczta")
	g.SetDescription("Potrzebne jest hasło do aplikacji, nie zwykłe hasło. Gmail: myaccount.google.com/apppasswords " +
		"(z włączoną weryfikacją dwuetapową). Hasło jest w pęku kluczy.")
	addr := adw.NewEntryRow()
	addr.SetTitle("Adres e-mail")
	pass := adw.NewPasswordEntryRow()
	pass.SetTitle("Hasło do aplikacji")
	g.Add(addr)
	g.Add(pass)
	g.Add(link("Utwórz hasło do aplikacji Gmaila", "", func() { w.launch("https://myaccount.google.com/apppasswords") }))
	var d *adw.Dialog
	ok := button("Połącz", func() {
		a, p := addr.Text(), pass.Text()
		later(func() (struct{}, error) { return struct{}{}, w.b.ConnectMail(a, p) }, func(_ struct{}, err error) {
			if w.fail("Nie udało się połączyć z pocztą", err) {
				return
			}
			d.Close()
			draw()
			w.background("Czytam pocztę", func() error { _, err := w.b.FetchMail(); return err })
		})
	}, "suggested-action", "pill")
	ok.SetHAlign(gtk.AlignCenter)
	d = w.dialog("Połącz pocztę", 520, g, ok)
	d.SetContentHeight(420)
}

type errText string

func (e errText) Error() string { return string(e) }
