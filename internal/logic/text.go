// Package logic is what Skarbonkozaur knows about money: reading the banks' wording, finding payees, sorting payments
// into categories, spotting recurring payments and adding up months. It has no storage and no network.
package logic

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Norm is lower case without Polish (or other) diacritics: the form all matching is done on.
func Norm(s string) string {
	s = strings.ReplaceAll(strings.ToLower(s), "ł", "l")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range norm.NFD.String(s) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Key is a name's identity: its normalised letters and digits, words single spaced.
func Key(s string) string {
	n := Norm(s)
	var b strings.Builder
	b.Grow(len(n))
	space := false
	for _, r := range n {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		} else {
			space = true
		}
	}
	return b.String()
}

// Words is Key split into words.
func Words(s string) []string { return strings.Fields(Key(s)) }

// Capitalised has its first letter upper case.
func Capitalised(s string) string {
	for i, r := range s {
		return string(unicode.ToTitle(r)) + s[i+len(string(r)):]
	}
	return s
}

// Titled is each word capitalised, the rest lower case: "JAN KOWALSKI" is "Jan Kowalski".
func Titled(s string) string {
	f := strings.Fields(strings.ToLower(s))
	for i, w := range f {
		f[i] = Capitalised(w)
	}
	return strings.Join(f, " ")
}

func hasDigit(s string) bool { return strings.IndexFunc(s, unicode.IsDigit) >= 0 }

// hasPhrase: one of phrases appears in key text t as whole words.
func hasPhrase(t string, phrases ...string) bool {
	padded := " " + t + " "
	for _, p := range phrases {
		if strings.Contains(padded, " "+p+" ") {
			return true
		}
	}
	return false
}

// listFile reads a comma-separated word list, skipping "#" lines.
func listFile(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		for _, w := range strings.Split(line, ",") {
			if w = strings.TrimSpace(w); w != "" {
				out = append(out, w)
			}
		}
	}
	return out
}
