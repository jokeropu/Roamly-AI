// Package calendar turns a saved plan into an iCalendar (RFC 5545) file.
package calendar

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

type plan struct {
	Title  string `json:"title"`
	Sample bool   `json:"sample"`
	Flight *struct {
		ID       string `json:"id"`
		Airline  string `json:"airline"`
		Numbers  string `json:"numbers"`
		From     string `json:"from"`
		To       string `json:"to"`
		DepartAt string `json:"depart_at"`
		ArriveAt string `json:"arrive_at"`
		Return   bool   `json:"round_trip"`
	} `json:"flight"`
	Hotel *struct {
		Name     string `json:"name"`
		Address  string `json:"address"`
		CheckIn  string `json:"check_in"`
		CheckOut string `json:"check_out"`
	} `json:"hotel"`
	Days []struct {
		Date  string `json:"date"`
		Items []struct {
			Start    string `json:"start"`
			End      string `json:"end"`
			Title    string `json:"title"`
			Note     string `json:"note"`
			OptionID string `json:"option_id"`
			Place    *struct {
				Address string `json:"address"`
			} `json:"place"`
		} `json:"items"`
	} `json:"days"`
}

const (
	minute = "2006-01-02 15:04"
	day    = "2006-01-02"
	date   = ";VALUE=DATE:20060102"
)

type file struct {
	b     strings.Builder
	id    string
	stamp string
	note  string
	n     int
}

// line writes one property, folded so that no line is longer than 75 bytes.
func (f *file) line(s string) {
	for limit := 75; len(s) > limit; limit = 74 {
		cut := limit
		for !utf8.RuneStart(s[cut]) {
			cut--
		}
		f.b.WriteString(s[:cut] + "\r\n ")
		s = s[cut:]
	}
	f.b.WriteString(s + "\r\n")
}

var escaper = strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\r\n", `\n`, "\n", `\n`, "\r", "")

func (f *file) event(start, end, title, place, note string) {
	f.n++
	f.line("BEGIN:VEVENT")
	f.line(fmt.Sprintf("UID:%s-%d@roamly", f.id, f.n))
	f.line("DTSTAMP:" + f.stamp)
	f.line("DTSTART" + start)
	f.line("DTEND" + end)
	f.line("SUMMARY:" + escaper.Replace(title))
	if place != "" {
		f.line("LOCATION:" + escaper.Replace(place))
	}
	if note = strings.TrimSpace(note + "\n" + f.note); note != "" {
		f.line("DESCRIPTION:" + escaper.Replace(note))
	}
	f.line("END:VEVENT")
}

// timed adds an event at the clock time of the place where it happens. Such "floating" times have no time zone, so
// they stay right when the traveller's phone changes zone.
func (f *file) timed(start, end time.Time, title, place, note string) {
	const layout = ":20060102T150405"
	f.event(start.Format(layout), end.Format(layout), title, place, note)
}

// Build returns the calendar file. Entries whose times cannot be read are left out.
func Build(planID string, raw json.RawMessage, created time.Time) ([]byte, error) {
	var p plan
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	f := &file{id: planID, stamp: created.UTC().Format("20060102T150405Z")}
	if p.Sample {
		f.note = "Sample data. Do not book from it."
	}
	f.line("BEGIN:VCALENDAR")
	f.line("VERSION:2.0")
	f.line("PRODID:-//Roamly AI//Trip plan//EN")
	f.line("X-WR-CALNAME:" + escaper.Replace(p.Title))
	flightID := ""
	if x := p.Flight; x != nil {
		start, err1 := time.Parse(minute, x.DepartAt)
		end, err2 := time.Parse(minute, x.ArriveAt)
		if err1 == nil && err2 == nil {
			flightID = x.ID
			if end.Before(start) { // the flight crosses the date line
				end = start
			}
			f.timed(start, end, fmt.Sprintf("Flight %s to %s", x.From, x.To), "",
				fmt.Sprintf("%s %s\nLeaves %s and arrives %s, both in local time.", x.Airline, x.Numbers, x.DepartAt, x.ArriveAt))
		}
	}
	if x := p.Flight; x != nil && x.Return && len(p.Days) > 0 {
		if start, err := time.Parse(day, p.Days[len(p.Days)-1].Date); err == nil {
			f.event(start.Format(date), start.AddDate(0, 0, 1).Format(date), fmt.Sprintf("Flight home, %s to %s", x.To, x.From), "",
				"Roamly does not know the time of this flight. Pick one when you book.")
		}
	}
	if x := p.Hotel; x != nil {
		start, err1 := time.Parse(day, x.CheckIn)
		end, err2 := time.Parse(day, x.CheckOut)
		if err1 == nil && err2 == nil {
			f.event(start.Format(date), end.Format(date), "Stay at "+x.Name, x.Address, "")
		}
	}
	for _, d := range p.Days {
		for _, it := range d.Items {
			if flightID != "" && it.OptionID == flightID {
				continue // already added with its exact times
			}
			start, err1 := time.Parse(minute, d.Date+" "+it.Start)
			end, err2 := time.Parse(minute, d.Date+" "+it.End)
			if err1 != nil || err2 != nil {
				continue
			}
			if end.Before(start) {
				end = end.AddDate(0, 0, 1)
			}
			place := ""
			if it.Place != nil {
				place = it.Place.Address
			}
			f.timed(start, end, it.Title, place, it.Note)
		}
	}
	f.line("END:VCALENDAR")
	return []byte(f.b.String()), nil
}
