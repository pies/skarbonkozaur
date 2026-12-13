package receipt

import (
	"reflect"
	"strings"
	"testing"

	"skarbonkozaur/internal/logic"
)

func TestRowsFromColumns(t *testing.T) {
	got := Rows([]Box{{"MLEKO UHT 3,2% 1L", 10, 100, 300, 120}, {"CHLEB ZYTNI", 10, 130, 200, 150},
		{"2 x3,49  6,98C", 400, 103, 600, 123}, {"4,99C", 500, 131, 600, 151}})
	want := []string{"MLEKO UHT 3,2% 1L  2 x3,49  6,98C", "CHLEB ZYTNI  4,99C"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
}

func lines(s string) []string {
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		out = append(out, strings.TrimSpace(l))
	}
	return out
}

func TestBiedronka(t *testing.T) {
	r := Parse(lines(`
JERONIMO MARTINS POLSKA S.A.
BIEDRONKA 1234
ul. Prosta 1, 00-001 Warszawa
NIP 779-10-11-327
2026-11-28    nr wydr. 123456
PARAGON FISKALNY
MLEKO UHT 3,2% 1L  C  2 x3,49  6,98C
POMIDOR MALINOWY LUZ  C  0,512 x 12,99  6,65C
Rabat  -1,00
CHLEB ZYTNI 500G
1 x4,99  4,99C
CZEKOLADA WEDEL  A  1 x5,49  5,49A
SPRZEDAŻ OPODATK. A  5,49
PTU A 23,00%  1,03
SUMA PTU  1,49
SUMA PLN  23,11
Karta płatnicza  23,11`))
	if r.Shop != "Biedronka" || r.Day != logic.DayOf(mustDate("2026-11-28")) || r.Total != 2311 || r.Missing() != 0 {
		t.Fatalf("%+v", r)
	}
	var names []string
	var amounts []int64
	for _, l := range r.Lines {
		names, amounts = append(names, l.Name), append(amounts, l.Amount)
	}
	if !reflect.DeepEqual(names, []string{"MLEKO UHT 3,2% 1L", "POMIDOR MALINOWY LUZ", "CHLEB ZYTNI 500G", "CZEKOLADA WEDEL"}) ||
		!reflect.DeepEqual(amounts, []int64{698, 565, 499, 549}) {
		t.Errorf("%q %v", names, amounts)
	}
}

func TestLidl(t *testing.T) {
	r := Parse(lines(`
Lidl sp. z o.o. sp.k.
ul. Poznańska 48, Jankowice
PARAGON FISKALNY
Mleko 3,2% 1l  1 * 3,49  3,49 C
Banany luz  0,846 * 5,99  5,07 C
Ser Gouda plastry  2 * 6,99  13,98 C
Lidl Plus kupon  -2,00
Woda niegaz. 1,5l  6 * 1,29  7,74 A
SUMA PLN  28,28
29.11.2026 18:04`))
	if r.Shop != "Lidl" || r.Day != logic.DayOf(mustDate("2026-11-29")) || len(r.Lines) != 4 || r.Lines[2].Amount != 1198 || r.Missing() != 0 {
		t.Errorf("%+v", r)
	}
}
