// Package httpapi serves the browser API and the built web app.
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/jokeropu/roamly-ai/backend/internal/auth"
	"github.com/jokeropu/roamly-ai/backend/internal/guard"
	"github.com/jokeropu/roamly-ai/backend/internal/mail"
	"github.com/jokeropu/roamly-ai/backend/internal/runs"
	"github.com/jokeropu/roamly-ai/backend/internal/store"
	"github.com/jokeropu/roamly-ai/backend/internal/tracing"
)

const (
	maxBody    = 16 << 10
	maxRequest = 2000
	maxAnswer  = 500
	maxChange  = 1000
)

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type API struct {
	Store     *store.Store
	Auth      *auth.Auth
	Queue     runs.Queue
	Hub       *runs.Hub
	DevLogin  bool
	Limits    store.Limits
	StaticDir string
	MapTiles  string
	MapCredit string
	Mail      mail.Sender // nil when no mail service is set up
	PublicURL string      // start of the links in emails
	IPHeader  string      // header in which the proxy puts the visitor's address, or empty without a proxy
	// UnconfirmedRuns is the daily number of plans for a person who has not confirmed their email.
	UnconfirmedRuns int
	Done            <-chan struct{} // closed at shutdown, so open event streams end
}

type apiError struct {
	status  int
	message string
}

func (e apiError) Error() string { return e.message }

func bad(msg string) error { return apiError{http.StatusBadRequest, msg} }

type handler func(w http.ResponseWriter, r *http.Request) error

func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	err := h(w, r)
	if err == nil {
		return
	}
	status, msg := http.StatusInternalServerError, "Something went wrong. Please try again."
	var ae apiError
	switch {
	case errors.As(err, &ae):
		status, msg = ae.status, ae.message
	case errors.Is(err, store.ErrNotFound):
		status, msg = http.StatusNotFound, "Not found."
	case errors.Is(err, store.ErrConflict):
		status, msg = http.StatusConflict, "This trip has changed. Reload to see the latest."
	case errors.Is(err, store.ErrBusy):
		status, msg = http.StatusTooManyRequests, "Two trips are already being planned. Wait for one to finish."
	case errors.Is(err, store.ErrLimit):
		status, msg = http.StatusTooManyRequests, "You have reached your planning limit. It frees up over the next 24 hours."
	case errors.Is(err, store.ErrAppLimit):
		status, msg = http.StatusTooManyRequests, "Roamly has reached its limit for all travellers today. Please try again later."
	default:
		slog.Error("request failed", "path", logPath(r.URL.Path), "request_id", middleware.GetReqID(r.Context()), "trace_id", tracing.ID(r.Context()), "error", err)
	}
	reply(w, status, map[string]string{"error": msg})
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func read(w http.ResponseWriter, r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return bad("The request could not be read.")
	}
	return nil
}

func text(s, what string, max int) (string, error) {
	s = guard.Clean(s)
	if s == "" {
		return "", bad(what + " cannot be empty.")
	}
	if utf8.RuneCountInString(s) > max {
		return "", bad(fmt.Sprintf("%s must be at most %d characters.", what, max))
	}
	return s, nil
}

// tripText reads text that will reach a language model.
func tripText(s, what string, max int) (string, error) {
	s, err := text(s, what, max)
	if err == nil && guard.Private(s) {
		return "", bad("Please leave out email addresses and card numbers. Roamly does not need them.")
	}
	return s, err
}

func id(r *http.Request) (string, error) {
	v := chi.URLParam(r, "id")
	if !uuidRe.MatchString(v) {
		return "", store.ErrNotFound
	}
	return v, nil
}

