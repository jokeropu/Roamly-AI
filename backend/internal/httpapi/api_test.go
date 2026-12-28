package httpapi_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/jokeropu/roamly-ai/backend/internal/agentclient"
	"github.com/jokeropu/roamly-ai/backend/internal/auth"
	"github.com/jokeropu/roamly-ai/backend/internal/db"
	"github.com/jokeropu/roamly-ai/backend/internal/httpapi"
	"github.com/jokeropu/roamly-ai/backend/internal/mail"
	"github.com/jokeropu/roamly-ai/backend/internal/runs"
	"github.com/jokeropu/roamly-ai/backend/internal/store"
)

// app runs the real backend against a real database, with a scripted agent service.
type app struct {
	*testing.T
	url   string
	store *store.Store
}

func start(t *testing.T, agent http.HandlerFunc) *app {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("TEST_DATABASE_URL is required in CI")
		}
		t.Skip("set TEST_DATABASE_URL to run")
	}
	ctx, cancel := context.WithCancel(context.Background())
	pool, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `TRUNCATE users, attempts, river_job CASCADE`); err != nil {
		t.Fatal(err)
	}
	as := httptest.NewServer(agent)
	st := &store.Store{Pool: pool}
	ws := river.NewWorkers()
	agents := &agentclient.Client{URL: as.URL, Token: "t", HTTP: as.Client()}
	river.AddWorker(ws, &runs.Worker{Store: st, Agents: agents, RetryAfter: 20 * time.Millisecond})
	river.AddWorker(ws, &runs.ForgetWorker{Agents: agents})
	jobs, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Workers: ws, TestOnly: true, FetchPollInterval: 100 * time.Millisecond,
		Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 4}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.Start(ctx); err != nil {
		t.Fatal(err)
	}
	hub := runs.NewHub()
	go hub.Listen(ctx, pool)
	api := &httpapi.API{Store: st, Auth: &auth.Auth{Store: st}, Queue: runs.Queue{Client: jobs}, Hub: hub, DevLogin: true, Mail: &mail.Box{}, PublicURL: "http://roamly.test", IPHeader: "X-Test-IP", UnconfirmedRuns: 2, Limits: store.Limits{Runs: 5, ModelCalls: 50, AllModelCalls: 1000}, Done: ctx.Done()}
	srv := httptest.NewServer(api.Handler())
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
		end, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		jobs.StopAndCancel(end)
		cancel()
		as.CloseClientConnections()
		as.Close()
		pool.Close()
	})
	return &app{t, srv.URL, st}
}

func (a *app) user(email string) *http.Client {
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 20 * time.Second}
	a.do(c, "POST", "/api/auth/dev", map[string]string{"email": email}, 204, nil)
	return c
}

func (a *app) do(c *http.Client, method, path string, body any, want int, out any) {
	a.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, a.url+path, bytes.NewReader(b))
	res, err := c.Do(req)
	if err != nil {
		a.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		a.Fatalf("%s %s: got %d %s, want %d", method, path, res.StatusCode, raw, want)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			a.Fatal(err)
		}
	}
}

type ids struct {
	Trip string `json:"trip_id"`
	Run  string `json:"run_id"`
}

func (a *app) trip(c *http.Client) (out ids) {
	a.Helper()
	a.do(c, "POST", "/api/trips", map[string]string{"request": "3 days in Rome"}, 201, &out)
	return
}

// stream reads events until the server ends the stream.
func (a *app) stream(c *http.Client, run string, after int) (types []string) {
	a.Helper()
	res, err := c.Get(fmt.Sprintf("%s/api/runs/%s/events?after=%d", a.url, run, after))
	if err != nil {
		a.Fatal(err)
	}
	defer res.Body.Close()
	seq := after
	for sc := bufio.NewScanner(res.Body); sc.Scan(); {
		line, ok := strings.CutPrefix(sc.Text(), "data: ")
		var e store.Event
		if !ok || json.Unmarshal([]byte(line), &e) != nil || e.Type == "" {
			continue
		}
		if seq++; e.Seq != seq {
			a.Errorf("event %d arrived when %d was expected", e.Seq, seq)
		}
		types = append(types, e.Type)
	}
	return
}

