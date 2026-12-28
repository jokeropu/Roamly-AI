package travel

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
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
	if res.StatusCode == http.StatusNoContent {
		return false, nil // a valid answer with nothing in it
	}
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

func (s *Service) serpFlights(ctx context.Context, q FlightQuery) (found[Flight], error) {
	if s.Keys.SerpAPI == "" {
		return found[Flight]{}, unavailable("flight search is not set up")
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
		return found[Flight]{}, err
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
	return found[Flight]{items: list, link: out.Meta.URL}, nil
}

type point struct {
	Lat float64 `json:"latitude"`
	Lon float64 `json:"longitude"`
}

func (s *Service) meteoSpend(ctx context.Context) func() error {
	return func() error { return s.take(ctx, "Open-Meteo", s.day(), s.Limits.OpenMeteo) }
}

// locate finds a city. The first geocoder matches names only, so the country picks between results. It does not know
// every spelling, such as Marrakech or Bangalore, so Geoapify is asked when it finds nothing.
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
		if country == "" || sameCountry(country, r.Country, r.Code) {
			return r.point, nil
		}
	}
	return s.geoapifyLocate(ctx, place, country)
}

func (s *Service) geoapifyLocate(ctx context.Context, place, country string) (point, error) {
	none := unavailable("the place could not be found")
	if s.Keys.Geoapify == "" {
		return point{}, none
	}
	var out struct {
		Results []struct {
			Lat     float64 `json:"lat"`
			Lon     float64 `json:"lon"`
			Country string  `json:"country"`
			Code    string  `json:"country_code"`
			Type    string  `json:"result_type"`
		} `json:"results"`
	}
	v := url.Values{"text": {place}, "lang": {"en"}, "limit": {"5"}, "format": {"json"}, "apiKey": {s.Keys.Geoapify}}
	if err := s.call(ctx, func() error { return s.take(ctx, "Geoapify", s.day(), s.Limits.Geoapify) }, get(s.Base.GeoapifySearch, v), &out); err != nil {
		return point{}, err
	}
	for _, r := range out.Results {
		// A shop or street can share the name, and "country" means that only the country was recognised.
		area := slices.Contains([]string{"city", "county", "state", "district", "suburb"}, r.Type)
		if area && (country == "" || sameCountry(country, r.Country, r.Code)) {
			return point{r.Lat, r.Lon}, nil
		}
	}
	return point{}, none
}

func at(v []*float64, i int) *float64 {
	if i < len(v) {
		return v[i]
	}
	return nil
}

