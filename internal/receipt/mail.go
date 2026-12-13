package receipt

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/htmlindex"

	"skarbonkozaur/internal/logic"
)

// MailReceipt is a purchase read from an e-mail: who sold it, when, and what was paid. Text is the mail as read: its
// subject, sender, an empty line and its rows.
type MailReceipt struct {
	ID, Shop string
	Day      logic.Day
	Total    int64
	Text     string
}

// Compared on logic.Key (lower case, no Polish letters).
var (
	purchaseWords = []string{"zamowien", "zamowil", "zakup", "paragon", "rachun", "faktur", "platnos", "oplac", "potwierdzenie",
		"transakc", "rezerwac", "bilet", "przejazd", "subskrypc", "odnowien", "order", "receipt", "invoice", "purchase", "payment",
		"paid", "booking", "ticket", "trip", "ride", "subscription", "renewal", "wplat", "pieniedz", "dziekujemy za", "thank you"}
	refundWords = []string{"zwrot", "refund", "anulow", "cancel"}
	senderNoise = set("no", "reply", "noreply", "donotreply", "do", "not", "info", "team", "zespol", "sklep", "store", "shop",
		"obsluga", "klienta", "customer", "service", "support", "receipts", "receipt", "orders", "order", "zamowienia",
		"powiadomienia", "notifications", "notification", "newsletter", "via", "the", "mail", "email", "kontakt", "biuro",
		"platnosci", "payments", "billing", "your", "twoj")
	genericDomains = set("com", "co", "org", "net", "gov", "edu", "mail", "email", "e", "info", "news")
	// Banks write about payments to others, and say no more than the payment itself does.
	banks = set("mbank", "pkobp", "ipko", "inteligo", "ing", "santander", "erste", "pekao", "millennium", "bankmillennium",
		"aliorbank", "alior", "bnpparibas", "credit-agricole", "velobank", "nestbank", "citibank", "citihandlowy", "revolut", "wise", "n26")
	// Payment services aren't the shop either, but their mails say which it was, and the code the bank gives too.
	services = set("paynow", "payu", "przelewy24", "paypro", "paypal", "tpay", "autopay", "bluemedia", "gopay", "dotpay", "blik", "blikmobile")
)

func set(s ...string) map[string]bool {
	m := map[string]bool{}
	for _, x := range s {
		m[x] = true
	}
	return m
}

