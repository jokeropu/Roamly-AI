// Package rest lets a free database sleep while nobody visits, although the server itself stays awake.
package rest

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Rest stops everything that uses the database in the background once visitors have been gone for a while. The next
// API request starts it again and waits for it.
type Rest struct {
	After time.Duration
	Start func() error
	Stop  func()
	// Busy reports whether background work is waiting or running.
	Busy func(context.Context) (bool, error)

	mu    sync.Mutex
	awake bool
	open  int
	last  time.Time
}

// Wake starts the background work if it is not running.
func (s *Rest) Wake() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wake()
}

func (s *Rest) wake() error {
	s.last = time.Now()
	if s.awake {
		return nil
	}
	if err := s.Start(); err != nil {
		return err
	}
	s.awake = true
	return nil
}

func (s *Rest) enter() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.wake(); err != nil {
		return err
	}
	s.open++
	return nil
}

func (s *Rest) leave() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open--
	s.last = time.Now()
}

// Handler wakes the background work for API requests. Health checks do not count as visits.
func (s *Rest) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/readyz" && s.resting():
			// Asking the database would wake it. An API request does that.
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"status":"resting"}`+"\n")
			return
		case strings.HasPrefix(r.URL.Path, "/api/"):
			if err := s.enter(); err != nil {
				slog.Error("could not wake up", "error", err)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", "3")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, `{"error":"Roamly is waking up. Try again in a few seconds."}`+"\n")
				return
			}
			defer s.leave()
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Rest) resting() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.awake
}

// Watch lets the background work rest whenever nobody has visited for a while, until ctx ends.
func (s *Rest) Watch(ctx context.Context) {
	tick := time.NewTicker(max(s.After/5, time.Millisecond))
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.tryRest(ctx)
		}
	}
}

func (s *Rest) tryRest(ctx context.Context) {
	// Requests that arrive now wait for the lock, and then wake everything again.
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || !s.awake || s.open > 0 || time.Since(s.last) < s.After {
		return
	}
	check, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if busy, err := s.Busy(check); err != nil || busy {
		return
	}
	s.Stop()
	s.awake = false
	slog.Info("resting until the next visitor")
}

// KeepAwake visits the public address of this server, because free hosts stop a server that gets no requests.
func KeepAwake(ctx context.Context, address string, every time.Duration, hours Hours) {
	client := &http.Client{Timeout: 30 * time.Second}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if !hours.Include(time.Now()) {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address+"/healthz", nil)
		if err != nil {
			return
		}
		res, err := client.Do(req)
		if err != nil {
			slog.Warn("keep-awake visit failed", "error", err)
			continue
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			slog.Warn("keep-awake visit failed", "status", res.StatusCode)
		}
	}
}
