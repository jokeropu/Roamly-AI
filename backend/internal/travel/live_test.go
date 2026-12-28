//go:build live

package travel

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// These tests call the real services that need no key: go test -tags live -run Live -v ./internal/travel
// The positions are rounded, because the model that supplies them only knows them roughly.
var liveCities = []struct {
	place string
	at    Near
	sight string
}{
	{"Istanbul, Turkey", Near{41, 29}, "Hagia Sophia"},
	{"Antalya, Turkey", Near{36.9, 30.7}, "Hadrian"},
	{"Göreme, Turkey", Near{38.6, 34.8}, "Göreme"},
	{"Dhaka, Bangladesh", Near{23.8, 90.4}, "Lalbagh Fort"},
	{"Cox's Bazar, Bangladesh", Near{21.4, 92}, "Himchari"},
	{"Delhi, India", Near{28.6, 77.2}, "Red Fort"},
	{"Agra, India", Near{27.2, 78}, "Taj Mahal"},
	{"Manali, India", Near{32.2, 77.2}, "Hidimba"},
	{"Panaji, India", Near{15.5, 73.8}, "Immaculate Conception"},
	{"Jaipur, India", Near{26.9, 75.8}, "Hawa Mahal"},
	{"Kathmandu, Nepal", Near{27.7, 85.3}, "Boudha"},
	{"Colombo, Sri Lanka", Near{6.9, 79.9}, ""},
	{"Bangkok, Thailand", Near{13.8, 100.5}, "Wat Pho"},
	{"Singapore, Singapore", Near{1.3, 103.8}, "Gardens by the Bay"},
	{"Kuala Lumpur, Malaysia", Near{3.1, 101.7}, "Petronas"},
	{"Ubud, Indonesia", Near{-8.5, 115.3}, "Monkey Forest"},
	{"Hanoi, Vietnam", Near{21, 105.8}, "Temple of Literature"},
	{"Siem Reap, Cambodia", Near{13.4, 103.9}, "Angkor Wat"},
	{"Tokyo, Japan", Near{35.7, 139.7}, "Sensō-ji"},
	{"Kyoto, Japan", Near{35, 135.8}, "Fushimi Inari"},
	{"Seoul, South Korea", Near{37.6, 127}, "Gyeongbokgung"},
	{"Beijing, China", Near{39.9, 116.4}, "Forbidden City"},
	{"Hong Kong, China", Near{22.3, 114.2}, ""},
	{"Dubai, UAE", Near{25.2, 55.3}, "Burj Khalifa"},
	{"Mecca, Saudi Arabia", Near{21.4, 39.8}, ""},
	{"Cairo, Egypt", Near{30, 31.2}, ""},
	{"London, UK", Near{51.5, -0.1}, "Tower of London"},
	{"Edinburgh, Scotland", Near{56, -3.2}, "Edinburgh Castle"},
	{"Paris, France", Near{48.9, 2.3}, "Eiffel Tower"},
	{"Rome, Italy", Near{41.9, 12.5}, "Colosseum"},
	{"Venice, Italy", Near{45.4, 12.3}, "Doge's Palace"},
	{"Barcelona, Spain", Near{41.4, 2.2}, "Sagrada Família"},
	{"Granada, Spain", Near{37.2, -3.6}, "Alhambra"},
	{"Lisbon, Portugal", Near{38.7, -9.1}, "Belém Tower"},
	{"Amsterdam, Netherlands", Near{52.4, 4.9}, "Rijksmuseum"},
	{"Prague, Czech Republic", Near{50.1, 14.4}, "Charles Bridge"},
	{"Vienna, Austria", Near{48.2, 16.4}, "Schönbrunn Palace"},
	{"Athens, Greece", Near{38, 23.7}, "Parthenon"},
	{"Reykjavik, Iceland", Near{64.1, -21.9}, "Hallgrímskirkja"},
	{"Moscow, Russia", Near{55.8, 37.6}, "Red Square"},
	{"New York City, USA", Near{40.7, -74}, "Statue of Liberty"},
	{"Washington, D.C., USA", Near{38.9, -77}, "Lincoln Memorial"},
	{"San Francisco, USA", Near{37.8, -122.4}, "Golden Gate Bridge"},
	{"Toronto, Canada", Near{43.7, -79.4}, "CN Tower"},
	{"Mexico City, Mexico", Near{19.4, -99.1}, ""},
	{"Cusco, Peru", Near{-13.5, -72}, "Sacsayhuamán"},
	{"Rio de Janeiro, Brazil", Near{-22.9, -43.2}, "Christ the Redeemer"},
	{"Marrakesh, Morocco", Near{31.6, -8}, "Jemaa el-Fnaa"},
	{"Cape Town, South Africa", Near{-33.9, 18.4}, ""},
	{"Sydney, Australia", Near{-33.9, 151.2}, "Sydney Opera House"},
	{"Queenstown, New Zealand", Near{-45, 168.7}, ""},
}

func TestLiveCities(t *testing.T) {
	s := &Service{Live: true, HTTP: http.DefaultClient, Now: time.Now, Base: DefaultURLs, BusyWait: 5 * time.Second,
		Cache:  &memCache{data: map[string][]byte{}, used: map[string]int{}},
		Limits: Limits{OpenMeteo: 1000, Wikidata: 1000, Frankfurter: 10}}
	ctx, day := context.Background(), func(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format(time.DateOnly) }
	for _, c := range liveCities {
		start := time.Now()
		if w := s.Weather(ctx, WeatherQuery{Near: c.at, Place: c.place, StartDate: day(100), EndDate: day(103)}); len(w.Items) != 4 {
			t.Errorf("%s weather: %s", c.place, w.Reason)
		}
		lists := map[string]string{}
		centre, _ := s.locate(ctx, c.place, c.at)
		far := 0
		for _, kind := range []string{"sights", "museums"} {
			r := s.Places(ctx, PlaceQuery{Near: c.at, Place: c.place, Category: kind, Limit: 15})
			var names []string
			for _, p := range r.Items {
				names = append(names, p.Name)
				if kind == "sights" && centre.km(point{p.Lat, p.Lon}) > 8 {
					far++
				}
			}
			lists[kind] = strings.Join(names, ", ")
			if len(names) == 0 && (kind == "sights" || r.Reason != "place search is not set up") {
				t.Errorf("%s %s: %s", c.place, kind, r.Reason)
			}
		}
		if !strings.Contains(lists["sights"]+lists["museums"], c.sight) {
			t.Errorf("%s: %s is missing", c.place, c.sight)
		}
		t.Logf("%s (%.1fs), %d sights further than 8 km\n  sights: %s\n  museums: %s", c.place, time.Since(start).Seconds(), far, lists["sights"], lists["museums"])
	}
	w := s.Weather(ctx, WeatherQuery{Place: "Istanbul, Turkey", StartDate: day(11), EndDate: day(14)})
	if len(w.Items) != 4 {
		t.Errorf("forecast: %+v", w)
	}
	if w.Source != "Open-Meteo" {
		t.Logf("no forecast was tested, because Open-Meteo is over its limit here and %s stood in", w.Source)
	}
	if r := s.ExchangeRate(ctx, RateQuery{"USD", "BDT"}); len(r.Items) != 1 {
		t.Errorf("rate: %+v", r)
	}
}
