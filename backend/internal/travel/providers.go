package travel

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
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

// meaning is what the traveller, who may also run this copy of Roamly, can do something with.
func (h httpStatus) meaning() string {
	switch h {
	case http.StatusUnauthorized, http.StatusForbidden:
		return " did not accept the key"
	case http.StatusTooManyRequests, 432, 433: // Tavily uses the last two for used-up plans
		return " has reached its usage limit"
	case http.StatusBadRequest:
		return " did not accept the search"
	}
	return " could not be reached"
}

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
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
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
	if err := json.Unmarshal(b, out); err != nil {
		return false, fmt.Errorf("%w: %w", errUnreadable, err)
	}
	return false, nil
}

var errUnreadable = errors.New("the answer could not be read")

// text reads a value that is meant to be text. Map data can hold a restaurant called 360 as a number.
type text string

func (t *text) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch v := v.(type) {
	case string:
		*t = text(v)
	case float64, bool:
		*t = text(b)
	default:
		*t = "" // missing, or something that is not a name
	}
	return nil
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

// aroundKm is how far a result may be from where the caller expects the place. Islands and regions are large.
const aroundKm = 75

func (p point) km(o point) float64 {
	return math.Hypot((p.Lat-o.Lat)*111, (p.Lon-o.Lon)*111*math.Cos(p.Lat*math.Pi/180))
}

type match struct {
	at            point
	name          string
	country, code string
	people        int
}

// pick chooses between places with similar names. A rough position is the best guide, because one country can have
// several towns with the same name. Without one, the name and the country must both match.
func pick(found []match, name, country string, near *point) (point, bool) {
	for _, m := range found {
		if near == nil || near.km(m.at) > aroundKm {
			continue
		}
		// The official middle of a large city can be far from where visitors go. In Dubai it is 14 km from the sights.
		if m.people > 500_000 && near.km(m.at) > 10 {
			return *near, true
		}
		return m.at, true
	}
	for _, m := range found {
		if near == nil && plain(m.name) == plain(name) && (country == "" || sameCountry(country, m.country, m.code)) {
			return m.at, true
		}
	}
	return point{}, false
}

// locate finds a city. Open-Meteo needs no key but does not know every spelling, such as Marrakech or Bangalore, so
// Geoapify is asked next. A wrong city would be worse than none, so a doubtful result is only used as a last resort
// and only in the right country.
func (s *Service) locate(ctx context.Context, place string, near Near) (point, error) {
	name, country, _ := strings.Cut(place, ",")
	if i := strings.LastIndex(country, ","); i >= 0 {
		country = country[i+1:]
	}
	name, country = strings.TrimSpace(name), strings.TrimSpace(country)
	guess := near.point()
	found, err := s.meteoSearch(ctx, name)
	if err == nil {
		if p, ok := pick(found, name, country, guess); ok {
			return p, nil
		}
	}
	if s.Keys.Geoapify != "" {
		more, gerr := s.geoapifySearch(ctx, place, guess)
		if p, ok := pick(more, name, country, guess); ok {
			return p, nil
		}
		for _, m := range more {
			if country != "" && sameCountry(country, m.country, m.code) {
				return m.at, nil
			}
		}
		if err == nil && gerr != nil {
			slog.Warn("second place lookup failed", "error", gerr)
		}
	}
	if err != nil {
		slog.Warn("place lookup failed", "error", err)
	}
	// The rough position can be wrong, but an exact name in the right country is not likely to be.
	if p, ok := pick(found, name, country, nil); ok && country != "" {
		return p, nil
	}
	// Some well-known places are listed under another name only, such as Panaji under Panjim.
	if guess != nil {
		return *guess, nil
	}
	if err != nil {
		return point{}, unavailable("the service that finds a city on the map did not answer")
	}
	return point{}, unavailable("the place could not be found on the map")
}

