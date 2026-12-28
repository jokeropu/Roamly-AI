package travel

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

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

var plainLetters = strings.NewReplacer("ø", "o", "ł", "l", "đ", "d", "ı", "i", "æ", "ae", "ß", "ss", "’", "'", "‘", "'", ".", "", "-", " ")

// plain makes names comparable: no accents, capital letters, hyphens or full stops.
func plain(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(strings.TrimSpace(s))) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	return plainLetters.Replace(b.String())
}

// latin says whether most letters of a name are ones that a reader of English can read.
func latin(s string) bool {
	yes, all := 0, 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			all++
			if unicode.Is(unicode.Latin, r) {
				yes++
			}
		}
	}
	return yes*2 >= all
}

func plainCountry(s string) string {
	return strings.TrimPrefix(strings.TrimPrefix(plain(s), "the "), "republic of ")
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
