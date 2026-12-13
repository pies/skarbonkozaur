package places

import (
	"strings"
	"testing"
)

const file = "B\t50.07000\t19.95000\tApteka Gemini\tamenity=pharmacy\tKraków\n" +
	"B\t50.07000\t19.95000\tGemini Park\tleisure=park\t\n" +
	"B\t52.20000\t21.00000\tApteka Gemini\tamenity=pharmacy\tWarszawa\n" +
	"B\t50.06000\t19.94000\tKwiaciarnia Róża\tshop=florist\tKraków\n" +
	"T\t50.06000\t19.94000\tKraków\n" +
	"T\t52.20000\t21.00000\tWarszawa\n" +
	"T\t49.00000\t20.00000\tKraków\n"

func TestFind(t *testing.T) {
	ix, err := Read(strings.NewReader(file))
	if err != nil || ix.Len() != 4 {
		t.Fatal(err)
	}
	home, ok := ix.Town("KRAKOW")
	if !ok || home.Lat != 50.06 {
		t.Fatal(home, ok)
	}
	found := ix.Find("APTEKA GEMINI", home, home)
	if len(found) != 1 || found[0].Category != "HEALTH/MEDICINE" || found[0].Town != "Kraków" || found[0].Km > 2 {
		t.Fatalf("%+v", found)
	}
	// Only the name's own word, cut by the card terminal.
	if f := ix.Find("ROZA", home, home); len(f) != 1 || f[0].Category != "GIFTS/FLOWERS" {
		t.Fatalf("%+v", f)
	}
	if !matches([]string{"apteka", "gemi"}, []string{"apteka", "gemini"}) || matches([]string{"apteka", "zdrowie"}, []string{"apteka", "gemini"}) {
		t.Error("matches")
	}
	if Category("highway", "bus_stop") != "" || Category("shop", "hairdresser") != "PERSONAL_CARE/HAIR" {
		t.Error("category")
	}
}
