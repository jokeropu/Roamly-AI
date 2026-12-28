package travel

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The replies use the names that Open-Meteo gives, which are not always the usual ones.
func TestLocateAcceptsCommonCountryNames(t *testing.T) {
	for _, c := range []struct{ place, name, country, code string }{
		{"Istanbul, Turkey", "Istanbul", "Republic of Türkiye", "TR"},
		{"Istanbul, Türkiye", "Istanbul", "Republic of Türkiye", "TR"},
		{"Amsterdam, Netherlands", "Amsterdam", "The Netherlands", "NL"},
		{"Prague, Czech Republic", "Prague", "Czechia", "CZ"},
		{"London, UK", "London", "United Kingdom", "GB"},
		{"Edinburgh, Scotland", "Edinburgh", "United Kingdom", "GB"},
		{"New York, U.S.A.", "New York", "United States", "US"},
		{"Seoul, Republic of Korea", "Seoul", "South Korea", "KR"},
		{"Hong Kong, Hong Kong", "Hong Kong", "", "HK"},
		{"Banjul, Gambia", "Banjul", "The Gambia", "GM"},
		{"Abidjan, Côte d'Ivoire", "Abidjan", "Ivory Coast", "CI"},
		{"Cancun, Mexico", "Cancún", "Mexico", "MX"},
		{"Cox's Bazar, Bangladesh", "Cox’s Bāzār", "Bangladesh", "BD"},
		{"Tokyo, jp", "Tokyo", "Japan", "JP"},
	} {
		s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/geocode" {
				t.Errorf("%s: asked %s too", c.place, r.URL.Path)
			}
			fmt.Fprintf(w, `{"results":[{"name":%q,"latitude":1,"longitude":1,"country":"Elsewhere","country_code":"XX"},{"name":%q,"latitude":2,"longitude":3,"country":%q,"country_code":%q}]}`, c.name, c.name, c.country, c.code)
		})
		if p, err := s.locate(context.Background(), c.place, Near{}); err != nil || p != (point{2, 3}) {
			t.Errorf("%s: %v %v", c.place, p, err)
		}
	}
}

// These are real replies, shortened. India has two towns called Manali, and the bigger one is not the hill station.
func TestLocateDoesNotTakeAnotherTownWithTheSameName(t *testing.T) {
	const manali = `{"results":[{"name":"Manali","latitude":13.17,"longitude":80.26,"country":"India","country_code":"IN"},{"name":"Manali","latitude":32.24,"longitude":77.19,"country":"India","country_code":"IN"}]}`
	const panaji = `{"results":[{"name":"Panāji Muwara","latitude":23.0,"longitude":73.6,"country":"India","country_code":"IN"}]}`
	const goa = `{"results":[{"lat":15.5,"lon":73.8,"city":"Panaji","country":"India","country_code":"in","result_type":"city"}]}`
	reply, second := manali, ""
	s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/geosearch" {
			io.WriteString(w, second)
			return
		}
		io.WriteString(w, reply)
	})
	ctx := context.Background()
	if p, err := s.locate(ctx, "Manali, India", Near{32.2, 77.2}); err != nil || p.Lat != 32.24 {
		t.Errorf("Manali: %v %v", p, err)
	}
	reply, second = panaji, goa
	if p, err := s.locate(ctx, "Panaji, India", Near{15.5, 73.8}); err != nil || p.Lat != 15.5 {
		t.Errorf("Panaji: %v %v", p, err)
	}
	if p, err := s.locate(ctx, "Panaji, India", Near{}); err != nil || p.Lat != 15.5 {
		t.Errorf("Panaji without a rough position: %v %v", p, err)
	}
	second = `{}`
	if p, err := s.locate(ctx, "Panaji, India", Near{15.4, 73.8}); err != nil || p.Lat != 15.4 {
		t.Errorf("the rough position was not used: %v %v", p, err)
	}
	if p, err := s.locate(ctx, "Panaji, India", Near{}); err == nil {
		t.Errorf("another town was used for Panaji: %v", p)
	}
	reply = manali
	if p, err := s.locate(ctx, "Manali, India", Near{60, 60}); err != nil || p.Lat != 13.17 {
		t.Errorf("a wrong rough position should not hide an exact match: %v %v", p, err)
	}
}

