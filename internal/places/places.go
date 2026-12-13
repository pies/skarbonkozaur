// Package places looks businesses up by name in OpenStreetMap's data for Poland, downloaded once (see Download) and
// searched here: nothing about the user's payments leaves the computer.
package places

import (
	"math"
	"strings"

	"skarbonkozaur/internal/logic"
)

// Spot is a point on the map.
type Spot struct{ Lat, Lon float64 }

// Km is how far another spot is, in kilometres.
func (s Spot) Km(o Spot) float64 {
	x := rad(o.Lon-s.Lon) * math.Cos(rad((s.Lat+o.Lat)/2))
	return 6371 * math.Hypot(x, rad(o.Lat-s.Lat))
}

func rad(d float64) float64 { return d * math.Pi / 180 }

// Place is a business on the map that could be the payee. Type is OpenStreetMap's word for it ("pharmacy").
type Place struct {
	Name     string         `json:"name"`
	Type     string         `json:"type"`
	Category logic.Category `json:"category"`
	Town     string         `json:"town"`
	Km       int            `json:"km"` // from home
	// Sure: the whole name, at most one word more, within 30 km of where it was paid.
	Sure bool `json:"sure"`
}

// match is how a place's name (title) fits the name asked: whole is every asked word in the title (a last word may be
// cut), extra how many more real words the title has; part is the title's real words all in the asked name ("Popeyes"
// for "POPEYES CH BLUE"), unless they are only first names or a town: "Agnieszka" and "Elbląg 1" say nothing.
func match(asked, title []string) (whole bool, extra int, part bool) {
	within := func(a, b []string) bool {
		for i, w := range a {
			if has(b, w) {
				continue
			}
			if i == len(a)-1 && i > 0 && len(w) >= 3 && prefixOf(b, w) {
				continue
			}
			return false
		}
		return len(a) > 0
	}
	var real []string
	n := 0
	names := true
	for _, w := range title {
		if len(w) >= 3 {
			real = append(real, w)
			n += len(w)
			if !has(asked, w) {
				extra++
			}
			if _, town := logic.CityIn(w); !logic.IsFirstName(w) && town == "" {
				names = false
			}
		}
	}
	whole = within(asked, title)
	part = !whole && len(real) > 0 && n >= 5 && !names && within(real, asked)
	return whole, extra, part
}

func matches(asked, title []string) bool {
	whole, _, part := match(asked, title)
	return whole || part
}

func has(ws []string, w string) bool {
	for _, x := range ws {
		if x == w {
			return true
		}
	}
	return false
}

func prefixOf(ws []string, w string) bool {
	for _, x := range ws {
		if strings.HasPrefix(x, w) {
			return true
		}
	}
	return false
}