func say(w http.ResponseWriter, lines ...string) {
	for _, l := range lines {
		fmt.Fprintln(w, l)
		w.(http.Flusher).Flush()
	}
}

const (
	step    = `{"type":"agent.started","data":{"agent":"intake"}}`
	ready   = `{"type":"plan.ready","data":{"title":"3 days in Rome","plan":{"summary":"s"},"usage":{"model_calls":2}}}`
	waiting = `{"type":"run.waiting","data":{"question":{"id":"q1","text":"When?"}}}`
)

func TestPlanIsStreamedAndSaved(t *testing.T) {
	a := start(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t" {
			t.Error("agent call has no token")
		}
		say(w, step, ready)
	})
	c := a.user("a@example.com")
	x := a.trip(c)
	if got := strings.Join(a.stream(c, x.Run, 0), " "); got != "agent.started plan.ready" {
		t.Errorf("events: %s", got)
	}
	if got := a.stream(c, x.Run, 1); len(got) != 1 || got[0] != "plan.ready" {
		t.Errorf("replay after 1: %v", got)
	}
	var d store.TripDetail
	a.do(c, "GET", "/api/trips/"+x.Trip, nil, 200, &d)
	if d.Trip.Status != "draft" || d.Trip.Title != "3 days in Rome" || d.Plan == nil || d.Plan.Version != 1 || d.Run.Status != "succeeded" {
		t.Errorf("trip: %+v", d)
	}
}

func TestOtherUsersSeeNothing(t *testing.T) {
	a := start(t, func(w http.ResponseWriter, _ *http.Request) { say(w, waiting) })
	owner, other := a.user("a@example.com"), a.user("b@example.com")
	x := a.trip(owner)
	a.stream(owner, x.Run, 0)
	a.do(other, "GET", "/api/trips/"+x.Trip, nil, 404, nil)
	a.do(other, "DELETE", "/api/trips/"+x.Trip, nil, 404, nil)
	a.do(other, "GET", "/api/runs/"+x.Run+"/events", nil, 404, nil)
	a.do(other, "POST", "/api/runs/"+x.Run+"/cancel", nil, 404, nil)
	a.do(other, "POST", "/api/trips/"+x.Trip+"/messages", map[string]string{"question_id": "q1", "answer": "x"}, 404, nil)
	a.do(http.DefaultClient, "GET", "/api/trips/"+x.Trip, nil, 401, nil)
	a.do(owner, "GET", "/api/trips/not-an-id", nil, 404, nil)
}

func TestQuestionIsAnsweredOnce(t *testing.T) {
	a := start(t, func(w http.ResponseWriter, r *http.Request) {
		var in agentclient.Request
		json.NewDecoder(r.Body).Decode(&in)
		if in.Resume == nil {
			say(w, waiting)
		} else if in.Resume.Answer == "1 May" && in.Resume.QuestionID == "q1" {
			say(w, ready)
		}
	})
	c := a.user("a@example.com")
	x := a.trip(c)
	a.stream(c, x.Run, 0)
	var d store.TripDetail
	a.do(c, "GET", "/api/trips/"+x.Trip, nil, 200, &d)
	if d.Trip.Status != "needs_input" || !strings.Contains(string(d.Run.Question), "When?") {
		t.Fatalf("trip: %+v", d)
	}
	path, ans := "/api/trips/"+x.Trip+"/messages", map[string]string{"question_id": "q1", "answer": "1 May"}
	a.do(c, "POST", path, map[string]string{"question_id": "q0", "answer": "1 May"}, 409, nil)
	a.do(c, "POST", path, ans, 202, nil)
	a.do(c, "POST", path, ans, 409, nil)
	if got := strings.Join(a.stream(c, x.Run, 1), " "); got != "user.answer plan.ready" {
		t.Errorf("events: %s", got)
	}
}