func (s *Service) meteoSearch(ctx context.Context, name string) ([]match, error) {
	var out struct {
		Results []struct {
			point
			Name    string `json:"name"`
			Country string `json:"country"`
			Code    string `json:"country_code"`
			Kind    string `json:"feature_code"`
			People  int    `json:"population"`
		} `json:"results"`
	}
	v := url.Values{"name": {name}, "count": {"20"}, "language": {"en"}}
	if err := s.call(ctx, s.meteoSpend(ctx), get(s.Base.Geocode, v), &out); err != nil {
		return nil, err
	}
	var list []match
	for _, r := range out.Results {
		if !strings.HasPrefix(r.Kind, "AIR") { // airports and heliports
			list = append(list, match{r.point, r.Name, r.Country, r.Code, r.People})
		}
	}
	return list, nil
}

func (s *Service) geoapifySearch(ctx context.Context, place string, near *point) ([]match, error) {
	var out struct {
		Results []struct {
			Lat     float64 `json:"lat"`
			Lon     float64 `json:"lon"`
			City    string  `json:"city"`
			Country string  `json:"country"`
			Code    string  `json:"country_code"`
			Type    string  `json:"result_type"`
		} `json:"results"`
	}
	v := url.Values{"text": {place}, "lang": {"en"}, "limit": {"5"}, "format": {"json"}, "apiKey": {s.Keys.Geoapify}}
	if near != nil {
		v.Set("bias", fmt.Sprintf("proximity:%f,%f", near.Lon, near.Lat))
	}
	if err := s.call(ctx, s.geoapifySpend(ctx, 1), get(s.Base.GeoapifySearch, v), &out); err != nil {
		return nil, err
	}
	var list []match
	for _, r := range out.Results {
		// A shop or street can share the name, and "country" means that only the country was recognised.
		if slices.Contains([]string{"city", "county", "state", "district", "suburb"}, r.Type) {
			list = append(list, match{point{r.Lat, r.Lon}, r.City, r.Country, r.Code, 0})
		}
	}
	return list, nil
}

func (s *Service) geoapifySpend(ctx context.Context, credits int) func() error {
	return func() error {
		for range credits {
			if err := s.take(ctx, "Geoapify", s.day(), s.Limits.Geoapify); err != nil {
				return err
			}
		}
		return nil
	}
}

func at(v []*float64, i int) *float64 {
	if i < len(v) {
		return v[i]
	}
	return nil
}

// weather asks Open-Meteo first. It counts requests by network address, which a hosting company shares between its
// customers, so NASA's records of a year earlier stand in when that allowance is used up.
func (s *Service) weather(ctx context.Context, q WeatherQuery, a, b time.Time) (found[WeatherDay], error) {
	p, err := s.locate(ctx, q.Place, q.Near)
	if err != nil {
		return found[WeatherDay]{}, err
	}
	got, err := s.meteo(ctx, p, a, b)
	if err == nil && len(got.items) > 0 {
		return got, nil
	}
	slog.Warn("first weather service failed", "error", err)
	if past, nerr := s.nasa(ctx, p, a, b); nerr == nil && len(past.items) > 0 {
		return past, nil
	}
	return got, err
}

func (s *Service) nasa(ctx context.Context, p point, a, b time.Time) (found[WeatherDay], error) {
	const day = "20060102"
	from, to := a.AddDate(-1, 0, 0), b.AddDate(-1, 0, 0)
	v := url.Values{"parameters": {"T2M_MAX,T2M_MIN,PRECTOTCORR"}, "community": {"RE"}, "format": {"JSON"}, "latitude": {fmt.Sprint(p.Lat)},
		"longitude": {fmt.Sprint(p.Lon)}, "start": {from.Format(day)}, "end": {to.Format(day)}}
	var out struct {
		Properties struct {
			Parameter struct {
				Max  map[string]float64 `json:"T2M_MAX"`
				Min  map[string]float64 `json:"T2M_MIN"`
				Rain map[string]float64 `json:"PRECTOTCORR"`
			} `json:"parameter"`
		} `json:"properties"`
	}
	if err := s.call(ctx, func() error { return s.take(ctx, "NASA POWER", s.day(), s.Limits.OpenMeteo) }, get(s.Base.NASA, v), &out); err != nil {
		return found[WeatherDay]{}, err
	}
	const missing = -999
	var days []WeatherDay
	for d := a; !d.After(b); d = d.AddDate(0, 0, 1) {
		k := d.AddDate(-1, 0, 0).Format(day)
		hi, ok1 := out.Properties.Parameter.Max[k]
		lo, ok2 := out.Properties.Parameter.Min[k]
		if !ok1 || !ok2 || hi == missing || lo == missing {
			continue
		}
		w := WeatherDay{Date: d.Format(time.DateOnly), Kind: "last_year", MinC: lo, MaxC: hi}
		if rain, ok := out.Properties.Parameter.Rain[k]; ok && rain != missing {
			w.RainMM = &rain
		}
		days = append(days, w)
	}
	return found[WeatherDay]{items: days, source: "NASA POWER", link: "https://power.larc.nasa.gov/"}, nil
}

