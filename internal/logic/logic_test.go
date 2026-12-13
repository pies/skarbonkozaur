package logic

import (
	"reflect"
	"sort"
	"testing"
)

func eq[T comparable](t *testing.T, want, got T) {
	t.Helper()
	if want != got {
		t.Errorf("want %v, got %v", want, got)
	}
}

func TestMoney(t *testing.T) {
	for s, want := range map[string]int64{"-1 234,56": -123456, "-45,67 PLN": -4567, "1234.5": 123450, "5": 500, "1 234,56": 123456, "−3,49": -349} {
		got, ok := ParseMoney(s)
		if !ok || got != want {
			t.Errorf("%q: want %d, got %d", s, want, got)
		}
	}
	eq(t, "1 234,56 zł", FormatMoney(123456, "PLN", false, true))
	eq(t, "−4,50 zł", FormatMoney(-450, "PLN", false, true))
	eq(t, "+12 zł", FormatMoney(1200, "PLN", true, false))
}

func TestPayees(t *testing.T) {
	var s *Said
	b := s.Payee("", "ZAKUP PRZY UŻYCIU KARTY BIEDRONKA 1234 /WARSZAWA")
	eq(t, "Biedronka", b.Name)
	eq(t, Groceries, b.Known)
	eq(t, "Piekarnia U Janka", s.Payee("", "Tytuł: 000498849 74230789 Lokalizacja: Adres: PIEKARNIA U JANKA Miasto: KRAKOW Kraj: POLSKA").Name)
	// The same shop in another town or with another terminal number is the same payee.
	eq(t, s.Payee("", "ZAKUP PRZY UŻYCIU KARTY KWIACIARNIA ROZA 12 /GDANSK").Key, s.Payee("", "ZAKUP PRZY UZYCIU KARTY KWIACIARNIA ROZA 99 /SOPOT").Key)
	eq(t, "Netflix", s.Payee("NETFLIX.COM", "").Name)
	eq(t, "Jan Kowalski", s.Payee("JAN KOWALSKI", "Przelew na telefon").Name)
	// What the user calls a payee.
	said := &Said{Names: map[string]string{s.Payee("", "A406 ZAKUP PRZY UŻYCIU KARTY").Key: "Action"}}
	eq(t, "Action", said.Payee("", "A406 ZAKUP PRZY UŻYCIU KARTY").Name)
}

func cat(c *Categorizer, party, desc string, amount int64, mcc, bank string) Category {
	var s *Said
	got, _ := c.Categorize(s.Payee(party, desc), party+" "+desc, amount, mcc, bank, party)
	return got
}

func TestCategories(t *testing.T) {
	c := &Categorizer{Rules: map[string]Category{}}
	eq(t, Groceries, cat(c, "", "ZAKUP PRZY UŻYCIU KARTY LIDL SKLEP 1234 /KRAKOW", -4500, "", ""))
	eq(t, Cash, cat(c, "", "WYPŁATA Z BANKOMATU EURONET 123", -20000, "", ""))
	eq(t, Income, cat(c, "ACME SP Z O O", "Wynagrodzenie za 11/2026", 850000, "", ""))
	eq(t, Transfers, cat(c, "", "Przelew własny", -100000, "", ""))
	eq(t, "EATING_OUT/RESTAURANTS", cat(c, "KOWAL POD LIPAMI", "", -3000, "5812", ""))
	eq(t, Health, cat(c, "", "Jakaś firma", -3000, "", "Zdrowie i uroda"))
	eq(t, Other, cat(c, "", "Coś nieznanego", -3000, "", ""))
	// An invoice with VAT on it isn't a tax payment.
	eq(t, "SHOPPING/ELECTRONICS", cat(c, "", "MEDIA EXPERT faktura VAT 123", -50000, "", ""))
	// What the user taught wins.
	var s *Said
	c.Rules[s.Payee("", "ZAKUP PRZY UŻYCIU KARTY LIDL SKLEP 1234").Key] = HouseholdGoods
	eq(t, HouseholdGoods, cat(c, "", "ZAKUP PRZY UŻYCIU KARTY LIDL SKLEP 9999 /GDANSK", -4500, "", ""))
}