func TestBrokenStreamIsRetried(t *testing.T) {
	var n atomic.Int32
	a := start(t, func(w http.ResponseWriter, _ *http.Request) {
		if n.Add(1) == 1 {
			say(w, step)
			return
		}
		say(w, ready)
	})
	c := a.user("a@example.com")
	if got := strings.Join(a.stream(c, a.trip(c).Run, 0), " "); got != "agent.started run.retrying plan.ready" {
		t.Errorf("events: %s", got)
	}
}

func TestPermanentErrorIsShown(t *testing.T) {
	var n atomic.Int32
	a := start(t, func(w http.ResponseWriter, _ *http.Request) {
		n.Add(1)
		say(w, `{"type":"run.error","data":{"message":"Too long."}}`)
	})
	c := a.user("a@example.com")
	x := a.trip(c)
	a.stream(c, x.Run, 0)
	var d store.TripDetail
	a.do(c, "GET", "/api/trips/"+x.Trip, nil, 200, &d)
	if d.Trip.Status != "failed" || d.Run.Error == nil || *d.Run.Error != "Too long." || n.Load() != 1 {
		t.Errorf("trip: %+v after %d calls", d, n.Load())
	}
}

func TestCancelStopsTheAgent(t *testing.T) {
	stopped := make(chan struct{})
	a := start(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body) // lets the server notice the client leaving
		say(w, step)
		<-r.Context().Done()
		close(stopped)
	})
	c := a.user("a@example.com")
	x := a.trip(c)
	for i := 0; ; i++ {
		if evs, _ := a.store.EventsAfter(context.Background(), x.Run, 0); len(evs) > 0 {
			break
		}
		if i == 100 {
			t.Fatal("run did not start")
		}
		time.Sleep(50 * time.Millisecond)
	}
	a.do(c, "DELETE", "/api/trips/"+x.Trip, nil, 409, nil)
	a.do(c, "POST", "/api/runs/"+x.Run+"/cancel", nil, 204, nil)
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("agent call kept running")
	}
	if got := strings.Join(a.stream(c, x.Run, 0), " "); got != "agent.started run.cancelled" {
		t.Errorf("events: %s", got)
	}
	a.do(c, "DELETE", "/api/trips/"+x.Trip, nil, 204, nil)
}

func TestDeletingATripDeletesTheAgentsSavedWork(t *testing.T) {
	forgotten := make(chan string, 9)
	var tries atomic.Int32
	a := start(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" {
			say(w, waiting)
			return
		}
		if tries.Add(1) == 1 { // the service is down at first
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(204)
		forgotten <- r.URL.Path
	})
	c := a.user("a@example.com")
	x := a.trip(c)
	a.stream(c, x.Run, 0)
	a.do(c, "DELETE", "/api/trips/"+x.Trip, nil, 204, nil)
	select {
	case path := <-forgotten:
		if path != "/internal/runs/"+x.Run {
			t.Errorf("deleted %s", path)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the saved work was not deleted")
	}
}

func TestLimitsAndBadInput(t *testing.T) {
	a := start(t, func(_ http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	})
	c := a.user("a@example.com")
	a.do(c, "POST", "/api/trips", map[string]string{"request": "  "}, 400, nil)
	a.do(c, "POST", "/api/trips", map[string]string{"request": strings.Repeat("x", 2001)}, 400, nil)
	a.trip(c)
	a.trip(c)
	a.do(c, "POST", "/api/trips", map[string]string{"request": "third"}, 429, nil)

	req, _ := http.NewRequest("POST", a.url+"/api/auth/logout", nil)
	req.Header.Set("Origin", "https://evil.example")
	if res, err := c.Do(req); err != nil || res.StatusCode != 403 {
		t.Errorf("request from another site: %v %v", res, err)
	}
	a.do(c, "POST", "/api/auth/logout", nil, 204, nil)
	a.do(c, "GET", "/api/me", nil, 401, nil)
}
