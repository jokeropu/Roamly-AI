package travel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type memCache struct {
	mu   sync.Mutex
	data map[string][]byte
	used map[string]int
}

func (m *memCache) Get(_ context.Context, k string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.data[k]
	return b, ok, nil
}
func (m *memCache) Put(_ context.Context, k string, v []byte, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[k] = v
	return nil
}
func (m *memCache) Take(_ context.Context, p, period string, limit int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.used[p+period] >= limit {
		return false, nil
	}
	m.used[p+period]++
	return true, nil
}

func service(t *testing.T, live bool, h http.HandlerFunc) *Service {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &Service{Live: live, HTTP: srv.Client(), Cache: &memCache{data: map[string][]byte{}, used: map[string]int{}},
		Now:    func() time.Time { return time.Date(2027, 1, 10, 9, 0, 0, 0, time.UTC) },
		Keys:   Keys{"serp-secret", "geo-secret", "tav-secret", "nui-secret"},
		Limits: Limits{SerpAPI: 2, Geoapify: 5, Tavily: 5, OpenMeteo: 20, Nuitee: 5, Frankfurter: 5},
		Base: BaseURLs{SerpAPI: srv.URL + "/serp", Geocode: srv.URL + "/geocode", Forecast: srv.URL + "/forecast",
			Archive: srv.URL + "/archive", Geoapify: srv.URL + "/geo", GeoapifySearch: srv.URL + "/geosearch", Tavily: srv.URL + "/tavily",
			Nuitee: srv.URL + "/nuitee", Frankfurter: srv.URL + "/fx"}, GuestNationality: "US"}
}

var flightQuery = FlightQuery{Origin: "dac", Destination: "HND", DepartDate: "2027-03-05", ReturnDate: "2027-03-08", Adults: 2, Currency: "usd"}

const serpReply = `{"search_metadata":{"google_flights_url":"https://www.google.com/travel/flights"},"best_flights":[{"flights":[
{"departure_airport":{"id":"DAC","time":"2027-03-05 01:00"},"arrival_airport":{"id":"SIN","time":"2027-03-05 07:00"},"airline":"SQ","flight_number":"SQ 1"},
{"departure_airport":{"id":"SIN","time":"2027-03-05 09:00"},"arrival_airport":{"id":"HND","time":"2027-03-05 17:00"},"airline":"SQ","flight_number":"SQ 2"}],
"total_duration":780,"price":910}],"other_flights":[{"flights":[],"price":1}]}`

func TestFlightsParsedCachedAndLimited(t *testing.T) {
	calls := 0
	s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if q := r.URL.Query(); q.Get("departure_id") != "DAC" || q.Get("type") != "1" || q.Get("adults") != "2" {
			t.Errorf("unexpected query %v", q)
		}
		w.Write([]byte(serpReply))
	})
	res := s.Flights(context.Background(), flightQuery)
	if res.Status != "ok" || len(res.Items) != 1 || res.Sample {
		t.Fatalf("unexpected result %+v", res)
	}
	if f := res.Items[0]; f.Stops != 1 || f.Price != 910 || f.To != "HND" || !f.RoundTrip || f.PriceCovers != "2 travellers" {
		t.Errorf("unexpected flight %+v", f)
	}
	if s.Flights(context.Background(), flightQuery); calls != 1 {
		t.Errorf("repeat search was not cached: %d calls", calls)
	}
	q := flightQuery
	q.ReturnDate = "2027-03-01"
	res = s.Flights(context.Background(), q)
	// A return before departure must not spend the allowance.
	if res.Status != "unavailable" || calls != 1 {
		t.Errorf("bad dates reached the provider: %+v, %d calls", res, calls)
	}
}

func TestQuotaStopsCalls(t *testing.T) {
	calls := 0
	s := service(t, true, func(w http.ResponseWriter, _ *http.Request) { calls++; w.Write([]byte(serpReply)) })
	s.Limits.SerpAPI = 1
	q := flightQuery
	s.Flights(context.Background(), q)
	q.ReturnDate = "2027-03-09"
	res := s.Flights(context.Background(), q)
	if calls != 1 || res.Status != "unavailable" || !strings.Contains(res.Reason, "allowance") {
		t.Errorf("got %+v after %d calls", res, calls)
	}
}

