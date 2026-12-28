package travel

import (
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"strings"
	"time"
)

// Sample answers are invented, repeatable for the same query and named so that
// nobody mistakes them for real offers. They let the app run without API keys.

func seeded(parts ...any) *rand.Rand {
	h := fnv.New64a()
	fmt.Fprint(h, parts...)
	return rand.New(rand.NewPCG(h.Sum64(), 1))
}

func sampleFlights(q FlightQuery) []Flight {
	r := seeded("flight", q)
	covers := "1 traveller"
	if q.Adults > 1 {
		covers = fmt.Sprintf("%d travellers", q.Adults)
	}
	base := 180 + r.Float64()*420 // in dollars
	if q.Currency == "INR" {
		base *= 90
	}
	if q.ReturnDate != "" {
		base *= 1.8
	}
	day, _ := time.Parse(time.DateOnly, q.DepartDate)
	var list []Flight
	for i, name := range []string{"Sample Air", "Example Airways", "Demo Jet"} {
		dep := day.Add(time.Duration(6+i*5)*time.Hour + time.Duration(r.IntN(12)*5)*time.Minute)
		mins := 200 + r.IntN(300) + i*70
		num := fmt.Sprintf("X%c %d", 'A'+i, 100+r.IntN(900))
		price := float64(int(base*(1.2-0.15*float64(i)))) * float64(q.Adults)
		list = append(list, Flight{ID: shortID("fl", num, dep, price), Airline: name, Numbers: num, From: q.Origin, To: q.Destination,
			DepartAt: dep.Format("2006-01-02 15:04"), ArriveAt: dep.Add(time.Duration(mins) * time.Minute).Format("2006-01-02 15:04"),
			Minutes: mins, Stops: i, Price: price, Currency: q.Currency, RoundTrip: q.ReturnDate != "", PriceCovers: covers})
	}
	return list
}

func sampleWeather(place string, a, b time.Time) []WeatherDay {
	r := seeded("weather", strings.ToLower(place), a.Month())
	low := 8 + r.Float64()*14
	var days []WeatherDay
	for d := a; !d.After(b); d = d.AddDate(0, 0, 1) {
		rain := float64(r.IntN(10) * 10)
		lo := float64(int((low+r.Float64()*3)*10)) / 10
		days = append(days, WeatherDay{Date: d.Format(time.DateOnly), Kind: "forecast", MinC: lo, MaxC: lo + 8, RainChance: &rain})
	}
	return days
}

func samplePlaces(q PlaceQuery) []Place {
	names := map[string][]string{
		"sights":        {"Old Town Walk", "Harbour Viewpoint", "Clock Tower", "Grand Temple", "City Walls"},
		"museums":       {"National Museum", "Museum of Modern Art", "Craft Museum", "Maritime Museum"},
		"food":          {"Morning Market Kitchen", "Riverside Restaurant", "Corner Noodle House", "Garden Cafe", "Night Food Street"},
		"nature":        {"Botanical Garden", "Lakeside Park", "Hill Trail", "Bamboo Grove"},
		"beaches":       {"North Beach", "Sunset Bay"},
		"shopping":      {"Covered Market", "Craft Arcade", "Station Mall"},
		"entertainment": {"City Theatre", "Observation Deck", "Music Hall"},
	}[q.Category]
	city, _, _ := strings.Cut(q.Place, ",")
	city = strings.TrimSpace(city)
	var list []Place
	for i, n := range names[:min(len(names), q.Limit)] {
		// No coordinates: a made-up pin would point at a real location.
		list = append(list, Place{ID: shortID("pl", city, n), Name: "Sample " + n, Category: q.Category, Address: fmt.Sprintf("%d Example Street, %s", i+1, city)})
	}
	return list
}

func sampleWeb(q WebQuery) []WebPage {
	return []WebPage{{ID: shortID("wb", q.Query), Title: "Sample travel advice", URL: "https://example.com/travel-advice",
		Excerpt: "This is sample text. Check opening hours before you go, carry some cash and buy a local transport card."}}
}

func sampleHotels(q HotelQuery, nights int) []Hotel {
	r := seeded("hotel", strings.ToLower(q.Place), q.CheckIn)
	city, _, _ := strings.Cut(q.Place, ",")
	rooms := (q.Travellers + 1) / 2
	var list []Hotel
	for i, name := range []string{"Sample Guest House", "Sample Garden Hotel", "Sample Grand Hotel"} {
		stars := i + 3
		if stars < q.MinStars {
			continue
		}
		nightly := 35 + i*55 + r.IntN(25)
		list = append(list, Hotel{ID: shortID("ht", q.Place, name, q.CheckIn), Name: name, Address: fmt.Sprintf("%d Example Road, %s", i+1, strings.TrimSpace(city)),
			Stars: float64(stars), Rating: 7.5 + float64(i)*0.6, Room: "Double room", Board: "Room only", Refundable: i > 0, CheckIn: q.CheckIn, CheckOut: q.CheckOut,
			Nights: nights, Rooms: rooms, Total: float64(nightly * nights * rooms), PayAtHotel: float64(2 * nights * rooms), Currency: "USD"})
	}
	return list
}

func sampleRate(q RateQuery, now time.Time) []Rate {
	usd := map[string]float64{"USD": 1, "EUR": 0.9, "GBP": 0.8, "INR": 85, "BDT": 120, "JPY": 150}
	from, ok1 := usd[q.From]
	to, ok2 := usd[q.To]
	if !ok1 || !ok2 {
		return []Rate{}
	}
	return []Rate{{From: q.From, To: q.To, Rate: to / from, Date: now.UTC().Format(time.DateOnly)}}
}