func containsAny(s string, parts []string) bool {
	for _, p := range parts {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

// LooksLikePurchase says if a mail with this subject may be about something bought.
func LooksLikePurchase(subject string) bool {
	s := logic.Key(subject)
	return containsAny(s, purchaseWords) && !containsAny(s, refundWords)
}

func labels(address string) []string {
	_, domain, _ := strings.Cut(address, "@")
	l := strings.Split(strings.ToLower(domain), ".")
	return l[:len(l)-1]
}

func anyLabel(address string, ok func(string) bool) bool {
	return slices.ContainsFunc(labels(address), ok)
}

// IsBank says if the sender is a bank, by its address: "kontakt@mbank.pl", "x@powiadomienia.pkobp.pl".
func IsBank(address string) bool { return anyLabel(address, func(l string) bool { return banks[l] }) }

// IsService says if the sender is a payment service: "noreply@payu.com".
func IsService(address string) bool {
	return anyLabel(address, func(l string) bool { return services[l] })
}

// IsSkipped are the mails there is no need to read: from banks, and from Allegro, whose purchases come from its app.
func IsSkipped(address string) bool {
	return IsBank(address) || anyLabel(address, func(l string) bool { return strings.HasPrefix(l, "allegro") })
}

var (
	site      = regexp.MustCompile(`(?i)^[\p{L}\d-]+\.(pl|eu|com|net|org|shop|store|de|cz)$`)
	nameParts = regexp.MustCompile(`\s+(\||-|–|—|via)\s+|[|:]`)
)

// MailShop is who sent it, as a shop's name: "Uber Receipts" <noreply@uber.com> is "Uber", <info@service.zalando.pl> is
// "Zalando", "Księgarnia internetowa matras.pl" <sklep@matras.pl> is "matras.pl".
func MailShop(name, address string) string {
	label := ""
	for _, l := range labels(address) {
		if !genericDomains[l] {
			label = l
		}
	}
	first := strings.Trim(strings.TrimSpace(nameParts.Split(name, 2)[0]), `"'`)
	words := strings.Fields(first)
	for _, w := range words {
		if site.MatchString(w) && strings.ToLower(strings.SplitN(w, ".", 2)[0]) == label {
			return w
		}
	}
	// Only around the name: the "Shop" of "British Shop in Warsaw" belongs to it.
	noise := func(w string) bool {
		for _, k := range strings.Split(logic.Key(w), " ") {
			if k != "" && !senderNoise[k] {
				return false
			}
		}
		return true
	}
	for len(words) > 0 && noise(words[0]) {
		words = words[1:]
	}
	for len(words) > 0 && noise(words[len(words)-1]) {
		words = words[:len(words)-1]
	}
	if len(words) == 0 {
		return logic.Capitalised(label)
	}
	return strings.Join(words, " ")
}

var (
	link        = regexp.MustCompile(`(?i)https?://(?:www\.)?([\p{L}\d.-]+)`)
	linkAtEnd   = regexp.MustCompile(`\(https?://[^)]+\)\.?$`)
	paidTo      = []*regexp.Regexp{regexp.MustCompile(`(?i)^Odbiorca(?: wpłaty)?\s*:\s*(.+)`), regexp.MustCompile(`(?i)^Opis zamówienia w (.+?)\s*:`)}
	companyForm = regexp.MustCompile(`(?i)\s*(,|\bspółka\b|\bsp\. ?(z|j|k)\b|\bs\. ?a\.|\bs\.c\.|\bPO no\.).*$`)
)

func isService(name string) bool {
	return slices.ContainsFunc(strings.Split(logic.Key(name), " "), func(w string) bool { return services[w] })
}

// PaidShop is the shop a payment service's mail is about: its site when the mail gives it, else the company's name. ""
// when neither.
func PaidShop(subject string, rows []string) string {
	// PayU: "płatności dla YES BIŻUTERIA SPÓŁKA AKCYJNA (https://yes.pl)"; Paynow: "tdruk.pl (https://tdruk.pl/)"; Autopay
	// has it in the subject.
	look := []string{subject}
	for _, r := range rows {
		if linkAtEnd.MatchString(r) {
			look = append(look, r)
		}
	}
	for _, r := range look {
		m := link.FindStringSubmatch(r)
		if m == nil {
			continue
		}
		host := strings.TrimRight(strings.ToLower(m[1]), ".")
		if !slices.ContainsFunc(strings.Split(host, "."), func(l string) bool { return services[l] }) {
			return host
		}
	}
	// "Odbiorca:" and the name may be on rows of their own. Autopay names itself first, then who it passed the money on to.
	found := ""
	for i, r := range rows {
		if strings.HasSuffix(r, ":") && i+1 < len(rows) {
			r += " " + rows[i+1]
		}
		for _, p := range paidTo {
			m := p.FindStringSubmatch(r)
			if m == nil {
				continue
			}
			n := strings.TrimSpace(companyForm.ReplaceAllString(strings.ReplaceAll(strings.TrimSpace(m[1]), `"`, ""), ""))
			if n != "" && !isService(n) {
				found = n
			}
		}
	}
	if found == "" || strings.IndexFunc(found, unicode.IsLower) >= 0 {
		return found
	}
	words := strings.Split(found, " ")
	for i, w := range words {
		if utf8.RuneCountInString(w) > 3 {
			words[i] = logic.Capitalised(strings.ToLower(w))
		}
	}
	return strings.Join(words, " ")
}

// "P24-J0Z-Q8D-Q7Z", "TR-55W-YM7NH9X", "PAYNOW_PTE3-L9G-B5S-7M7", "BPID:AQMGM4MFF5" (Autopay), "PAYU XX4965920789XX".
var payCodes = regexp.MustCompile(`\b(P24(?:-[A-Z0-9]{3}){3}|TR-[A-Z0-9]{3}-[A-Z0-9]{5,})\b|PAYNOW_([A-Z0-9]{4}(?:-[A-Z0-9]{3}){3})|BPID:([A-Z0-9]{8,})|PAYU XX(\d{8,})XX`)

// PayCode is the payment service's own number for a payment, from what the bank says about it. Its mail has the same one.
func PayCode(description string) string {
	m := payCodes.FindStringSubmatch(strings.ToUpper(description))
	for _, g := range m[min(1, len(m)):] {
		if g != "" {
			return g
		}
	}
	return ""
}

var (
	strongTotal = []string{"do zaplaty", "zaplacono", "oplacono", "kwota do zaplaty", "amount paid", "total paid", "you paid", "charged",
		"grand total", "order total", "total amount", "suma zamowienia", "wartosc zamowienia", "laczna kwota", "lacznie", "naleznosc",
		"kwota transakcji", "kwota platnosci", "razem brutto", "total due"}
	weakTotal = []string{"razem", "suma", "total", "kwota", "wartosc", "do zaplacenia"}
	notTotal  = []string{"czesciow", "subtotal", "sub total", "vat", "podat", "tax", "dostaw", "delivery", "shipping", "wysylk",
		"przesylk", "rabat", "discount", "oszczedz", "saved", "znizk", "netto", "zwrot", "refund", "napiwek", "tip"}
	// The company's details at the bottom, with its share capital.
	footer   = regexp.MustCompile(`(^| )(kapital|krs|regon|court regist|share capital)`)
	withVAT  = regexp.MustCompile(` (z|incl|including) vat\b`)
	amountAt = regexp.MustCompile("^(\\d{1,3}(?:[  .,]\\d{3})+|\\d+)[,.](\\d{2})")
	before   = regexp.MustCompile(`(?i)(pln|zł|zl)\s*$`)
	after    = regexp.MustCompile(`(?i)^\s*(pln|zł|zl)`)
)

func letter(s string, last bool) bool {
	var r rune
	if last {
		r, _ = utf8.DecodeLastRuneInString(s)
	} else {
		r, _ = utf8.DecodeRuneInString(s)
	}
	return unicode.IsLetter(r)
}

// mailAmounts are the amounts in złoty in a row: "123,45 zł", "PLN 1 234.56", "1.234,56 PLN".
func mailAmounts(row string) []int64 {
	var out []int64
	for i := 0; i < len(row); i++ {
		c := row[i]
		if c < '0' || c > '9' || (i > 0 && strings.IndexByte("0123456789,.", row[i-1]) >= 0) {
			continue
		}
		m := amountAt.FindStringSubmatchIndex(row[i:])
		if m == nil {
			continue
		}
		end := i + m[1]
		if end < len(row) && row[end] >= '0' && row[end] <= '9' {
			continue
		}
		rest := row[end:]
		currency := before.MatchString(row[:i])
		if a := after.FindStringIndex(rest); a != nil && !letter(rest[a[1]:], false) {
			currency = true
			end += a[1]
		} else if letter(rest, false) {
			continue
		}
		if currency {
			digits := strings.Map(func(r rune) rune {
				if r >= '0' && r <= '9' {
					return r
				}
				return -1
			}, row[i+m[2]:i+m[3]])
			var v int64
			fmt.Sscan(digits+row[i+m[4]:i+m[5]], &v)
			if v > 0 {
				out = append(out, v)
			}
		}
		i = end - 1
	}
	return out
}

func hasPhrase(key, phrase string) bool { return strings.Contains(" "+key+" ", " "+phrase+" ") }

// MailTotal is what was paid, from the mail's rows: the amount by "Do zapłaty", "Total" and the like (not a subtotal, VAT
// or delivery), the last of the most telling ones; or the only amount in złoty there is. False when it can't be told.
func MailTotal(all []string) (int64, bool) {
	var rows []string
	for _, r := range all {
		if !footer.MatchString(logic.Key(r)) {
			rows = append(rows, r)
		}
	}
	best, found := 0, int64(-1)
	for i, row := range rows {
		key := withVAT.ReplaceAllString(logic.Key(row), "") // "Razem do zapłaty (z VAT)" is a total
		if slices.ContainsFunc(notTotal, func(n string) bool { return strings.Contains(" "+key, " "+n) }) {
			continue
		}
		score := 0
		if slices.ContainsFunc(strongTotal, func(p string) bool { return hasPhrase(key, p) }) {
			score = 2
		} else if slices.ContainsFunc(weakTotal, func(p string) bool { return hasPhrase(key, p) }) {
			score = 1
		} else {
			continue
		}
		var here int64 = -1
		if a := mailAmounts(row); len(a) > 0 {
			here = a[len(a)-1]
		} else if i+1 < len(rows) {
			// A table whose label and amount are on rows of their own.
			next := rows[i+1]
			if !slices.ContainsFunc(strings.Split(logic.Key(next), " "), func(w string) bool {
				return strings.IndexFunc(w, unicode.IsLetter) >= 0 && w != "pln" && w != "zl"
			}) {
				if a := mailAmounts(next); len(a) > 0 {
					here = a[0]
				}
			}
		}
		if here >= 0 && score >= best {
			best, found = score, here
		}
	}
	if found >= 0 {
		return found, true
	}
	var distinct []int64
	for _, r := range rows {
		for _, a := range mailAmounts(r) {
			if !slices.Contains(distinct, a) {
				distinct = append(distinct, a)
			}
		}
	}
	if len(distinct) == 1 {
		return distinct[0], true
	}
	return 0, false
}

// purchase is who was paid and how much, from a mail's parts; false when it doesn't say.
func purchase(subject string, from *mail.Address, rows []string) (string, int64, bool) {
	if IsSkipped(from.Address) {
		return "", 0, false
	}
	var shop string
	if IsService(from.Address) {
		shop = PaidShop(subject, rows)
	} else {
		shop = MailShop(from.Name, from.Address)
	}
	total, ok := MailTotal(rows)
	return shop, total, ok && shop != ""
}

var decoder = &mime.WordDecoder{CharsetReader: charsetReader}

func charsetReader(charset string, in io.Reader) (io.Reader, error) {
	switch strings.ToLower(charset) {
	case "utf-8", "utf8", "us-ascii", "":
		return in, nil
	}
	e, err := htmlindex.Get(charset)
	if err != nil {
		return in, nil // most likely UTF-8 anyway
	}
	return e.NewDecoder().Reader(in), nil
}

var addresses = &mail.AddressParser{WordDecoder: decoder}

func sender(text string) *mail.Address {
	rows := strings.Split(text, "\n")
	if len(rows) < 2 {
		return nil
	}
	a, err := addresses.Parse(rows[1])
	if err != nil {
		return nil
	}
	return a
}

// MailAgain reads a saved MailReceipt.Text again, when the reading has improved.
func MailAgain(text string) (string, int64, bool) {
	rows := strings.Split(text, "\n")
	from := sender(text)
	if from == nil || len(rows) < 3 {
		return "", 0, false
	}
	return purchase(rows[0], from, rows[3:])
}

// FromService says if a saved mail is a payment service's.
func FromService(text string) bool {
	a := sender(text)
	return a != nil && IsService(a.Address)
}

func showAddress(a *mail.Address) string {
	if a.Name == "" {
		return a.Address
	}
	return fmt.Sprintf("%q <%s>", a.Name, a.Address)
}

// ReadMail is the purchase in a raw mail; false when it doesn't say who was paid or how much.
func ReadMail(raw []byte, fallbackID string, zone *time.Location) (MailReceipt, bool, error) {
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return MailReceipt{}, false, err
	}
	from, err := addresses.Parse(m.Header.Get("From"))
	if err != nil {
		return MailReceipt{}, false, nil
	}
	subject, err := decoder.DecodeHeader(m.Header.Get("Subject"))
	if err != nil {
		subject = m.Header.Get("Subject")
	}
	rows := MailRows(m.Header, m.Body)
	shop, total, ok := purchase(subject, from, rows)
	if !ok {
		return MailReceipt{}, false, nil
	}
	date, err := m.Header.Date()
	if err != nil {
		return MailReceipt{}, false, nil
	}
	id := m.Header.Get("Message-Id")
	if id == "" {
		id = fallbackID
	}
	h := sha256.Sum256([]byte(id))
	text := strings.Join(append([]string{subject, showAddress(from), ""}, rows...), "\n")
	if r := []rune(text); len(r) > 20_000 {
		text = string(r[:20_000])
	}
	return MailReceipt{ID: fmt.Sprintf("mail:%x", h[:12]), Shop: shop, Day: logic.DayOf(date.In(zone)), Total: total, Text: text}, true, nil
}

var (
	unseen      = regexp.MustCompile(`(?is)<head\b.*?</head>|<style\b.*?</style>|<script\b.*?</script>|<!--.*?-->`)
	plainBlanks = regexp.MustCompile("[ \t ]+")
)

type header interface{ Get(string) string }

// MailRows are the mail's text as rows: from its HTML when it has some, else its plain text.
func MailRows(h header, body io.Reader) []string {
	var html, plain *string
	var walk func(h header, body io.Reader)
	walk = func(h header, body io.Reader) {
		if d, _, _ := mime.ParseMediaType(h.Get("Content-Disposition")); d == "attachment" {
			return
		}
		t, params, err := mime.ParseMediaType(h.Get("Content-Type"))
		if err != nil {
			t, params = "text/plain", map[string]string{}
		}
		switch {
		case strings.HasPrefix(t, "multipart/"):
			r := multipart.NewReader(body, params["boundary"])
			for {
				p, err := r.NextRawPart()
				if err != nil {
					return
				}
				walk(p.Header, p)
			}
		case t == "message/rfc822":
			if m, err := mail.ReadMessage(decoded(h, body)); err == nil {
				walk(m.Header, m.Body)
			}
		case t == "text/html" && html == nil, t == "text/plain" && plain == nil:
			r, _ := charsetReader(params["charset"], decoded(h, body))
			b, _ := io.ReadAll(r)
			s := string(b)
			if t == "text/html" {
				html = &s
			} else {
				plain = &s
			}
		}
	}
	walk(h, body)
	if html != nil {
		return HTMLRows(unseen.ReplaceAllString(*html, " "))
	}
	if plain == nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(*plain, "\n") {
		if l = strings.TrimSpace(plainBlanks.ReplaceAllString(l, " ")); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func decoded(h header, body io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(h.Get("Content-Transfer-Encoding"))) {
	case "quoted-printable":
		return quotedprintable.NewReader(body)
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, &noSpace{body})
	}
	return body
}

// noSpace drops the line breaks base64 bodies have.
type noSpace struct{ r io.Reader }

func (n *noSpace) Read(p []byte) (int, error) {
	k, err := n.r.Read(p)
	j := 0
	for _, c := range p[:k] {
		if c != '\r' && c != '\n' && c != ' ' && c != '\t' {
			p[j] = c
			j++
		}
	}
	return j, err
}