func TestShopsInBankTexts(t *testing.T) {
	var s *Said
	name := func(d string) string { return s.Payee("", d).Name }
	eq(t, "Żabka", name("GDANSKZABKA Z5389 K.1PL CARD-PAYMENT"))
	eq(t, "IKEA", name("GdanskIKEA GdanskPL CARD-PAYMENT"))
	eq(t, "Dom Lekow", name("Dom Lekow 01             Gdansk       POL PAYMENT"))
	eq(t, "Orlen", name("NOWY DWOR GDAORLEN STACJA NR 129PL CARD-PAYMENT"))
	eq(t, "MOL", name("MALA WIESMOL SF812 K.2PL CARD-PAYMENT"))
	eq(t, "Airbnb", name("822-307-2000AIRBNB * HMK8CEQCNRLU CARD-PAYMENT"))
	eq(t, "Salon Roza", name("SALON ROZA ZAKUP PRZY UŻYCIU KARTY W KRAJU"))
	eq(t, name("SALON ROZA ZAKUP PRZY UŻYCIU KARTY"), name("SOPOTSALON ROZAPL CARD-PAYMENT"))
	eq(t, "E.Leclerc", name("eLeclerc 02 ZAKUP PRZY UŻYCIU KARTY"))
	eq(t, "Piroman Steak House", name("PIROMAN STEAK HOUSE ZAKUP PRZY UŻYCIU KARTY W KRAJU"))
}

func TestMoneyThatOnlyMoves(t *testing.T) {
	family := NewHolders([]string{"JAN KOWALSKI", "FIRMA X JAN KOWALSKI ", "…3534"})
	if !reflect.DeepEqual(map[string]bool{"kowalski": true}, family.Surnames) {
		t.Errorf("surnames %v", family.Surnames)
	}
	c := &Categorizer{Holders: family}
	eq(t, Savings, cat(c, "", "Disney Plus ZAKUP PRZY UŻYCIU KARTY KWOTA 34,99 PRZELEW NA TWOJE CELE", -1, "", ""))
	eq(t, Transfers, cat(c, "", "UZNANIE NATYCH. TRANSAKCJA WALUT.", 4000000, "", ""))
	eq(t, Transfers, cat(c, "", "SPŁATA - PRZELEW WEWNĘTRZNY - DZIĘKUJEMY", 100000, "", ""))
	eq(t, Transfers, cat(c, "KOWALSKI JAN", "PRZELEW ŚRODKÓW", -5000, "", ""))
	eq(t, Family, cat(c, "ANNA NOWAK-KOWALSKI", "PRZELEW ŚRODKÓW BLIK P2P-WYCHODZĄCY", -5000, "", ""))
	eq(t, Loans, cat(c, "", "UG 1/2024 @ 2026-09-10 KREDYT - SPŁATA RATY", -100000, "", ""))
	// Salary from a company in "Globe House" isn't a purchase from the shop House.
	eq(t, Income, cat(c, "1/Acme Limited 2/Globe House London", "/PURP/SALA PRZELEW WALUTOWY PRZYCHODZĄCY", 900000, "", ""))
	var s *Said
	eq(t, "Acme Limited", s.Payee("1/Acme Limited 2/Globe House London", "PRZELEW").Name)
	eq(t, "HEALTH/DENTIST", cat(c, "", "GDANSKNOWAK DENTAL SP ZPL CARD-PAYMENT", -30000, "", ""))
	eq(t, "EDUCATION/UNIVERSITY", cat(c, "WYZSZA UCZELNIA X", "CZESNE TRANSFER", -90000, "", ""))
	eq(t, Other, cat(c, "EWA NOWAK", "PRZELEW NA TELEFONOD: 48500 DO: 486 MOBILE-PAYMENT-C2C-EXTERNAL", -5000, "", ""))
	eq(t, Other, cat(c, "", "COS DZIWNEGO ZAKUP PRZY UŻYCIU KARTY - INTERNET", -5000, "", ""))
	// A refund lowers spending.
	eq(t, Shopping, cat(c, "", "Allegro POS ZWROT TOWARU", 5000, "", ""))
}

