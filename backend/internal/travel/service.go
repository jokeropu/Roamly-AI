package travel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Cache stores live answers and counts calls against each provider's allowance.
type Cache interface {
	Get(ctx context.Context, key string) ([]byte, bool, error)
	Put(ctx context.Context, key string, value []byte, ttl time.Duration) error
	// Take uses one call from the allowance and reports whether one was left.
	Take(ctx context.Context, provider, period string, limit int) (bool, error)
}

type Keys struct{ SerpAPI, Geoapify, Tavily, Nuitee string }

type Limits struct{ SerpAPI, Geoapify, Tavily, OpenMeteo, Nuitee, Frankfurter, Wikidata int }

type Service struct {
	Live   bool
	Keys   Keys
	Limits Limits
	Cache  Cache
	HTTP   *http.Client
	Now    func() time.Time
	Base   BaseURLs
	// GuestNationality is a two-letter country code. Some hotel prices depend on it.
	GuestNationality string
	// BusyWait is how long to wait before asking a busy public service again.
	BusyWait time.Duration
}

// BaseURLs can be replaced in tests.
type BaseURLs struct{ SerpAPI, Geocode, Forecast, Archive, Geoapify, GeoapifySearch, Tavily, Nuitee, Frankfurter, Wikidata, NASA string }

var DefaultURLs = BaseURLs{
	SerpAPI:        "https://serpapi.com/search.json",
	Geocode:        "https://geocoding-api.open-meteo.com/v1/search",
	Forecast:       "https://api.open-meteo.com/v1/forecast",
	Archive:        "https://archive-api.open-meteo.com/v1/archive",
	Geoapify:       "https://api.geoapify.com/v2/places",
	GeoapifySearch: "https://api.geoapify.com/v1/geocode/search",
	Tavily:         "https://api.tavily.com/search",
	Nuitee:         "https://api.liteapi.travel/v3.0/hotels/rates",
	Wikidata:       "https://query.wikidata.org/sparql",
	NASA:           "https://power.larc.nasa.gov/api/temporal/daily/point",
	Frankfurter:    "https://api.frankfurter.dev/v2/rate",
}

// unavailable is a failure that is safe to show to the traveller.
type unavailable string

func (u unavailable) Error() string { return string(u) }

const maxTripDays = 30

var (
	flightCurrencies = []string{"USD", "EUR", "GBP", "INR", "AUD", "CAD", "JPY", "SGD", "AED", "CHF"}
	iata             = regexp.MustCompile(`^[A-Z]{3}$`)
	diets            = []string{"vegetarian", "vegan", "halal", "kosher"}
	category         = map[string]string{
		"sights":        "tourism.sights,tourism.attraction",
		"museums":       "entertainment.museum,entertainment.culture.gallery",
		"food":          "catering.restaurant,catering.cafe",
		"nature":        "natural,leisure.park",
		"beaches":       "beach",
		"shopping":      "commercial.marketplace,commercial.shopping_mall",
		"entertainment": "entertainment",
	}
)

func date(s string) (time.Time, error) {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return t, unavailable("dates must be written as YYYY-MM-DD")
	}
	return t, nil
}

func dates(from, to string) (a, b time.Time, err error) {
	if a, err = date(from); err != nil {
		return
	}
	if b, err = date(to); err != nil {
		return
	}
	if b.Before(a) || b.Sub(a) > maxTripDays*24*time.Hour {
		err = unavailable(fmt.Sprintf("the end date must be within %d days after the start date", maxTripDays))
	}
	return
}

// found is what a provider returned. Test marks data from a provider's own test system.
type found[T any] struct {
	items []T
	link  string
	test  bool
	// source replaces the usual name of the source.
	source string
}