func TestFailureIsHonestAndHidesKeys(t *testing.T) {
	calls := 0
	s := service(t, true, func(w http.ResponseWriter, _ *http.Request) { calls++; w.WriteHeader(500) })
	res := s.Flights(context.Background(), flightQuery)
	b, _ := json.Marshal(res)
	if res.Status != "unavailable" || len(res.Items) != 0 || calls != 2 || strings.Contains(string(b), "secret") {
		t.Errorf("got %s after %d calls", b, calls)
	}
	s.Base.SerpAPI = "http://127.0.0.1:1/serp"
	err := s.call(context.Background(), func() error { return nil }, get(s.Base.SerpAPI, map[string][]string{"api_key": {"serp-secret"}}), nil)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("connection error is missing or shows the key: %v", err)
	}
}

func meteo(t *testing.T, want string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/geocode" {
			w.Write([]byte(`{"results":[{"latitude":37,"longitude":-90,"country":"United States","country_code":"US"},{"latitude":48.8,"longitude":2.3,"country":"France","country_code":"FR"}]}`))
			return
		}
		if got := r.URL.Path + " " + r.URL.Query().Get("start_date") + " " + r.URL.Query().Get("latitude"); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		w.Write([]byte(`{"daily":{"time":["x","y"],"temperature_2m_max":[12,null],"temperature_2m_min":[4,3],"precipitation_sum":[1.5,0]}}`))
	}
}

func TestWeatherPicksCountryAndSource(t *testing.T) {
	s := service(t, true, meteo(t, "/forecast 2027-01-12 48.8"))
	if r := s.Weather(context.Background(), WeatherQuery{"Paris, France", "2027-01-12", "2027-01-13"}); len(r.Items) != 1 || r.Items[0].Kind != "forecast" {
		t.Errorf("near dates: %+v", r)
	}
	s = service(t, true, meteo(t, "/archive 2026-06-01 48.8"))
	r := s.Weather(context.Background(), WeatherQuery{"Paris, France", "2027-06-01", "2027-06-02"})
	if len(r.Items) != 1 || r.Items[0].Kind != "last_year" || r.Items[0].Date != "2027-06-01" || r.Items[0].RainChance != nil {
		t.Errorf("distant dates: %+v", r)
	}
}

func TestPlacesAndWeb(t *testing.T) {
	s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/geocode":
			w.Write([]byte(`{"results":[{"latitude":35,"longitude":139,"country":"Japan"}]}`))
		case "/geo":
			w.Write([]byte(`{"features":[{"properties":{"name":"Senso-ji","formatted":"Asakusa","lat":35.7,"lon":139.8,"place_id":"p1"}},{"properties":{"formatted":"no name"}}]}`))
		case "/tavily":
			if r.Header.Get("Authorization") != "Bearer tav-secret" {
				t.Error("missing key")
			}
			w.Write([]byte(`{"results":[{"title":"A","url":"https://a.example/x","content":"c"},{"title":"B","url":"javascript:alert(1)","content":"c"}]}`))
		}
	})
	if r := s.Places(context.Background(), PlaceQuery{Place: "Tokyo, Japan", Category: "sights"}); len(r.Items) != 1 || r.Items[0].Name != "Senso-ji" {
		t.Errorf("places: %+v", r)
	}
	if r := s.Places(context.Background(), PlaceQuery{Place: "Tokyo", Category: "bars"}); r.Status != "unavailable" {
		t.Errorf("unknown category accepted: %+v", r)
	}
	if r := s.Web(context.Background(), WebQuery{"tokyo tips"}); len(r.Items) != 1 || r.Items[0].Title != "A" {
		t.Errorf("web: %+v", r)
	}
}

func TestLiveModeWithoutKeyNeverUsesSamples(t *testing.T) {
	s := service(t, true, func(http.ResponseWriter, *http.Request) { t.Error("provider was called") })
	s.Keys = Keys{}
	if r := s.Flights(context.Background(), flightQuery); r.Status != "unavailable" || r.Sample || len(r.Items) != 0 {
		t.Errorf("got %+v", r)
	}
}