func TestLocateAsksGeoapifyForOtherSpellings(t *testing.T) {
	reply := ""
	s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/geosearch" {
			if q := r.URL.Query(); q.Get("text") != "Marrakech, Morocco" || q.Get("apiKey") != "geo-secret" {
				t.Errorf("unexpected query %v", q)
			}
			io.WriteString(w, reply)
			return
		}
		io.WriteString(w, `{}`)
	})
	reply = `{"results":[{"lat":9,"lon":9,"city":"Marrakech","country":"France","country_code":"fr","result_type":"city"},
		{"lat":8,"lon":8,"country":"Morocco","country_code":"ma","result_type":"amenity"},
		{"lat":31.6,"lon":-8,"city":"Marrakesh","country":"Morocco","country_code":"ma","result_type":"city"}]}`
	if p, err := s.locate(context.Background(), "Marrakech, Morocco", Near{}); err != nil || p != (point{31.6, -8}) {
		t.Errorf("got %v %v", p, err)
	}
	reply = `{"results":[{"lat":30,"lon":-6,"country":"Morocco","country_code":"ma","result_type":"country"}]}`
	if p, err := s.locate(context.Background(), "Marrakech, Morocco", Near{}); err == nil {
		t.Errorf("a whole country was taken for the city: %v", p)
	}
	s.Keys.Geoapify = ""
	if _, err := s.locate(context.Background(), "Marrakech, Morocco", Near{}); err == nil || !strings.Contains(err.Error(), "could not be found") {
		t.Errorf("without a key: %v", err)
	}
}

const wikidataNear = `{"results":{"bindings":[
{"i":{"value":"http://www.wikidata.org/entity/Q12506"},"n":{"value":"152"},"c":{"value":"Point(28.98 41.008333333)"}},
{"i":{"value":"http://www.wikidata.org/entity/Q1"},"n":{"value":"130"},"c":{"value":"Point(28.97 41.01)"}},
{"i":{"value":"http://www.wikidata.org/entity/Q2"},"n":{"value":"71"},"c":{"value":"Point(28.99 41.1)"}},
{"i":{"value":"http://www.wikidata.org/entity/Q3"},"n":{"value":"60"},"c":{"value":"Point(28.9 41)"}},
{"i":{"value":"http://www.wikidata.org/entity/Q4"},"n":{"value":"37"},"c":{"value":"Point(28.981 41.011)"}},
{"i":{"value":"http://www.wikidata.org/entity/Q5"},"n":{"value":"12"},"c":{"value":"Point(28.95 41.02)"}}]}}`

func wikidataDetails(q string) string {
	row := func(id, kind, name, end string) string {
		return fmt.Sprintf(`{"i":{"value":"http://www.wikidata.org/entity/%s"},"k":{"value":"http://www.wikidata.org/entity/%s"},"name":{"value":%q},"about":{"value":"about it"}%s}`, id, kind, name, end)
	}
	return `{"results":{"bindings":[` + strings.Join([]string{
		row("Q12506", "Q1370598", "Hagia Sophia", `,"end":{"value":"0532-01-16T00:00:00Z"}`),
		row("Q12506", museum, "Hagia Sophia", ""),
		row("Q1", settlement, "Constantinople", ""), row("Q1", "Q4989906", "Constantinople", ""),
		row("Q2", sportsVenue, "A Stadium", ""), row("Q2", attraction, "A Stadium", ""),
		row("Q3", "Q16560", "Demolished Palace", `,"end":{"value":"1883-01-01T00:00:00Z"}`),
		row("Q4", museum, "Archaeology Museums", ""),
		row("Q5", archaeology, "Old Ruins", ""), row("Q5", museum, "Old Ruins", ""),
	}, ",") + `]}}`
}

