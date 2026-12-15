package budget

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"skarbonkozaur/internal/ai"
	"skarbonkozaur/internal/logic"
	"skarbonkozaur/internal/places"
	"skarbonkozaur/internal/registry"
)

// Businesses the app isn't sure of are recognised by themselves, before the user is asked: the name, town and card
// code are read from the payment, the business is looked up in the public registers (by the account paid, or by name)
// and on the map (OpenStreetMap) near where it was paid, and Claude,
// when it has a key, searches the web and picks a category, or makes a new one. Only businesses: people's names are
// never sent anywhere without the user asking.

// MapOn says if businesses are looked up on the map. On unless the user turns it off.
func (b *Budget) MapOn() bool { return b.setting("places.off") == "" }

func (b *Budget) SetMapOn(on bool) error {
	v := ""
	if !on {
		v = "1"
	}
	return b.setSetting("places.off", v)
}

// HomeTown is the town set by the user, or else the one most card payments were made in; "" when there is none.
func (b *Budget) HomeTown() string {
	if t := b.setting("home.town"); t != "" {
		return t
	}
	return b.guessedHome()
}

// OwnHomeTown is the town the user set; "" when the app guesses it.
func (b *Budget) OwnHomeTown() string { return b.setting("home.town") }

func (b *Budget) SetHomeTown(t string) error { return b.setSetting("home.town", strings.TrimSpace(t)) }

func (b *Budget) guessedHome() string {
	rows, err := b.db.Query("SELECT counterparty, description FROM payment WHERE amount < 0 ORDER BY day DESC LIMIT 2000")
	if err != nil {
		return ""
	}
	defer rows.Close()
	count := map[string]int{}
	best := ""
	for rows.Next() {
		var c, d string
		if rows.Scan(&c, &d) != nil {
			return ""
		}
		if t := logic.ReadBankText(c, d).Town; t != "" {
			count[t]++
			if count[t] > count[best] {
				best = t
			}
		}
	}
	return best
}

// PlacesURL is where the file of businesses is downloaded from: made each month from OpenStreetMap by cmd/places.
var PlacesURL = "https://github.com/pies/skarbonkozaur/releases/download/places/places-pl.tsv.gz"

// placesAge is how old the file may get before a new one is downloaded.
const placesAge = 35 * 24 * time.Hour

// places is the map's businesses: downloaded the first time and then monthly, kept in the data dir. nil when the
// map is off or there is no file.
func (b *Budget) places() *places.Index {
	if !b.MapOn() {
		return nil
	}
	if b.Places != nil || b.dir == "" {
		return b.Places
	}
	path := filepath.Join(b.dir, "places-pl.tsv.gz")
	if st, err := os.Stat(path); err != nil || time.Since(st.ModTime()) > placesAge {
		if err := places.Download(PlacesURL, path); err != nil {
			b.Log("Mapa: nie udało się pobrać firm: %v", err)
		}
	}
	ix, err := places.Load(path)
	if err != nil {
		if !os.IsNotExist(err) {
			b.Log("Mapa: %v", err)
		}
		return nil
	}
	b.Places = ix
	return ix
}

// onMap is the businesses on the map that could be the one named, paid in town (or "", near home).
func (b *Budget) onMap(name, town, home string) []places.Place {
	ix := b.places()
	if ix == nil || name == "" {
		return nil
	}
	if town == "" {
		town = home
	}
	near, ok := ix.Town(town)
	if !ok {
		return nil
	}
	from := near
	if h, ok := ix.Town(home); ok {
		from = h
	}
	return ix.Find(name, near, from)
}

// MaxRecognise is how many businesses one run recognises at most: the map asks to be used gently, and Claude costs money.
const MaxRecognise = 100