func TestTownsAndBusinesses(t *testing.T) {
	eq(t, "Gdańsk", ReadBankText("", "GDANSKZABKA Z5389 K.1PL CARD-PAYMENT").Town)
	eq(t, "Gdańsk", ReadBankText("", "Dom Lekow 01             Gdansk       POL PAYMENT").Town)
	eq(t, true, IsBusiness("", "SALON ROZA ZAKUP PRZY UŻYCIU KARTY"))
	eq(t, true, IsBusiness("CENTRUM ROZA SP. Z O.O.", "PRZELEW"))
	eq(t, false, IsBusiness("EWA NOWAK", "PRZELEW ŚRODKÓW"))
	rest, town := CityIn("LIDL KRAKOW")
	eq(t, "lidl", rest)
	eq(t, "Kraków", town)
}

func day(s string) Day {
	d, _ := ParseDay(s)
	return d
}

func pay(key, date string, amount int64) Payment {
	return Payment{key, key, day(date), amount, Digital}
}

func TestRecurringMonthly(t *testing.T) {
	ps := []Payment{
		pay("netflix", "2026-08-05", -4300), pay("netflix", "2026-09-05", -4300), pay("netflix", "2026-10-06", -4300), pay("netflix", "2026-11-05", -4900),
		// Two subscriptions at one company, different amounts.
		pay("google", "2026-09-10", -899), pay("google", "2026-10-10", -899), pay("google", "2026-11-10", -899),
		pay("google", "2026-09-20", -2999), pay("google", "2026-10-20", -2999), pay("google", "2026-11-20", -2999),
		// Irregular shopping isn't recurring.
		pay("biedronka", "2026-11-01", -5000), pay("biedronka", "2026-11-03", -2300), pay("biedronka", "2026-11-10", -8000), pay("biedronka", "2026-11-11", -1500),
	}
	r := DetectRecurring(ps, day("2026-12-02"), nil)
	n := 0
	for _, x := range r {
		switch x.PayeeKey {
		case "netflix":
			eq(t, Monthly, x.Period)
			eq(t, day("2026-12-05"), x.Next)
			eq(t, true, x.PriceUp())
		case "google":
			n++
		case "biedronka":
			t.Error("biedronka is not recurring")
		}
	}
	eq(t, 2, n)
}

func TestRecurringYearlyAndStopped(t *testing.T) {
	ps := []Payment{
		pay("oc", "2024-12-10", -90000), pay("oc", "2025-12-08", -95000),
		pay("gym", "2026-03-01", -15000), pay("gym", "2026-04-01", -15000), pay("gym", "2026-05-01", -15000), pay("gym", "2026-06-01", -15000),
	}
	r := DetectRecurring(ps, day("2026-12-02"), nil)
	if len(r) != 1 || r[0].PayeeKey != "oc" || r[0].Period != Yearly {
		t.Errorf("got %+v", r)
	}
}

func TestSummary(t *testing.T) {
	m, _ := ParseMonth("2026-11")
	e := []Entry{{day("2026-11-03"), -10000, Groceries}, {day("2026-11-04"), 2000, Groceries}, {day("2026-11-05"), -50000, Transfers}, {day("2026-11-25"), 800000, Income}}
	s := Summarize(m, e, map[Category]int64{Groceries: 150000, Health: 20000}, nil, day("2026-11-30"))
	eq(t, int64(8000), s.Spent)
	eq(t, int64(800000), s.Income)
	for _, c := range s.Categories {
		switch c.Category {
		case Groceries:
			eq(t, int64(8000), c.Spent)
		case Health:
			eq(t, int64(0), c.Spent)
		}
	}
}

