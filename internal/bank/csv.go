package bank

import (
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"skarbonkozaur/internal/logic"
)

// CSVFile is what an export file held: which bank and account, and its payments.
type CSVFile struct {
	Bank, Account string
	Payments      []Payment
}

// DecodeCSV is the file's text: UTF-8 if it is valid UTF-8, otherwise Windows-1250 (Polish Windows).
func DecodeCSV(b []byte) string {
	s := string(b)
	if !utf8.Valid(b) {
		d, err := charmap.Windows1250.NewDecoder().Bytes(b)
		if err == nil {
			s = string(d)
		}
	}
	return strings.TrimPrefix(s, "\uFEFF")
}

var (
	accountNumber = regexp.MustCompile(`(?:PL)?\d{2}(?: ?\d{4}){6}`)
	currencyCode  = regexp.MustCompile(`\b[A-Z]{3}\b`)
	spaces        = regexp.MustCompile(`\s+`)
)

// ParseCSV reads payment history exported from internet banking: mBank ("Lista operacji", semicolons, Windows-1250,
// "#Data operacji;#Opis operacji;...") and PKO BP ("Historia rachunku", "Data operacji","Data waluty","Typ transakcji",
// "Kwota",... with the details in unnamed columns). Columns are found by their names, so other banks' similar files
// mostly work too.
func ParseCSV(text string) (CSVFile, error) {
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), "\n")
	headerAt := -1
	for i, l := range lines {
		k := logic.Key(l)
		if (strings.Contains(k, "data operacji") || strings.Contains(k, "data transakcji") || strings.Contains(k, "data ksiegowania")) && strings.Contains(k, "kwota") {
			headerAt = i
			break
		}
	}
	if headerAt < 0 {
		return CSVFile{}, errors.New(`no column headings found (expected e.g. "Data operacji" and "Kwota")`)
	}
	header := lines[headerAt]
	sep, most := ';', -1
	for _, c := range []rune{';', '\t', ','} {
		if n := strings.Count(header, string(c)); n > most {
			sep, most = c, n
		}
	}
	var names []string
	for _, h := range SplitCSV(header, sep) {
		names = append(names, logic.Key(h))
	}
	preamble := strings.Join(lines[:headerAt], "\n")
	col := func(wanted ...string) int {
		for _, w := range wanted {
			for i, n := range names {
				if n == w {
					return i
				}
			}
		}
		for _, w := range wanted {
			for i, n := range names {
				if strings.Contains(n, w) && !strings.Contains(n, "oryginaln") {
					return i
				}
			}
		}
		return -1
	}
	date := col("data operacji", "data transakcji", "data ksiegowania", "data")
	amount := col("kwota", "kwota operacji", "kwota transakcji")
	currency := col("waluta")
	description := col("opis operacji", "opis transakcji", "tytul", "opis")
	title := col("tytul")
	if title == description {
		title = -1
	}
	partyCol := col("nadawca odbiorca", "odbiorca nadawca", "kontrahent", "odbiorca", "nadawca")
	category := col("kategoria")
	kind := col("typ transakcji", "typ operacji", "rodzaj operacji")
	if date < 0 || amount < 0 {
		return CSVFile{}, errors.New("no date or amount column")
	}
	// PKO puts the details ("Tytuł: ...", "Lokalizacja: Adres: ...") in columns without names.
	var unnamed []int
	for i, n := range names {
		if n == "" {
			unnamed = append(unnamed, i)
		}
	}
	f := CSVFile{Bank: "CSV"}
	switch {
	case strings.Contains(logic.Key(preamble), "mbank") || contains(names, "rachunek"):
		f.Bank = "mBank"
	case kind >= 0:
		f.Bank = "PKO BP"
	}
	if m := accountNumber.FindString(preamble); m != "" {
		f.Account = strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, m)
	}
	for i := headerAt + 1; i < len(lines); {
		row := lines[i]
		i++
		// A quoted field may run over several lines.
		for strings.Count(row, `"`)%2 == 1 && i < len(lines) {
			row += " " + lines[i]
			i++
		}
		if strings.TrimSpace(row) == "" {
			continue
		}
		cells := SplitCSV(row, sep)
		cell := func(c int) string {
			if c >= 0 && c < len(cells) {
				return strings.TrimSpace(cells[c])
			}
			return ""
		}
		d, ok := ParseDate(cell(date))
		if !ok {
			continue
		}
		a, ok := logic.ParseMoney(cell(amount))
		if !ok {
			continue
		}
		cur := currencyCode.FindString(cell(amount))
		if cur == "" {
			cur = cell(currency)
		}
		if cur == "" {
			cur = "PLN"
		}
		var parts []string
		add := func(s string) {
			if strings.TrimSpace(s) != "" && !contains(parts, s) {
				parts = append(parts, s)
			}
		}
		if kind >= 0 {
			add(cell(kind))
		}
		add(cell(description))
		if title >= 0 {
			add(cell(title))
		}
		for _, u := range unnamed {
			add(cell(u))
		}
		f.Payments = append(f.Payments, Payment{Day: d, Amount: a, Currency: cur, Counterparty: cell(partyCol),
			Description: strings.TrimSpace(spaces.ReplaceAllString(strings.Join(parts, " "), " ")), BankCategory: cell(category)})
	}
	return f, nil
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// SplitCSV splits one CSV row on sep, honouring double quotes ("" is a quote inside a field).
func SplitCSV(line string, sep rune) []string {
	var out []string
	var b strings.Builder
	quoted := false
	r := []rune(line)
	for i := 0; i < len(r); i++ {
		c := r[i]
		switch {
		case c == '"' && quoted && i+1 < len(r) && r[i+1] == '"':
			b.WriteRune('"')
			i++
		case c == '"':
			quoted = !quoted
		case c == sep && !quoted:
			out = append(out, b.String())
			b.Reset()
		default:
			b.WriteRune(c)
		}
	}
	out = append(out, b.String())
	for i, s := range out {
		out[i] = strings.TrimPrefix(strings.TrimSpace(s), "#")
	}
	return out
}

var dateLayouts = []string{"2006-01-02", "02-01-2006", "02.01.2006", "2006.01.02", "02/01/2006"}

func ParseDate(s string) (logic.Day, bool) {
	t := strings.TrimSpace(s)
	if len(t) > 10 {
		t = t[:10]
	}
	for _, l := range dateLayouts {
		if x, err := time.Parse(l, t); err == nil {
			return logic.DayOf(x), true
		}
	}
	return 0, false
}
