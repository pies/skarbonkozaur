package places

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"skarbonkozaur/internal/logic"
)

// The file is gzipped lines of tab-separated fields, made by Extract from OpenStreetMap's data:
//
//	B  lat  lon  name  key=value  town   a business ("shop=florist")
//	T  lat  lon  name                    a town or village
//
// Data © OpenStreetMap contributors, under the ODbL.

// Index is the businesses and towns of the file, in memory, to search by name.
type Index struct {
	places []place
	words  map[string][]int32 // word of a name -> its places
	towns  map[string]Spot    // by Key
}

type place struct {
	spot             Spot
	name, kind, town string
}

// Load reads a file made by Extract.
func Load(path string) (*Index, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	return Read(z)
}

// Read reads the lines of a file made by Extract, not gzipped.
func Read(r io.Reader) (*Index, error) {
	ix := &Index{words: map[string][]int32{}, towns: map[string]Spot{}}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) < 4 {
			continue
		}
		lat, err1 := strconv.ParseFloat(f[1], 64)
		lon, err2 := strconv.ParseFloat(f[2], 64)
		if err1 != nil || err2 != nil {
			continue
		}
		s := Spot{lat, lon}
		switch {
		case f[0] == "T":
			// The first of a name is kept: the file has cities first, then towns, then villages.
			if k := logic.Key(f[3]); k != "" {
				if _, ok := ix.towns[k]; !ok {
					ix.towns[k] = s
				}
			}
		case f[0] == "B" && len(f) >= 6:
			i := int32(len(ix.places))
			ix.places = append(ix.places, place{s, f[3], f[4], f[5]})
			seen := map[string]bool{}
			for _, w := range logic.Words(f[3]) {
				if !seen[w] {
					seen[w] = true
					ix.words[w] = append(ix.words[w], i)
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(ix.places) == 0 {
		return nil, fmt.Errorf("mapa: pusty plik")
	}
	return ix, nil
}

// Len is how many businesses there are.
func (ix *Index) Len() int { return len(ix.places) }

// Town is where a town is; false when there is none of that name.
func (ix *Index) Town(name string) (Spot, bool) {
	s, ok := ix.towns[logic.Key(name)]
	return s, ok
}

// Find is up to 3 businesses called name, at most about 150 km from near (where the payment was made, or home),
// the nearest first. Km on each is from home. Card payments cut long names, so the last word may be unfinished; when
// nothing has every word, the name without its last word is tried.
func (ix *Index) Find(name string, near, home Spot) []Place {
	var words []string
	for _, w := range logic.Words(name) {
		if !forms[w] && len(w) > 1 {
			words = append(words, w)
		}
	}
	if len(words) == 0 {
		return nil
	}
	tries := []int{len(words)}
	if len(words) >= 3 {
		tries = append(tries, len(words)-1)
	}
	for _, n := range tries {
		some := words[:n]
		type found struct {
			p    Place
			dist float64
		}
		var all []found
		seen := map[int32]bool{}
		for _, w := range some {
			for _, i := range ix.words[w] {
				if seen[i] {
					continue
				}
				seen[i] = true
				p := ix.places[i]
				d := p.spot.Km(near)
				if d > 150 {
					continue
				}
				whole, extra, part := match(some, logic.Words(p.name))
				if !whole && !part {
					continue
				}
				key, value, _ := strings.Cut(p.kind, "=")
				c := Category(key, value)
				if c == "" {
					continue
				}
				sure := whole && extra <= 1 && d <= 30 && n == len(words)
				all = append(all, found{Place{p.name, strings.ReplaceAll(value, "_", " "), c, p.town, int(math.Round(p.spot.Km(home))), sure}, d})
			}
		}
		// The sure ones first, then the nearest.
		sort.SliceStable(all, func(i, j int) bool {
			if all[i].p.Sure != all[j].p.Sure {
				return all[i].p.Sure
			}
			return all[i].dist < all[j].dist
		})
		var out []Place
		kept := map[string]bool{}
		for _, f := range all {
			k := logic.Key(f.p.Name) + "|" + string(f.p.Category)
			if !kept[k] && len(out) < 3 {
				kept[k] = true
				out = append(out, f.p)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

// forms are the words of a company's legal form, which banks write and maps don't: "PHU Bagietka" is "Bagietka".
var forms = map[string]bool{"phu": true, "php": true, "fhu": true, "ppuh": true, "pphu": true, "fphu": true, "phup": true,
	"fuh": true, "zph": true, "puh": true, "sc": true, "sp": true, "zoo": true, "spolka": true, "spj": true, "ipl": true}

// Download fetches the file from url to path, through a temporary file so a broken download leaves the old one.
func Download(url, path string) error {
	c := &http.Client{Timeout: 10 * time.Minute}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Skarbonkozaur/1.0")
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("mapa: HTTP %d", res.StatusCode)
	}
	tmp := path + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, res.Body); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	// Only a file that reads is kept.
	if _, err := Load(tmp); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
