package receipt

import (
	"strings"
	"testing"
	"time"
)

func TestMailShop(t *testing.T) {
	for _, c := range [][3]string{
		{"Uber Receipts", "noreply@uber.com", "Uber"},
		{"", "info@service.zalando.pl", "Zalando"},
		{"no-reply", "info@service.zalando.pl", "Zalando"},
		{"Pyszne.pl", "noreply@pyszne.pl", "Pyszne.pl"},
		{"IKEA | Obsługa Klienta", "noreply@ikea.com", "IKEA"},
		{"", "no_reply@email.apple.com", "Apple"},
		{"Księgarnia internetowa matras.pl", "sklep@matras.pl", "matras.pl"},
		{"British Shop in Warsaw", "info@britishshop.pl", "British Shop in Warsaw"},
		{"Sklep Modelarski Agtom", "agtom@agtom.eu", "Modelarski Agtom"},
		{"Sprzedaz net-s.pl", "sklep@net-s.pl", "net-s.pl"},
	} {
		eq(t, c[2], MailShop(c[0], c[1]))
	}
}

func TestBanksAndServices(t *testing.T) {
	for _, a := range []string{"kontakt@mbank.pl", "info@powiadomienia.pkobp.pl"} {
		eq(t, true, IsBank(a))
	}
	for _, a := range []string{"service@paypal.com", "noreply@payu.com", "info@paynow.pl"} {
		eq(t, true, IsService(a))
	}
	for _, a := range []string{"info@service.zalando.pl", "noreply@booking.com", "mbank@example.com"} {
		eq(t, false, IsBank(a) || IsService(a) || IsSkipped(a))
	}
	eq(t, true, IsSkipped("x@allegromail.pl"))
	raw := "From: mBank <kontakt@mbank.pl>\r\nSubject: Potwierdzenie transakcji\r\nDate: Tue, 1 Dec 2026 21:15:00 +0100\r\n\r\nKwota: 99,00 PLN\r\n"
	_, ok, _ := ReadMail([]byte(raw), "x", time.UTC)
	eq(t, false, ok)
}

func TestPurchaseSubjects(t *testing.T) {
	for s, want := range map[string]bool{"Potwierdzenie zamówienia nr 12345": true, "Your receipt from Apple.": true, "Twój paragon": true,
		"Zwrot za zamówienie 12345": false, "Newsletter: nowości tygodnia": false, "": false} {
		eq(t, want, LooksLikePurchase(s))
	}
}

func TestPaidShop(t *testing.T) {
	eq(t, "yes.pl", PaidShop("Sprawdź status swojej płatności (4965920789)",
		[]string{"Witaj,", "zarejestrowaliśmy rozpoczęcie płatności dla YES BIŻUTERIA SPÓŁKA AKCYJNA (https://yes.pl).", "https://poland.payu.com"}))
	eq(t, "publio.pl", PaidShop("", []string{"We have registered your payment for AGORA KSIĄŻKA I MUZYKA SPÓŁKA Z OGRANICZONĄ ODPOWIEDZIALNOŚCIĄ (https://www.publio.pl/)."}))
	eq(t, "tdruk.pl", PaidShop("Status płatności PTE3-L9G-B5S-7M7", []string{"Odbiorca:", "tdruk.pl (https://tdruk.pl/)"}))
	eq(t, "britishshop.pl", PaidShop("Przekazaliśmy Twoją płatność dla https://britishshop.pl", []string{"Odbiorca:", "FISH AND CHIPS SPÓŁKA Z OGRANICZONĄ ODPOWIEDZIALNOŚCIĄ"}))
	eq(t, "Energa - Obrót", PaidShop("Potwierdzenie przekazania pieniędzy do Energa24", []string{"Odbiorca: Autopay S.A.", "Odbiorca: ENERGA - OBRÓT SPÓŁKA AKCYJNA"}))
	eq(t, "TVN", PaidShop("Nowa transakcja płatnicza (P24-A2Y-Z5H-M7J)", []string{"Odbiorca wpłaty: TVN spółka akcyjna sp. j. PO no. 4700404873 TVN"}))
	eq(t, "CDA", PaidShop("Nowa transakcja płatnicza TR-55W-YM7NH9X", []string{"Opis zamówienia w CDA S.A. : CDA TV Start + CDA Premium na 30 dni"}))
	eq(t, "", PaidShop("Your payment's waiting", []string{"Hello"}))
}

