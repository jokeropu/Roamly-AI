package rest

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // small images have no time zones of their own
)

// Hours says when a server should stay awake.
type Hours struct {
	days     [7]bool
	from, to int
	zone     *time.Location
}

var hoursRe = regexp.MustCompile(`^(\w{3})-(\w{3}) (\d{1,2})-(\d{1,2}) (\S+)$`)

// ParseHours reads "always", or days, hours and a time zone, such as "Mon-Sat 10-20 Asia/Kolkata".
func ParseHours(s string) (Hours, error) {
	if s == "always" {
		s = "Sun-Sat 0-24 UTC"
	}
	bad := fmt.Errorf("%q is not always, or days, hours and a time zone, such as Mon-Sat 10-20 Asia/Kolkata", s)
	m := hoursRe.FindStringSubmatch(s)
	if m == nil {
		return Hours{}, bad
	}
	day := func(name string) int {
		for d := range 7 {
			if strings.EqualFold(time.Weekday(d).String()[:3], name) {
				return d
			}
		}
		return -1
	}
	first, last := day(m[1]), day(m[2])
	h := Hours{}
	h.from, _ = strconv.Atoi(m[3])
	h.to, _ = strconv.Atoi(m[4])
	zone, err := time.LoadLocation(m[5])
	if err != nil || first < 0 || last < 0 || h.from >= h.to || h.to > 24 {
		return Hours{}, bad
	}
	h.zone = zone
	for d := first; ; d = (d + 1) % 7 {
		h.days[d] = true
		if d == last {
			return h, nil
		}
	}
}

// Include reports whether t is within the hours.
func (h Hours) Include(t time.Time) bool {
	t = t.In(h.zone)
	return h.days[t.Weekday()] && t.Hour() >= h.from && t.Hour() < h.to
}