func (s *Service) meteo(ctx context.Context, p point, a, b time.Time) (found[WeatherDay], error) {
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

// geoapify lists places near a point. It returns the nearest first and has no ratings, so more are fetched than needed
// and those with a Wikipedia article or an English name go first.
func (s *Service) geoapify(ctx context.Context, p point, q PlaceQuery) ([]Place, error) {
	if s.Keys.Geoapify == "" {
		return nil, unavailable("place search is not set up")
	}
	if q.Category == "food" && q.Diet != "" {
		list, err := s.geoapifyNear(ctx, p, q, q.Diet)
		enough := min(q.Limit, 6)
		if q.around() {
			enough = 3 // so that lunch and dinner by the same stop can differ
		}
		if len(list) >= enough {
			return list, nil
		}
		if err != nil {
			slog.Warn("search by diet failed", "error", err)
		}
		// Few places are marked with a diet, so ordinary ones fill the gap without the mark.
		more, err := s.geoapifyNear(ctx, p, q, "")
		for _, m := range more {
			if len(list) < q.Limit && !slices.ContainsFunc(list, func(o Place) bool { return o.ID == m.ID }) {
				list = append(list, m)
			}
		}
		if len(list) > 0 {
			return list, nil
		}
		return nil, err
	}
	return s.geoapifyNear(ctx, p, q, "")
}

// longNumber is a phone number that was entered as part of an address.
var longNumber = regexp.MustCompile(`\s*\b\d{8,}\b`)

func (q PlaceQuery) around() bool { return q.AroundLat != 0 || q.AroundLon != 0 }

func (s *Service) geoapifyNear(ctx context.Context, p point, q PlaceQuery, diet string) ([]Place, error) {
	fetch, credits, radius := 100, 5, 15000 // one credit for every 20 places
	kinds := category[q.Category]
	if q.around() {
		// A lunch or dinner, so cafes are left out.
		fetch, credits, radius, kinds = 20, 1, 1200, "catering.restaurant"
		if diet != "" {
			radius = 2000 // few places are marked with a diet
		}
	}
	v := url.Values{"categories": {kinds}, "filter": {fmt.Sprintf("circle:%f,%f,%d", p.Lon, p.Lat, radius)},
		"bias": {fmt.Sprintf("proximity:%f,%f", p.Lon, p.Lat)}, "limit": {strconv.Itoa(fetch)}, "lang": {"en"},
		"conditions": {"named"}, "apiKey": {s.Keys.Geoapify}}
	if diet != "" {
		v.Set("conditions", "named,"+diet)
	}
	var out struct {
		Features []json.RawMessage `json:"features"`
	}
	if err := s.call(ctx, s.geoapifySpend(ctx, credits), get(s.Base.Geoapify, v), &out); err != nil {
		return nil, err
	}
	type ranked struct {
		Place
		rank int
	}
	var list []ranked
	seen := map[string]bool{}
	for _, raw := range out.Features {
		var f struct {
			Properties struct {
				Name          text            `json:"name"`
				International map[string]text `json:"name_international"`
				Street        text            `json:"address_line2"`
				Lat           float64         `json:"lat"`
				Lon           float64         `json:"lon"`
				PlaceID       string          `json:"place_id"`
				Source        struct {
					Raw struct {
						Wikipedia text `json:"wikipedia"`
						Wikidata  text `json:"wikidata"`
						Brand     text `json:"brand"`
					} `json:"raw"`
				} `json:"datasource"`
			} `json:"properties"`
		}
		// One odd entry must not lose the others.
		if err := json.Unmarshal(raw, &f); err != nil {
			slog.Warn("a place was skipped", "error", err)
			continue
		}
		x := f.Properties
		name := string(cmp.Or(x.International["en"], x.Name))
		if name == "" || seen[plain(name)] {
			continue
		}
		seen[plain(name)] = true
		r := ranked{Place: Place{ID: shortID("pl", x.PlaceID), Name: name, Category: q.Category, Address: longNumber.ReplaceAllString(string(x.Street), ""), Lat: x.Lat, Lon: x.Lon, Diet: diet}}
		switch {
		case !latin(name):
			r.rank = 4 // the traveller may not be able to read it
		case q.Category == "food" && x.Source.Raw.Brand != "":
			r.rank = 3 // a chain says little about the city
		case q.Category == "food" || x.Source.Raw.Wikipedia == "" && x.Source.Raw.Wikidata == "":
			r.rank = 2
		case x.Source.Raw.Wikipedia == "":
			r.rank = 1
		}
		list = append(list, r)
	}
	slices.SortStableFunc(list, func(a, b ranked) int { return cmp.Compare(a.rank, b.rank) })
	var places []Place
	for _, r := range list[:min(len(list), q.Limit)] {
		places = append(places, r.Place)
	}
	return places, nil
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
		if strings.HasPrefix(r.Title, "http") {
			r.Title = u.Hostname() // some pages have only their address as a title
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
	p, err := s.locate(ctx, q.Place, q.Near)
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
			Lat     float64 `json:"latitude"`
			Lon     float64 `json:"longitude"`
		} `json:"hotels"`
	}
	if err := s.call(ctx, func() error { return s.take(ctx, "Nuitee", s.day(), s.Limits.Nuitee) }, build, &out); err != nil {
		return found[Hotel]{}, err
	}
	rates := map[string]float64{}
	inCurrency := func(from, to string) (float64, bool) {
		if from == to {
			return 1, true
		}
		key := from + to
		if _, asked := rates[key]; !asked {
			rates[key] = 0
			if r := s.ExchangeRate(ctx, RateQuery{From: from, To: to}); len(r.Items) > 0 {
				rates[key] = r.Items[0].Rate
			}
		}
		return rates[key], rates[key] > 0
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
			Lat: out.Hotels[i].Lat, Lon: out.Hotels[i].Lon,
			Stars: out.Hotels[i].Stars, Rating: out.Hotels[i].Rating, Room: offer.Rates[0].Name, Board: offer.Rates[0].Board, Refundable: true,
			CheckIn: q.CheckIn, CheckOut: q.CheckOut, Nights: nights, Rooms: len(rooms), Total: offer.Price.Amount, Currency: cmp.Or(offer.Price.Currency, "USD")}
		usable := true
		for _, r := range offer.Rates {
			h.Refundable = h.Refundable && r.Cancel.Tag == "RFN"
			for _, t := range r.Price.Taxes {
				if t.Included || t.Amount == 0 {
					continue
				}
				// Many hotels charge local taxes in their own currency. Without a rate the real price is not known, so
				// the offer is left out.
				rate, ok := inCurrency(t.Currency, h.Currency)
				usable = usable && ok
				h.PayAtHotel += t.Amount * rate
				if t.Currency != h.Currency {
					h.FeeCurrency = t.Currency
				}
			}
		}
		if usable {
			h.PayAtHotel = math.Round(h.PayAtHotel*100) / 100
			list = append(list, h)
		}
	}
	slices.SortFunc(list, func(a, b Hotel) int { return cmp.Compare(a.Total+a.PayAtHotel, b.Total+b.PayAtHotel) })
	// Test hotels must never look real, so the key is checked as well as the reply.
	return found[Hotel]{items: spread(list, 10), test: out.Sandbox || strings.HasPrefix(s.Keys.Nuitee, "sand")}, nil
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
