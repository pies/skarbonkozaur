package budget

import (
	"strings"
	"testing"

	"skarbonkozaur/internal/receipt"
)

type fakeBrain struct{ asked []string }

func (f *fakeBrain) Answer(system, user string, _ map[string]any) (string, error) {
	f.asked = append(f.asked, user)
	switch {
	case strings.Contains(user, "name_these"):
		return `{"names":[{"id":"0","name":"Konto główne"}]}`, nil
	case strings.Contains(user, "Xyzzy"):
		return `{"things":[{"id":0,"name":"Xyzzy","what":"klej","options":["HOUSEHOLD/DIY"],"sure":true}]}`, nil
	}
	return `{"things":[{"id":0,"name":"Marek Kowalczyk","what":"sklep z narzędziami","options":["HOUSEHOLD/DIY"],"sure":true}]}`, nil
}

func TestClaude(t *testing.T) {
	b, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := b.ImportCSV([]byte(mbank)); err != nil {
		t.Fatal(err)
	}
	f := &fakeBrain{}
	b.Brain = f
	so, _ := b.SortOut()
	u := so.ToSort[0]
	if u.Name != "Kowalczyk Marek" {
		t.Fatalf("%+v", u)
	}
	i, err := b.AskPayee(u)
	if err != nil || i.What != "sklep z narzędziami" {
		t.Fatal(i, err)
	}
	rows, _ := b.Rows(Filter{PayeeKey: u.Key})
	for _, r := range rows {
		if r.Category != "HOUSEHOLD/DIY" || !r.Sure {
			t.Errorf("not sorted by the idea: %+v", r.Payment)
		}
	}
	// A product nothing places.
	if _, _, err := b.SaveReceipt("Biedronka", day("2026-11-28"), 3000, []receipt.Line{{Name: "Xyzzy 12", Amount: 3000}}, "", "photo:2", ""); err != nil {
		t.Fatal(err)
	}
	if n, err := b.AskClaude(1); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	rs, _ := b.Receipts()
	if it := rs[0].Items[0]; it.Category != "HOUSEHOLD/DIY" || !it.Sure {
		t.Errorf("item %+v", it)
	}
	// Asked once only.
	if n, _ := b.AskClaude(1); n != 0 {
		t.Error("asked again")
	}
	if n, err := b.NameAccounts(); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	a, _ := b.Accounts()
	if a[0].Label != "Konto główne" {
		t.Errorf("label %q", a[0].Label)
	}
	if n, _ := b.NameAccounts(); n != 0 {
		t.Error("named again")
	}
	for _, sent := range f.asked {
		if strings.Contains(sent, "4567") || strings.Contains(sent, "1140 2004") {
			t.Errorf("sent amounts or account numbers: %s", sent)
		}
	}
}

func TestInsights(t *testing.T) {
	b, _ := OpenMemory()
	if _, _, _, err := b.ImportCSV([]byte(mbank)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.SaveReceipt("Biedronka", day("2026-11-28"), 4567, []receipt.Line{{Name: "Płyn do naczyń Ludwik", Amount: 567}, {Name: "Mleko UHT", Amount: 4000}}, "", "photo:1", ""); err != nil {
		t.Fatal(err)
	}
	v, err := b.Insights(InsightQuery{Period: PeriodYear, Group: GroupCategory, Day: day("2026-11-05")})
	if err != nil {
		t.Fatal(err)
	}
	if v.Total != 4567+5000+500 || len(v.Bars) != 12 || v.Bars[10].Spent != v.Total || v.PerMonth != v.Total {
		t.Errorf("year %+v", v)
	}
	got := map[string]int64{}
	for _, r := range v.Ranks {
		got[r.Label] = r.Amount
	}
	if got["Dom"] != 567 || got["Zakupy spożywcze"] != 4000 {
		t.Errorf("ranks %v", got)
	}
	v, _ = b.Insights(InsightQuery{Period: PeriodMonth, Group: GroupSeller, Day: day("2026-11-05")})
	if len(v.Bars) != 30 || v.Ranks[0].Label != "Kowalczyk Marek" || v.Ranks[0].Filter.Month != "2026-11" {
		t.Errorf("sellers %+v", v.Ranks)
	}
	v, _ = b.Insights(InsightQuery{Period: PeriodDay, Group: GroupAccount, Day: day("2026-11-28")})
	if v.Total != 4567 || len(v.Bars) != 0 || len(v.Ranks) != 1 {
		t.Errorf("day %+v", v)
	}
	views, chosen := b.InsightViews()
	views = append(views, InsightQuery{Name: "Mój", Period: PeriodDay, Group: GroupAccount})
	if err := b.SaveInsightViews(views, len(views)-1); err != nil {
		t.Fatal(err)
	}
	again, at := b.InsightViews()
	if chosen != 0 || at != 2 || again[2].Name != "Mój" {
		t.Errorf("views %v %d", again, at)
	}
}
