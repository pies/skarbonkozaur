package logic

import (
	"embed"
	"sort"
	"strings"
	"sync"
)

//go:embed data/*.txt
var data embed.FS

func file(name string) string {
	b, err := data.ReadFile("data/" + name)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// Category is what money was spent on: a path in a tree of any depth ("ENTERTAINMENT/BOOKS/AUDIOBOOKS"). The built-in tree
// is data/categories.txt; the user's own branches carry their title in the path ("ENTERTAINMENT/~Board games").
// The zero value is no category.
type Category string

type node struct {
	en, pl string
	order  int
}

var tree = sync.OnceValue(func() map[string]node {
	out := map[string]node{}
	var open []string
	for _, line := range strings.Split(file("categories.txt"), "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "|")
		depth := (len(line) - len(strings.TrimLeft(line, " "))) / 2
		if len(open) > depth {
			open = open[:depth]
		}
		open = append(open, strings.TrimSpace(parts[0]))
		out[strings.Join(open, "/")] = node{strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2]), len(out)}
	}
	return out
})

const (
	Groceries      Category = "GROCERIES"
	EatingOut      Category = "EATING_OUT"
	Housing        Category = "HOUSING"
	Bills          Category = "BILLS"
	Digital        Category = "DIGITAL"
	Transport      Category = "TRANSPORT"
	Car            Category = "CAR"
	Health         Category = "HEALTH"
	PersonalCare   Category = "PERSONAL_CARE"
	Shopping       Category = "SHOPPING"
	HouseholdGoods Category = "HOUSEHOLD"
	Entertain      Category = "ENTERTAINMENT"
	Travel         Category = "TRAVEL"
	Kids           Category = "KIDS"
	PocketMoney    Category = "KIDS/POCKET_MONEY"
	Pets           Category = "PETS"
	Education      Category = "EDUCATION"
	Gifts          Category = "GIFTS"
	Insurance      Category = "INSURANCE"
	FeesTaxes      Category = "FEES_TAXES"
	Cash           Category = "CASH"
	Other          Category = "OTHER"
	Income         Category = "INCOME"
	Transfers      Category = "TRANSFERS"
	Loans          Category = "LOANS"
	Savings        Category = "SAVINGS"
	Family         Category = "FAMILY"
)

// moves are the roots of money that only moves: neither spending nor income... except INCOME, which is income.
var moves = map[Category]bool{Income: true, Transfers: true, Savings: true, Family: true}

func (c Category) Parent() Category {
	if i := strings.LastIndexByte(string(c), '/'); i >= 0 {
		return c[:i]
	}
	return ""
}

func (c Category) Root() Category {
	if i := strings.IndexByte(string(c), '/'); i >= 0 {
		return c[:i]
	}
	return c
}

func (c Category) Depth() int { return strings.Count(string(c), "/") }

// Path is from the root down to c.
func (c Category) Path() []Category {
	var out []Category
	for x := c; x != ""; x = x.Parent() {
		out = append([]Category{x}, out...)
	}
	return out
}

// Spending is false for money that only moves (income, own transfers, savings, the family's).
func (c Category) Spending() bool { return c != "" && !moves[c.Root()] }

// Own is made by the user.
func (c Category) Own() bool {
	s := string(c)
	return strings.HasPrefix(s[strings.LastIndexByte(s, '/')+1:], "~")
}

// In is c or one under other.
func (c Category) In(other Category) bool {
	return c == other || strings.HasPrefix(string(c), string(other)+"/")
}

func (c Category) Label(polish bool) string {
	s := string(c)
	if c.Own() {
		return s[strings.LastIndexByte(s, '/')+2:]
	}
	if n, ok := tree()[s]; ok {
		if polish {
			return n.pl
		}
		return n.en
	}
	return s
}

func (c Category) PathLabel(polish bool) string {
	var parts []string
	for _, p := range c.Path() {
		parts = append(parts, p.Label(polish))
	}
	return strings.Join(parts, " › ")
}

// Less is the order of categories.txt; the user's own come after their built-in siblings, by title.
func (c Category) Less(o Category) bool {
	a, b := c.Path(), o.Path()
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] == b[i] {
			continue
		}
		na, okA := tree()[string(a[i])]
		nb, okB := tree()[string(b[i])]
		switch {
		case okA && okB:
			return na.order < nb.order
		case okA != okB:
			return okA
		}
		return strings.ToLower(string(a[i])) < strings.ToLower(string(b[i]))
	}
	return len(a) < len(b)
}

// CategoryOf is the category at a saved path, or the nearest one above it that exists; "" for anything else.
func CategoryOf(name string) Category {
	found := ""
	for _, part := range strings.Split(name, "/") {
		next := part
		if found != "" {
			next = found + "/" + part
		}
		if _, ok := tree()[next]; !ok && !(len(part) > 1 && strings.HasPrefix(part, "~")) {
			break
		}
		found = next
	}
	return Category(found)
}

// OwnCategory is the user's category called title under parent ("" at the top), or the built-in one with that title.
func OwnCategory(parent Category, title string) Category {
	t := strings.Join(strings.Fields(strings.ReplaceAll(title, "/", " ")), " ")
	if t == "" {
		return ""
	}
	for _, c := range Children(parent) {
		if strings.EqualFold(c.Label(false), t) || strings.EqualFold(c.Label(true), t) {
			return c
		}
	}
	if parent == "" {
		return Category("~" + t)
	}
	return parent + Category("/~"+t)
}

// Proposed is a path suggested from outside (Claude): existing steps, then at most two new ones ("~Title"); "" if it makes no sense.
func Proposed(path string) Category {
	var at Category
	added := 0
	for _, part := range strings.Split(path, "/") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		next := Category(part)
		if at != "" {
			next = at + "/" + Category(part)
		}
		if known := CategoryOf(string(next)); !strings.HasPrefix(part, "~") && known != "" && strings.HasSuffix(string(known), part) && known != at {
			at = known
			continue
		}
		if !strings.HasPrefix(part, "~") {
			return ""
		}
		title := strings.TrimSpace(part[1:])
		if n := len([]rune(title)); n < 2 || n > 40 {
			return ""
		}
		at = OwnCategory(at, title)
		if at.Own() {
			added++
		}
	}
	if at == Other || added > 2 || at.Depth() > 4 {
		return ""
	}
	return at
}

// BuiltIn is every built-in category, in the file's order.
var BuiltIn = sync.OnceValue(func() []Category {
	out := make([]Category, 0, len(tree()))
	for k := range tree() {
		out = append(out, Category(k))
	}
	sort.Slice(out, func(i, j int) bool { return tree()[string(out[i])].order < tree()[string(out[j])].order })
	return out
})

// Children are the built-in categories right under parent ("" for the roots).
func Children(parent Category) []Category {
	var out []Category
	for _, c := range BuiltIn() {
		if c.Parent() == parent {
			out = append(out, c)
		}
	}
	return out
}
