package travel

import "strings"

// otherNames are country names in common use that differ from the ones the place services give. The key is the ISO code.
var otherNames = map[string][]string{
	"AE": {"uae", "emirates"},
	"BA": {"bosnia"},
	"BN": {"brunei darussalam"},
	"CD": {"dr congo", "drc", "congo-kinshasa", "democratic republic of the congo"},
	"CG": {"congo", "congo-brazzaville", "the congo"},
	"CI": {"cote d'ivoire"},
	"CV": {"cape verde"},
	"CZ": {"czech republic"},
	"GB": {"uk", "great britain", "britain", "england", "scotland", "wales", "northern ireland"},
	"HK": {"hong kong", "hong kong sar", "china"},
	"KR": {"korea"},
	"LA": {"lao pdr"},
	"MK": {"macedonia"},
	"MM": {"burma"},
	"MO": {"macau", "macao", "macau sar", "macao sar", "china"},
	"NL": {"holland"},
	"PS": {"palestine", "palestinian territories", "state of palestine"},
	"RU": {"russian federation"},
	"SZ": {"swaziland"},
	"TL": {"east timor"},
	"TR": {"turkey", "turkiye"},
	"US": {"usa", "united states of america", "america"},
	"VA": {"vatican", "holy see"},
	"VN": {"viet nam"},
}

var plainLetters = strings.NewReplacer("ü", "u", "ô", "o", "ç", "c", "é", "e", "ã", "a", "í", "i", "’", "'", ".", "")

func plainCountry(s string) string {
	s = plainLetters.Replace(strings.ToLower(strings.TrimSpace(s)))
	return strings.TrimPrefix(strings.TrimPrefix(s, "the "), "republic of ")
}

// sameCountry says whether a traveller's or model's word for a country means the one that a service returned.
// A service may leave the name out, as Open-Meteo does for Hong Kong.
func sameCountry(asked, name, code string) bool {
	a := plainCountry(asked)
	if a == plainCountry(name) || strings.EqualFold(a, code) {
		return true
	}
	for _, other := range otherNames[strings.ToUpper(code)] {
		if a == plainCountry(other) {
			return true
		}
	}
	return false
}
