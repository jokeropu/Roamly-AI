package travel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxResponse = 5 << 20

func (s *Service) month() string { return s.Now().UTC().Format("2006-01") }
func (s *Service) day() string   { return s.Now().UTC().Format(time.DateOnly) }

func (s *Service) take(ctx context.Context, provider, period string, limit int) error {
	ok, err := s.Cache.Take(ctx, provider, period, limit)
	if err != nil {
		return err
	}
	if !ok {
		return unavailable("the " + provider + " allowance for this period is used up")
	}
	return nil
}

type httpStatus int

func (h httpStatus) Error() string { return fmt.Sprintf("provider answered %d", int(h)) }

// call sends a request and retries once when the provider is briefly unwell.
// spend runs before every attempt, because providers may count failed calls.
func (s *Service) call(ctx context.Context, spend func() error, build func() (*http.Request, error), out any) error {
	var err error
	for try := range 2 {
		if try > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(700 * time.Millisecond):
			}
		}
		if serr := spend(); serr != nil {
			return serr
		}
		var again bool
		if again, err = s.once(ctx, build, out); err == nil || !again {
			return err
		}
	}
	return err
}

func (s *Service) once(ctx context.Context, build func() (*http.Request, error), out any) (retry bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, 11*time.Second)
	defer cancel()
	req, err := build()
	if err != nil {
		return false, err
	}
	res, err := s.HTTP.Do(req.WithContext(ctx))
	if err != nil {
		// url.Error includes the full address, which can hold an API key.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return true, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return res.StatusCode >= 500, httpStatus(res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxResponse))
	if err != nil {
		return true, err
	}
	return false, json.Unmarshal(b, out)
}

func get(base string, q url.Values) func() (*http.Request, error) {
	return func() (*http.Request, error) { return http.NewRequest(http.MethodGet, base+"?"+q.Encode(), nil) }
}

func (s *Service) serpFlights(ctx context.Context, q FlightQuery) ([]Flight, string, error) {
	if s.Keys.SerpAPI == "" {
		return nil, "", unavailable("flight search is not set up")
	}
	v := url.Values{"engine": {"google_flights"}, "departure_id": {q.Origin}, "arrival_id": {q.Destination}, "outbound_date": {q.DepartDate},
		"currency": {q.Currency}, "adults": {strconv.Itoa(q.Adults)}, "hl": {"en"}, "type": {"2"}, "api_key": {s.Keys.SerpAPI}}
	if q.ReturnDate != "" {
		v.Set("type", "1")
		v.Set("return_date", q.ReturnDate)
	}
	type leg struct {
		Dep struct {
			ID, Time string
		} `json:"departure_airport"`
		Arr struct {
			ID, Time string
		} `json:"arrival_airport"`
		Airline string `json:"airline"`
		Number  string `json:"flight_number"`
	}
	type group struct {
		Flights []leg   `json:"flights"`
		Minutes int     `json:"total_duration"`
		Price   float64 `json:"price"`
	}
	var out struct {
		Best  []group `json:"best_flights"`
		Other []group `json:"other_flights"`
		Meta  struct {
			URL string `json:"google_flights_url"`
		} `json:"search_metadata"`
	}
	err := s.call(ctx, func() error { return s.take(ctx, "SerpApi", s.month(), s.Limits.SerpAPI) }, get(s.Base.SerpAPI, v), &out)
	if err != nil {
		return nil, "", err
	}
	covers := "1 traveller"
	if q.Adults > 1 {
		covers = fmt.Sprintf("%d travellers", q.Adults)
	}
	var list []Flight
	for _, g := range append(out.Best, out.Other...) {
		if len(g.Flights) == 0 || g.Price <= 0 || len(list) == 8 {
			continue
		}
		first, last := g.Flights[0], g.Flights[len(g.Flights)-1]
		var names, nums []string
		for _, f := range g.Flights {
			if len(names) == 0 || names[len(names)-1] != f.Airline {
				names = append(names, f.Airline)
			}
			nums = append(nums, f.Number)
		}
		numbers := strings.Join(nums, ", ")
		list = append(list, Flight{ID: shortID("fl", numbers, first.Dep.Time, g.Price), Airline: strings.Join(names, ", "), Numbers: numbers,
			From: first.Dep.ID, To: last.Arr.ID, DepartAt: first.Dep.Time, ArriveAt: last.Arr.Time, Minutes: g.Minutes,
			Stops: len(g.Flights) - 1, Price: g.Price, Currency: q.Currency, RoundTrip: q.ReturnDate != "", PriceCovers: covers})
	}
	return list, out.Meta.URL, nil
}

type point struct {
	Lat float64 `json:"latitude"`
	Lon float64 `json:"longitude"`
}

func (s *Service) meteoSpend(ctx context.Context) func() error {
	return func() error { return s.take(ctx, "Open-Meteo", s.day(), s.Limits.OpenMeteo) }
}

// locate finds a city. The geocoder matches names only, so the country picks between results.
func (s *Service) locate(ctx context.Context, place string) (point, error) {
	name, country, _ := strings.Cut(place, ",")
	if i := strings.LastIndex(country, ","); i >= 0 {
		country = country[i+1:]
	}
	country = strings.TrimSpace(country)
	var out struct {
		Results []struct {
			point
			Country string `json:"country"`
			Code    string `json:"country_code"`
		} `json:"results"`
	}
	v := url.Values{"name": {strings.TrimSpace(name)}, "count": {"10"}, "language": {"en"}}
	if err := s.call(ctx, s.meteoSpend(ctx), get(s.Base.Geocode, v), &out); err != nil {
		return point{}, err
	}
	for _, r := range out.Results {
		if country == "" || strings.EqualFold(r.Country, country) || strings.EqualFold(r.Code, country) {
			return r.point, nil
		}
	}
	return point{}, unavailable("the place could not be found")
}