func TestSightsAreTheBestKnownOnes(t *testing.T) {
	broken := false
	s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/geocode":
			io.WriteString(w, `{"results":[{"name":"Istanbul","latitude":41,"longitude":28.9,"country":"Republic of Türkiye","country_code":"TR"}]}`)
		case "/wikidata":
			if broken {
				w.WriteHeader(429)
				return
			}
			q := r.FormValue("query")
			if strings.Contains(q, "wikibase:around") {
				io.WriteString(w, wikidataNear)
			} else {
				io.WriteString(w, wikidataDetails(q))
			}
		case "/geo":
			io.WriteString(w, `{"features":[{"properties":{"name":"Ayasofya","name_international":{"en":"Hagia Sophia"},"place_id":"a"}},{"properties":{"name":"Small Statue","place_id":"b","address_line2":"1 Road"}}]}`)
		}
	})
	names := func(category string, limit int) (string, string) {
		r := s.Places(context.Background(), PlaceQuery{Place: "Istanbul, Turkey", Category: category, Limit: limit})
		var out []string
		for _, p := range r.Items {
			out = append(out, p.Name)
		}
		return strings.Join(out, ", "), r.Source
	}
	if got, from := names("sights", 2); got != "Hagia Sophia, Old Ruins" || from != "Wikidata" {
		t.Errorf("sights: %s from %s", got, from)
	}
	if got, from := names("sights", 5); got != "Hagia Sophia, Old Ruins, Small Statue" || from != "Wikidata and Geoapify" {
		t.Errorf("topped up: %s from %s", got, from)
	}
	if got, _ := names("museums", 2); got != "Hagia Sophia, Archaeology Museums" {
		t.Errorf("museums: %s", got)
	}
	broken = true
	if got, _ := names("sights", 4); got != "Hagia Sophia, Old Ruins, Small Statue" {
		t.Errorf("the saved list was not used: %s", got)
	}
	s.Cache = &memCache{data: map[string][]byte{}, used: map[string]int{}}
	if got, from := names("sights", 6); got != "Hagia Sophia, Small Statue" || from != "Geoapify" {
		t.Errorf("without Wikidata: %s from %s", got, from)
	}
	s.Keys.Geoapify = ""
	if r := s.Places(context.Background(), PlaceQuery{Place: "Istanbul, Turkey", Category: "sights", Limit: 7}); r.Status != "unavailable" || !strings.Contains(r.Reason, "Wikidata") {
		t.Errorf("without both: %+v", r)
	}
}

// Shortened from real replies for Tokyo, where most names are in Japanese.
func TestGeoapifyPrefersKnownAndReadablePlaces(t *testing.T) {
	var seen []url.Values
	s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/geocode" {
			io.WriteString(w, `{"results":[{"name":"Tokyo","latitude":35.7,"longitude":139.7,"country":"Japan","country_code":"JP"}]}`)
			return
		}
		seen = append(seen, r.URL.Query())
		if strings.Contains(r.URL.Query().Get("conditions"), "vegetarian") {
			io.WriteString(w, `{"features":[{"properties":{"name":"Green Table","place_id":"v"}}]}`)
			return
		}
		io.WriteString(w, `{"features":[
			{"properties":{"name":"ちいさな動物たちのおうち","place_id":"1"}},
			{"properties":{"name":"鳥たちのおうち2","name_international":{"en":"Aviary 2"},"place_id":"2"}},
			{"properties":{"name":"恩賜上野動物園","name_international":{"en":"Ueno Zoological Gardens"},"place_id":"3","address_line2":"Tokyo, Japan","datasource":{"raw":{"wikipedia":"ja:x","wikidata":"Q1"}}}},
			{"properties":{"name":"Ueno Zoological Gardens","place_id":"4"}}]}`)
	})
	r := s.Places(context.Background(), PlaceQuery{Place: "Tokyo, Japan", Category: "entertainment"})
	if len(r.Items) != 3 || r.Items[0].Name != "Ueno Zoological Gardens" || r.Items[0].Address != "Tokyo, Japan" || r.Items[1].Name != "Aviary 2" {
		t.Errorf("got %+v", r.Items)
	}
	r = s.Places(context.Background(), PlaceQuery{Place: "Tokyo, Japan", Category: "food", Diet: "vegetarian"})
	if len(r.Items) != 4 || r.Items[0].Diet != "vegetarian" || r.Items[1].Diet != "" {
		t.Errorf("diet: %+v", r.Items)
	}
	if len(seen) != 3 || seen[0].Get("conditions") != "named" || seen[1].Get("conditions") != "named,vegetarian" {
		t.Errorf("queries: %v", seen)
	}
}

