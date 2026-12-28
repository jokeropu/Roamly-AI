// Command tools runs the private travel tool server, which speaks MCP over HTTP.
package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel/attribute"

	"github.com/jokeropu/roamly-ai/backend/internal/config"
	"github.com/jokeropu/roamly-ai/backend/internal/db"
	"github.com/jokeropu/roamly-ai/backend/internal/tracing"
	"github.com/jokeropu/roamly-ai/backend/internal/travel"
)

func add[In, T any](s *mcp.Server, name, about string, fn func(context.Context, In) travel.Result[T]) {
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: about}, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, travel.Result[T], error) {
		start := time.Now()
		ctx, span := tracing.Span(ctx, name)
		out := fn(ctx, in)
		span.SetAttributes(attribute.String("roamly.status", string(out.Status)), attribute.Int("roamly.items", len(out.Items)))
		span.End()
		slog.Info("tool", "name", name, "status", out.Status, "items", len(out.Items), "ms", time.Since(start).Milliseconds())
		return nil, out, nil
	})
}

func newServer(t *travel.Service) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "roamly-travel-tools", Version: "0.1.0"}, nil)
	add(s, "search_flights", "Find flights with prices between two airports.", t.Flights)
	add(s, "search_hotels", "Find hotel offers with the total price of the stay.", t.Hotels)
	add(s, "get_exchange_rate", "Get the latest daily exchange rate between two currencies.", t.ExchangeRate)
	add(s, "search_places", "Find places to visit or eat in a city, by category.", t.Places)
	add(s, "search_web", "Search the web for travel advice, events and opening times.", t.Web)
	add(s, "get_weather", "Daily weather for a place: a forecast for near dates, last year's weather for later ones.", t.Weather)
	return s
}

func guard(token string, next http.Handler) http.Handler {
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("tool server stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.LoadTools()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	sendTraces, err := tracing.Start(ctx, "tools")
	if err != nil {
		return err
	}
	defer sendTraces()
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		return err
	}
	server := newServer(&travel.Service{
		Live: cfg.Mode == "live", Cache: travel.PGCache{Pool: pool}, HTTP: &http.Client{}, Now: time.Now, Base: travel.DefaultURLs,
		GuestNationality: cfg.Nationality, BusyWait: 5 * time.Second,
		Keys:   travel.Keys{SerpAPI: cfg.SerpAPIKey, Geoapify: cfg.GeoapifyKey, Tavily: cfg.TavilyKey, Nuitee: cfg.NuiteeKey},
		Limits: travel.Limits{SerpAPI: cfg.SerpAPILimit, Geoapify: cfg.GeoLimit, Tavily: cfg.TavilyLimit, OpenMeteo: cfg.MeteoLimit, Nuitee: cfg.NuiteeLimit, Frankfurter: cfg.RateLimit, Wikidata: cfg.WikidataLimit},
	})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.Handle("/mcp", guard(cfg.Token, tracing.Receive(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))))
	srv := &http.Server{Addr: cfg.Addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		end, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(end)
	}()
	slog.Info("tool server listening", "addr", cfg.Addr, "mode", cfg.Mode)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
