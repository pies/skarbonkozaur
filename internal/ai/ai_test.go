package ai

import (
	"strings"
	"testing"

	"skarbonkozaur/internal/logic"
)

type fake struct {
	answer       string
	system, user string
}

func (f *fake) Answer(system, user string, _ map[string]any) (string, error) {
	f.system, f.user = system, user
	return f.answer, nil
}

func TestAsk(t *testing.T) {
	f := &fake{answer: `{"things":[{"id":1,"name":"Kajzerka pszenna 65 g","what":"bułka","options":["GROCERIES/BAKERY","NOPE","ENTERTAINMENT/~Gry planszowe"],"sure":true},{"id":0,"name":"","what":"","options":[],"sure":true},{"id":7,"name":"x","what":"","options":[],"sure":false}]}`}
	ideas, err := Ask(f, []Unknown{{Kind: "business", Name: "ABC"}, {Kind: "product", Name: "KajzPszen65g", Where: "Lidl"}},
		[]Example{{"Mleko", "GROCERIES/DAIRY"}}, logic.BuiltIn())
	if err != nil {
		t.Fatal(err)
	}
	if len(ideas) != 2 || ideas[0] == nil || ideas[0].Sure || ideas[1].Name != "Kajzerka pszenna 65 g" || !ideas[1].Sure {
		t.Fatalf("%+v %+v", ideas[0], ideas[1])
	}
	if len(ideas[1].Options) != 2 || ideas[1].Options[0] != "GROCERIES/BAKERY" || !ideas[1].Options[1].Own() {
		t.Errorf("options %v", ideas[1].Options)
	}
	if !strings.Contains(f.user, `"where":"Lidl"`) || !strings.Contains(f.system, "GROCERIES/DAIRY:") {
		t.Errorf("sent %s", f.user)
	}
}

func TestNameAccounts(t *testing.T) {
	f := &fake{answer: `{"names":[{"id":"0","name":"Konto główne"},{"id":"1","name":"Karta kredytowa do zakupów w internecie"},{"id":"9","name":"x"}]}`}
	n, err := NameAccounts(f, []string{"0", "1"}, []AccountFacts{{ID: "0"}, {ID: "1"}})
	if err != nil {
		t.Fatal(err)
	}
	if n["0"] != "Konto główne" || n["1"] != "Karta kredytowa do" || len(n) != 2 {
		t.Errorf("%v", n)
	}
}