func TestForeignMoney(t *testing.T) {
	r := NewRates([]Exchange{{100, -100000, "GBP"}, {100, 480000, "PLN"}, {200, -100000, "GBP"}, {200, 500000, "PLN"}})
	eq(t, int64(4800), r.ToPLN(1000, "GBP", 110))
	eq(t, int64(-5000), r.ToPLN(-1000, "GBP", 190))
	eq(t, int64(4250), r.ToPLN(1000, "EUR", 110))
	eq(t, int64(77), r.ToPLN(77, "PLN", 1))
}

func ids(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestOwnTransfers(t *testing.T) {
	m := func(id, acc string, d Day, amount int64, other string, family bool) Move {
		return Move{id, acc, d, amount, "PLN", other, family}
	}
	iban := "PL61109010140000071219812874"
	check := func(want []string, got map[string]bool) {
		t.Helper()
		if g := ids(got); !reflect.DeepEqual(want, g) && !(len(want) == 0 && len(g) == 0) {
			t.Errorf("want %v, got %v", want, g)
		}
	}
	check([]string{"a", "b"}, OwnTransfers([]Move{m("a", "1", 10, -5000, "", false), m("b", "2", 10, 5000, "", false), m("c", "2", 10, 4000, "", false)}, nil))
	check(nil, OwnTransfers([]Move{m("a", "1", 10, -5000, "", false), m("b", "2", 12, 5000, "", false)}, nil))
	check([]string{"a", "b"}, OwnTransfers([]Move{m("a", "1", 10, -5000, "", true), m("b", "2", 12, 5000, "", true)}, nil))
	check(nil, OwnTransfers([]Move{m("a", "1", 10, -5000, "", false), m("b", "1", 10, 5000, "", false)}, nil))
	check([]string{"in", "me"}, OwnTransfers([]Move{m("friend", "1", 10, -5000, "", false), m("me", "1", 10, -5000, "", true), m("in", "2", 10, 5000, "", true)}, nil))
	got := OwnTransfers([]Move{m("friend", "1", 10, -5000, "", false), m("me", "1", 10, -5000, iban, false), m("in", "2", 10, 5000, "", false)}, []string{iban})
	eq(t, false, got["friend"])
	eq(t, 2, len(OwnTransfers([]Move{m("a", "1", 10, -5000, "", false), m("a2", "1", 10, -5000, "", false), m("b", "2", 10, 5000, "", false)}, nil)))
	check([]string{"a"}, OwnTransfers([]Move{m("a", "1", 10, -5000, "61 1090 1014 0000 0712 1981 2874", false)}, []string{iban}))
}

func TestCategoryTree(t *testing.T) {
	eq(t, Category("ENTERTAINMENT/BOOKS"), CategoryOf("ENTERTAINMENT/BOOKS/NOPE"))
	eq(t, Category("ENTERTAINMENT/~Board games"), OwnCategory(Entertain, "Board  games"))
	eq(t, "Board games", OwnCategory(Entertain, "Board games").Label(true))
	eq(t, Category("ENTERTAINMENT/BOOKS"), OwnCategory(Entertain, "books"))
	eq(t, false, Transfers.Spending())
	eq(t, true, Category("GROCERIES/DAIRY").In(Groceries))
	eq(t, true, Groceries.Less(EatingOut))
	eq(t, Category("ENTERTAINMENT/~Board games"), Proposed("ENTERTAINMENT/~Board games"))
	eq(t, Category(""), Proposed("NONSENSE"))
}

func TestHousehold(t *testing.T) {
	people := HouseholdPeople([]string{"JAN KOWALSKI", "ANNA KOWALSKA", "FIRMA X"}, nil)
	if len(people) != 2 || people[0].Name != "Anna" || people[1].Name != "Jan" {
		t.Errorf("got %+v", people)
	}
	eq(t, "mBank …8119 · Jan", AccountLabel("mBank", "JAN KOWALSKI", "PL0000008119", "PLN", "Jan"))
}