func TestReasonsNameTheRealProblem(t *testing.T) {
	status, city := 401, `{"results":[{"name":"Tokyo","latitude":35.7,"longitude":139.7,"country":"Japan"}]}`
	s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/geocode" {
			if city == "" {
				w.WriteHeader(400)
			}
			io.WriteString(w, city)
			return
		}
		w.WriteHeader(status)
	})
	hotels := func() string {
		return s.Hotels(context.Background(), HotelQuery{Place: "Tokyo, Japan", CheckIn: "2027-03-05", CheckOut: "2027-03-08", Travellers: 1}).Reason
	}
	if got := hotels(); got != "Nuitee did not accept the key" {
		t.Error(got)
	}
	status = 429
	if got := hotels(); got != "Nuitee has reached its usage limit" {
		t.Error(got)
	}
	if got := s.Places(context.Background(), PlaceQuery{Place: "Tokyo, Japan", Category: "food"}).Reason; got != "Geoapify has reached its usage limit" {
		t.Error(got)
	}
	city = ""
	if got := hotels(); !strings.Contains(got, "finds a city") {
		t.Error(got)
	}
}

func TestWeatherHasASecondSource(t *testing.T) {
	s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/geocode":
			io.WriteString(w, `{"results":[{"name":"Istanbul","latitude":41,"longitude":29,"country":"Republic of Türkiye","country_code":"TR"}]}`)
		case "/nasa":
			if q := r.URL.Query(); q.Get("start") != "20260409" || q.Get("end") != "20260411" {
				t.Errorf("dates: %v", q)
			}
			io.WriteString(w, `{"properties":{"parameter":{"T2M_MAX":{"20260409":12.5,"20260410":9.5,"20260411":-999},"T2M_MIN":{"20260409":6.9,"20260410":6,"20260411":-999},"PRECTOTCORR":{"20260409":0.3,"20260410":-999,"20260411":0}}}}`)
		default:
			w.WriteHeader(429)
		}
	})
	r := s.Weather(context.Background(), WeatherQuery{Place: "Istanbul, Turkey", StartDate: "2027-04-09", EndDate: "2027-04-11"})
	if len(r.Items) != 2 || r.Source != "NASA POWER" || r.Items[0].Date != "2027-04-09" || r.Items[0].Kind != "last_year" || *r.Items[0].RainMM != 0.3 || r.Items[1].RainMM != nil {
		t.Errorf("got %+v", r)
	}
}