func TestSamplesAreLabelledAndRepeatable(t *testing.T) {
	s := service(t, false, func(http.ResponseWriter, *http.Request) { t.Error("provider was called") })
	a, b := s.Flights(context.Background(), flightQuery), s.Flights(context.Background(), flightQuery)
	if !a.Sample || a.Source != "Sample data" || len(a.Items) == 0 || a.Items[0] != b.Items[0] {
		t.Errorf("got %+v and %+v", a, b)
	}
}

const nuiteeReply = `{"sandbox":%v,"data":[
{"hotelId":"a","roomTypes":[
 {"offerRetailRate":{"amount":400,"currency":"USD"},"rates":[{"name":"Suite"}]},
 {"offerRetailRate":{"amount":300,"currency":"USD"},"rates":[
  {"name":"Double","boardName":"Room Only","retailRate":{"taxesAndFees":[{"included":true,"amount":9,"currency":"USD"},{"included":false,"amount":12,"currency":"USD"}]},"cancellationPolicies":{"refundableTag":"RFN"}},
  {"name":"Single","retailRate":{"taxesAndFees":null},"cancellationPolicies":{"refundableTag":"NRFN"}}]}]},
{"hotelId":"unnamed","roomTypes":[{"offerRetailRate":{"amount":1,"currency":"USD"},"rates":[{}]}]},
{"hotelId":"b","roomTypes":[{"offerRetailRate":{"amount":90,"currency":"USD"},"rates":[{"name":"Twin","retailRate":{"taxesAndFees":[{"included":false,"amount":5,"currency":"EUR"}]}}]}]},
{"hotelId":"c","roomTypes":[{"offerRetailRate":{"amount":200,"currency":"USD"},"rates":[{"name":"Twin","cancellationPolicies":{"refundableTag":"RFN"}}]}]}],
"hotels":[{"id":"a","name":"Hotel A","address":"1 Road","stars":4,"rating":8.1},{"id":"b","name":"Hotel B"},{"id":"c","name":"Hotel C"}]}`

func TestHotels(t *testing.T) {
	for _, sandbox := range []bool{true, false} {
		s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/geocode" {
				w.Write([]byte(`{"results":[{"latitude":35,"longitude":139,"country":"Japan"}]}`))
				return
			}
			var in struct {
				Occupancies []struct{ Adults int }
				Checkin     string
			}
			json.NewDecoder(r.Body).Decode(&in)
			if r.Header.Get("X-API-Key") != "nui-secret" || len(in.Occupancies) != 2 || in.Occupancies[1].Adults != 1 || in.Checkin != "2027-03-05" {
				t.Errorf("unexpected request %+v", in)
			}
			fmt.Fprintf(w, nuiteeReply, sandbox)
		})
		r := s.Hotels(context.Background(), HotelQuery{Place: "Tokyo, Japan", CheckIn: "2027-03-05", CheckOut: "2027-03-08", Travellers: 3})
		if r.Status != "ok" || r.Sample != sandbox || len(r.Items) != 2 || r.Items[0].Name != "Hotel C" {
			t.Fatalf("got %+v", r)
		}
		if h := r.Items[1]; h.Total != 300 || h.PayAtHotel != 12 || h.Refundable || h.Nights != 3 || h.Rooms != 2 || h.Room != "Double" {
			t.Errorf("got %+v", h)
		}
	}
}

func TestNoHotelsIsUnavailable(t *testing.T) {
	s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/geocode" {
			w.Write([]byte(`{"results":[{"latitude":35,"longitude":139}]}`))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	q := HotelQuery{Place: "Tokyo", CheckIn: "2027-03-05", CheckOut: "2027-03-08", Travellers: 1}
	if r := s.Hotels(context.Background(), q); r.Status != "unavailable" || r.Reason != "Nuitee returned no results" {
		t.Errorf("got %+v", r)
	}
	q.CheckOut = q.CheckIn
	if r := s.Hotels(context.Background(), q); r.Status != "unavailable" {
		t.Errorf("zero nights accepted: %+v", r)
	}
}

