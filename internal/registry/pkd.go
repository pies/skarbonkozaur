package registry

import (
	"strings"

	"skarbonkozaur/internal/logic"
)

// pkd2007 are categories by the start of a PKD 2007 code (digits only: "5610" is 56.10), the longest that fits.
// Wholesale, making things and the like say nothing about what a household buys, so they aren't here.
var pkd2007 = map[string]string{
	"4511": "CAR", "4519": "CAR", "452": "CAR/SERVICE", "453": "CAR/SERVICE", "454": "CAR",
	"4711": "GROCERIES", "4719": "SHOPPING", "472": "GROCERIES", "4730": "CAR/FUEL",
	"474": "SHOPPING/ELECTRONICS", "4751": "SHOPPING", "4752": "HOUSEHOLD/DIY", "4753": "HOUSEHOLD/FURNITURE",
	"4754": "HOUSEHOLD/KITCHEN", "4759": "HOUSEHOLD/FURNITURE", "4761": "ENTERTAINMENT/BOOKS", "4762": "ENTERTAINMENT/BOOKS",
	"4763": "ENTERTAINMENT", "4764": "ENTERTAINMENT/SPORT", "4765": "KIDS/TOYS", "4771": "SHOPPING/CLOTHES",
	"4772": "SHOPPING/CLOTHES", "4773": "HEALTH/MEDICINE", "4774": "HEALTH", "4775": "PERSONAL_CARE/COSMETICS",
	"4776": "GIFTS/FLOWERS", "4777": "SHOPPING/JEWELLERY", "4778": "SHOPPING", "4779": "SHOPPING", "478": "SHOPPING",
	"479": "SHOPPING",
	"4910": "TRANSPORT/PUBLIC", "4931": "TRANSPORT/PUBLIC", "4932": "TRANSPORT/TAXI", "4939": "TRANSPORT/PUBLIC",
	"5110": "TRAVEL", "5221": "TRANSPORT/PARKING",
	"55": "TRAVEL/HOTELS", "5610": "EATING_OUT/RESTAURANTS", "56": "EATING_OUT", "5630": "EATING_OUT",
	"5914": "ENTERTAINMENT/CINEMA", "61": "BILLS", "65": "INSURANCE", "68": "HOUSING", "69": "FEES_TAXES",
	"7420": "ENTERTAINMENT", "75": "PETS/VET", "7711": "CAR", "79": "TRAVEL",
	"8121": "HOUSEHOLD", "8122": "HOUSEHOLD", "851": "KIDS/SCHOOL", "85": "EDUCATION", "8553": "EDUCATION",
	"8621": "HEALTH/DOCTORS", "8622": "HEALTH/DOCTORS", "8623": "HEALTH/DENTIST", "86": "HEALTH", "8891": "KIDS/SCHOOL",
	"90": "ENTERTAINMENT/EVENTS", "91": "ENTERTAINMENT/OUTINGS", "931": "ENTERTAINMENT/SPORT", "932": "ENTERTAINMENT",
	"95": "HOUSEHOLD", "9601": "PERSONAL_CARE", "9602": "PERSONAL_CARE/HAIR", "9604": "PERSONAL_CARE",
	"35": "HOUSING", "36": "HOUSING", "37": "HOUSING", "38": "HOUSING", "43": "HOUSEHOLD/DIY",
}

// pkd2025 are those of PKD 2025's divisions that mean the same as in PKD 2007; its classes moved about, so only
// divisions are trusted.
var pkd2025 = map[string]string{
	"55": "TRAVEL/HOTELS", "56": "EATING_OUT", "61": "BILLS", "65": "INSURANCE", "68": "HOUSING", "69": "FEES_TAXES",
	"75": "PETS/VET", "79": "TRAVEL", "85": "EDUCATION", "86": "HEALTH", "35": "HOUSING", "36": "HOUSING",
}

// PKDCategory is the category for a PKD code ("56.10.A", "5610A") of the given year ("2007", "2025", or "" for 2007).
func PKDCategory(code, year string) logic.Category {
	d := onlyDigits(code)
	table := pkd2007
	if strings.Contains(year, "2025") {
		table = pkd2025
	}
	for n := len(d); n >= 2; n-- {
		if c, ok := table[d[:n]]; ok {
			return logic.CategoryOf(c)
		}
	}
	return ""
}
