package travel

import (
	"context"
	"encoding/json"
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
		Keys:   Keys{"serp-secret", "geo-secret", "tav-secret"},
		Limits: Limits{SerpAPI: 2, Geoapify: 5, Tavily: 5, OpenMeteo: 20},
		Base: BaseURLs{SerpAPI: srv.URL + "/serp", Geocode: srv.URL + "/geocode", Forecast: srv.URL + "/forecast",
			Archive: srv.URL + "/archive", Geoapify: srv.URL + "/geo", Tavily: srv.URL + "/tavily"}}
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
