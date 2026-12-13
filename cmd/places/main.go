// Command places makes the app's file of businesses and towns from OpenStreetMap data (a .osm.pbf from
// download.geofabrik.de): places poland-latest.osm.pbf places-pl.tsv.gz
//
// Only named businesses of the kinds the app has a category for are kept, with their place, kind and town; shops drawn
// as buildings get their middle. Data © OpenStreetMap contributors, under the ODbL.
package main

import (
	"bufio"
	"compress/gzip"
	"context"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"

	"github.com/paulmach/osm"
	"github.com/paulmach/osm/osmpbf"

	"skarbonkozaur/internal/places"
)

var keys = []string{"shop", "amenity", "healthcare", "craft", "office", "tourism", "leisure"}

// kind is the tag that makes it a business the app can place ("shop=florist"); "" for anything else.
func kind(tags osm.Tags) string {
	if tags.Find("name") == "" {
		return ""
	}
	for _, k := range keys {
		if v := tags.Find(k); v != "" && places.Category(k, v) != "" {
			return k + "=" + v
		}
	}
	return ""
}

var townRank = map[string]int{"city": 0, "town": 1, "village": 2}

type town struct {
	rank     int
	name     string
	lat, lon float64
}

func scan(path string, each func(osm.Object)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	s := osmpbf.New(context.Background(), f, runtime.GOMAXPROCS(0))
	defer s.Close()
	for s.Scan() {
		each(s.Object())
	}
	return s.Err()
}

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "places input.osm.pbf... output.tsv.gz")
		os.Exit(2)
	}
	inputs, output := os.Args[1:len(os.Args)-1], os.Args[len(os.Args)-1]
	out, err := os.Create(output)
	if err != nil {
		fail(err)
	}
	z := gzip.NewWriter(out)
	w := bufio.NewWriter(z)
	var towns []town
	n := 0
	line := func(lat, lon float64, tags osm.Tags, k string) {
		city := tags.Find("addr:city")
		if city == "" {
			city = tags.Find("addr:place")
		}
		clean := func(s string) string { return strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(s) }
		fmt.Fprintf(w, "B\t%.5f\t%.5f\t%s\t%s\t%s\n", lat, lon, clean(tags.Find("name")), k, clean(city))
		n++
	}
	for _, in := range inputs {
		// First: businesses and towns that are points, and which points the business buildings need.
		need := map[osm.NodeID]bool{}
		err := scan(in, func(o osm.Object) {
			switch x := o.(type) {
			case *osm.Node:
				if k := kind(x.Tags); k != "" {
					line(x.Lat, x.Lon, x.Tags, k)
				}
				if r, ok := townRank[x.Tags.Find("place")]; ok && x.Tags.Find("name") != "" {
					towns = append(towns, town{r, x.Tags.Find("name"), x.Lat, x.Lon})
				}
			case *osm.Way:
				if kind(x.Tags) != "" {
					for _, wn := range x.Nodes {
						need[wn.ID] = true
					}
				}
			}
		})
		if err != nil {
			fail(err)
		}
		// Then: where those points are, and the buildings' middles.
		at := map[osm.NodeID][2]float64{}
		err = scan(in, func(o osm.Object) {
			switch x := o.(type) {
			case *osm.Node:
				if need[x.ID] {
					at[x.ID] = [2]float64{x.Lat, x.Lon}
				}
			case *osm.Way:
				k := kind(x.Tags)
				if k == "" {
					return
				}
				var lat, lon float64
				m := 0
				for _, wn := range x.Nodes {
					if p, ok := at[wn.ID]; ok {
						lat += p[0]
						lon += p[1]
						m++
					}
				}
				if m > 0 {
					line(lat/float64(m), lon/float64(m), x.Tags, k)
				}
			}
		})
		if err != nil {
			fail(err)
		}
	}
	// Cities first, so a town's name means the biggest place of that name.
	sort.SliceStable(towns, func(i, j int) bool { return towns[i].rank < towns[j].rank })
	for _, t := range towns {
		fmt.Fprintf(w, "T\t%.5f\t%.5f\t%s\n", t.lat, t.lon, t.name)
	}
	if err := w.Flush(); err != nil {
		fail(err)
	}
	if err := z.Close(); err != nil {
		fail(err)
	}
	if err := out.Close(); err != nil {
		fail(err)
	}
	fmt.Printf("%d businesses, %d towns\n", n, len(towns))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