func at(v []*float64, i int) *float64 {
	if i < len(v) {
		return v[i]
	}
	return nil
}

func (s *Service) meteo(ctx context.Context, place string, a, b time.Time) ([]WeatherDay, string, error) {
	p, err := s.locate(ctx, place)
	if err != nil {
		return nil, "", err
	}
	base, kind, shift, rain := s.Base.Forecast, "forecast", 0, "precipitation_probability_max"
	// Forecasts reach about two weeks. Later trips show the same dates a year earlier.
	if b.After(s.Now().UTC().AddDate(0, 0, 14)) {
		base, kind, shift, rain = s.Base.Archive, "last_year", -1, "precipitation_sum"
	}
	v := url.Values{"latitude": {fmt.Sprint(p.Lat)}, "longitude": {fmt.Sprint(p.Lon)}, "timezone": {"auto"},
		"daily":      {"temperature_2m_max,temperature_2m_min," + rain},
		"start_date": {a.AddDate(shift, 0, 0).Format(time.DateOnly)}, "end_date": {b.AddDate(shift, 0, 0).Format(time.DateOnly)}}
	var out struct {
		Daily struct {
			Time   []string   `json:"time"`
			Max    []*float64 `json:"temperature_2m_max"`
			Min    []*float64 `json:"temperature_2m_min"`
			Chance []*float64 `json:"precipitation_probability_max"`
			Sum    []*float64 `json:"precipitation_sum"`
		} `json:"daily"`
	}
	if err := s.call(ctx, s.meteoSpend(ctx), get(base, v), &out); err != nil {
		return nil, "", err
	}
	var days []WeatherDay
	for i := range out.Daily.Time {
		hi, lo := at(out.Daily.Max, i), at(out.Daily.Min, i)
		if hi == nil || lo == nil {
			continue
		}
		days = append(days, WeatherDay{Date: a.AddDate(0, 0, i).Format(time.DateOnly), Kind: kind, MinC: *lo, MaxC: *hi,
			RainChance: at(out.Daily.Chance, i), RainMM: at(out.Daily.Sum, i)})
	}
	return days, "https://open-meteo.com/", nil
}

func (s *Service) geoapify(ctx context.Context, q PlaceQuery) ([]Place, string, error) {
	if s.Keys.Geoapify == "" {
		return nil, "", unavailable("place search is not set up")
	}
	p, err := s.locate(ctx, q.Place)
	if err != nil {
		return nil, "", err
	}
	v := url.Values{"categories": {category[q.Category]}, "filter": {fmt.Sprintf("circle:%f,%f,15000", p.Lon, p.Lat)},
		"bias": {fmt.Sprintf("proximity:%f,%f", p.Lon, p.Lat)}, "limit": {strconv.Itoa(q.Limit)}, "lang": {"en"}, "apiKey": {s.Keys.Geoapify}}
	var out struct {
		Features []struct {
			Properties struct {
				Name      string  `json:"name"`
				Formatted string  `json:"formatted"`
				Lat       float64 `json:"lat"`
				Lon       float64 `json:"lon"`
				PlaceID   string  `json:"place_id"`
			} `json:"properties"`
		} `json:"features"`
	}
	if err := s.call(ctx, func() error { return s.take(ctx, "Geoapify", s.day(), s.Limits.Geoapify) }, get(s.Base.Geoapify, v), &out); err != nil {
		return nil, "", err
	}
	var list []Place
	for _, f := range out.Features {
		if x := f.Properties; x.Name != "" {
			list = append(list, Place{ID: shortID("pl", x.PlaceID), Name: x.Name, Category: q.Category, Address: x.Formatted, Lat: x.Lat, Lon: x.Lon})
		}
	}
	return list, "https://www.geoapify.com/", nil
}

func (s *Service) tavily(ctx context.Context, q WebQuery) ([]WebPage, string, error) {
	if s.Keys.Tavily == "" {
		return nil, "", unavailable("web search is not set up")
	}
	body, _ := json.Marshal(map[string]any{"query": q.Query, "max_results": 5, "search_depth": "basic"})
	build := func() (*http.Request, error) {
		r, err := http.NewRequest(http.MethodPost, s.Base.Tavily, bytes.NewReader(body))
		if err == nil {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Authorization", "Bearer "+s.Keys.Tavily)
		}
		return r, err
	}
	var out struct {
		Results []struct{ Title, URL, Content string } `json:"results"`
	}
	if err := s.call(ctx, func() error { return s.take(ctx, "Tavily", s.month(), s.Limits.Tavily) }, build, &out); err != nil {
		return nil, "", err
	}
	var list []WebPage
	for _, r := range out.Results {
		u, err := url.Parse(r.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
			continue // the link is shown to the traveller, so only web addresses pass
		}
		text := []rune(r.Content)
		list = append(list, WebPage{ID: shortID("wb", r.URL), Title: r.Title, URL: r.URL, Excerpt: string(text[:min(len(text), 700)])})
	}
	return list, "", nil
}