// answer checks the cache, calls the provider and turns every failure into an "unavailable" result.
func answer[T any](ctx context.Context, s *Service, name string, query any, ttl time.Duration, source string,
	sample func() []T, live func(ctx context.Context) (found[T], error)) Result[T] {
	res := Result[T]{Status: "ok", Source: source, CheckedAt: s.Now().UTC(), Items: []T{}}
	if !s.Live {
		res.Source, res.Sample, res.Items = "Sample data", true, sample()
		return res
	}
	q, _ := json.Marshal(query)
	sum := sha256.Sum256(q)
	key := name + ":" + hex.EncodeToString(sum[:])
	if b, ok, err := s.Cache.Get(ctx, key); err != nil {
		slog.Warn("cache read failed", "tool", name, "error", err)
	} else if ok {
		var hit Result[T]
		if json.Unmarshal(b, &hit) == nil {
			return hit
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	got, err := live(ctx)
	if err != nil {
		res.Status, res.Reason = "unavailable", source+" could not be reached"
		var u unavailable
		var status httpStatus
		if errors.As(err, &u) {
			res.Reason = string(u)
		} else if errors.As(err, &status) {
			res.Reason = source + status.meaning()
		} else if errors.Is(err, errUnreadable) {
			res.Reason = source + " sent an answer that Roamly could not read"
		}
		slog.Warn("provider call failed", "tool", name, "error", err)
		return res
	}
	if len(got.items) == 0 {
		res.Status, res.Reason = "unavailable", source+" returned no results"
		return res
	}
	res.Items, res.SourceURL, res.Sample = got.items, got.link, got.test
	if got.source != "" {
		res.Source = got.source
	}
	if got.test {
		res.Source += " (test data)"
	}
	if b, err := json.Marshal(res); err == nil {
		if err := s.Cache.Put(ctx, key, b, ttl); err != nil {
			slog.Warn("cache write failed", "tool", name, "error", err)
		}
	}
	return res
}

func refuse[T any](s *Service, err error) Result[T] {
	return Result[T]{Status: "unavailable", Reason: err.Error(), Source: "Roamly", CheckedAt: s.Now().UTC(), Items: []T{}}
}

func (s *Service) Flights(ctx context.Context, q FlightQuery) Result[Flight] {
	q.Origin, q.Destination = strings.ToUpper(strings.TrimSpace(q.Origin)), strings.ToUpper(strings.TrimSpace(q.Destination))
	q.Currency = strings.ToUpper(strings.TrimSpace(q.Currency))
	// Prices are asked for in a widely supported currency. The budget step converts the rest.
	if !slices.Contains(flightCurrencies, q.Currency) {
		q.Currency = "USD"
	}
	q.Adults = min(max(q.Adults, 1), 9)
	if !iata.MatchString(q.Origin) || !iata.MatchString(q.Destination) || q.Origin == q.Destination {
		return refuse[Flight](s, unavailable("origin and destination must be two different three-letter airport codes"))
	}
	end := q.ReturnDate
	if end == "" {
		end = q.DepartDate
	}
	from, _, err := dates(q.DepartDate, end)
	if err != nil {
		return refuse[Flight](s, err)
	}
	if from.Before(s.Now().Truncate(24 * time.Hour)) {
		return refuse[Flight](s, unavailable("the departure date is in the past"))
	}
	return answer(ctx, s, "flights", q, 3*time.Hour, "Google Flights via SerpApi",
		func() []Flight { return sampleFlights(q) },
		func(ctx context.Context) (found[Flight], error) { return s.serpFlights(ctx, q) })
}

func (s *Service) Weather(ctx context.Context, q WeatherQuery) Result[WeatherDay] {
	a, b, err := dates(q.StartDate, q.EndDate)
	if err != nil {
		return refuse[WeatherDay](s, err)
	}
	return answer(ctx, s, "weather", q, 3*time.Hour, "Open-Meteo",
		func() []WeatherDay { return sampleWeather(q.Place, a, b) },
		func(ctx context.Context) (found[WeatherDay], error) { return s.weather(ctx, q, a, b) })
}

func (s *Service) Places(ctx context.Context, q PlaceQuery) Result[Place] {
	if _, ok := category[q.Category]; !ok {
		names := make([]string, 0, len(category))
		for k := range category {
			names = append(names, k)
		}
		slices.Sort(names)
		return refuse[Place](s, unavailable("category must be one of "+strings.Join(names, ", ")))
	}
	if strings.TrimSpace(q.Place) == "" {
		return refuse[Place](s, unavailable("place is required"))
	}
	if q.Limit < 1 || q.Limit > 40 {
		q.Limit = 12
	}
	if q.Category != "food" || !slices.Contains(diets, q.Diet) {
		q.Diet = ""
	}
	if q.Category != "food" || math.Abs(q.AroundLat) > 90 || math.Abs(q.AroundLon) > 180 {
		q.AroundLat, q.AroundLon = 0, 0
	}
	return answer(ctx, s, "places", q, 7*24*time.Hour, "Geoapify",
		func() []Place { return samplePlaces(q) },
		func(ctx context.Context) (found[Place], error) { return s.places(ctx, q) })
}

func (s *Service) Hotels(ctx context.Context, q HotelQuery) Result[Hotel] {
	in, out, err := dates(q.CheckIn, q.CheckOut)
	if err != nil {
		return refuse[Hotel](s, err)
	}
	if !out.After(in) || in.Before(s.Now().Truncate(24*time.Hour)) {
		return refuse[Hotel](s, unavailable("check-in must be today or later, and check-out must be after it"))
	}
	if strings.TrimSpace(q.Place) == "" {
		return refuse[Hotel](s, unavailable("place is required"))
	}
	q.Travellers, q.MinStars = min(max(q.Travellers, 1), 9), min(max(q.MinStars, 0), 5)
	nights := int(out.Sub(in).Hours() / 24)
	return answer(ctx, s, "hotels", q, time.Hour, "Nuitee",
		func() []Hotel { return sampleHotels(q, nights) },
		func(ctx context.Context) (found[Hotel], error) { return s.nuitee(ctx, q, nights) })
}

func (s *Service) ExchangeRate(ctx context.Context, q RateQuery) Result[Rate] {
	q.From, q.To = strings.ToUpper(strings.TrimSpace(q.From)), strings.ToUpper(strings.TrimSpace(q.To))
	if !iata.MatchString(q.From) || !iata.MatchString(q.To) || q.From == q.To {
		return refuse[Rate](s, unavailable("from and to must be two different three-letter currency codes"))
	}
	return answer(ctx, s, "rate", q, 12*time.Hour, "Frankfurter",
		func() []Rate { return sampleRate(q, s.Now()) },
		func(ctx context.Context) (found[Rate], error) { return s.frankfurter(ctx, q) })
}

func (s *Service) Web(ctx context.Context, q WebQuery) Result[WebPage] {
	q.Query = strings.TrimSpace(q.Query)
	if q.Query == "" || len(q.Query) > 400 {
		return refuse[WebPage](s, unavailable("the query must have 1 to 400 characters"))
	}
	return answer(ctx, s, "web", q, 24*time.Hour, "Tavily web search",
		func() []WebPage { return sampleWeb(q) },
		func(ctx context.Context) (found[WebPage], error) { return s.tavily(ctx, q) })
}

func shortID(prefix string, parts ...any) string {
	h := sha256.Sum256([]byte(fmt.Sprint(parts...)))
	return prefix + "_" + hex.EncodeToString(h[:5])
}
