package ui

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"skarbonkozaur/internal/ai"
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
	w.dialog("Ustawienia", 640, look, w.claudeSettings(), w.registerSettings(), w.mapSettings(), budgets, own)
}

// claudeSettings: the user's own Anthropic API key, which model, and asking now.
func (w *Window) claudeSettings() gtk.Widgetter {
	g := group("Claude")
	g.SetDescription("Claude rozpoznaje nieznane firmy (szuka ich też w internecie) i produkty z paragonów, wybiera im kategorie, " +
		"w razie potrzeby nowe, i nazywa konta. Robi to sam przy każdym pobieraniu. Wysyłane są tylko nazwy firm i produktów, miasto, kod " +
		"branży karty i wpis firmy w rejestrze: bez kwot, dat, numerów kont, tytułów przelewów i nazwisk osób.")
	code := ai.FindCode()
	via := []string{"code", "api"}
	at := 0
	if w.b.AIVia() == "api" {
		at = 1
	}
	codeNote := "Twoja subskrypcja Claude, przez zainstalowany Claude Code"
	if code == "" {
		codeNote = "Nie znaleziono Claude Code (polecenie claude)"
	}
	how := choice("Przez", []string{"Claude Code", "Klucz API"}, at, func(i int) {
		w.fail("Nie udało się zapisać", w.b.SetAIVia(via[i]))
	})
	how.SetSubtitle(codeNote + "; albo własny klucz API z platform.claude.com, płatny za użycie")
	g.Add(how)
	key := adw.NewPasswordEntryRow()
	key.SetTitle("Klucz API")
	key.SetText(w.b.AIKey())
	key.SetShowApplyButton(true)
	key.ConnectApply(func() {
		if !w.fail("Nie udało się zapisać", w.b.SetAIKey(key.Text())) {
			w.toast("Zapisano klucz")
		}
	})
	g.Add(key)
	at = 0
	for i, m := range ai.Models {
		if m == w.b.AIModel() {
			at = i
		}
	}
	g.Add(choice("Model", []string{"Haiku 5.5 (szybki i tani)", "Opus 5.5 (dokładniejszy)"}, at, func(i int) {
		w.fail("Nie udało się zapisać", w.b.SetAIModel(ai.Models[i]))
	}))
	g.Add(link("Zapytaj teraz", "O nowe firmy, produkty z paragonów i nienazwane konta. Dzieje się to też przy każdym pobieraniu.", func() {
		if !w.b.HasAI() {
			w.toast("Najpierw wpisz klucz API")
			return
		}
		w.background("Pytam Claude'a", func() error {
			if _, err := w.b.AskClaude(8); err != nil {
				return err
			}
			if _, err := w.b.NameAccounts(); err != nil {
				return err
			}
			_, err := w.b.Recognise()
			return err
		})
	}))
	g.Add(link("Utwórz klucz API", "platform.claude.com", func() { w.launch("https://platform.claude.com/settings/keys") }))
	return g
}

// mapSettings: looking businesses up on OpenStreetMap, and the home town to look near.
func (w *Window) mapSettings() gtk.Widgetter {
	g := group("Mapa")
	g.SetDescription("Nieznane firmy są wyszukiwane po nazwie wśród firm z OpenStreetMap, w pobliżu miejsca płatności albo domu, " +
		"żeby rozpoznać, czym są. Lista firm w Polsce jest pobierana raz w miesiącu i przeszukiwana na tym komputerze: nic nie jest wysyłane.")
	on := adw.NewSwitchRow()
	on.SetTitle("Szukaj firm na mapie")
	on.SetActive(w.b.MapOn())
	on.NotifyProperty("active", func() { w.fail("Nie udało się zapisać", w.b.SetMapOn(on.Active())) })
	g.Add(on)
	home := adw.NewEntryRow()
	home.SetTitle("Miasto, w którym mieszkasz")
	home.SetText(w.b.OwnHomeTown())
	if w.b.OwnHomeTown() == "" {
		if t := w.b.HomeTown(); t != "" {
			home.SetTitle("Miasto, w którym mieszkasz (z płatności: " + t + ")")
		}
	}
	home.SetShowApplyButton(true)
	home.ConnectApply(func() { w.fail("Nie udało się zapisać", w.b.SetHomeTown(home.Text())) })
	g.Add(home)
	return g
}

