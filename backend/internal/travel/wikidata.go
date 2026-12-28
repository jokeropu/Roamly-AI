package travel

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Wikidata classes. An item counts as one when it is an instance of the class or of any narrower class.
const (
	attraction   = "Q570116"
	archaeology  = "Q839954"
	square       = "Q174782"
	park         = "Q22698"
	museum       = "Q33506"
	artMuseum    = "Q1007870"
	settlement   = "Q486972"
	sportsVenue  = "Q1076486"
	militaryBase = "Q245016"
	skyscraper   = "Q11303"
	worship      = "Q1370598"
	stupa        = "Q180987"
	lake         = "Q23397"
	mountain     = "Q8502"
	beach        = "Q40080"
)

var sightKinds = []string{
	attraction, archaeology, square, park, beach,
	"Q4989906", // monument
	"Q5003624", // memorial
	"Q381885",  // tomb
	"Q2319498", // architectural landmark
	worship, stupa,
	"Q44613",   // monastery
	"Q16560",   // palace
	"Q23413",   // castle
	"Q751876",  // château
	"Q57821",   // fortification
	"Q82117",   // city gate
	"Q12518",   // tower
	"Q12280",   // bridge
	"Q483453",  // fountain
	"Q153562",  // opera house
	"Q132510",  // market
	"Q1107656", // garden
	"Q43501",   // zoo
	"Q194195",  // amusement park
	"Q34038",   // waterfall
	"Q35509",   // cave
	"Q46169",   // national park
}

// landmark has exported fields because lists of them are kept in the cache.
type landmark struct {
	ID, Name, About string
	At              point
	Languages       int
	Kinds           map[string]bool
	Gone            bool
}

type sparqlRow map[string]struct {
	Value string `json:"value"`
}

func (s *Service) sparql(ctx context.Context, query string) ([]sparqlRow, error) {
	var out struct {
		Results struct {
			Bindings []sparqlRow `json:"bindings"`
		} `json:"results"`
	}
	build := func() (*http.Request, error) {
		r, err := http.NewRequest(http.MethodPost, s.Base.Wikidata, strings.NewReader(url.Values{"query": {query}}.Encode()))
		if err == nil {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Accept", "application/sparql-results+json")
			r.Header.Set("User-Agent", "RoamlyAI/1.0")
		}
		return r, err
	}
	spend := func() error { return s.take(ctx, "Wikidata", s.day(), s.Limits.Wikidata) }
	err := s.call(ctx, spend, build, &out)
	var status httpStatus
	if errors.As(err, &status) && (status == http.StatusTooManyRequests || status >= 500) {
		// This public service is often busy for a few seconds.
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(s.BusyWait):
		}
		err = s.call(ctx, spend, build, &out)
	}
	return out.Results.Bindings, err
}

// wikidata returns the best-known sights or museums near a point.
func (s *Service) wikidata(ctx context.Context, p point, category string, limit int) ([]Place, error) {
	// Sights and museums come from the same list, which changes slowly.
	key := fmt.Sprintf("landmarks:%.3f,%.3f", p.Lat, p.Lon)
	var list []landmark
	if b, ok, err := s.Cache.Get(ctx, key); err != nil || !ok || json.Unmarshal(b, &list) != nil {
		if list, err = s.landmarks(ctx, p); err != nil {
			return nil, err
		}
		if b, err := json.Marshal(list); err == nil {
			if err := s.Cache.Put(ctx, key, b, 30*24*time.Hour); err != nil {
				slog.Warn("cache write failed", "tool", "landmarks", "error", err)
			}
		}
	}
	var out []Place
	for _, l := range list {
		if len(out) < limit && l.fits(category) {
			out = append(out, Place{ID: shortID("pl", l.ID), Name: l.Name, Category: category, About: l.About, Lat: l.At.Lat, Lon: l.At.Lon})
		}
	}
	return out, nil
}

