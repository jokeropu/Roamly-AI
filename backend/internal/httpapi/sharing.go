package httpapi

import (
	"encoding/json"
	"net/http"
	"regexp"

	"github.com/go-chi/chi/v5"

	"github.com/jokeropu/roamly-ai/backend/internal/auth"
	"github.com/jokeropu/roamly-ai/backend/internal/calendar"
	"github.com/jokeropu/roamly-ai/backend/internal/guard"
	"github.com/jokeropu/roamly-ai/backend/internal/store"
)

var tokenRe = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

func (a *API) getPreferences(w http.ResponseWriter, r *http.Request) error {
	p, err := a.Store.Preferences(r.Context(), auth.UserFrom(r.Context()).ID)
	if err != nil {
		return err
	}
	reply(w, 200, p)
	return nil
}

func (a *API) savePreferences(w http.ResponseWriter, r *http.Request) error {
	var p store.Preferences
	if err := read(w, r, &p); err != nil {
		return err
	}
	for _, f := range []struct {
		value *string
		name  string
		max   int
	}{{&p.HomeCity, "Home city", 100}, {&p.Diet, "Diet", 200}, {&p.Needs, "Other needs", 300}} {
		if *f.value = guard.Clean(*f.value); *f.value == "" {
			continue
		}
		if _, err := tripText(*f.value, f.name, f.max); err != nil {
			return err
		}
	}
	switch p.Pace {
	case "", "slow", "medium", "fast":
	default:
		return bad("Choose a pace from the list.")
	}
	switch p.BudgetStyle {
	case "", "low", "medium", "high":
	default:
		return bad("Choose a spending style from the list.")
	}
	if err := a.Store.SavePreferences(r.Context(), auth.UserFrom(r.Context()).ID, p); err != nil {
		return err
	}
	reply(w, 200, p)
	return nil
}

func (a *API) deletePreferences(w http.ResponseWriter, r *http.Request) error {
	if err := a.Store.DeletePreferences(r.Context(), auth.UserFrom(r.Context()).ID); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) sharePlan(w http.ResponseWriter, r *http.Request) error {
	pid, err := id(r)
	if err != nil {
		return err
	}
	sh, err := a.Store.SharePlan(r.Context(), auth.UserFrom(r.Context()).ID, pid, auth.Token())
	if err != nil {
		return err
	}
	reply(w, 200, sh)
	return nil
}

func (a *API) stopSharing(w http.ResponseWriter, r *http.Request) error {
	tid, err := id(r)
	if err != nil {
		return err
	}
	if err := a.Store.StopSharing(r.Context(), auth.UserFrom(r.Context()).ID, tid); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) shared(w http.ResponseWriter, r *http.Request) error {
	token := chi.URLParam(r, "token")
	if !tokenRe.MatchString(token) {
		return store.ErrNotFound
	}
	p, err := a.Store.SharedPlan(r.Context(), token)
	if err != nil {
		return err
	}
	public, err := publicPlan(p.Plan)
	if err != nil {
		return err
	}
	w.Header().Set("X-Robots-Tag", "noindex")
	reply(w, 200, map[string]any{"plan": public})
	return nil
}

// publicPlan copies only the parts meant for other people. It leaves out the traveller's request, needs, budget,
// changes, notices and review, and any field added later stays private until it is listed here.
func publicPlan(raw json.RawMessage) (map[string]any, error) {
	var p map[string]any
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	out := map[string]any{"other_flights": []any{}, "other_hotels": []any{}, "notices": []any{}}
	for _, k := range []string{"title", "summary", "flight", "hotel", "days", "tips", "sources", "sample"} {
		out[k] = p[k]
	}
	if c, ok := p["costs"].(map[string]any); ok {
		costs := map[string]any{"budget": nil}
		for _, k := range []string{"currency", "lines", "total", "missing", "not_counted", "rates", "estimate"} {
			costs[k] = c[k]
		}
		out["costs"] = costs
	}
	return out, nil
}

func (a *API) calendar(w http.ResponseWriter, r *http.Request) error {
	pid, err := id(r)
	if err != nil {
		return err
	}
	p, err := a.Store.Plan(r.Context(), auth.UserFrom(r.Context()).ID, pid)
	if err != nil {
		return err
	}
	b, err := calendar.Build(p.ID, p.Plan, p.CreatedAt)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="roamly-trip.ics"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
	return nil
}
