// Package tracing records how long each step of a request or trip takes. It is off unless OTEL_EXPORTER_OTLP_ENDPOINT is
// set. Spans carry ids, names and numbers only: no request text, email, link or key.
package tracing

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

var (
	tracer = otel.Tracer("roamly")
	format = propagation.TraceContext{}
)

// Start sets up the export and returns a function that sends what is left. Without an address it does nothing.
func Start(ctx context.Context, service string) (func(), error) {
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" {
		return func() {}, nil
	}
	exporter, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, err
	}
	provider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", service))))
	otel.SetTracerProvider(provider)
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) { slog.Warn("tracing", "error", err) }))
	return func() {
		end, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := provider.Shutdown(end); err != nil {
			slog.Warn("tracing shutdown", "error", err)
		}
	}, nil
}

// Span starts a step. Finish it with End.
func Span(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	return tracer.Start(ctx, name, trace.WithAttributes(attrs...))
}

// End finishes a step and marks it when it failed.
func End(span trace.Span, err error) {
	if err != nil {
		span.SetStatus(codes.Error, fmt.Sprintf("%T", err)) // the text is in the logs, and may quote a request
	}
	span.End()
}

// ID identifies the current trace in the logs, or is empty when tracing is off.
func ID(ctx context.Context) string {
	if c := trace.SpanContextFromContext(ctx); c.IsValid() {
		return c.TraceID().String()
	}
	return ""
}

// Parent is the current step in a form that can be saved with a job.
func Parent(ctx context.Context) string {
	c := propagation.MapCarrier{}
	format.Inject(ctx, c)
	return c["traceparent"]
}

// Continue makes a saved step the parent of what follows.
func Continue(ctx context.Context, parent string) context.Context {
	return format.Extract(ctx, propagation.MapCarrier{"traceparent": parent})
}

// Send passes the current step on to another of Roamly's own services.
func Send(ctx context.Context, h http.Header) { format.Inject(ctx, propagation.HeaderCarrier(h)) }

// Receive continues a trace from another of Roamly's own services. The public API must not use it, because visitors
// could then choose the trace that their request joins.
func Receive(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(format.Extract(r.Context(), propagation.HeaderCarrier(r.Header))))
	})
}

// Requests traces each API request under its route, such as "GET /api/shared/{token}", and never its real path.
func Requests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, span := tracer.Start(r.Context(), r.Method, trace.WithSpanKind(trace.SpanKindServer))
		defer func() {
			route := chi.RouteContext(ctx).RoutePattern()
			span.SetName(r.Method + " " + route)
			span.SetAttributes(attribute.String("http.route", route))
			span.End()
		}()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
