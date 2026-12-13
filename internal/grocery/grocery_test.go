package grocery

import "testing"

func TestSections(t *testing.T) {
	for name, want := range map[string]Section{
		"MLEKO UHT 3,2% 1L":    Dairy,
		"MlekoUHT b.laktozy 1": Dairy,
		"POMIDOR MALINOWY LUZ": Produce,
		"Banany luz":           Produce,
		"CHLEB ZYTNI 500G":     Bakery,
		"Ser Gouda plastry":    Dairy,
		"Woda niegaz. 1,5l":    Drinks,
		"Filet z kurczaka":     Meat,
		"Pizza mrożona":        Frozen,
	} {
		if got := Of(name); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
	if Dairy.Category() != "GROCERIES/DAIRY" || Other.Category() != "" {
		t.Error("categories")
	}
}
