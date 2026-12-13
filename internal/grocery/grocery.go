// Package grocery says which shop section a product on a receipt is in ("MlekoUHT 3,2%" is dairy), from the product
// dictionary of Clever Lists: products.txt, brands.txt and brands_pl.txt.
package grocery

import (
	"embed"
	"regexp"
	"sort"
	"strings"
	"sync"

	"skarbonkozaur/internal/logic"
)

//go:embed data/*.txt
var files embed.FS

// Section is a shop section: where a product is on the shelves.
type Section string

const (
	Produce     Section = "PRODUCE"
	Bakery      Section = "BAKERY"
	Meat        Section = "MEAT"
	Fish        Section = "FISH"
	Dairy       Section = "DAIRY"
	Chilled     Section = "CHILLED"
	Frozen      Section = "FROZEN"
	Pantry      Section = "PANTRY"
	Spices      Section = "SPICES"
	Breakfast   Section = "BREAKFAST"
	Snacks      Section = "SNACKS"
	Drinks      Section = "DRINKS"
	Alcohol     Section = "ALCOHOL"
	Household   Section = "HOUSEHOLD"
	Personal    Section = "PERSONAL"
	Health      Section = "HEALTH"
	Baby        Section = "BABY"
	Pets        Section = "PETS"
	Home        Section = "HOME"
	DIY         Section = "DIY"
	Garden      Section = "GARDEN"
	Electronics Section = "ELECTRONICS"
	Office      Section = "OFFICE"
	Clothes     Section = "CLOTHES"
	Toys        Section = "TOYS"
	Auto        Section = "AUTO"
	Other       Section = "OTHER"
)

// Sections are all of them.
var Sections = []Section{Produce, Bakery, Meat, Fish, Dairy, Chilled, Frozen, Pantry, Spices, Breakfast, Snacks, Drinks, Alcohol,
	Household, Personal, Health, Baby, Pets, Home, DIY, Garden, Electronics, Office, Clothes, Toys, Auto, Other}

// SectionOf is the section with that name, or "".
func SectionOf(name string) Section {
	for _, s := range Sections {
		if string(s) == name {
			return s
		}
	}
	return ""
}

// Category is the budget category a section's products go in; "" for Other.
func (s Section) Category() logic.Category {
	switch s {
	case Produce, Bakery, Meat, Fish, Dairy, Chilled, Frozen, Pantry, Spices, Breakfast, Snacks, Drinks, Alcohol:
		return logic.Category("GROCERIES/" + string(s))
	case Household:
		return "HOUSEHOLD/CLEANING"
	case Personal:
		return "PERSONAL_CARE/COSMETICS"
	case Health:
		return "HEALTH/MEDICINE"
	case Baby:
		return "KIDS/BABY"
	case Pets:
		return "PETS/SUPPLIES"
	case Home:
		return "HOUSEHOLD"
	case DIY:
		return "HOUSEHOLD/DIY"
	case Garden:
		return "HOUSEHOLD/GARDEN"
	case Electronics:
		return "SHOPPING/ELECTRONICS"
	case Office:
		return "SHOPPING/OFFICE"
	case Clothes:
		return "SHOPPING/CLOTHES"
	case Toys:
		return "KIDS/TOYS"
	case Auto:
		return "CAR"
	}
	return ""
}

// entry is a product or a brand.
type entry struct {
	section    Section
	categories map[Section]bool // a brand's sections; one for a product
	brand      bool
}

// form is one way a product is written: its words, and whether they are Polish.
type form struct {
	words  []string
	polish bool
	entry  *entry
}

type dictionary struct {
	byFirst map[string][]form // longest first
	byStem  map[string][]form
}

var (
	dict     *dictionary
	dictOnce sync.Once
)

