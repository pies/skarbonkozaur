package registry

import (
	"strings"
	"testing"
)

func fake(t *testing.T, sent *[]string) *Registers {
	return &Registers{WhiteList: "wl", KRS: "krs", CEIDG: "ceidg", Token: "T", Get: func(u string, h map[string]string) (int, []byte, error) {
		*sent = append(*sent, u)
		switch {
		case strings.HasPrefix(u, "wl/api/search/bank-account/11114020040000310212345678"):
			return 200, []byte(`{"result":{"subjects":[{"name":"STUDNIA SMAKÓW SPÓŁKA Z OGRANICZONĄ ODPOWIEDZIALNOŚCIĄ","nip":"5780000000","krs":"0000123456","workingAddress":"STUDZIENNA 34, 82-300 ELBLĄG"}]}}`), nil
		case strings.HasPrefix(u, "wl/api/search/bank-account/33"):
			return 200, []byte(`{"result":{"subjects":[{"name":"AUTOPAY SPÓŁKA AKCYJNA","nip":"5851351185","krs":"0000320590"}]}}`), nil
		case strings.HasPrefix(u, "wl/api/search/bank-account/"):
			return 200, []byte(`{"result":{"subjects":[{"name":"JAN NOWAK FRYZJER","nip":"5780000001","workingAddress":"DŁUGA 1, 82-300 ELBLĄG"}]}}`), nil
		case strings.HasPrefix(u, "krs/api/krs/OdpisAktualny/0000123456?rejestr=P"):
			return 200, []byte(`{"odpis":{"dane":{"dzial3":{"przedmiotDzialalnosci":{"przedmiotPrzewazajacejDzialalnosci":[{"opis":"RESTAURACJE I INNE STAŁE PLACÓWKI GASTRONOMICZNE","kodDzial":"56","kodKlasa":"10","kodPodklasa":"A"}]}}}}}`), nil
		case strings.HasPrefix(u, "ceidg/firma?nip=5780000001"), strings.HasPrefix(u, "ceidg/firma?ids=X1"):
			if h["Authorization"] != "Bearer T" {
				return 401, nil, nil
			}
			return 200, []byte(`{"firma":[{"rokPkd":"2007","pkdGlowny":{"kod":"9602Z","nazwa":"Fryzjerstwo i pozostałe zabiegi kosmetyczne"}}]}`), nil
		case strings.HasPrefix(u, "ceidg/firmy?"):
			return 200, []byte(`{"firmy":[{"id":"X1","nazwa":"Salon Róża Anna Kowalska","status":"AKTYWNY","adresDzialalnosci":{"miasto":"Elbląg"}},
				{"id":"X2","nazwa":"Kowalska Usługi","status":"AKTYWNY","adresDzialalnosci":{"miasto":"Elbląg"}}]}`), nil
		}
		t.Errorf("unexpected %s", u)
		return 404, nil, nil
	}}
}

func TestRegisters(t *testing.T) {
	var sent []string
	r := fake(t, &sent)
	f, err := r.ByAccount("PL 11 1140 2004 0000 3102 1234 5678")
	if err != nil || f == nil || f.Register != "KRS" || f.Category() != "EATING_OUT/RESTAURANTS" || f.Town != "ELBLĄG" {
		t.Fatalf("%+v %v", f, err)
	}
	// A sole trader: what it does is in CEIDG.
	f, err = r.ByAccount("22 1140 2004 0000 3102 1234 5678")
	if err != nil || f == nil || f.Register != "CEIDG" || f.Category() != "PERSONAL_CARE/HAIR" {
		t.Fatalf("%+v %v", f, err)
	}
	// By the name a card terminal gives: only one has every word.
	f, err = r.ByName("SALON ROZA", "Elbląg")
	if err != nil || f == nil || f.Name != "Salon Róża Anna Kowalska" || f.Category() != "PERSONAL_CARE/HAIR" {
		t.Fatalf("%+v %v", f, err)
	}
	// A payment operator's account says nothing about the shop.
	if f, err := r.ByAccount("33 1140 2004 0000 3102 1234 5678"); f != nil || err != nil {
		t.Errorf("operator: %+v %v", f, err)
	}
	// Not an account number: nothing is asked.
	n := len(sent)
	if f, _ := r.ByAccount("486*****151"); f != nil || len(sent) != n {
		t.Error("asked about a phone number")
	}
	r.Token = "wrong"
	if _, err := r.ByAccount("22 1140 2004 0000 3102 1234 5678"); err != ErrToken {
		t.Errorf("bad token: %v", err)
	}
}

func TestPKD(t *testing.T) {
	for code, want := range map[string]string{"56.10.A": "EATING_OUT/RESTAURANTS", "5621Z": "EATING_OUT", "4773Z": "HEALTH/MEDICINE",
		"8623Z": "HEALTH/DENTIST", "4690Z": "", "56.11.Z|2025": "EATING_OUT", "47.73.Z|2025": ""} {
		c, year, _ := strings.Cut(code, "|")
		if got := PKDCategory(c, year); string(got) != want {
			t.Errorf("%s: %q, want %q", code, got, want)
		}
	}
}
