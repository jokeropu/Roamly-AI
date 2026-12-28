// Package travel fetches flights, weather, places and web pages in one result format.
package travel

import (
	"math"
	"time"
)

// Result wraps every tool answer. Status "unavailable" always has a reason, and
// Sample marks invented data so it can never be mistaken for a real price.
type Result[T any] struct {
	Status    string    `json:"status" jsonschema:"ok or unavailable"`
	Reason    string    `json:"reason,omitempty"`
	Source    string    `json:"source"`
	SourceURL string    `json:"source_url,omitempty"`
	Sample    bool      `json:"sample"`
	CheckedAt time.Time `json:"checked_at"`
	Items     []T       `json:"items"`
}

type FlightQuery struct {
	Origin      string `json:"origin" jsonschema:"three-letter IATA airport code to leave from"`
	Destination string `json:"destination" jsonschema:"three-letter IATA airport code to arrive at"`
	DepartDate  string `json:"depart_date" jsonschema:"YYYY-MM-DD"`
	ReturnDate  string `json:"return_date,omitempty" jsonschema:"YYYY-MM-DD, or empty for one way"`
	Adults      int    `json:"adults" jsonschema:"number of travellers, 1 to 9"`
	Currency    string `json:"currency" jsonschema:"three-letter currency code"`
}

type Flight struct {
	ID          string  `json:"id"`
	Airline     string  `json:"airline"`
	Numbers     string  `json:"numbers"`
	From        string  `json:"from"`
	To          string  `json:"to"`
	DepartAt    string  `json:"depart_at"`
	ArriveAt    string  `json:"arrive_at"`
	Minutes     int     `json:"minutes"`
	Stops       int     `json:"stops"`
	Price       float64 `json:"price"`
	Currency    string  `json:"currency"`
	RoundTrip   bool    `json:"round_trip"`
	PriceCovers string  `json:"price_covers"`
}

// Near is roughly where a place is, to tell apart places with the same name. Both zero means not known.
type Near struct {
	Lat float64 `json:"near_lat,omitempty" jsonschema:"rough latitude of the place"`
	Lon float64 `json:"near_lon,omitempty" jsonschema:"rough longitude of the place"`
}

func (n Near) point() *point {
	if n == (Near{}) || math.Abs(n.Lat) > 90 || math.Abs(n.Lon) > 180 {
		return nil
	}
	return &point{n.Lat, n.Lon}
}

type WeatherQuery struct {
	Near
	Place     string `json:"place" jsonschema:"city and country, for example Kyoto, Japan"`
	StartDate string `json:"start_date" jsonschema:"YYYY-MM-DD"`
	EndDate   string `json:"end_date" jsonschema:"YYYY-MM-DD"`
}

type WeatherDay struct {
	Date       string   `json:"date"`
	Kind       string   `json:"kind" jsonschema:"forecast, or last_year for the same date a year earlier"`
	MinC       float64  `json:"min_c"`
	MaxC       float64  `json:"max_c"`
	RainChance *float64 `json:"rain_chance,omitempty" jsonschema:"percent"`
	RainMM     *float64 `json:"rain_mm,omitempty"`
}

type PlaceQuery struct {
	Near
	Place    string `json:"place" jsonschema:"city and country to search in"`
	Category string `json:"category" jsonschema:"one of sights, museums, beaches, food, nature, shopping, entertainment"`
	Limit    int    `json:"limit,omitempty" jsonschema:"1 to 40"`
	Diet     string `json:"diet,omitempty" jsonschema:"for food only: vegetarian, vegan, halal or kosher"`
	// The exact spot to eat near, when it is known. The city is not looked up then.
	AroundLat float64 `json:"around_lat,omitempty" jsonschema:"for food only: latitude to search within walking distance of"`
	AroundLon float64 `json:"around_lon,omitempty" jsonschema:"for food only: longitude to search within walking distance of"`
}

type Place struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Category string  `json:"category"`
	Address  string  `json:"address"`
	About    string  `json:"about,omitempty" jsonschema:"one line on what it is"`
	Diet     string  `json:"diet,omitempty" jsonschema:"the diet that the source says it caters for"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
}

type HotelQuery struct {
	Near
	Place      string `json:"place" jsonschema:"city and country to stay in"`
	CheckIn    string `json:"check_in" jsonschema:"YYYY-MM-DD"`
	CheckOut   string `json:"check_out" jsonschema:"YYYY-MM-DD"`
	Travellers int    `json:"travellers" jsonschema:"1 to 9; two share a room"`
	MinStars   int    `json:"min_stars,omitempty" jsonschema:"0 for any, up to 5"`
}

// Hotel is one offer. Total is paid to book the whole stay for everyone, and
// PayAtHotel is charged on top by the hotel.
type Hotel struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Address     string  `json:"address"`
	Stars       float64 `json:"stars,omitempty"`
	Rating      float64 `json:"rating,omitempty" jsonschema:"guest score out of 10"`
	Room        string  `json:"room"`
	Board       string  `json:"board"`
	Refundable  bool    `json:"refundable"`
	CheckIn     string  `json:"check_in"`
	CheckOut    string  `json:"check_out"`
	Nights      int     `json:"nights"`
	Rooms       int     `json:"rooms"`
	Total       float64 `json:"total"`
	PayAtHotel  float64 `json:"pay_at_hotel"`
	Lat         float64 `json:"lat,omitempty"`
	Lon         float64 `json:"lon,omitempty"`
	FeeCurrency string  `json:"fee_currency,omitempty" jsonschema:"set when the hotel charges pay_at_hotel in another currency, so the amount is converted"`
	Currency    string  `json:"currency"`
}

type RateQuery struct {
	From string `json:"from" jsonschema:"three-letter currency code"`
	To   string `json:"to" jsonschema:"three-letter currency code"`
}

type Rate struct {
	From string  `json:"from"`
	To   string  `json:"to"`
	Rate float64 `json:"rate" jsonschema:"one unit of from, in to"`
	Date string  `json:"date"`
}

type WebQuery struct {
	Query string `json:"query" jsonschema:"what to search the web for"`
}

type WebPage struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	URL     string `json:"url"`
	Excerpt string `json:"excerpt"`
}