func read(name string) string {
	b, err := files.ReadFile("data/" + name)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func load() *dictionary {
	dictOnce.Do(func() { dict = parse(read("products.txt"), read("brands.txt")+"\n# END\n"+read("brands_pl.txt")) })
	return dict
}

// stem is a word without its final vowels: "kawa" is "kaw".
func stem(w string) string { return strings.TrimRight(w, "aeiouy") }

func words(s string) []string { return strings.Fields(logic.Key(s)) }

func parse(products, brands string) *dictionary {
	var all []form
	section := Other
	for _, raw := range strings.Split(products, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			section = SectionOf(strings.TrimSpace(line[1:]))
			if section == "" {
				section = Other
			}
			continue
		}
		e := &entry{section: section, categories: map[Section]bool{section: true}}
		for side, forms := range strings.Split(line, "|") {
			if side > 1 {
				break
			}
			for _, f := range strings.Split(forms, ",") {
				f = strings.TrimPrefix(strings.TrimSpace(f), "~")
				if i := strings.IndexByte(f, '#'); i >= 0 {
					f = strings.TrimSpace(f[:i])
				}
				if w := words(f); len(w) > 0 {
					all = append(all, form{w, side == 0, e})
				}
			}
		}
	}
	brandsByKey := map[string]*entry{}
	anySection := false
	for _, raw := range strings.Split(brands, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			heading := strings.TrimSpace(line[1:])
			anySection = heading == "ANY"
			if s := SectionOf(heading); s != "" {
				section = s
			}
			continue
		}
		names := strings.Split(line, ",")
		key := logic.Key(names[0])
		if key == "" {
			continue
		}
		e := brandsByKey[key]
		if e == nil {
			e = &entry{section: section, categories: map[Section]bool{}, brand: true}
			if anySection {
				e.section = Other
			}
			brandsByKey[key] = e
			for _, n := range names {
				if w := words(n); len(w) > 0 {
					all = append(all, form{w, true, e})
				}
			}
		}
		if anySection {
			for _, s := range Sections {
				e.categories[s] = true
			}
		} else {
			e.categories[section] = true
		}
	}
	d := &dictionary{byFirst: map[string][]form{}, byStem: map[string][]form{}}
	for _, f := range all {
		d.byFirst[f.words[0]] = append(d.byFirst[f.words[0]], f)
		// Brands only as written (their stems would catch ordinary words); English forms whole.
		if len(f.words) == 1 && !f.entry.brand && f.polish {
			if s := stem(f.words[0]); len(s) >= 3 {
				d.byStem[s] = append(d.byStem[s], f)
			}
		}
	}
	for k, v := range d.byFirst {
		sort.SliceStable(v, func(i, j int) bool { return len(v[i].words) > len(v[j].words) })
		d.byFirst[k] = v
	}
	return d
}

type match struct {
	start, length int
	form          form
	exact         bool
}

var adjectiveEndings = regexp.MustCompile(`^(ow|n[aeyio]|sk|cz)`)

// stemAt is the single-word product a word is an unlisted form of ("pomidorków" is pomidory), not counting adjectives
// made from it ("pomidorowa").
func stemAt(w string) *form {
	d := load()
	for cut := len(w); cut >= 3; cut-- {
		forms := d.byStem[w[:cut]]
		if forms == nil {
			continue
		}
		rest := w[cut:]
		if len(rest) > 3 || adjectiveEndings.MatchString(rest) {
			return nil
		}
		return &forms[0]
	}
	return nil
}

func at(ws []string, i int) *match {
	for _, f := range load().byFirst[ws[i]] {
		if i+len(f.words) > len(ws) {
			continue
		}
		ok := true
		for j := range f.words {
			if ws[i+j] != f.words[j] {
				ok = false
				break
			}
		}
		if ok {
			return &match{i, len(f.words), f, true}
		}
	}
	if f := stemAt(ws[i]); f != nil {
		return &match{i, 1, *f, false}
	}
	return nil
}

