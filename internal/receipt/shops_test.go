package receipt

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

var listed = Listed{ID: "T1", Day: dayOf("2026-11-29"), Total: 2828}

func amounts(ls []Line) []int64 {
	var out []int64
	for _, l := range ls {
		out = append(out, l.Amount)
	}
	return out
}

func names(ls []Line) []string {
	var out []string
	for _, l := range ls {
		out = append(out, l.Name)
	}
	return out
}

func eq(t *testing.T, want, got any) {
	t.Helper()
	if !reflect.DeepEqual(want, got) {
		t.Errorf("want %v, got %v", want, got)
	}
}

func TestLidlStructured(t *testing.T) {
	r, err := parseLidl(listed, `{"id":"T1","date":"2026-11-29T18:04:00+01:00","totalAmount":"28,28","itemsLine":[
      {"name":"Mleko 3,2% 1l","originalAmount":"3,49","quantity":"1","discounts":[]},
      {"name":"Ser Gouda plastry","originalAmount":"13,98","quantity":"2","discounts":[{"description":"Lidl Plus","amount":"2,00"}]},
      {"name":"Woda niegaz. 1,5l","originalAmount":"7,74","quantity":"6"},
      {"name":"Banany","originalAmount":"5,07","quantity":"0,846"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "lidl:T1", r.ID)
	eq(t, "2026-11-29", r.Day.String())
	eq(t, int64(2828), r.Total)
	eq(t, []int64{349, 1198, 774, 507}, amounts(r.Lines))
	eq(t, r.Total, sum(r.Lines))
}

func TestLidlHTML(t *testing.T) {
	html := `<div class="receipt"><p>Lidl sp. z o.o. sp.k.</p><p>PARAGON FISKALNY</p>
      <table><tr><td>Mleko 3,2% 1l</td><td>1 * 3,49</td><td>3,49 C</td></tr>
      <tr><td>Banany luz</td><td>0,846 * 5,99</td><td>5,07 C</td></tr>
      <tr><td>SUMA PLN</td><td>8,56</td></tr></table></div>`
	q, _ := json.Marshal(html)
	r, err := parseLidl(listed, `{"id":"T1","date":"2026-11-29T18:04:00","totalAmount":8.56,"htmlPrintedReceipt":`+string(q)+`}`)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, int64(856), r.Total)
	eq(t, []string{"Mleko 3,2% 1l", "Banany luz"}, names(r.Lines))
	eq(t, []int64{349, 507}, amounts(r.Lines))
}

func TestBiedronkaApp(t *testing.T) {
	for _, j := range []string{`{"id":"55","date":"2026-11-28T10:00:00","total_price":10.48,"store_name":"Biedronka 1234","items":[
      {"name":"MLEKO UHT 1L","quantity":2,"unit_price":3.49,"total_discount":0,"total_price_without_discount":6.98,"total_price":6.98},
      {"name":"CHLEB","quantity":1,"unit_price":4.5,"total_discount":1,"total_price_without_discount":4.5,"total_price":3.5}]}`,
		`{"id":"56","date":"2026-11-28","total_price":1048,"items":[
      {"name":"MLEKO UHT 1L","unit_price":349,"total_price":698},{"name":"CHLEB","unit_price":450,"total_price":350}]}`} {
		r, err := parseBiedronka(Listed{ID: "55", Total: -1}, j)
		if err != nil {
			t.Fatal(err)
		}
		eq(t, int64(1048), r.Total)
		eq(t, []int64{698, 350}, amounts(r.Lines))
	}
}

func TestCodeFrom(t *testing.T) {
	c, err := CodeFrom("com.lidlplus.app://callback?code=ABC123&scope=openid&state=x")
	eq(t, "ABC123", c)
	eq(t, nil, err)
	c, _ = CodeFrom("app://cma20.biedronka.pl?session_state=s&code=x-y")
	eq(t, "x-y", c)
	if _, err := CodeFrom("app://cma20.biedronka.pl?error=access_denied"); err == nil {
		t.Error("an error should fail")
	}
}

func TestPaidFromAccount(t *testing.T) {
	for raw, want := range map[string]int64{
		`{"payments":[{"payment_type":"DiscountVoucher","value":49.99},{"payment_type":"Card","value":80.1}]}`: 8010,
		`{"payments":[{"payment_type":"Cash","value":171.7}]}`:                                                 0,
		`{"payments":[{"type":"CreditCard","amount":"109,81"}]}`:                                               10981,
	} {
		got, ok := PaidFromAccount(raw)
		eq(t, true, ok)
		eq(t, want, got)
	}
	for _, raw := range []string{`{"id":"1"}`, "SUMA PLN 12,00"} {
		if _, ok := PaidFromAccount(raw); ok {
			t.Errorf("%s: shouldn't say", raw)
		}
	}
}

type recorded struct {
	method, url, body string
	headers           map[string]string
}

func fake(calls *[]recorded, answer func(url string) string) Sender {
	return func(method, url string, headers map[string]string, body string) (int, string, error) {
		*calls = append(*calls, recorded{method, url, body, headers})
		return 200, answer(url), nil
	}
}

func TestBiedronkaArchive(t *testing.T) {
	var calls []recorded
	send := fake(&calls, func(url string) string {
		next := "null"
		if strings.HasSuffix(url, "=1") {
			next = "2"
		}
		return `{"transactions":[{"id":"9","date":"2026-03-02T10:00:00Z","total_price":12.5}],"page_count":2,"page_number":1,"next_page":` + next + `}`
	})
	p, err := ClientOf(Biedronka, send).Archive("tok", 1)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, true, p.More)
	eq(t, "9", p.Receipts[0].ID)
	eq(t, true, strings.HasSuffix(calls[0].url, "/api/v1/transactions/archived/?page=1"))
	p, _ = ClientOf(Biedronka, send).Archive("tok", 2)
	eq(t, false, p.More)
	a, _ := ClientOf(Lidl, send).Archive("tok", 1)
	eq(t, (*Page)(nil), a)
}

func TestLidlPages(t *testing.T) {
	var calls []recorded
	send := fake(&calls, func(string) string {
		return `{"tickets":[{"id":"A","date":"2026-11-29T10:00:00","totalAmount":12.5}],"totalCount":30,"size":25}`
	})
	p, err := ClientOf(Lidl, send).List("tok", 1)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "Bearer tok", calls[0].headers["Authorization"])
	eq(t, true, p.More)
	eq(t, int64(1250), p.Receipts[0].Total)
	eq(t, true, strings.HasSuffix(calls[0].url, "/api/v2/PL/tickets?pageNumber=1&onlyFavorite=false"))
	p, _ = ClientOf(Lidl, send).List("tok", 2)
	eq(t, false, p.More)
}

func TestAccounts(t *testing.T) {
	var ids []string
	for _, a := range Accounts {
		ids = append(ids, a.ID())
	}
	eq(t, []string{"LIDL", "LIDL2", "BIEDRONKA", "BIEDRONKA2", "KAUFLAND", "KAUFLAND2", "LECLERC", "LECLERC2", "ALLEGRO", "ALLEGRO2"}, ids)
	jwt := "e30." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"anna-1","exp":1}`)) + ".x"
	eq(t, "anna-1", UserOf(jwt))
	eq(t, "", UserOf("opaque"))
}

