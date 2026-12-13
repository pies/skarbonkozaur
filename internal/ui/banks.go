package ui

import (
	"errors"
	"slices"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"skarbonkozaur/internal/bank"
	"skarbonkozaur/internal/budget"
)

// banksPage connects banks through Enable Banking, shows the accounts, and imports CSV statements.
func (w *Window) banksPage() gtk.Widgetter {
	setup := w.b.BankSetup()
	ready := setup.HasKey && setup.AppID != ""
	var parts []gtk.Widgetter

	links, _ := w.b.Links()
	users, _ := w.b.BankUsers()
	if len(links) > 0 {
		g := group("Połączone banki")
		fetch := button("Pobierz teraz", w.fetchNow, "flat")
		fetch.SetTooltipText("Ctrl+R")
		g.SetHeaderSuffix(fetch)
		for _, l := range links {
			l := l
			r := adw.NewExpanderRow()
			r.SetTitle(l.Bank)
			sub := "zgoda do " + time.Unix(l.ValidUntil, 0).Format("2.01.2006")
			if l.LastSync > 0 {
				sub += " · pobrano " + time.Unix(l.LastSync, 0).Format("2.01 15:04")
			}
			r.SetSubtitle(sub)
			if l.LastError != "" {
				r.AddSuffix(tag("błąd", "red"))
				e := row("Ostatni błąd", l.LastError)
				e.SetSubtitleLines(0)
				r.AddRow(e)
			} else if l.ConsentEnding(7) {
				r.AddSuffix(tag("zgoda wygasa", "yellow"))
			}
			user := adw.NewEntryRow()
			user.SetTitle("Kto głównie używa tych kont")
			user.SetText(users[l.Bank])
			user.SetShowApplyButton(true)
			user.ConnectApply(func() { w.fail("Nie udało się zapisać", w.b.SetBankUser(l.Bank, user.Text())) })
			r.AddRow(user)
			again := link("Zaloguj ponownie", "Odnawia zgodę banku na kolejne miesiące", func() { w.login(l.Bank) })
			r.AddRow(again)
			off := link("Rozłącz", "Płatności zostają, nowe przestaną przychodzić", func() {
				w.ask("Rozłączyć "+l.Bank+"?", "Pobrane płatności zostaną. Żeby znów pobierać, trzeba będzie zalogować się do banku.", "Rozłącz", func() {
					w.fail("Nie udało się rozłączyć", w.b.Disconnect(l.SessionID))
				})
			})
			off.AddCSSClass("error")
			r.AddRow(off)
			g.Add(r)
		}
		parts = append(parts, g)
	}

	if accounts, _ := w.b.Accounts(); len(accounts) > 0 {
		// One group per bank, banks in alphabetical order, each with its total in złoty.
		byBank := map[string][]budget.Account{}
		var names []string
		for _, a := range accounts {
			if byBank[a.Bank] == nil {
				names = append(names, a.Bank)
			}
			byBank[a.Bank] = append(byBank[a.Bank], a)
		}
		slices.SortFunc(names, polish)
		for i, name := range names {
			g := group(name)
			if i == 0 {
				g.SetDescription("Nazwij konta po swojemu: tak będą widoczne przy płatnościach.")
			}
			var total int64
			counted := false
			for _, a := range byBank[name] {
				a := a
				e := adw.NewEntryRow()
				e.SetTitle(groups(a.IBAN) + " · " + payments(a.Payments))
				e.SetText(a.Label)
				e.SetShowApplyButton(true)
				e.ConnectApply(func() { w.fail("Nie udało się zapisać", w.b.SetAccountLabel(a.UID, e.Text())) })
				if a.Balance != nil {
					e.AddSuffix(number(moneyIn(*a.Balance, a.Currency)))
					if a.Currency == "PLN" {
						total += *a.Balance
						counted = true
					}
				}
				g.Add(e)
			}
			if counted && len(byBank[name]) > 1 {
				g.SetHeaderSuffix(number(money(total), "dim-label"))
			}
			parts = append(parts, g)
		}
	}

	if ready {
		g := group("Połącz bank")
		g.SetDescription("Zaloguj się w przeglądarce. Potem przeglądarka sama otworzy Skarbonkozaura (za pierwszym razem zapyta, czy może). Gdyby to nie zadziałało, wklej niżej adres ze strony, na której skończyłeś.")
		drop := gtk.NewDropDownFromStrings([]string{"Wczytuję banki…"})
		drop.SetSensitive(false)
		drop.SetEnableSearch(true)
		drop.SetExpression(gtk.NewPropertyExpression(gtk.GTypeStringObject, nil, "string"))
		drop.SetSearchMatchMode(gtk.StringFilterMatchModeSubstring)
		show := func() {
			drop.SetModel(gtk.NewStringList(w.bankNames))
			if i := slices.Index(w.bankNames, w.bankPick); i >= 0 {
				drop.SetSelected(uint(i))
			}
			drop.SetSensitive(true)
			drop.NotifyProperty("selected", func() {
				if i := int(drop.Selected()); i < len(w.bankNames) {
					w.bankPick = w.bankNames[i]
				}
			})
		}
		if w.bankNames != nil {
			show()
		} else { // once a run: the list comes from Enable Banking
			later(w.b.Banks, func(banks []bank.Aspsp, err error) {
				if err != nil {
					drop.SetModel(gtk.NewStringList([]string{"Nie udało się wczytać banków"}))
					w.b.Log("Banki: %v", err)
					return
				}
				names := []string{}
				for _, a := range banks {
					names = append(names, a.Name)
				}
				slices.SortFunc(names, polish)
				w.bankNames = names
				show()
			})
		}
		pick := row("Bank", "")
		drop.SetVAlign(gtk.AlignCenter)
		pick.AddSuffix(drop)
		pick.AddSuffix(button("Zaloguj", func() {
			if i := int(drop.Selected()); i < len(w.bankNames) {
				w.login(w.bankNames[i])
			}
		}, "suggested-action"))
		g.Add(pick)
		g.Add(w.browserChoice())
		back := adw.NewEntryRow()
		back.SetTitle("Adres ze strony po zalogowaniu (gdy aplikacja się nie otworzy)")
		back.SetShowApplyButton(true)
		back.ConnectApply(func() {
			if w.FinishLogin(back.Text()) {
				back.SetText("")
			}
		})
		g.Add(back)
		parts = append(parts, g)
	}

	csv := group("Wyciąg z banku")
	csv.SetDescription("Bez Enable Banking też się da: pobierz historię z serwisu banku jako CSV (mBank, PKO BP).")
	csv.Add(link("Importuj plik CSV", "", func() {
		w.readFile("Wyciąg CSV", "*.csv", func(_ string, data []byte) {
			name, added, total, err := w.b.ImportCSV(data)
			if !w.fail("Nie udało się zaimportować", err) {
				w.toast(name + ": nowych " + itoa(added) + " z " + itoa(total))
			}
		})
	}))
	parts = append(parts, csv)
	parts = append(parts, w.bankSetup(setup))
	return column(860, parts...)
}