func matches(ws []string) []match {
	var out []match
	for i := 0; i < len(ws); {
		if m := at(ws, i); m != nil {
			out = append(out, *m)
			i += m.length
		} else {
			i++
		}
	}
	return out
}

var frozen = regexp.MustCompile(`^(mrozon|mrozn|frozen)`)

// categorize is the section of a name, read as Polish: the product comes first ("ser żółty").
func categorize(name string) Section {
	ws := words(name)
	if len(ws) == 0 {
		return Other
	}
	ms := matches(ws)
	isFrozen := false
	for _, w := range ws {
		if frozen.MatchString(w) {
			isFrozen = true
		}
	}
	if isFrozen {
		hasFrozen := false
		for _, m := range ms {
			if m.form.entry.section == Frozen {
				hasFrozen = true
			}
		}
		if !hasFrozen {
			return Frozen
		}
	}
	if len(ms) == 0 {
		return Other
	}
	return head(ms).form.entry.section
}

// head is the match that names the product: a product over its brand, the longest, exact over guessed, the first.
func head(all []match) match {
	var ms []match
	for _, m := range all {
		if !m.form.entry.brand {
			ms = append(ms, m)
		}
	}
	if len(ms) == 0 {
		ms = all
	}
	best := 0
	for _, m := range ms {
		best = max(best, m.length)
	}
	var cands, exact []match
	for _, m := range ms {
		if m.length == best {
			cands = append(cands, m)
			if m.exact {
				exact = append(exact, m)
			}
		}
	}
	if len(exact) > 0 {
		cands = exact
	}
	return cands[0]
}

var (
	entities   = regexp.MustCompile(`&[a-z]+;`)
	lowerUpper = regexp.MustCompile(`(\p{Ll})(\p{Lu})`)
	letterNum  = regexp.MustCompile(`(\p{L})(\d)`)
	marks      = regexp.MustCompile(`[.,/+*]`)
	spaces     = regexp.MustCompile(`\s+`)
)

// Spaced puts back the spaces shops leave out: "MlekoUHT b.laktozy 1" is "Mleko UHT b laktozy 1".
func Spaced(name string) string {
	s := entities.ReplaceAllString(name, " ")
	s = lowerUpper.ReplaceAllString(s, "$1 $2")
	s = letterNum.ReplaceAllString(s, "$1 $2")
	s = marks.ReplaceAllString(s, " ")
	return strings.TrimSpace(spaces.ReplaceAllString(s, " "))
}

// Of is the section of a receipt line, which shops print short: words run together ("SerGorgonzola200g") and cut
// ("Mandar.Prem.luz"). Words still unknown are read as the start of a known one ("Pomid" is pomidory) when the words
// starting that way agree on a section.
func Of(name string) Section {
	spaced := Spaced(name)
	if s := categorize(spaced); s != Other {
		return s
	}
	ws := words(spaced)
	for _, w := range ws {
		for _, p := range []string{"mini", "bio", "eko"} {
			if strings.HasPrefix(w, p) && len(w) > len(p)+3 {
				if s := categorize(w[len(p):]); s != Other {
					return s
				}
			}
		}
	}
	for _, w := range ws {
		if s := abbreviation(w); s != "" {
			return s
		}
	}
	return Other
}

// abbreviation is the section of the one-word Polish products starting with w, if nearly all agree.
func abbreviation(w string) Section {
	if len(w) < 4 {
		return ""
	}
	count := map[Section]int{}
	n := 0
	for k, forms := range load().byFirst {
		if !strings.HasPrefix(k, w) {
			continue
		}
		for _, f := range forms {
			if f.polish && !f.entry.brand && len(f.words) == 1 {
				count[f.entry.section]++
				n++
			}
		}
	}
	var top Section
	for s, c := range count {
		if top == "" || c > count[top] || c == count[top] && s < top {
			top = s
		}
	}
	if n > 0 && float64(count[top]) >= float64(n)*0.8 {
		return top
	}
	return ""
}