// landmarks lists what is near a point, best known first. How many languages have a Wikipedia article about a place is
// a good measure of how well known it is, and the place services have no such measure.
func (s *Service) landmarks(ctx context.Context, p point) ([]landmark, error) {
	// Two small queries answer in a few seconds, while a single one takes too long in a large city.
	rows, err := s.sparql(ctx, fmt.Sprintf(`SELECT ?i ?n (SAMPLE(?p) AS ?c) WHERE {
  hint:Query hint:optimizer "None".
  SERVICE wikibase:around {
    ?i wdt:P625 ?p.
    bd:serviceParam wikibase:center "Point(%f %f)"^^geo:wktLiteral; wikibase:radius "12".
  }
  ?i wikibase:sitelinks ?n. FILTER(?n >= 3)
} GROUP BY ?i ?n ORDER BY DESC(?n) LIMIT 250`, p.Lon, p.Lat))
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	near := map[string]*landmark{}
	var ids []string
	for _, r := range rows {
		id := r["i"].Value[strings.LastIndex(r["i"].Value, "/")+1:]
		l := &landmark{ID: id, Kinds: map[string]bool{}}
		if _, err := fmt.Sscanf(r["c"].Value, "Point(%f %f)", &l.At.Lon, &l.At.Lat); err != nil {
			continue
		}
		l.Languages, _ = strconv.Atoi(r["n"].Value)
		near[id] = l
		ids = append(ids, "wd:"+id)
	}
	kinds := append(slices.Clone(sightKinds), museum, artMuseum, settlement, sportsVenue, militaryBase, skyscraper, lake, mountain)
	rows, err = s.sparql(ctx, fmt.Sprintf(`SELECT DISTINCT ?i ?k ?name ?title ?about ?end ?closed WHERE {
  hint:Query hint:optimizer "None".
  VALUES ?i { %s }
  ?i wdt:P31 ?t. ?t wdt:P279* ?k. hint:Prior hint:gearing "forward".
  FILTER(?k IN (wd:%s))
  ?i rdfs:label ?name. FILTER(LANG(?name) = "en")
  OPTIONAL { ?page schema:about ?i; schema:isPartOf <https://en.wikipedia.org/>; schema:name ?title }
  OPTIONAL { ?i schema:description ?about. FILTER(LANG(?about) = "en") }
  OPTIONAL { ?i wdt:P576 ?end }
  OPTIONAL { ?i wdt:P3999 ?closed }
}`, strings.Join(ids, " "), strings.Join(kinds, ", wd:")))
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		l := near[r["i"].Value[strings.LastIndex(r["i"].Value, "/")+1:]]
		if l == nil {
			continue
		}
		// Article titles are the usual names, such as Sagrada Família. Some end with a word in brackets to be unique.
		title, _, _ := strings.Cut(r["title"].Value, " (")
		l.Name, l.About = cmp.Or(title, r["name"].Value), r["about"].Value
		l.Kinds[r["k"].Value[strings.LastIndex(r["k"].Value, "/")+1:]] = true
		// An old end date often belongs to an earlier building on the site, as for Hagia Sophia, or to a ruin.
		year, _, _ := strings.Cut(r["end"].Value, "-")
		if y, err := strconv.Atoi(year); err == nil && y >= 1500 || r["closed"].Value != "" {
			l.Gone = true
		}
	}
	var list []landmark
	for _, l := range near {
		if l.Name != "" {
			list = append(list, *l)
		}
	}
	slices.SortFunc(list, func(a, b landmark) int {
		return cmp.Or(cmp.Compare(b.Languages, a.Languages), cmp.Compare(a.ID, b.ID))
	})
	return list, nil
}

func (l *landmark) is(kinds ...string) bool {
	return slices.ContainsFunc(kinds, func(k string) bool { return l.Kinds[k] })
}

func (l *landmark) fits(category string) bool {
	switch {
	case l.is(militaryBase),
		// The Colosseum counts as a sports venue too.
		l.is(sportsVenue) && !l.is(archaeology),
		l.Gone && !l.is(archaeology),
		// A town or a vanished city is not a stop in a day, unless visitors go there to see it, as in Pompeii.
		l.is(settlement) && !l.is(attraction, worship, stupa):
		return false
	case category == "beaches":
		return l.is(beach)
	case category == "museums":
		// Rainy days are filled with museums, so open-air ones do not count.
		return l.is(museum, artMuseum) && !l.is(archaeology, park, square)
	}
	// Most tall buildings are offices, but the ones known all over the world are sights.
	// Little-known lakes and mountains can be a day's walk away.
	return l.is(sightKinds...) || l.is(skyscraper) && l.Languages >= 60 || l.is(lake, mountain) && l.Languages >= 10
}

func cutLast(s, sep string) (before, after string, ok bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

// places finds sights and museums by how well known they are, and everything else, or what is still missing, nearby.
func (s *Service) places(ctx context.Context, q PlaceQuery) (found[Place], error) {
	p, err := point{q.AroundLat, q.AroundLon}, error(nil)
	if !q.around() {
		if p, err = s.locate(ctx, q.Place, q.Near); err != nil {
			return found[Place]{}, err
		}
	}
	city, _, _ := strings.Cut(q.Place, ",")
	var known []Place
	if q.Category == "sights" || q.Category == "museums" || q.Category == "beaches" {
		if known, err = s.wikidata(ctx, p, q.Category, q.Limit); err != nil {
			slog.Warn("sight lookup failed", "error", err)
			known = nil
		}
		for i := range known {
			// Titles can end with the city or region, such as "Se Cathedral, Goa".
			name, region, ok := cutLast(known[i].Name, ", ")
			if ok && (region == strings.TrimSpace(city) || strings.Contains(known[i].About, region)) {
				known[i].Name = name
			}
		}
		if len(known) == q.Limit || len(known) > 0 && s.Keys.Geoapify == "" {
			return found[Place]{items: known, source: "Wikidata", link: "https://www.wikidata.org/"}, nil
		}
	}
	first := err
	near, err := s.geoapify(ctx, p, q)
	if err != nil {
		if len(known) > 0 {
			return found[Place]{items: known, source: "Wikidata", link: "https://www.wikidata.org/"}, nil
		}
		if s.Keys.Geoapify == "" && first != nil {
			return found[Place]{}, errors.Join(unavailable("Wikidata did not answer, and place search is not set up"), first)
		}
		return found[Place]{}, err
	}
	out := found[Place]{items: known, link: "https://www.geoapify.com/"}
	if len(known) > 0 {
		out.source = "Wikidata and Geoapify"
	}
	for _, n := range near {
		same := func(o Place) bool { return plain(o.Name) == plain(n.Name) }
		if len(out.items) < q.Limit && !slices.ContainsFunc(out.items, same) {
			out.items = append(out.items, n)
		}
	}
	return out, nil
}