const bought = `{"viewMode":"REGISTERED","orderGroups":[
    {"groupId":"g1","myorders":[
      {"id":"o1","orderDate":"2026-11-20T10:00:00Z","totalCost":{"amount":"58.99","currency":"PLN"},"offers":[{"title":"Kabel USB-C","quantity":2,"unitPrice":{"amount":"25.00","currency":"PLN"}}]},
      {"id":"o2","orderDate":"2026-11-20T10:00:00Z","totalCost":{"amount":"30.00","currency":"PLN"},"offers":[{"title":"Notes A5","quantity":1,"unitPrice":{"amount":"30.00","currency":"PLN"}}]}]},
    {"groupId":"g2","myorders":[{"id":"o3","orderDate":"2026-11-19T10:00:00Z","status":{"primary":{"status":"ORDER_CANCELLED"}},"offers":[]}]}]}`

func TestAllegro(t *testing.T) {
	var calls []recorded
	c := ClientOf(Allegro, fake(&calls, func(string) string { return bought }))
	p, err := c.List("tok", 1)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, true, strings.HasSuffix(calls[0].url, "limit=25&offset=0"))
	eq(t, "QXLSESSID=tok", calls[0].headers["Cookie"])
	eq(t, 1, len(p.Receipts))
	eq(t, "g1", p.Receipts[0].ID)
	eq(t, false, p.More)
	r, err := c.Receipt("tok", p.Receipts[0])
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "allegro:g1", r.ID)
	eq(t, "2026-11-20", r.Day.String())
	eq(t, int64(8899), r.Total)
	eq(t, []Line{{"Kabel USB-C", 5000}, {"Dostawa", 899}, {"Notes A5", 3000}}, r.Lines)
	again, _ := ParseAgain(r.ID, p.Receipts[0], r.Raw)
	eq(t, r.Lines, again.Lines)
}

