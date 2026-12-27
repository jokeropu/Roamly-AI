package httpapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jokeropu/roamly-ai/backend/internal/agentclient"
	"github.com/jokeropu/roamly-ai/backend/internal/store"
)

const private = `{"type":"plan.ready","data":{"title":"T","plan":{"title":"T","summary":"S","request":{"needs":["SECRET"],"budget_amount":1},
	"change":"SECRET","differences":["SECRET"],"notices":["SECRET"],"review":{"problems":["SECRET"]},"other_flights":[{"id":"SECRET"}],
	"costs":{"currency":"USD","total":5,"budget":"SECRET","left":"SECRET","left_per_person_per_day":"SECRET"},"added_later":"SECRET",
	"days":[{"date":"2027-03-05","items":[{"start":"09:00","end":"10:00","title":"Walk"}]}]}}}`

func (a *app) raw(c *http.Client, path string) (*http.Response, string) {
	a.Helper()
	res, err := c.Get(a.url + path)
	if err != nil {
		a.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func TestSharedLinkShowsOneVersionAndNothingPrivate(t *testing.T) {
	a := start(t, func(w http.ResponseWriter, _ *http.Request) { say(w, strings.ReplaceAll(private, "\n", "")) })
	c, other := a.user("a@example.com"), a.user("b@example.com")
	x := a.trip(c)
	a.stream(c, x.Run, 0)
	first := a.detail(c, x.Trip).Plan.ID
	a.do(other, "POST", "/api/plans/"+first+"/share", nil, 404, nil)
	var sh, again store.Share
	a.do(c, "POST", "/api/plans/"+first+"/share", nil, 200, &sh)

	res, body := a.raw(http.DefaultClient, "/api/shared/"+sh.Token)
	if res.StatusCode != 200 || !strings.Contains(body, "Walk") || !strings.Contains(body, `"total":5`) || strings.Contains(body, "SECRET") {
		t.Errorf("shared plan: %d %s", res.StatusCode, body)
	}
	if res.Header.Get("X-Robots-Tag") != "noindex" {
		t.Error("search engines may list a shared plan")
	}

	// A new version stays private until its owner shares it, and then the link stays the same.
	a.stream(c, a.revise(c, first, "slower"), 0)
	d := a.detail(c, x.Trip)
	if d.Share == nil || d.Share.Version != 1 || d.Plan.Version != 2 {
		t.Fatalf("after a change: %+v", d.Share)
	}
	a.do(c, "POST", "/api/plans/"+d.Plan.ID+"/share", nil, 200, &again)
	if again.Token != sh.Token || again.Version != 2 {
		t.Errorf("share moved to %+v from %+v", again, sh)
	}

	a.do(other, "DELETE", "/api/trips/"+x.Trip+"/share", nil, 404, nil)
	a.do(c, "DELETE", "/api/trips/"+x.Trip+"/share", nil, 204, nil)
	a.do(http.DefaultClient, "GET", "/api/shared/"+sh.Token, nil, 404, nil)
	a.do(http.DefaultClient, "GET", "/api/shared/x", nil, 404, nil)
	a.do(c, "POST", "/api/plans/"+first+"/share", nil, 200, &again)
	if again.Token == sh.Token {
		t.Error("a stopped link came back to life")
	}
	a.do(c, "DELETE", "/api/trips/"+x.Trip, nil, 204, nil)
	a.do(http.DefaultClient, "GET", "/api/shared/"+again.Token, nil, 404, nil)
}

func TestCalendarFileIsForTheOwner(t *testing.T) {
	a := start(t, func(w http.ResponseWriter, _ *http.Request) { say(w, strings.ReplaceAll(private, "\n", "")) })
	c := a.user("a@example.com")
	x := a.trip(c)
	a.stream(c, x.Run, 0)
	path := "/api/plans/" + a.detail(c, x.Trip).Plan.ID + "/calendar.ics"
	res, body := a.raw(c, path)
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "text/calendar") || !strings.Contains(body, "SUMMARY:Walk") {
		t.Errorf("calendar: %v %s", res.Header, body)
	}
	a.do(a.user("b@example.com"), "GET", path, nil, 404, nil)
}

func TestPreferencesReachTheAgents(t *testing.T) {
	var got atomic.Value
	a := start(t, func(w http.ResponseWriter, r *http.Request) {
		var in agentclient.Request
		json.NewDecoder(r.Body).Decode(&in)
		got.Store(in)
		say(w, ready)
	})
	c, other := a.user("a@example.com"), a.user("b@example.com")
	want := store.Preferences{HomeCity: "Dhaka", Diet: "halal", Pace: "slow", BudgetStyle: "low"}
	a.do(c, "PUT", "/api/preferences", map[string]string{"pace": "sprint"}, 400, nil)
	a.do(c, "PUT", "/api/preferences", map[string]string{"needs": "mail me@example.com"}, 400, nil)
	a.do(c, "PUT", "/api/preferences", want, 200, nil)
	var p store.Preferences
	if a.do(c, "GET", "/api/preferences", nil, 200, &p); p != want {
		t.Errorf("saved %+v", p)
	}
	if a.do(other, "GET", "/api/preferences", nil, 200, &p); p != (store.Preferences{}) {
		t.Errorf("another user sees %+v", p)
	}
	a.stream(c, a.trip(c).Run, 0)
	in := got.Load().(agentclient.Request).Preferences
	if in == nil || in.HomeCity != "Dhaka" || strings.Join(in.Needs, "|") != "Diet: halal|Pace: slow|Spending: low-cost" {
		t.Errorf("agents got %+v", in)
	}
	a.do(c, "DELETE", "/api/preferences", nil, 204, nil)
	a.stream(c, a.trip(c).Run, 0)
	if in := got.Load().(agentclient.Request).Preferences; in != nil {
		t.Errorf("after deleting: %+v", in)
	}
}