func (s *Service) meteo(ctx context.Context, place string, a, b time.Time) (found[WeatherDay], error) {
	p, err := s.locate(ctx, place)
	if err != nil {
		return found[WeatherDay]{}, err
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
		return found[WeatherDay]{}, err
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
	return found[WeatherDay]{items: days, link: "https://open-meteo.com/"}, nil
}

func (s *Service) geoapify(ctx context.Context, q PlaceQuery) (found[Place], error) {
	if s.Keys.Geoapify == "" {
		return found[Place]{}, unavailable("place search is not set up")
	}
	p, err := s.locate(ctx, q.Place)
	if err != nil {
		return found[Place]{}, err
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
		return found[Place]{}, err
	}
	var list []Place
	for _, f := range out.Features {
		if x := f.Properties; x.Name != "" {
			list = append(list, Place{ID: shortID("pl", x.PlaceID), Name: x.Name, Category: q.Category, Address: x.Formatted, Lat: x.Lat, Lon: x.Lon})
		}
	}
	return found[Place]{items: list, link: "https://www.geoapify.com/"}, nil
}

func (s *Service) tavily(ctx context.Context, q WebQuery) (found[WebPage], error) {
	if s.Keys.Tavily == "" {
		return found[WebPage]{}, unavailable("web search is not set up")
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
		return found[WebPage]{}, err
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
	return found[WebPage]{items: list}, nil
}

type money struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

func (s *Service) nuitee(ctx context.Context, q HotelQuery, nights int) (found[Hotel], error) {
	if s.Keys.Nuitee == "" {
		return found[Hotel]{}, unavailable("hotel search is not set up")
	}
	p, err := s.locate(ctx, q.Place)
	if err != nil {
		return found[Hotel]{}, err
	}
	type occupancy struct {
		Adults int `json:"adults"`
	}
	var rooms []occupancy
	for left := q.Travellers; left > 0; left -= 2 {
		rooms = append(rooms, occupancy{min(left, 2)})
	}
	in := map[string]any{"occupancies": rooms, "currency": "USD", "guestNationality": s.GuestNationality, "checkin": q.CheckIn, "checkout": q.CheckOut,
		"latitude": p.Lat, "longitude": p.Lon, "radius": 8000, "limit": 40, "timeout": 8, "maxRatesPerHotel": 1, "includeHotelData": true}
	if q.MinStars > 0 {
		var stars []float64
		for v := float64(q.MinStars); v <= 5; v += 0.5 {
			stars = append(stars, v)
		}
		in["starRating"] = stars
	}
	body, _ := json.Marshal(in)
	build := func() (*http.Request, error) {
		r, err := http.NewRequest(http.MethodPost, s.Base.Nuitee, bytes.NewReader(body))
		if err == nil {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json")
			r.Header.Set("X-API-Key", s.Keys.Nuitee)
		}
		return r, err
	}
	var out struct {
		Sandbox bool `json:"sandbox"`
		Data    []struct {
			HotelID string `json:"hotelId"`
			Rooms   []struct {
				Price money `json:"offerRetailRate"`
				Rates []struct {
					Name  string `json:"name"`
					Board string `json:"boardName"`
					Price struct {
						Taxes []struct {
							money
							Included bool `json:"included"`
						} `json:"taxesAndFees"`
					} `json:"retailRate"`
					Cancel struct {
						Tag string `json:"refundableTag"`
					} `json:"cancellationPolicies"`
				} `json:"rates"`
			} `json:"roomTypes"`
		} `json:"data"`
		Hotels []struct {
			ID      string  `json:"id"`
			Name    string  `json:"name"`
			Address string  `json:"address"`
			Stars   float64 `json:"stars"`
			Rating  float64 `json:"rating"`
		} `json:"hotels"`
	}
	if err := s.call(ctx, func() error { return s.take(ctx, "Nuitee", s.day(), s.Limits.Nuitee) }, build, &out); err != nil {
		return found[Hotel]{}, err
	}
	about := map[string]int{}
	for i, h := range out.Hotels {
		about[h.ID] = i
	}
	var list []Hotel
	for _, d := range out.Data {
		i, known := about[d.HotelID]
		if !known || out.Hotels[i].Name == "" || len(d.Rooms) == 0 {
			continue // a price without a hotel name is no use to a traveller
		}
		offer := d.Rooms[0]
		for _, r := range d.Rooms[1:] {
			if r.Price.Amount > 0 && r.Price.Amount < offer.Price.Amount {
				offer = r
			}
		}
		if offer.Price.Amount <= 0 || len(offer.Rates) == 0 {
			continue
		}
		h := Hotel{ID: shortID("ht", d.HotelID, q.CheckIn, offer.Price.Amount), Name: out.Hotels[i].Name, Address: out.Hotels[i].Address,
			Stars: out.Hotels[i].Stars, Rating: out.Hotels[i].Rating, Room: offer.Rates[0].Name, Board: offer.Rates[0].Board, Refundable: true,
			CheckIn: q.CheckIn, CheckOut: q.CheckOut, Nights: nights, Rooms: len(rooms), Total: offer.Price.Amount, Currency: offer.Price.Currency}
		usable := true
		for _, r := range offer.Rates {
			h.Refundable = h.Refundable && r.Cancel.Tag == "RFN"
			for _, t := range r.Price.Taxes {
				if t.Included || t.Amount == 0 {
					continue
				}
				// A fee in another currency cannot be added safely, so the offer is left out.
				usable = usable && t.Currency == h.Currency
				h.PayAtHotel += t.Amount
			}
		}
		if usable {
			list = append(list, h)
		}
	}
	slices.SortFunc(list, func(a, b Hotel) int { return cmp.Compare(a.Total+a.PayAtHotel, b.Total+b.PayAtHotel) })
	return found[Hotel]{items: spread(list, 10), test: out.Sandbox}, nil
}

// spread keeps n items evenly across a sorted list, so both cheap and expensive choices remain.
func spread[T any](list []T, n int) []T {
	if len(list) <= n {
		return list
	}
	out := make([]T, n)
	for i := range n {
		out[i] = list[i*(len(list)-1)/(n-1)]
	}
	return out
}

func (s *Service) frankfurter(ctx context.Context, q RateQuery) (found[Rate], error) {
	build := func() (*http.Request, error) {
		return http.NewRequest(http.MethodGet, s.Base.Frankfurter+"/"+q.From+"/"+q.To, nil)
	}
	var out struct {
		Date string  `json:"date"`
		Rate float64 `json:"rate"`
	}
	if err := s.call(ctx, func() error { return s.take(ctx, "Frankfurter", s.day(), s.Limits.Frankfurter) }, build, &out); err != nil {
		return found[Rate]{}, err
	}
	if out.Rate <= 0 {
		return found[Rate]{}, nil
	}
	return found[Rate]{items: []Rate{{From: q.From, To: q.To, Rate: out.Rate, Date: out.Date}}, link: "https://frankfurter.dev/"}, nil
}
