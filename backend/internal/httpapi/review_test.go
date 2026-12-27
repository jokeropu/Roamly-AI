package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/jokeropu/roamly-ai/backend/internal/agentclient"
	"github.com/jokeropu/roamly-ai/backend/internal/store"
)

func (a *app) detail(c *http.Client, trip string) (d store.TripDetail) {
	a.Helper()
	a.do(c, "GET", "/api/trips/"+trip, nil, 200, &d)
	return
}

func (a *app) revise(c *http.Client, plan, change string) string {
	a.Helper()
	var out ids
	a.do(c, "POST", "/api/plans/"+plan+"/decision", map[string]string{"action": "revise", "change": change}, 202, &out)
	return out.Run
}

var approve = map[string]string{"action": "approve"}

// changing makes a plan at first, then answers each change with the given event.
func changing(change string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in agentclient.Request
		json.NewDecoder(r.Body).Decode(&in)
		if in.Revise == nil {
			say(w, ready)
			return
		}
		say(w, step, change)
	}
}

func TestChangesMakeVersionsAndOneIsApproved(t *testing.T) {
	var mu sync.Mutex
	bases := map[string]string{}
	a := start(t, func(w http.ResponseWriter, r *http.Request) {
		var in agentclient.Request
		json.NewDecoder(r.Body).Decode(&in)
		if in.Revise != nil {
			mu.Lock()
			bases[in.Revise.Change] = in.Revise.BaseRunID
			mu.Unlock()
			say(w, fmt.Sprintf(`{"type":"plan.ready","data":{"title":"T","plan":{"summary":%q}}}`, in.Revise.Change))
			return
		}
		say(w, ready)
	})
	c, other := a.user("a@example.com"), a.user("b@example.com")
	x := a.trip(c)
	a.stream(c, x.Run, 0)
	first := a.detail(c, x.Trip).Plan.ID

	second := a.revise(c, first, "cheaper")
	a.stream(c, second, 0)
	d := a.detail(c, x.Trip)
	if d.Trip.Status != "draft" || d.Plan.Version != 2 || len(d.Versions) != 2 || *d.Versions[0].Change != "cheaper" || d.Versions[1].Change != nil {
		t.Fatalf("after one change: %+v", d)
	}
	a.stream(c, a.revise(c, d.Plan.ID, "slower"), 0)
	if bases["cheaper"] != x.Run || bases["slower"] != second {
		t.Errorf("changes started from %v", bases)
	}

	// The traveller can go back to the version in the middle.
	path := "/api/plans/" + d.Plan.ID
	a.do(other, "GET", path, nil, 404, nil)
	a.do(other, "POST", path+"/decision", approve, 404, nil)
	a.do(other, "POST", path+"/decision", map[string]string{"action": "revise", "change": "x"}, 404, nil)
	a.do(c, "POST", path+"/decision", map[string]string{"action": "book"}, 400, nil)
	a.do(c, "POST", path+"/decision", approve, 204, nil)
	a.do(c, "POST", path+"/decision", approve, 204, nil)
	d = a.detail(c, x.Trip)
	if d.Trip.Status != "approved" || d.Trip.ApprovedVersion == nil || *d.Trip.ApprovedVersion != 2 || d.Plan.Version != 3 {
		t.Errorf("after approval: %+v", d)
	}
	var p store.PlanVersion
	a.do(c, "GET", path, nil, 200, &p)
	if p.Version != 2 || !strings.Contains(string(p.Plan), "cheaper") {
		t.Errorf("version 2: %+v", p)
	}
	var decisions string
	if err := a.store.Pool.QueryRow(t.Context(), `SELECT string_agg(action, ' ' ORDER BY created_at) FROM decisions`).Scan(&decisions); err != nil || decisions != "revise revise approve" {
		t.Errorf("decisions: %q %v", decisions, err)
	}
	a.do(c, "DELETE", "/api/trips/"+x.Trip, nil, 204, nil)
}