// Category is the category for OpenStreetMap's kind of place; "" for what isn't a business (streets, villages...).
func Category(key, value string) logic.Category {
	at := logic.CategoryOf
	in := func(v string, xs ...string) bool { return has(xs, v) }
	switch key {
	case "healthcare":
		return at("HEALTH/DOCTORS")
	case "amenity":
		switch {
		case value == "pharmacy":
			return at("HEALTH/MEDICINE")
		case value == "dentist":
			return at("HEALTH/DENTIST")
		case in(value, "doctors", "clinic", "hospital"):
			return at("HEALTH/DOCTORS")
		case value == "restaurant":
			return at("EATING_OUT/RESTAURANTS")
		case in(value, "fast_food", "food_court"):
			return at("EATING_OUT/FAST_FOOD")
		case in(value, "cafe", "ice_cream"):
			return at("EATING_OUT/CAFES")
		case in(value, "bar", "pub", "biergarten"):
			return logic.EatingOut
		case value == "fuel":
			return at("CAR/FUEL")
		case value == "car_wash":
			return at("CAR/WASH")
		case value == "vehicle_inspection":
			return at("CAR/SERVICE")
		case value == "car_rental":
			return logic.Car
		case value == "parking":
			return at("TRANSPORT/PARKING")
		case value == "taxi":
			return at("TRANSPORT/TAXI")
		case in(value, "bus_station", "ferry_terminal"):
			return at("TRANSPORT/PUBLIC")
		case value == "bicycle_rental":
			return at("TRANSPORT/SHARED")
		case in(value, "kindergarten", "childcare"):
			return at("KIDS/SCHOOL")
		case in(value, "school", "university", "college", "music_school", "language_school", "driving_school", "library", "prep_school"):
			return logic.Education
		case value == "cinema":
			return at("ENTERTAINMENT/CINEMA")
		case value == "theatre":
			return at("ENTERTAINMENT/EVENTS")
		case in(value, "arts_centre", "nightclub", "casino", "events_venue", "community_centre"):
			return logic.Entertain
		case value == "veterinary":
			return at("PETS/VET")
		case value == "animal_boarding":
			return logic.Pets
		case in(value, "place_of_worship", "social_facility"):
			return at("GIFTS/CHARITY")
		case in(value, "townhall", "courthouse", "post_office"):
			return logic.FeesTaxes
		case in(value, "atm", "bank"):
			return logic.Cash
		}
		return ""
	case "shop":
		switch {
		case in(value, "supermarket", "convenience", "bakery", "butcher", "greengrocer", "deli", "seafood", "pastry", "confectionery", "alcohol",
			"beverages", "dairy", "cheese", "farm", "frozen_food", "health_food", "wholesale", "coffee", "tea", "chocolate", "general", "kiosk",
			"wine", "spices"):
			return logic.Groceries
		case value == "hairdresser":
			return at("PERSONAL_CARE/HAIR")
		case value == "beauty":
			return at("PERSONAL_CARE/BEAUTICIAN")
		case in(value, "cosmetics", "chemist", "perfumery"):
			return at("PERSONAL_CARE/COSMETICS")
		case in(value, "massage", "tattoo", "dry_cleaning", "laundry"):
			return logic.PersonalCare
		case in(value, "car_repair", "car_parts", "tyres"):
			return at("CAR/SERVICE")
		case in(value, "car", "motorcycle"):
			return logic.Car
		case value == "pet":
			return at("PETS/SUPPLIES")
		case value == "pet_grooming":
			return logic.Pets
		case value == "optician":
			return at("HEALTH/OPTICIAN")
		case in(value, "medical_supply", "hearing_aids", "herbalist"):
			return logic.Health
		case in(value, "doityourself", "hardware", "paint", "flooring", "tiles", "trade", "electrical", "doors"):
			return at("HOUSEHOLD/DIY")
		case in(value, "furniture", "interior_decoration", "curtain", "carpet", "lighting", "bed", "fireplace"):
			return at("HOUSEHOLD/FURNITURE")
		case in(value, "kitchen", "houseware", "appliance"):
			return at("HOUSEHOLD/KITCHEN")
		case value == "garden_centre":
			return at("HOUSEHOLD/GARDEN")
		case value == "bathroom_furnishing":
			return logic.HouseholdGoods
		case value == "florist":
			return at("GIFTS/FLOWERS")
		case value == "gift":
			return logic.Gifts
		case value == "travel_agency":
			return logic.Travel
		case in(value, "mobile_phone", "telecommunication"):
			return logic.Bills
		case value == "ticket":
			return at("ENTERTAINMENT/EVENTS")
		case value == "toys":
			return at("KIDS/TOYS")
		case value == "baby_goods":
			return at("KIDS/BABY")
		case value == "books":
			return at("ENTERTAINMENT/BOOKS")
		case in(value, "clothes", "shoes", "boutique", "fashion"):
			return at("SHOPPING/CLOTHES")
		case in(value, "electronics", "computer"):
			return at("SHOPPING/ELECTRONICS")
		case value == "jewelry":
			return at("SHOPPING/JEWELLERY")
		case value == "stationery":
			return at("SHOPPING/OFFICE")
		case in(value, "sports", "bicycle"):
			return at("ENTERTAINMENT/SPORT")
		case value == "vacant":
			return ""
		}
		return logic.Shopping
	case "tourism":
		if in(value, "hotel", "hostel", "guest_house", "apartment", "motel", "camp_site", "chalet", "caravan_site") {
			return at("TRAVEL/HOTELS")
		}
		if in(value, "information", "artwork", "viewpoint") {
			return ""
		}
		return at("ENTERTAINMENT/OUTINGS")
	case "leisure":
		if in(value, "park", "garden", "pitch", "playground", "nature_reserve") {
			return ""
		}
		return logic.Entertain
	case "craft":
		return at("HOUSEHOLD/DIY")
	case "office":
		switch {
		case value == "insurance":
			return logic.Insurance
		case in(value, "tax_advisor", "accountant", "lawyer", "notary", "government"):
			return logic.FeesTaxes
		case value == "telecommunication":
			return logic.Bills
		case in(value, "therapist", "physician"):
			return at("HEALTH/DOCTORS")
		case value == "educational_institution":
			return logic.Education
		case in(value, "ngo", "charity", "association"):
			return at("GIFTS/CHARITY")
		case in(value, "energy_supplier", "water_utility", "property_management"):
			return logic.Housing
		}
	}
	return ""
}