func TestLargeCityUsesTheVisitorsCentre(t *testing.T) {
	s := service(t, true, func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"results":[{"name":"Dubai","latitude":25.08,"longitude":55.31,"country":"United Arab Emirates","country_code":"AE","population":3790000}]}`)
	})
	if p, err := s.locate(context.Background(), "Dubai, UAE", Near{25.2, 55.27}); err != nil || p.Lat != 25.2 {
		t.Errorf("got %v %v", p, err)
	}
	if p, err := s.locate(context.Background(), "Dubai, UAE", Near{25.1, 55.3}); err != nil || p.Lat != 25.08 {
		t.Errorf("close enough: %v %v", p, err)
	}
}

func TestHotelFeesInAnotherCurrencyAreConverted(t *testing.T) {
	rate := `{"rate":1.2,"date":"2027-01-08"}`
	s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/geocode":
			io.WriteString(w, `{"results":[{"name":"Lisbon","latitude":38.7,"longitude":-9.1,"country":"Portugal","country_code":"PT"}]}`)
		case strings.HasPrefix(r.URL.Path, "/fx"):
			io.WriteString(w, rate)
		default:
			io.WriteString(w, `{"data":[{"hotelId":"a","roomTypes":[{"offerRetailRate":{"amount":400,"currency":"USD"},"rates":[{"name":"Twin","retailRate":{"taxesAndFees":[{"included":false,"amount":32,"currency":"EUR"}]}}]}]}],"hotels":[{"id":"a","name":"Hotel A"}]}`)
		}
	})
	q := HotelQuery{Place: "Lisbon, Portugal", CheckIn: "2027-05-10", CheckOut: "2027-05-14", Travellers: 2}
	if r := s.Hotels(context.Background(), q); len(r.Items) != 1 || r.Items[0].PayAtHotel != 38.4 || r.Items[0].FeeCurrency != "EUR" {
		t.Errorf("got %+v", r)
	}
	rate, s.Cache = `{}`, &memCache{data: map[string][]byte{}, used: map[string]int{}}
	if r := s.Hotels(context.Background(), q); r.Status != "unavailable" {
		t.Errorf("a price with an unknown part was shown: %+v", r)
	}
}

func TestOddPlaceEntriesDoNotLoseTheOthers(t *testing.T) {
	answer := `{"features":[
		{"properties":{"name":360,"place_id":"a","lat":41,"lon":28.9,"address_line2":12,"datasource":{"raw":{"wikidata":7}}}},
		{"properties":{"name":"Corner Cafe","place_id":"b","lat":41,"lon":28.9,"name_international":{"en":1924}}},
		{"properties":{"name":"Broken","place_id":"c","lat":"north"}},
		{"properties":{"name":"Garden","place_id":"d","lat":41,"lon":28.9}}]}`
	s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/geo" {
			io.WriteString(w, answer)
			return
		}
		io.WriteString(w, `{"results":[{"name":"Istanbul","latitude":41,"longitude":28.9,"country":"Turkey","country_code":"TR"}]}`)
	})
	q := PlaceQuery{Place: "Istanbul, Turkey", Category: "food", Limit: 5}
	var names []string
	for _, p := range s.Places(context.Background(), q).Items {
		names = append(names, p.Name)
	}
	if got := strings.Join(names, ", "); got != "360, 1924, Garden" {
		t.Errorf("places: %s", got)
	}
	answer = `<html>`
	q.Limit = 6
	if r := s.Places(context.Background(), q); !strings.Contains(r.Reason, "could not read") {
		t.Errorf("reason: %q", r.Reason)
	}
}

func TestRestaurantsAreFoundWhenTheDietSearchFails(t *testing.T) {
	s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/geo":
			io.WriteString(w, `{"results":[{"name":"Istanbul","latitude":41,"longitude":28.9,"country":"Turkey","country_code":"TR"}]}`)
		case strings.Contains(r.URL.Query().Get("conditions"), "vegan"):
			w.WriteHeader(400)
		default:
			io.WriteString(w, `{"features":[{"properties":{"name":"Cafe","place_id":"a"}}]}`)
		}
	})
	r := s.Places(context.Background(), PlaceQuery{Place: "Istanbul, Turkey", Category: "food", Diet: "vegan", Limit: 5})
	if len(r.Items) != 1 || r.Items[0].Diet != "" {
		t.Errorf("got %+v", r)
	}
}

func TestBeachesAndRegionNames(t *testing.T) {
	b := &landmark{Languages: 3, Kinds: map[string]bool{beach: true}}
	c := &landmark{Languages: 9, Kinds: map[string]bool{worship: true}}
	if !b.fits("beaches") || !b.fits("sights") || c.fits("beaches") {
		t.Error("beaches are chosen wrongly")
	}
	if name, region, ok := cutLast("Church, Chapel, Goa", ", "); name != "Church, Chapel" || region != "Goa" || !ok {
		t.Errorf("got %q and %q", name, region)
	}
}

func TestRestaurantsAroundASpot(t *testing.T) {
	var asked []string
	s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/geo" {
			t.Errorf("the city was looked up: %s", r.URL.Path)
		}
		asked = append(asked, r.URL.Query().Get("filter")+" "+r.URL.Query().Get("limit"))
		io.WriteString(w, `{"features":[{"properties":{"name":"Cafe","place_id":"a"}}]}`)
	})
	r := s.Places(context.Background(), PlaceQuery{Place: "Istanbul, Turkey", Category: "food", Diet: "vegan", AroundLat: 41.01, AroundLon: 28.98})
	// One marked restaurant is too few for two meals, so ordinary ones close by are asked for as well.
	if len(r.Items) != 1 || r.Items[0].Diet != "vegan" || len(asked) != 2 || asked[0] != "circle:28.980000,41.010000,2000 20" ||
		asked[1] != "circle:28.980000,41.010000,1200 20" {
		t.Errorf("got %+v after %v", r.Items, asked)
	}
}

func TestChainsComeLastAndPhoneNumbersLeaveAddresses(t *testing.T) {
	s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("categories"); got != "catering.restaurant" {
			t.Errorf("asked for %s", got)
		}
		io.WriteString(w, `{"features":[
			{"properties":{"name":"Big Chain","place_id":"a","datasource":{"raw":{"brand":"Big Chain"}}}},
			{"properties":{"name":"Bistro","place_id":"b","address_line2":"Sokak 902125227496, 34134 Fatih, Turkey"}}]}`)
	})
	r := s.Places(context.Background(), PlaceQuery{Place: "Istanbul, Turkey", Category: "food", AroundLat: 41.01, AroundLon: 28.98})
	if len(r.Items) != 2 || r.Items[0].Address != "Sokak, 34134 Fatih, Turkey" || r.Items[1].Name != "Big Chain" {
		t.Errorf("got %+v", r.Items)
	}
}