func (a *API) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID, accessLog, middleware.Recoverer, a.headers)
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, map[string]string{"status": "ok"}) })
	r.Method("GET", "/readyz", handler(func(w http.ResponseWriter, r *http.Request) error {
		if err := a.Store.Pool.Ping(r.Context()); err != nil {
			return apiError{http.StatusServiceUnavailable, "Database unavailable."}
		}
		reply(w, 200, map[string]string{"status": "ready"})
		return nil
	}))
	r.Route("/api", func(r chi.Router) {
		r.Use(tracing.Requests)
		// Blocks state-changing requests that another website sends from the user's browser.
		r.Use(http.NewCrossOriginProtection().Handler)
		r.Get("/auth/options", func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 200, map[string]bool{"google": a.Auth.GoogleEnabled(), "dev": a.DevLogin, "email": a.Mail != nil})
		})
		r.Get("/map", func(w http.ResponseWriter, _ *http.Request) {
			reply(w, 200, map[string]string{"tiles": a.MapTiles, "credit": a.MapCredit})
		})
		r.Method("GET", "/shared/{token}", handler(a.shared))
		if a.Auth.GoogleEnabled() {
			r.Method("GET", "/auth/google", handler(a.Auth.StartGoogle))
			r.Get("/auth/google/callback", func(w http.ResponseWriter, r *http.Request) {
				if err := a.Auth.FinishGoogle(w, r); err != nil {
					slog.Warn("sign-in failed", "error", err)
					http.Redirect(w, r, "/login?failed=google", http.StatusFound)
					return
				}
				http.Redirect(w, r, "/", http.StatusFound)
			})
		}
		if a.DevLogin {
			r.Method("POST", "/auth/dev", handler(a.devLogin))
			if box, ok := a.Mail.(*mail.Box); ok {
				r.Get("/dev/mail", a.devMail(box))
			}
		}
		r.Method("POST", "/auth/logout", handler(a.endSession))
		a.accountRoutes(r)
		r.Group(func(r chi.Router) {
			r.Use(a.signedIn)
			r.Get("/me", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, auth.UserFrom(r.Context())) })
			a.ownAccountRoutes(r)
			r.Method("GET", "/trips", handler(a.listTrips))
			r.Method("POST", "/trips", handler(a.createTrip))
			r.Method("GET", "/trips/{id}", handler(a.getTrip))
			r.Method("DELETE", "/trips/{id}", handler(a.deleteTrip))
			r.Method("POST", "/trips/{id}/messages", handler(a.answer))
			r.Method("GET", "/plans/{id}", handler(a.getPlan))
			r.Method("POST", "/plans/{id}/decision", handler(a.decide))
			r.Method("GET", "/plans/{id}/calendar.ics", handler(a.calendar))
			r.Method("POST", "/plans/{id}/share", handler(a.sharePlan))
			r.Method("DELETE", "/trips/{id}/share", handler(a.stopSharing))
			r.Method("GET", "/preferences", handler(a.getPreferences))
			r.Method("PUT", "/preferences", handler(a.savePreferences))
			r.Method("DELETE", "/preferences", handler(a.deletePreferences))
			r.Method("GET", "/usage", handler(a.usage))
			r.Method("POST", "/runs/{id}/cancel", handler(a.cancelRun))
			r.Method("GET", "/runs/{id}/events", handler(a.events))
		})
		r.NotFound(func(w http.ResponseWriter, _ *http.Request) { reply(w, 404, map[string]string{"error": "Not found."}) })
	})
	if a.StaticDir != "" {
		r.Get("/*", a.static)
	}
	return r
}

func (a *API) headers(next http.Handler) http.Handler {
	images := "'self' data:"
	if u, err := url.Parse(a.MapTiles); err == nil && u.Host != "" {
		images += " https://" + u.Host
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src "+images+"; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// logPath keeps share links out of the logs, because the link is all that is needed to read a plan.
func logPath(p string) string {
	for _, prefix := range []string{"/api/shared/", "/shared/"} {
		if strings.HasPrefix(p, prefix) {
			return prefix + "[link]"
		}
	}
	return p
}

func accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ww, start := middleware.NewWrapResponseWriter(w, r.ProtoMajor), time.Now()
		next.ServeHTTP(ww, r)
		if r.URL.Path != "/healthz" && r.URL.Path != "/readyz" {
			slog.Info("request", "method", r.Method, "path", logPath(r.URL.Path), "status", ww.Status(), "ms", time.Since(start).Milliseconds(), "request_id", middleware.GetReqID(r.Context()))
		}
	})
}