func TestPayCode(t *testing.T) {
	for d, want := range map[string]string{
		"/OPT/X/////P24-J0Z-Q8D-Q7Z PRZELEW WEWNĘTRZNY WYCHODZĄCY":          "P24-J0Z-Q8D-Q7Z",
		"/OPT/X/////TR-55W-YM7NH9X PRZELEW":                                 "TR-55W-YM7NH9X",
		"/OPT/X///// TDRUK.PL PAYNOW_PTE3-L9G-B5S-7M7 - ZAMÓWIENIE: 230166": "PTE3-L9G-B5S-7M7",
		"/OPT/X///// BPID:AQMGM4MFF5 PRZELEW":                               "AQMGM4MFF5",
		"/OPT/X///// PAYU XX4965920789XX 1526873/2025/12/04":                "4965920789",
		"STEAMGAMES.COM 4259522 ZAKUP PRZY UŻYCIU KARTY":                    "",
	} {
		eq(t, want, PayCode(d))
	}
}

func TestMailAgain(t *testing.T) {
	text := "Status płatności PA3H-JRS-CR6-4DY\nPaynow <info@paynow.pl>\n\nOdbiorca:\nagtom.eu (https://www.agtom.eu)\nKwota: 589,00 PLN"
	shop, total, ok := MailAgain(text)
	eq(t, []any{"agtom.eu", int64(58900), true}, []any{shop, total, ok})
	eq(t, true, FromService(text))
	shop, total, ok = MailAgain("Zamówienie\n\"YES.pl\" <powiadomienia@yes.pl>\n\nRazem do zapłaty (z VAT)\n2 515,50 PLN\nKoszt dostawy\n9,00 PLN")
	eq(t, []any{"YES.pl", int64(251550), true}, []any{shop, total, ok})
}

func total(t *testing.T, rows ...string) int64 {
	t.Helper()
	v, ok := MailTotal(rows)
	if !ok {
		return -1
	}
	return v
}

func TestMailTotal(t *testing.T) {
	eq(t, int64(-1), total(t, "Twoje zamówienie", "YES Biżuteria S.A., KRS: 0000743417, Kapitał zakładowy: 4 579 480,00 zł."))
	eq(t, int64(3520), total(t, "Zapłacono 35,20 zł", "Kapitał zakładowy i wpłacony: 10 409 967,60 PLN"))
	eq(t, int64(15948), total(t, "Sukienka 129,99 zł", "Buty 19,99 zł", "Suma częściowa 149,98 zł", "Dostawa 9,50 zł", "VAT 29,82 zł", "Do zapłaty 159,48 zł"))
	eq(t, int64(4250), total(t, "Pizza 38,00 zł", "Total", "PLN 42.50", "Thanks!"))
	eq(t, int64(2300), total(t, "Taxi total 23,00 zł"))
	eq(t, int64(123456), total(t, "Razem: 1 234,56 PLN"))
	eq(t, int64(1999), total(t, "Subskrypcja Premium", "19,99 zł / miesiąc"))
	eq(t, int64(-1), total(t, "Produkt A 10,00 zł", "Produkt B 20,00 zł"))
	eq(t, int64(-1), total(t, "Total 12.99 USD"))
	eq(t, int64(-1), total(t, "Zamówienie 2026.12.03"))
}

func TestReadMail(t *testing.T) {
	raw := strings.ReplaceAll(`From: "Zalando" <info@service.zalando.pl>
To: someone@example.com
Subject: =?UTF-8?Q?Potwierdzenie_zam=C3=B3wienia?=
Date: Tue, 1 Dec 2026 21:15:00 +0100
Message-ID: <abc@zalando>
MIME-Version: 1.0
Content-Type: multipart/alternative; boundary="b"

--b
Content-Type: text/plain; charset=UTF-8

Do zapłaty 1 zł
--b
Content-Type: text/html; charset=UTF-8
Content-Transfer-Encoding: quoted-printable

<html><head><style>td { color: red }</style></head><body><table>
<tr><td>Sukienka</td><td>129,99&nbsp;z=C5=82</td></tr>
<tr><td>Do zap=C5=82aty</td><td>139,49 z=C5=82</td></tr>
</table></body></html>
--b--
`, "\n", "\r\n")
	warsaw, _ := time.LoadLocation("Europe/Warsaw")
	r, ok, err := ReadMail([]byte(raw), "x", warsaw)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	eq(t, "Zalando", r.Shop)
	eq(t, int64(13949), r.Total)
	eq(t, "2026-12-01", r.Day.String())
	eq(t, true, strings.HasPrefix(r.ID, "mail:"))
	eq(t, true, strings.Contains(r.Text, "Potwierdzenie zamówienia"))
	eq(t, false, strings.Contains(r.Text, "color"))
}
