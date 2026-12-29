package main

import (
	"net/http"
	"strings"
	"sync/atomic"
)

const wakingPage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="3">
<title>Roamly AI is waking up</title>
<style>
body { margin: 0; min-height: 100vh; display: grid; place-items: center; text-align: center;
  font: 18px/1.5 system-ui, sans-serif; color: #1d2b2a; background: #f6f4ee }
@media (prefers-color-scheme: dark) { body { color: #eef2f0; background: #14201f } }
</style>
</head>
<body><main><h1>Roamly AI is waking up</h1><p>This takes a few seconds. The page opens by itself.</p></main></body>
</html>
`

// waking answers from the first moment, because a host shows visitors its own error page while nothing listens on the
// port. The real handler takes over as soon as the database is ready.
type waking struct{ ready atomic.Pointer[http.Handler] }

func (w *waking) open(h http.Handler) { w.ready.Store(&h) }

func (w *waking) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	if h := w.ready.Load(); h != nil {
		(*h).ServeHTTP(rw, r)
		return
	}
	h := rw.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Retry-After", "3")
	switch {
	case r.URL.Path == "/healthz":
		h.Set("Content-Type", "application/json")
		_, _ = rw.Write([]byte(`{"status":"ok"}` + "\n"))
	case r.URL.Path == "/readyz" || strings.HasPrefix(r.URL.Path, "/api/"):
		h.Set("Content-Type", "application/json")
		rw.WriteHeader(http.StatusServiceUnavailable)
		_, _ = rw.Write([]byte(`{"error":"Roamly is waking up. Try again in a few seconds."}` + "\n"))
	default:
		h.Set("Content-Type", "text/html; charset=utf-8")
		rw.WriteHeader(http.StatusServiceUnavailable)
		_, _ = rw.Write([]byte(wakingPage))
	}
}