func (a *API) signedIn(next http.Handler) http.Handler {
	return handler(func(w http.ResponseWriter, r *http.Request) error {
		u, err := a.Auth.User(r)
		if errors.Is(err, store.ErrNotFound) {
			return apiError{http.StatusUnauthorized, "Please sign in."}
		}
		if err != nil {
			return err
		}
		next.ServeHTTP(w, auth.WithUser(r, u))
		return nil
	})
}

func (a *API) devLogin(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Email string `json:"email"`
	}
	if err := read(w, r, &in); err != nil {
		return err
	}
	email, err := text(strings.ToLower(in.Email), "Email", 200)
	if err != nil {
		return err
	}
	if !strings.Contains(email, "@") {
		return bad("Enter a valid email.")
	}
	u, err := a.Store.DevUser(r.Context(), email, strings.Split(email, "@")[0])
	if err != nil {
		return err
	}
	if err := a.Auth.SignIn(w, r, u); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) listTrips(w http.ResponseWriter, r *http.Request) error {
	trips, err := a.Store.ListTrips(r.Context(), auth.UserFrom(r.Context()).ID)
	if err != nil {
		return err
	}
	reply(w, 200, map[string]any{"trips": trips})
	return nil
}

func (a *API) createTrip(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Request string `json:"request"`
	}
	if err := read(w, r, &in); err != nil {
		return err
	}
	req, err := tripText(in.Request, "Your request", maxRequest)
	if err != nil {
		return err
	}
	title := []rune(strings.Join(strings.Fields(req), " "))
	if len(title) > 60 {
		title = append(title[:59], '…')
	}
	user := auth.UserFrom(r.Context())
	trip, run, err := a.Store.CreateTrip(r.Context(), user.ID, string(title), req, a.limits(user), a.Queue.Enqueue("", ""))
	if err != nil {
		return err
	}
	reply(w, http.StatusCreated, map[string]string{"trip_id": trip, "run_id": run})
	return nil
}

func (a *API) getTrip(w http.ResponseWriter, r *http.Request) error {
	tid, err := id(r)
	if err != nil {
		return err
	}
	d, err := a.Store.TripDetail(r.Context(), auth.UserFrom(r.Context()).ID, tid)
	if err != nil {
		return err
	}
	reply(w, 200, d)
	return nil
}

func (a *API) deleteTrip(w http.ResponseWriter, r *http.Request) error {
	tid, err := id(r)
	if err != nil {
		return err
	}
	if err := a.Store.DeleteTrip(r.Context(), auth.UserFrom(r.Context()).ID, tid, a.Queue.Forget); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) answer(w http.ResponseWriter, r *http.Request) error {
	tid, err := id(r)
	if err != nil {
		return err
	}
	var in struct {
		QuestionID string `json:"question_id"`
		Answer     string `json:"answer"`
	}
	if err := read(w, r, &in); err != nil {
		return err
	}
	ans, err := tripText(in.Answer, "Your answer", maxAnswer)
	if err != nil {
		return err
	}
	run, err := a.Store.AnswerQuestion(r.Context(), auth.UserFrom(r.Context()).ID, tid, in.QuestionID, ans, a.Queue.Enqueue(in.QuestionID, ans))
	if err != nil {
		return err
	}
	reply(w, http.StatusAccepted, map[string]string{"run_id": run})
	return nil
}

func (a *API) getPlan(w http.ResponseWriter, r *http.Request) error {
	pid, err := id(r)
	if err != nil {
		return err
	}
	p, err := a.Store.Plan(r.Context(), auth.UserFrom(r.Context()).ID, pid)
	if err != nil {
		return err
	}
	reply(w, 200, p)
	return nil
}