func TestExchangeRate(t *testing.T) {
	s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/fx/USD/BDT" {
			t.Errorf("path %s", r.URL.Path)
		}
		w.Write([]byte(`{"date":"2027-01-08","base":"USD","quote":"BDT","rate":121.5}`))
	})
	if r := s.ExchangeRate(context.Background(), RateQuery{"usd", "bdt"}); len(r.Items) != 1 || r.Items[0].Rate != 121.5 || r.Items[0].Date != "2027-01-08" {
		t.Errorf("got %+v", r)
	}
	if r := s.ExchangeRate(context.Background(), RateQuery{"USD", "../x"}); r.Status != "unavailable" {
		t.Errorf("bad code accepted: %+v", r)
	}
}

func TestSpreadKeepsBothEnds(t *testing.T) {
	list := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	if got := spread(list, 3); got[0] != 0 || got[1] != 5 || got[2] != 10 {
		t.Errorf("got %v", got)
	}
}

// The replies use the names that Open-Meteo gives, which are not always the usual ones.
func TestLocateAcceptsCommonCountryNames(t *testing.T) {
	for _, c := range []struct{ place, country, code string }{
		{"Istanbul, Turkey", "Republic of Türkiye", "TR"},
		{"Istanbul, Türkiye", "Republic of Türkiye", "TR"},
		{"Amsterdam, Netherlands", "The Netherlands", "NL"},
		{"Prague, Czech Republic", "Czechia", "CZ"},
		{"London, UK", "United Kingdom", "GB"},
		{"New York, USA", "United States", "US"},
		{"New York, U.S.A.", "United States", "US"},
		{"Seoul, Republic of Korea", "South Korea", "KR"},
		{"Hong Kong, Hong Kong", "", "HK"},
		{"Banjul, Gambia", "The Gambia", "GM"},
		{"Abidjan, Côte d'Ivoire", "Ivory Coast", "CI"},
		{"Tokyo, jp", "Japan", "JP"},
	} {
		s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/geocode" {
				t.Errorf("%s: asked %s too", c.place, r.URL.Path)
			}
			fmt.Fprintf(w, `{"results":[{"latitude":1,"longitude":1,"country":"Elsewhere","country_code":"XX"},{"latitude":2,"longitude":3,"country":%q,"country_code":%q}]}`, c.country, c.code)
		})
		if p, err := s.locate(context.Background(), c.place); err != nil || p != (point{2, 3}) {
			t.Errorf("%s: %v %v", c.place, p, err)
		}
	}
}

func TestLocateAsksGeoapifyForOtherSpellings(t *testing.T) {
	reply := ""
	s := service(t, true, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/geosearch" {
			if q := r.URL.Query(); q.Get("text") != "Marrakech, Morocco" || q.Get("apiKey") != "geo-secret" {
				t.Errorf("unexpected query %v", q)
			}
			w.Write([]byte(reply))
			return
		}
		w.Write([]byte(`{}`))
	})
	reply = `{"results":[{"lat":9,"lon":9,"country":"France","country_code":"fr","result_type":"city"},
		{"lat":8,"lon":8,"country":"Morocco","country_code":"ma","result_type":"amenity"},
		{"lat":31.6,"lon":-8,"country":"Morocco","country_code":"ma","result_type":"city"}]}`
	if p, err := s.locate(context.Background(), "Marrakech, Morocco"); err != nil || p != (point{31.6, -8}) {
		t.Errorf("got %v %v", p, err)
	}
	reply = `{"results":[{"lat":30,"lon":-6,"country":"Morocco","country_code":"ma","result_type":"country"}]}`
	if p, err := s.locate(context.Background(), "Marrakech, Morocco"); err == nil {
		t.Errorf("a whole country was taken for the city: %v", p)
	}
	s.Keys.Geoapify = ""
	if _, err := s.locate(context.Background(), "Marrakech, Morocco"); err == nil || err.Error() != "the place could not be found" {
		t.Errorf("without a key: %v", err)
	}
}
