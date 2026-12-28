package tracing

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestATripStaysOneTrace(t *testing.T) {
	seen := tracetest.NewInMemoryExporter()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(seen)))

	var saved string
	r := chi.NewRouter()
	r.Route("/api", func(r chi.Router) {
		r.Use(Requests)
		r.Get("/shared/{token}", func(_ http.ResponseWriter, r *http.Request) { saved = Parent(r.Context()) })
	})
	req := httptest.NewRequest("GET", "/api/shared/secret-link", nil)
	req.Header.Set("traceparent", "00-11111111111111111111111111111111-2222222222222222-01") // a visitor cannot choose the trace
	r.ServeHTTP(httptest.NewRecorder(), req)

	ctx, job := Span(Continue(context.Background(), saved), "plan trip")
	h := http.Header{}
	Send(ctx, h)
	var inside string
	Receive(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { inside = ID(r.Context()) })).
		ServeHTTP(nil, &http.Request{Header: h})
	End(job, nil)

	spans := seen.GetSpans()
	if len(spans) != 2 || spans[0].Name != "GET /api/shared/{token}" {
		t.Fatalf("spans: %+v", spans)
	}
	first := spans[0].SpanContext.TraceID().String()
	if strings.HasPrefix(first, "1111") || first != spans[1].SpanContext.TraceID().String() || first != inside {
		t.Errorf("traces: %s, %s, %s", first, spans[1].SpanContext.TraceID(), inside)
	}
	for _, s := range spans {
		for _, a := range s.Attributes {
			if strings.Contains(a.Value.Emit(), "secret-link") {
				t.Errorf("%s holds the link in %s", s.Name, a.Key)
			}
		}
	}
}
