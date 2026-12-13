package bank

import (
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"

	"skarbonkozaur/internal/logic"
)

func TestCSVMbank(t *testing.T) {
	text := strings.Join([]string{
		"mBank S.A. Bankowość Detaliczna;", "#Klient;", "JAN KOWALSKI;", "#Za okres:;", "01.11.2026;30.11.2026;", "#Numer rachunku;",
		"11 1140 2004 0000 3102 1234 5678;", "",
		"#Data operacji;#Opis operacji;#Rachunek;#Kategoria;#Kwota;",
		`2026-11-28;"ZAKUP PRZY UŻYCIU KARTY BIEDRONKA 1234 /WARSZAWA";"eKonto 1111 ... 5678";"Żywność i chemia domowa";-45,67 PLN;`,
		`2026-11-27;"NETFLIX.COM  /AMSTERDAM";"eKonto 1111 ... 5678";"Multimedia, książki i prasa";-43,00 PLN;`,
		`2026-11-25;"PRZELEW PRZYCHODZĄCY ACME WYNAGRODZENIE";"eKonto 1111 ... 5678";"Wpływy";8 500,00 PLN;`,
	}, "\n")
	f, err := ParseCSV(text)
	if err != nil {
		t.Fatal(err)
	}
	if f.Bank != "mBank" || f.Account != "11114020040000310212345678" || len(f.Payments) != 3 {
		t.Fatalf("got %+v", f)
	}
	p := f.Payments[0]
	d, _ := logic.ParseDay("2026-11-28")
	if p.Day != d || p.Amount != -4567 || p.Currency != "PLN" || p.BankCategory != "Żywność i chemia domowa" || f.Payments[2].Amount != 850000 {
		t.Errorf("got %+v", f.Payments)
	}
}

func TestCSVPko(t *testing.T) {
	text := `"Data operacji","Data waluty","Typ transakcji","Kwota","Waluta","Saldo po transakcji","Opis transakcji","","","",""
"2026-11-28","2026-11-28","Płatność kartą","-45.67","PLN","+1234.56","Tytuł: 00000012345678","Lokalizacja: Adres: LIDL SKLEP 1234 Miasto: WARSZAWA Kraj: POLSKA","Data wykonania operacji: 2026-11-27","Oryginalna kwota operacji: 45.67 PLN","Numer karty: 425125******1234"
"2026-11-26","2026-11-26","Przelew na konto","-150.00","PLN","+1280.23","Rachunek odbiorcy: 12 3456 7890 1234 5678 9012 3456","Nazwa odbiorcy: TAURON SPRZEDAZ","Tytuł: Faktura 123/2026","",""`
	f, err := ParseCSV(text)
	if err != nil {
		t.Fatal(err)
	}
	if f.Bank != "PKO BP" || len(f.Payments) != 2 || f.Payments[0].Amount != -4567 {
		t.Fatalf("got %+v", f)
	}
	var s *logic.Said
	if n := s.Payee(f.Payments[0].Counterparty, f.Payments[0].Description).Name; n != "Lidl" {
		t.Errorf("first: %s", n)
	}
	if n := s.Payee(f.Payments[1].Counterparty, f.Payments[1].Description).Name; n != "Tauron" {
		t.Errorf("second: %s", n)
	}
}

func TestCSVWindows1250(t *testing.T) {
	b, _ := charmap.Windows1250.NewEncoder().Bytes([]byte("#Data operacji;#Opis operacji;#Kwota;\n2026-11-28;ŻABKA Z1234;-5,99 PLN;\n"))
	f, err := ParseCSV(DecodeCSV(b))
	if err != nil || f.Payments[0].Description != "ŻABKA Z1234" {
		t.Errorf("got %+v %v", f, err)
	}
}

func TestTransactions(t *testing.T) {
	raw := `{"transactions":[
	 {"status":"BOOK","transaction_amount":{"amount":"12.50","currency":"PLN"},"credit_debit_indicator":"DBIT","booking_date":"2026-12-01",
	  "creditor":{"name":"SKLEP"},"debtor":{"name":"JAN KOWALSKI"},"creditor_account":{"iban":"PL1234"},"remittance_information":["Zakup",null],
	  "entry_reference":"r1","merchant_category_code":"5411"},
	 {"status":"RJCT","transaction_amount":{"amount":"1","currency":"PLN"},"credit_debit_indicator":"CRDT","booking_date":"2026-12-01"}
	],"continuation_key":"next"}`
	ps, next, err := ParseTransactions([]byte(raw))
	if err != nil || next != "next" || len(ps) != 1 {
		t.Fatalf("%v %q %+v", err, next, ps)
	}
	p := ps[0]
	if p.Amount != -1250 || p.Counterparty != "SKLEP" || p.OwnParty != "JAN KOWALSKI" || p.OtherAccount != "PL1234" || p.Description != "Zakup" || p.MCC != "5411" {
		t.Errorf("got %+v", p)
	}
}

func TestAppID(t *testing.T) {
	if id := AppIDIn("/home/x/Downloads/3F2504E0-4F89-11D3-9A0C-0305E82C3301.pem"); id != "3f2504e0-4f89-11d3-9a0c-0305e82c3301" {
		t.Error(id)
	}
}