// bankSetup is the Enable Banking application: its key, its ID and where banks send the user back to.
func (w *Window) bankSetup(s budget.BankSetup) gtk.Widgetter {
	g := group("Enable Banking")
	g.SetDescription("Skarbonkozaur pobiera płatności przez Enable Banking. Załóż konto na enablebanking.com, utwórz aplikację, a potem podaj tu jej klucz i ID.")
	g.SetHeaderSuffix(button("Otwórz panel", func() { w.launch("https://enablebanking.com/cp/applications") }, "flat"))
	key := row("Klucz prywatny (.pem)", "Nie wczytany")
	if s.HasKey {
		key.SetSubtitle("Wczytany, trzymany w pęku kluczy")
	}
	key.AddSuffix(button("Wczytaj…", func() {
		w.readFile("Klucz prywatny", "*.pem", func(name string, data []byte) {
			if !w.fail("Nie udało się wczytać klucza", w.b.UseKeyFile(name, data)) {
				w.toast("Wczytano klucz")
				w.refresh()
			}
		})
	}, "flat"))
	g.Add(key)
	id := adw.NewEntryRow()
	id.SetTitle("ID aplikacji")
	id.SetText(s.AppID)
	id.SetShowApplyButton(true)
	id.ConnectApply(func() {
		if !w.fail("Nie udało się zapisać", w.b.SetAppID(id.Text())) {
			w.refresh()
		}
	})
	g.Add(id)
	redirect := adw.NewEntryRow()
	redirect.SetTitle("Adres przekierowania (taki sam jak w aplikacji)")
	redirect.SetText(s.Redirect)
	redirect.SetShowApplyButton(true)
	redirect.ConnectApply(func() { w.fail("Nie udało się zapisać", w.b.SetRedirect(redirect.Text())) })
	g.Add(redirect)
	if s.HasKey && s.AppID != "" {
		state := row("Stan aplikacji", "Sprawdzam…")
		later(w.b.BankApp, func(a bank.App, err error) {
			switch {
			case err != nil:
				state.SetSubtitle("Błąd: " + err.Error())
			case !a.Active:
				state.SetSubtitle(a.Name + ": nieaktywna. Aktywuj ją w panelu, łącząc swoje konta.")
			default:
				state.SetSubtitle(a.Name + ": aktywna")
			}
		})
		g.Add(state)
	}
	return g
}

// login opens the bank's login page in the browser.
func (w *Window) login(name string) {
	u, err := w.b.StartAuth(name)
	if w.fail("Nie udało się zacząć logowania", err) {
		return
	}
	w.launch(u)
	w.toast("Zaloguj się w przeglądarce: potem wrócisz tutaj")
}

// groups writes an account number in fours, as banks print it.
func groups(iban string) string {
	out := ""
	for i, r := range []rune(iban) {
		if i > 0 && (len([]rune(iban))-i)%4 == 0 {
			out += " "
		}
		out += string(r)
	}
	return out
}

// FinishLogin finishes logging in to a bank with its reply (the address it sent the browser to: pasted, or opened
// as skarbonkozaur://callback?code=...), then fetches the bank's payments. It says if it worked.
func (w *Window) FinishLogin(reply string) bool {
	session, err := w.b.FinishAuth(reply)
	var none budget.NoAccountsError
	if errors.As(err, &none) {
		w.fail("Bank nie dał dostępu do żadnego konta", errors.New("W panelu Enable Banking sprawdź, czy aplikacja ma podpięte twoje konta, i zaloguj się jeszcze raz."))
		return false
	}
	if w.fail("Nie udało się połączyć", err) {
		return false
	}
	w.toast("Połączono. Pobieram płatności…")
	w.show("banks")
	w.background("Pobieram płatności", func() error {
		_, err := w.b.Sync(session, true)
		return err
	})
	return true
}
