// Package config reads process settings from the environment.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// hostRe keeps anything but a host name out of the content security policy.
var hostRe = regexp.MustCompile(`^[A-Za-z0-9.-]+(:\d+)?$`)

type API struct {
	Addr               string
	DatabaseURL        string
	PublicURL          string
	AgentURL           string
	AgentToken         string
	GoogleClientID     string
	GoogleClientSecret string
	DevLogin           bool
	Production         bool
	StaticDir          string
	MapTiles           string // address pattern of map images, or empty for no map
	MapCredit          string
	Workers            int
	RunsPerDay         int
	ModelCallsPerUser  int
	ModelCallsPerDay   int
	UnconfirmedRuns    int
	BrevoKey           string
	MailFrom           string
	IPHeader           string
	KeepAwake          string // hours, for free hosts that stop a server without visitors
	RestAfter          int    // minutes without visitors, only with KeepAwake
}

type Tools struct {
	Addr          string
	DatabaseURL   string
	Token         string
	Mode          string // "sample" or "live"
	SerpAPIKey    string
	GeoapifyKey   string
	TavilyKey     string
	NuiteeKey     string
	Nationality   string
	SerpAPILimit  int
	GeoLimit      int
	TavilyLimit   int
	MeteoLimit    int
	NuiteeLimit   int
	RateLimit     int
	WikidataLimit int
}

func get(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func num(k string, def int) (int, error) {
	v := get(k, "")
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s must be a positive whole number", k)
	}
	return n, nil
}

func LoadAPI() (API, error) {
	c := API{
		Addr:               get("API_ADDR", ":8080"),
		DatabaseURL:        get("DATABASE_URL", ""),
		PublicURL:          strings.TrimRight(get("PUBLIC_URL", "http://localhost:8080"), "/"),
		AgentURL:           strings.TrimRight(get("AGENT_URL", "http://localhost:8000"), "/"),
		AgentToken:         get("AGENT_TOKEN", ""),
		GoogleClientID:     get("GOOGLE_CLIENT_ID", ""),
		GoogleClientSecret: get("GOOGLE_CLIENT_SECRET", ""),
		DevLogin:           get("DEV_LOGIN", "false") == "true",
		Production:         get("APP_ENV", "production") == "production",
		StaticDir:          get("STATIC_DIR", ""),
		KeepAwake:          get("KEEP_AWAKE", "off"),
		MapTiles:           get("MAP_TILE_URL", "https://tile.openstreetmap.org/{z}/{x}/{y}.png"),
		MapCredit:          get("MAP_CREDIT", "© OpenStreetMap contributors"),
	}
	c.BrevoKey, c.MailFrom, c.IPHeader = get("BREVO_API_KEY", ""), get("MAIL_FROM", ""), get("CLIENT_IP_HEADER", "")
	var err1, err2, err3, err4, err5, err6 error
	c.Workers, err1 = num("RUN_WORKERS", 4)
	c.RunsPerDay, err2 = num("RUNS_PER_USER_PER_DAY", 20)
	c.ModelCallsPerUser, err3 = num("MODEL_CALLS_PER_USER_PER_DAY", 250)
	c.ModelCallsPerDay, err4 = num("MODEL_CALLS_PER_DAY", 1000)
	c.UnconfirmedRuns, err5 = num("RUNS_PER_UNCONFIRMED_USER_PER_DAY", 3)
	c.RestAfter, err6 = num("REST_AFTER_MINUTES", 5)
	errs := []error{err1, err2, err3, err4, err5, err6}
	if c.MapTiles == "off" {
		c.MapTiles = ""
	} else if u, err := url.Parse(c.MapTiles); err != nil || u.Scheme != "https" || !hostRe.MatchString(u.Host) {
		errs = append(errs, errors.New("MAP_TILE_URL must be an https address, or off"))
	}
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if c.AgentToken == "" {
		errs = append(errs, errors.New("AGENT_TOKEN is required"))
	}
	if c.Production && c.DevLogin {
		errs = append(errs, errors.New("DEV_LOGIN cannot be used when APP_ENV is production"))
	}
	if c.Production && !strings.HasPrefix(c.PublicURL, "https://") {
		errs = append(errs, errors.New("PUBLIC_URL must use https in production"))
	}
	if (c.GoogleClientID == "") != (c.GoogleClientSecret == "") {
		errs = append(errs, errors.New("set both GOOGLE_CLIENT_ID and GOOGLE_CLIENT_SECRET, or neither"))
	}
	return c, errors.Join(errs...)
}

func LoadTools() (Tools, error) {
	c := Tools{
		Addr:        get("TOOLS_ADDR", ":8090"),
		DatabaseURL: get("DATABASE_URL", ""),
		Token:       get("TOOLS_TOKEN", ""),
		Mode:        get("TRAVEL_DATA_MODE", "sample"),
		SerpAPIKey:  get("SERPAPI_API_KEY", ""),
		GeoapifyKey: get("GEOAPIFY_API_KEY", ""),
		TavilyKey:   get("TAVILY_API_KEY", ""),
		NuiteeKey:   get("NUITEE_API_KEY", ""),
		Nationality: strings.ToUpper(get("GUEST_NATIONALITY", "US")),
	}
	var errs []error
	for _, l := range []struct {
		key string
		def int
		dst *int
	}{
		{"SERPAPI_MONTHLY_LIMIT", 240, &c.SerpAPILimit},
		{"GEOAPIFY_DAILY_LIMIT", 2900, &c.GeoLimit},
		{"TAVILY_MONTHLY_LIMIT", 950, &c.TavilyLimit},
		{"OPEN_METEO_DAILY_LIMIT", 9000, &c.MeteoLimit},
		{"NUITEE_DAILY_LIMIT", 1000, &c.NuiteeLimit},
		{"WIKIDATA_DAILY_LIMIT", 2000, &c.WikidataLimit},
		{"FRANKFURTER_DAILY_LIMIT", 1000, &c.RateLimit},
	} {
		n, err := num(l.key, l.def)
		*l.dst = n
		errs = append(errs, err)
	}
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if c.Token == "" {
		errs = append(errs, errors.New("TOOLS_TOKEN is required"))
	}
	if len(c.Nationality) != 2 {
		errs = append(errs, errors.New("GUEST_NATIONALITY must be a two-letter country code"))
	}
	if c.Mode != "sample" && c.Mode != "live" {
		errs = append(errs, errors.New("TRAVEL_DATA_MODE must be sample or live"))
	}
	return c, errors.Join(errs...)
}
