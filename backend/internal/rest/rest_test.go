package rest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestItRestsWithoutVisitorsAndWakesForTheNextOne(t *testing.T) {
	var started, stopped atomic.Int32
	var busy atomic.Bool
	var down atomic.Bool
	busy.Store(true)
	s := &Rest{
		After: 50 * time.Millisecond,
		Start: func() error {
			if down.Load() {
				return errors.New("down")
			}
			started.Add(1)
			return nil
		},
		Stop: func() { stopped.Add(1) },
		Busy: func(context.Context) (bool, error) { return busy.Load(), nil },
	}
	hold := make(chan struct{})
	h := s.Handler(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/slow" {
			<-hold
		}
	}))
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	wait := func(n *atomic.Int32, want int32) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); n.Load() != want; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("got %d, want %d", n.Load(), want)
			}
		}
	}
	if err := s.Wake(); err != nil {
		t.Fatal(err)
	}
	go s.Watch(t.Context())
	time.Sleep(150 * time.Millisecond)
	if stopped.Load() != 0 {
		t.Fatal("rested while there was work")
	}
	finished := make(chan struct{})
	go func() { get("/api/slow"); close(finished) }()
	time.Sleep(20 * time.Millisecond)
	busy.Store(false)
	time.Sleep(150 * time.Millisecond)
	if stopped.Load() != 0 {
		t.Fatal("rested during a request")
	}
	close(hold)
	<-finished
	wait(&stopped, 1)
	if got := get("/readyz").Body.String(); got != "{\"status\":\"resting\"}\n" || started.Load() != 1 {
		t.Fatalf("a health check got %q and %d starts", got, started.Load())
	}
	down.Store(true)
	if w := get("/api/trips"); w.Code != 503 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("with the database down got %d", w.Code)
	}
	down.Store(false)
	if w := get("/api/trips"); w.Code != 200 || started.Load() != 2 {
		t.Fatalf("got %d after %d starts", w.Code, started.Load())
	}
	wait(&stopped, 2)
}

func TestKeepAwakeVisitsTheSite(t *testing.T) {
	visits := make(chan string, 100)
	site := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { visits <- r.URL.Path }))
	defer site.Close()
	hours, _ := ParseHours("always")
	go KeepAwake(t.Context(), site.URL, 10*time.Millisecond, hours)
	for range 2 {
		if p := <-visits; p != "/healthz" {
			t.Fatal(p)
		}
	}
}

func TestHours(t *testing.T) {
	h, err := ParseHours("Mon-Sat 10-20 Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	for at, want := range map[string]bool{
		"2027-01-04T04:29:00Z": false, // Monday 9:59
		"2027-01-04T04:30:00Z": true,
		"2027-01-09T14:29:00Z": true, // Saturday 19:59
		"2027-01-09T14:30:00Z": false,
		"2027-01-10T08:00:00Z": false, // Sunday
	} {
		when, _ := time.Parse(time.RFC3339, at)
		if h.Include(when) != want {
			t.Errorf("%s: want %v", at, want)
		}
	}
	if always, err := ParseHours("always"); err != nil || !always.Include(time.Now()) {
		t.Error("always", err)
	}
	if weekend, err := ParseHours("Sat-Mon 8-9 UTC"); err != nil || weekend.days != [7]bool{true, true, false, false, false, false, true} {
		t.Error("over the end of the week", err)
	}
	for _, s := range []string{"true", "Mon-Sat 20-10 UTC", "Mon-Sat 8-25 UTC", "Mon-Abc 8-9 UTC", "Mon-Sat 8-9 Nowhere/City"} {
		if _, err := ParseHours(s); err == nil {
			t.Errorf("%s was accepted", s)
		}
	}
}
