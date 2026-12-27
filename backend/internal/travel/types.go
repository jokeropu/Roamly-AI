// Package travel fetches flights, weather, places and web pages in one result format.
package travel

import "time"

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

type WeatherQuery struct {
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
	Place    string `json:"place" jsonschema:"city and country to search in"`
	Category string `json:"category" jsonschema:"one of sights, museums, food, nature, shopping, entertainment"`
	Limit    int    `json:"limit,omitempty" jsonschema:"1 to 15"`
}

type Place struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Category string  `json:"category"`
	Address  string  `json:"address"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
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