func TestAChangeThatFailsLeavesTheApprovedPlan(t *testing.T) {
	for name, event := range map[string]string{
		"error":   `{"type":"run.error","data":{"message":"No."}}`,
		"refused": `{"type":"run.refused","data":{"message":"No."}}`,
		"stopped": waiting,
	} {
		t.Run(name, func(t *testing.T) {
			a := start(t, changing(event))
			c := a.user("a@example.com")
			x := a.trip(c)
			a.stream(c, x.Run, 0)
			plan := a.detail(c, x.Trip).Plan.ID
			a.do(c, "POST", "/api/plans/"+plan+"/decision", approve, 204, nil)
			run := a.revise(c, plan, "something")
			a.stream(c, run, 0)
			if name == "stopped" {
				if d := a.detail(c, x.Trip); d.Trip.Status != "needs_input" {
					t.Fatalf("trip: %+v", d)
				}
				a.do(c, "POST", "/api/plans/"+plan+"/decision", approve, 409, nil)
				a.do(c, "POST", "/api/runs/"+run+"/cancel", nil, 204, nil)
			}
			if d := a.detail(c, x.Trip); d.Trip.Status != "approved" || d.Plan.Version != 1 || *d.Run.Change != "something" {
				t.Errorf("trip: %+v", d)
			}
		})
	}
}

func TestOnlyOneChangeRunsAtATime(t *testing.T) {
	a := start(t, func(w http.ResponseWriter, r *http.Request) {
		var in agentclient.Request
		json.NewDecoder(r.Body).Decode(&in)
		if in.Revise == nil {
			say(w, ready)
			return
		}
		<-r.Context().Done()
	})
	c := a.user("a@example.com")
	x := a.trip(c)
	a.stream(c, x.Run, 0)
	path := "/api/plans/" + a.detail(c, x.Trip).Plan.ID + "/decision"
	codes := make(chan int, 4)
	for range 4 {
		go func() {
			res, err := c.Post(a.url+path, "application/json", strings.NewReader(`{"action":"revise","change":"cheaper"}`))
			if err != nil {
				codes <- 0
				return
			}
			res.Body.Close()
			codes <- res.StatusCode
		}()
	}
	got := map[int]int{}
	for range 4 {
		got[<-codes]++
	}
	if got[202] != 1 || got[409] != 3 {
		t.Errorf("answers: %v", got)
	}
	a.do(c, "POST", path, approve, 409, nil)
}

func TestModelUseCountsEvenWhenARunFails(t *testing.T) {
	a := start(t, func(w http.ResponseWriter, _ *http.Request) {
		say(w, `{"type":"run.usage","data":{"model_calls":60}}`, `{"type":"run.error","data":{"message":"No."}}`)
	})
	c := a.user("a@example.com")
	a.stream(c, a.trip(c).Run, 0)
	a.do(c, "POST", "/api/trips", map[string]string{"request": "again"}, 429, nil)
	var u struct {
		Plans   int
		Limited bool
	}
	a.do(c, "GET", "/api/usage", nil, 200, &u)
	if u.Plans != 1 || !u.Limited {
		t.Errorf("usage: %+v", u)
	}
	// Another traveller is not affected until everyone together reaches the shared limit.
	other := a.user("b@example.com")
	a.stream(other, a.trip(other).Run, 0)
	if _, err := a.store.Pool.Exec(t.Context(), `UPDATE runs SET usage = '{"model_calls": 500}'`); err != nil {
		t.Fatal(err)
	}
	third := a.user("c@example.com")
	a.do(third, "POST", "/api/trips", map[string]string{"request": "x"}, 429, nil)
}

func TestPrivateDetailsAreNotSaved(t *testing.T) {
	a := start(t, func(w http.ResponseWriter, _ *http.Request) { say(w, ready) })
	c := a.user("a@example.com")
	a.do(c, "POST", "/api/trips", map[string]string{"request": "Rome, pay with 4242 4242 4242 4242"}, 400, nil)
	a.do(c, "POST", "/api/trips", map[string]string{"request": "\u200b\u202e"}, 400, nil)
	x := a.trip(c)
	a.stream(c, x.Run, 0)
	path := "/api/plans/" + a.detail(c, x.Trip).Plan.ID + "/decision"
	a.do(c, "POST", path, map[string]string{"action": "revise", "change": "write to me@example.com"}, 400, nil)
	a.do(c, "POST", path, map[string]string{"action": "revise", "change": " "}, 400, nil)
}

func TestReasonIsShownWhenEveryTryFails(t *testing.T) {
	a := start(t, func(w http.ResponseWriter, _ *http.Request) {
		say(w, step, `{"type":"run.problem","data":{"message":"The model is busy."}}`)
	})
	c := a.user("a@example.com")
	x := a.trip(c)
	if got := strings.Join(a.stream(c, x.Run, 0), " "); got != "agent.started run.retrying agent.started run.retrying agent.started run.retrying agent.started run.failed" {
		t.Errorf("events: %s", got)
	}
	if d := a.detail(c, x.Trip); d.Run.Error == nil || *d.Run.Error != "The model is busy." {
		t.Errorf("trip: %+v", d.Run)
	}
}