func TestAllegroSignedOut(t *testing.T) {
	for _, answer := range []string{"<html>login</html>", `{"viewMode":"GUEST","orderGroups":[]}`} {
		var calls []recorded
		_, err := ClientOf(Allegro, fake(&calls, func(string) string { return answer })).Login("tok", "")
		eq(t, true, NeedsLogin(err))
	}
}

func TestLeclerc(t *testing.T) {
	var calls []recorded
	send := fake(&calls, func(url string) string {
		switch {
		case strings.HasSuffix(url, "/login"):
			return `{"SessionId":"S-1","IsPasswordChangeRequired":false}`
		case strings.Contains(url, "receipts/R1"):
			return `{"Id":"777","DateTime":"2026-11-30T14:23:00","TotalValue":23.48,"Store":"Elbląg","Positions":[
          {"ProductName":"Mleko 2%","Quantity":2.0,"UnitPrice":3.49,"DiscountValue":0.0},
          {"ProductName":"Jabłka luz","Quantity":1.5,"UnitPrice":5.0,"DiscountValue":1.0}]}`
		}
		return `{"NumberOfPages":1,"Receipts":[{"Id":"R1","DateTime":"2026-11-30T14:23:00","TotalValue":23.48}]}`
	})
	c := ClientOf(Leclerc, send)
	f, ok := c.(FormLogin)
	eq(t, true, ok)
	tk, err := f.LoginForm("1234567890123", "secret")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "S-1", tk.Access)
	eq(t, `{"Login":"1234567890123","Password":"secret"}`, calls[0].body)
	p, err := c.List(tk.Access, 1)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, false, p.More)
	eq(t, "R1", p.Receipts[0].ID)
	eq(t, "S-1", calls[1].headers["Authorization"])
	r, err := c.Receipt(tk.Access, p.Receipts[0])
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "leclerc:R1", r.ID)
	eq(t, "2026-11-30", r.Day.String())
	eq(t, []Line{{"Mleko 2%", 698}, {"Jabłka luz", 650}}, r.Lines)
	eq(t, int64(2348), r.Total)
	again, _ := ParseAgain(r.ID, p.Receipts[0], r.Raw)
	eq(t, r.Lines, again.Lines)
}

func TestKaufland(t *testing.T) {
	token := "h." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"cust-1"}`)) + ".s"
	var calls []recorded
	c := ClientOf(Kaufland, fake(&calls, func(string) string {
		return `[{"id":"T1","timestamp":"2026-11-28T09:15:00Z","currency":"PLN","sum":1248,
        "store":{"name":"Kaufland Gdańsk"},
        "positions":[{"name":"Masło","quantity":1.0,"total":799},{"name":"Chleb","quantity":2.0,"total":449}]}]`
	}))
	p, err := c.List(token, 1)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "Bearer "+token, calls[0].headers["Authorization"])
	eq(t, "88207bfc-780b-400d-92ee-893ae72dab40", calls[0].headers["client-id"])
	eq(t, true, strings.Contains(calls[0].url, "customers/cust-1/transactions?start=0&limit=50&country=PL&version=2"))
	eq(t, false, p.More)
	r, err := c.Receipt(token, p.Receipts[0])
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "kaufland:T1", r.ID)
	eq(t, "2026-11-28", r.Day.String())
	eq(t, int64(1248), r.Total)
	eq(t, []Line{{"Masło", 799}, {"Chleb", 449}}, r.Lines)
	again, _ := ParseAgain(r.ID, p.Receipts[0], r.Raw)
	eq(t, r.Lines, again.Lines)
}