// Recognise recognises the businesses waiting to be sorted out that weren't tried yet, and sorts their payments again.
// Returns how many it found a category for.
func (b *Budget) Recognise() (int, error) {
	list, err := b.Unsorted()
	if err != nil {
		return 0, err
	}
	all, err := b.ideas("payee")
	if err != nil {
		return 0, err
	}
	withAI := b.HasAI()
	home := b.HomeTown()
	var subjects []string
	var things []ai.Unknown
	var maps [][]places.Place
	var firms []*registry.Firm
	var errs []error
	rs := &registerSearch{b: b, r: b.registers()}
	for _, u := range list {
		if u.Person || len(things) >= MaxRecognise {
			continue
		}
		subject := u.Key
		if subject == "" {
			subject = "id:" + u.First
		}
		// Asked before: by Claude, or (without Claude) on the map.
		if i, ok := all[subject]; ok && (i.Source == "claude" || !withAI) {
			continue
		}
		p, err := b.Payment(u.First)
		if err != nil {
			return 0, err
		}
		name := logic.SearchName(p.Counterparty, p.Description)
		town := u.Town
		// A town in the name ("TUTTI SANTI ELBLAG") is where it was paid, not part of its name.
		if rest, t := logic.CityIn(name); t != "" && rest != "" && (town == "" || logic.Key(t) == logic.Key(town)) {
			name, town = rest, t
		}
		if strings.TrimSpace(name) == "" {
			name = u.Name
		}
		found := b.onMap(name, town, home)
		thing := ai.Unknown{Kind: "business", Name: name, Where: town, CardCode: p.MCC, Note: p.Note}
		for _, f := range found {
			s := f.Name + " (" + f.Type + ")"
			if f.Town != "" {
				s += ", " + f.Town
			}
			if home != "" {
				s += ", " + itoa(f.Km) + " km from home"
			}
			thing.Map = append(thing.Map, s)
		}
		firm, err := rs.find(p, name, town)
		if err != nil {
			errs = append(errs, err)
		}
		if firm != nil {
			thing.Register = describe(firm)
		}
		subjects = append(subjects, subject)
		things = append(things, thing)
		maps = append(maps, found)
		firms = append(firms, firm)
	}
	if len(things) == 0 {
		return 0, errors.Join(errs...)
	}

	got := make([]bool, len(things))
	if withAI {
		brain := b.brain()
		for start := 0; start < len(things); start += ai.Batch {
			end := min(start+ai.Batch, len(things))
			batch := things[start:end]
			if s, ok := brain.(ai.Searcher); ok {
				web, err := ai.Research(s, batch)
				if err != nil {
					b.Log("Claude, wyszukiwanie: %v", err)
				}
				for i, w := range web {
					batch[i].Web = w
				}
			}
			if _, err := b.ask("payee", subjects[start:end], batch); err != nil {
				errs = append(errs, err)
				break
			}
			for k := start; k < end; k++ {
				if i, ok := b.IdeaOf("payee", subjects[k]); ok && len(i.Options) > 0 {
					got[k] = true
					// A new category Claude is sure of is made, so its payments go there now.
					if i.Sure {
						if err := b.keep(i.Options[0]); err != nil {
							return 0, err
						}
					}
				}
			}
		}
	}
	// Without Claude, or where it had no idea: what the register says it officially does, or else what the map says,
	// if it says it clearly.
	for _, from := range []string{"register", "map"} {
		var subs []string
		var ts []ai.Unknown
		var ideas []*ai.Idea
		for k := range things {
			if got[k] {
				continue
			}
			var i *ai.Idea
			if from == "register" {
				i = registerIdea(firms[k])
			} else {
				i = mapIdea(maps[k])
			}
			if i != nil {
				subs, ts, ideas = append(subs, subjects[k]), append(ts, things[k]), append(ideas, i)
				got[k] = true
			}
		}
		if len(ideas) > 0 {
			if err := b.saveIdeasFrom(from, "payee", subs, ts, ideas); err != nil {
				return 0, err
			}
		}
	}
	found := 0
	for _, g := range got {
		if g {
			found++
		}
	}
	if found > 0 {
		if err := b.Resort(true); err != nil {
			return found, err
		}
		b.changed("payments")
	}
	b.Log("Rozpoznawanie firm: %d z %d", found, len(things))
	return found, errors.Join(errs...)
}

// registerIdea is what a register says a business does, when its kind says which category: sure, since it was found
// by the account paid, or as the only one of its name in the town.
func registerIdea(f *registry.Firm) *ai.Idea {
	if f == nil || f.Category() == "" {
		return nil
	}
	return &ai.Idea{Name: f.Name, What: "W rejestrze: " + describe(f), Sure: true, Options: []logic.Category{f.Category()}}
}

// mapIdea is what the map says a business is: sure when the nearest is surely it and every place found is the same kind.
func mapIdea(found []places.Place) *ai.Idea {
	if len(found) == 0 {
		return nil
	}
	var options []logic.Category
	for _, f := range found {
		if f.Category != "" && !hasCategory(options, f.Category) {
			options = append(options, f.Category)
		}
	}
	if len(options) == 0 {
		return nil
	}
	f := found[0]
	what := "Na mapie: " + f.Name
	if f.Town != "" {
		what += ", " + f.Town
	}
	return &ai.Idea{Name: f.Name, What: what, Sure: f.Sure && len(options) == 1, Options: options}
}

func hasCategory(cs []logic.Category, c logic.Category) bool {
	for _, x := range cs {
		if x == c {
			return true
		}
	}
	return false
}