// registerSettings: Poland's business registers, and the CEIDG token, with how to get one.
func (w *Window) registerSettings() gtk.Widgetter {
	g := group("Rejestry firm")
	g.SetDescription("Firmy, którym płacisz przelewem, są szukane po numerze ich konta na białej liście VAT, a to, czym się zajmują " +
		"(kod PKD), w KRS albo CEIDG. Z kluczem CEIDG także firmy z płatności kartą, po nazwie i mieście. Wysyłany jest tylko numer konta " +
		"firmy albo jej nazwa i miasto, nigdy konta i nazwiska osób.")
	on := adw.NewSwitchRow()
	on.SetTitle("Szukaj w rejestrach firm")
	on.SetActive(w.b.RegistersOn())
	on.NotifyProperty("active", func() { w.fail("Nie udało się zapisać", w.b.SetRegistersOn(on.Active())) })
	g.Add(on)
	token := adw.NewPasswordEntryRow()
	token.SetTitle("Klucz API CEIDG (dane.biznes.gov.pl)")
	token.SetText(w.b.CEIDGToken())
	token.SetShowApplyButton(true)
	token.ConnectApply(func() {
		t := token.Text()
		if t == "" {
			w.fail("Nie udało się zapisać", w.b.SetCEIDGToken(""))
			return
		}
		w.toast("Sprawdzam klucz…")
		later(func() (struct{}, error) { return struct{}{}, w.b.CheckCEIDG(t) }, func(_ struct{}, err error) {
			if w.fail("Klucz CEIDG nie działa", err) {
				return
			}
			if !w.fail("Nie udało się zapisać", w.b.SetCEIDGToken(t)) {
				w.toast("Klucz CEIDG działa, zapisano")
			}
		})
	})
	g.Add(token)
	g.Add(link("Jak zdobyć klucz CEIDG", "Bezpłatnie, w kilka minut, z profilem zaufanym albo logowaniem przez bank", w.ceidgHelp))
	return g
}

// ceidgHelp says how to get CEIDG's free API key.
func (w *Window) ceidgHelp() {
	g := group("")
	g.SetDescription("Klucz do API Hurtowni danych CEIDG jest bezpłatny. Każdy może go dostać:\n\n" +
		"1. Zaloguj się do Biznes.gov.pl (profil zaufany, e-dowód albo bank).\n" +
		"2. Złóż wniosek „Hurtownia danych CEIDG i Biznes.gov.pl” (przycisk niżej) i zarejestruj się na dane.biznes.gov.pl.\n" +
		"3. Klucz do API przyjdzie mailem. Wklej go w ustawieniach, w polu „Klucz API CEIDG”, i zatwierdź: aplikacja go sprawdzi.\n\n" +
		"Bez klucza aplikacja i tak szuka firm na białej liście VAT i w KRS. Klucz dodaje jednoosobowe firmy (sklepy, salony, " +
		"warsztaty), a takich jest najwięcej wśród płatności kartą.")
	open := button("Złóż wniosek na Biznes.gov.pl", func() { w.launch("https://www.biznes.gov.pl/pl/e-uslugi/00_9999_00") }, "suggested-action", "pill")
	open.SetHAlign(gtk.AlignCenter)
	site := button("Otwórz dane.biznes.gov.pl", func() { w.launch("https://dane.biznes.gov.pl/pl/portal") }, "flat")
	site.SetHAlign(gtk.AlignCenter)
	d := w.dialog("Klucz CEIDG", 520, g, vbox(6, open, site))
	d.SetContentHeight(480)
}
