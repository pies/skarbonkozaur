package budget

import (
	"testing"

	"skarbonkozaur/internal/logic"
)

const mbank = `mBank S.A. Bankowość Detaliczna;
#Numer rachunku;
11 1140 2004 0000 3102 1234 5678;

#Data operacji;#Opis operacji;#Rachunek;#Kategoria;#Kwota;
2026-11-28;"ZAKUP PRZY UŻYCIU KARTY BIEDRONKA 1234 /WARSZAWA";"eKonto";"Żywność i chemia domowa";-45,67 PLN;
2026-11-27;"ZAKUP PRZY UŻYCIU KARTY KOWALCZYK MAREK 12 /GDANSK";"eKonto";"";-20,00 PLN;
2026-11-26;"ZAKUP PRZY UŻYCIU KARTY KOWALCZYK MAREK 12 /GDANSK";"eKonto";"";-30,00 PLN;
2026-11-25;"PRZELEW PRZYCHODZĄCY ACME WYNAGRODZENIE";"eKonto";"Wpływy";8 500,00 PLN;
2026-11-24;"PRZELEW NA TELEFON DO: 486*****151 MOBILE-PAYMENT-C2C";"eKonto";"";-5,00 PLN;
`

func TestImportSortAndLearn(t *testing.T) {
	b, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	bankName, added, total, err := b.ImportCSV([]byte(mbank))
	if err != nil || bankName != "mBank" || added != 5 || total != 5 {
		t.Fatalf("%s %d %d %v", bankName, added, total, err)
	}
	// The same file again adds nothing.
	if _, added, _, _ := b.ImportCSV([]byte(mbank)); added != 0 {
		t.Errorf("again: %d", added)
	}
	m, err := b.Month("2026-11", "")
	if err != nil {
		t.Fatal(err)
	}
	if m.Income != 850000 || m.Spent != 4567+5000+500 {
		t.Errorf("month %+v", m)
	}
	so, err := b.SortOut()
	if err != nil {
		t.Fatal(err)
	}
	if len(so.ToSort) != 2 || so.ToSort[0].Name != "Kowalczyk Marek" || so.ToSort[0].Count != 2 {
		t.Fatalf("sort out %+v", so.ToSort)
	}
	// Sorting one payment for its payee sorts the other one too.
	if _, err := b.SetCategory(so.ToSort[0].First, "HOUSEHOLD/DIY", true); err != nil {
		t.Fatal(err)
	}
	rows, _ := b.Rows(Filter{PayeeKey: so.ToSort[0].Key})
	for _, r := range rows {
		if r.Category != "HOUSEHOLD/DIY" || !r.Sure {
			t.Errorf("row %+v", r)
		}
	}
	// Put aside: out of the list, in its own place.
	phone := so.ToSort[1]
	if err := b.SetIgnored(phone.Key, phone.First, phone.Name, true); err != nil {
		t.Fatal(err)
	}
	so, _ = b.SortOut()
	if len(so.ToSort) != 0 || len(so.Ignored) != 1 {
		t.Errorf("after ignoring %+v", so)
	}
	// A real name for a payee.
	if _, err := b.SetPayeeName(phone.Key, phone.Name, "Action"); err != nil {
		t.Fatal(err)
	}
	rows, _ = b.Rows(Filter{PayeeKey: "m:action"})
	if len(rows) != 1 || rows[0].Payee != "Action" {
		t.Errorf("named %+v", rows)
	}
	if err := b.SetBudget(logic.Groceries, 100000); err != nil {
		t.Fatal(err)
	}
	m, _ = b.Month("2026-11", "")
	if !m.HasBudget || m.BudgetLeft != 100000-4567 {
		t.Errorf("budget %+v", m)
	}
	if err := b.Resort(true); err != nil {
		t.Fatal(err)
	}
}
