package budget

import (
	"encoding/json"
	"strings"
	"testing"

	"skarbonkozaur/internal/places"
)

const shops = `mBank S.A. Bankowość Detaliczna;
#Numer rachunku;
11 1140 2004 0000 3102 1234 5678;

#Data operacji;#Opis operacji;#Rachunek;#Kategoria;#Kwota;
2026-11-28;"ZAKUP PRZY UŻYCIU KARTY ROZA 12 /KRAKOW";"eKonto";"";-45,67 PLN;
2026-11-27;"ZAKUP PRZY UŻYCIU KARTY XQZ STUDIO /KRAKOW";"eKonto";"";-120,00 PLN;
2026-11-24;"PRZELEW NA TELEFON DO: 486*****151 MOBILE-PAYMENT-C2C";"eKonto";"";-5,00 PLN;
`

func fakeMap(t *testing.T) *places.Index {
	ix, err := places.Read(strings.NewReader("B\t50.07\t19.95\tKwiaciarnia Róża\tshop=florist\tKraków\nT\t50.06\t19.94\tKraków\n"))
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

// searchingBrain searches the web and answers about each thing by its name.
type searchingBrain struct{ sent []string }

func (f *searchingBrain) Research(system, user string, searches int) (string, error) {
	f.sent = append(f.sent, user)
	var out []string
	for _, line := range strings.Split(user, "\n") {
		if strings.Contains(line, "xqz") {
			out = append(out, strings.SplitN(line, ".", 2)[0]+": XQZ Studio — salon stylizacji paznokci w Krakowie")
		}
	}
	return "Oto co znalazłem:\n" + strings.Join(out, "\n"), nil
}

func (f *searchingBrain) Answer(system, user string, _ map[string]any) (string, error) {
	f.sent = append(f.sent, user)
	var in struct {
		Things []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
			Web  string `json:"found_on_the_web"`
		} `json:"things"`
	}
	json.Unmarshal([]byte(user), &in)
	type idea struct {
		ID      int      `json:"id"`
		Name    string   `json:"name"`
		What    string   `json:"what"`
		Options []string `json:"options"`
		Sure    bool     `json:"sure"`
	}
	var out struct {
		Things []idea `json:"things"`
	}
	for _, t := range in.Things {
		if strings.Contains(t.Web, "paznokci") {
			out.Things = append(out.Things, idea{t.ID, "XQZ Studio", "salon paznokci", []string{"PERSONAL_CARE/~Paznokcie"}, true})
		}
	}
	data, _ := json.Marshal(out)
	return string(data), nil
}

func TestRecognise(t *testing.T) {
	b, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	b.Places = fakeMap(t)
	if _, _, _, err := b.ImportCSV([]byte(shops)); err != nil {
		t.Fatal(err)
	}
	if b.HomeTown() == "" {
		t.Error("no home town from the payments")
	}
	// Without Claude: the map alone knows the florist.
	if n, err := b.Recognise(); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	rows, _ := b.Rows(Filter{Query: "roza"})
	if len(rows) != 1 || rows[0].Category != "GIFTS/FLOWERS" || !rows[0].Sure {
		t.Fatalf("%+v", rows)
	}

	// With Claude: it searches the web, and makes a new category it is sure of.
	f := &searchingBrain{}
	b.Brain = f
	if n, err := b.Recognise(); n < 1 || err != nil {
		t.Fatal(n, err)
	}
	rows, _ = b.Rows(Filter{Query: "xqz"})
	if len(rows) != 1 || rows[0].Category != "PERSONAL_CARE/~Paznokcie" || !rows[0].Sure {
		t.Fatalf("%+v", rows)
	}
	u, _ := b.Unsorted()
	for _, x := range u {
		if !x.Person {
			t.Errorf("a business is still to sort out: %+v", x)
		}
	}
	for _, s := range f.sent {
		if strings.Contains(s, "486") || strings.Contains(s, "45,67") || strings.Contains(s, "1140") {
			t.Errorf("sent a person, an amount or an account: %s", s)
		}
	}
	if len(f.sent) == 0 || !strings.Contains(strings.Join(f.sent, ""), "found_on_the_web") {
		t.Error("the web search wasn't passed on")
	}
}
