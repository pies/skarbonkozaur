package budget

import (
	"strings"
	"testing"

	"skarbonkozaur/internal/logic"
	"skarbonkozaur/internal/receipt"
)

func day(s string) logic.Day {
	d, _ := logic.ParseDay(s)
	return d
}

func TestReceiptSplitsItsPayment(t *testing.T) {
	b, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := b.ImportCSV([]byte(mbank)); err != nil {
		t.Fatal(err)
	}
	lines := []receipt.Line{{Name: "Mleko UHT 3,2% 1l", Amount: 1000}, {Name: "Płyn do naczyń Ludwik", Amount: 567}, {Name: "Xyzzy 12", Amount: 3000}}
	id, added, err := b.SaveReceipt("Biedronka", day("2026-11-28"), 4567, lines, "", "photo:1", "")
	if err != nil || !added {
		t.Fatal(added, err)
	}
	if _, added, _ := b.SaveReceipt("Biedronka", day("2026-11-28"), 4567, lines, "", "photo:1", ""); added {
		t.Error("saved twice")
	}
	r, err := b.Receipt(id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Payment == "" {
		t.Fatal("not matched to its payment")
	}
	if r.Items[0].Category != "GROCERIES/DAIRY" || r.Items[1].Category != "HOUSEHOLD/CLEANING" || r.Items[2].Sure {
		t.Errorf("items %+v", r.Items)
	}
	m, err := b.Month("2026-11", "")
	if err != nil {
		t.Fatal(err)
	}
	if m.Spent != 4567+5000+500 {
		t.Errorf("spent %d", m.Spent)
	}
	spent := map[string]int64{}
	for _, c := range m.Categories {
		spent[c.Cat.ID] = c.Spent
	}
	if spent["HOUSEHOLD"] != 567 || spent["GROCERIES"] != 4000 {
		t.Errorf("categories %v", spent)
	}
	// Taught once, every line with those words goes there.
	if err := b.SetItemCategory(r.Items[2].ID, "HOUSEHOLD/DIY"); err != nil {
		t.Fatal(err)
	}
	r, _ = b.Receipt(id)
	if r.Items[2].Category != "HOUSEHOLD/DIY" || !r.Items[2].Sure {
		t.Errorf("taught %+v", r.Items[2])
	}
	if err := b.DeleteReceipt(id); err != nil {
		t.Fatal(err)
	}
}

func TestFetchShopReceipts(t *testing.T) {
	b, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	b.ShopSender = func(method, url string, headers map[string]string, body string) (int, string, error) {
		calls++
		switch {
		case strings.HasSuffix(url, "/login"):
			return 200, `{"SessionId":"S-1"}`, nil
		case strings.Contains(url, "receipts/R1"):
			return 200, `{"DateTime":"2026-11-30T14:23:00","TotalValue":23.48,"Positions":[{"ProductName":"Mleko 2%","Quantity":2.0,"UnitPrice":3.49,"DiscountValue":0.0},{"ProductName":"Jabłka luz","Quantity":1.5,"UnitPrice":5.0,"DiscountValue":1.0}]}`, nil
		}
		return 200, `{"NumberOfPages":1,"Receipts":[{"Id":"R1","DateTime":"2026-11-30T14:23:00","TotalValue":23.48}]}`, nil
	}
	a := receipt.Account{App: receipt.Leclerc}
	if err := b.LoginShopForm(a, " 123 ", "secret"); err != nil {
		t.Fatal(err)
	}
	if !b.ShopConnected(a) {
		t.Fatal("not connected")
	}
	if n, err := b.FetchReceipts(a); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if n, err := b.FetchReceipts(a); n != 0 || err != nil {
		t.Fatal("again", n, err)
	}
	rs, _ := b.Receipts()
	if len(rs) != 1 || rs[0].Total != 2348 || len(rs[0].Items) != 2 || rs[0].Source() != "E.Leclerc" {
		t.Errorf("receipts %+v", rs)
	}
	b.DisconnectShop(a)
	if b.ShopConnected(a) {
		t.Error("still connected")
	}
}