// decide approves one exact plan version, or asks for a change to it.
func (a *API) decide(w http.ResponseWriter, r *http.Request) error {
	pid, err := id(r)
	if err != nil {
		return err
	}
	var in struct {
		Action string `json:"action"`
		Change string `json:"change"`
	}
	if err := read(w, r, &in); err != nil {
		return err
	}
	u := auth.UserFrom(r.Context())
	user := u.ID
	switch in.Action {
	case "approve":
		if err := a.Store.Approve(r.Context(), user, pid); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	case "revise":
		change, err := tripText(in.Change, "Your change", maxChange)
		if err != nil {
			return err
		}
		run, err := a.Store.Revise(r.Context(), user, pid, change, a.limits(u), a.Queue.Enqueue("", ""))
		if err != nil {
			return err
		}
		reply(w, http.StatusAccepted, map[string]string{"run_id": run})
		return nil
	}
	return bad("The action must be approve or revise.")
}

func (a *API) usage(w http.ResponseWriter, r *http.Request) error {
	u := auth.UserFrom(r.Context())
	l := a.limits(u)
	runs, calls, err := a.Store.Usage(r.Context(), u.ID)
	if err != nil {
		return err
	}
	reply(w, 200, map[string]any{"plans": runs, "plans_limit": l.Runs, "limited": runs >= l.Runs || calls >= l.ModelCalls})
	return nil
}

func (a *API) cancelRun(w http.ResponseWriter, r *http.Request) error {
	rid, err := id(r)
	if err != nil {
		return err
	}
	if err := a.Store.CancelRun(r.Context(), auth.UserFrom(r.Context()).ID, rid, a.Queue.Cancel); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// closes reports whether an event ends the stream: nothing follows until the user acts.
func closes(t string) bool {
	switch t {
	case "plan.ready", "run.waiting", "run.refused", "run.failed", "run.cancelled":
		return true
	}
	return false
}

// events streams saved events after Last-Event-ID, then new ones as they arrive.
func (a *API) events(w http.ResponseWriter, r *http.Request) error {
	rid, err := id(r)
	if err != nil {
		return err
	}
	if _, err := a.Store.RunOwned(r.Context(), auth.UserFrom(r.Context()).ID, rid); err != nil {
		return err
	}
	last := 0
	for _, v := range []string{r.Header.Get("Last-Event-ID"), r.URL.Query().Get("after")} {
		if n, err := strconv.Atoi(v); err == nil && n > last {
			last = n
		}
	}
	news, stop := a.Hub.Subscribe(rid)
	defer stop()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	rc := http.NewResponseController(w)
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		evs, err := a.Store.EventsAfter(r.Context(), rid, last)
		if err != nil {
			return nil // headers are sent; the browser reconnects from its last event
		}
		for _, e := range evs {
			b, _ := json.Marshal(e)
			if _, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", e.Seq, b); err != nil {
				return nil
			}
			last = e.Seq
		}
		// A question is followed by more events once answered, so only the newest event can close the stream.
		if n := len(evs); n > 0 && closes(evs[n-1].Type) {
			fmt.Fprint(w, "event: end\ndata: {}\n\n")
			_ = rc.Flush()
			return nil
		}
		if len(evs) == 0 {
			fmt.Fprint(w, ": keep-alive\n\n")
		}
		if err := rc.Flush(); err != nil {
			return nil
		}
		select {
		case <-r.Context().Done():
			return nil
		case <-a.Done:
			return nil
		case <-news:
		case <-tick.C:
		}
	}
}

func (a *API) static(w http.ResponseWriter, r *http.Request) {
	p := filepath.Join(a.StaticDir, filepath.Clean("/"+r.URL.Path))
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.ServeFile(w, r, p)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/shared/") {
		w.Header().Set("X-Robots-Tag", "noindex")
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, filepath.Join(a.StaticDir, "index.html"))
}
