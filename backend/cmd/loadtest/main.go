// Command loadtest lets many people use a local Roamly at once and reports how long each step took.
//
//	go run ./cmd/loadtest -people 50
//
// Each person signs up, logs in, plans a trip, opens it, asks for a change and lists their trips. Run it against a copy
// with DEV_LOGIN=true and sample data. A public server refuses that many sign-ups from one place.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/cookiejar"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

type result struct {
	step string
	took time.Duration
	err  error
}

type person struct {
	base string
	http *http.Client
	out  chan<- result
}

func main() {
	base := flag.String("url", "http://localhost:8080", "address of Roamly")
	people := flag.Int("people", 50, "how many people")
	over := flag.Duration("over", 10*time.Second, "time in which they all arrive")
	limit := flag.Duration("limit", 10*time.Minute, "when to give up")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), *limit)
	defer cancel()
	out := make(chan result, 100)
	began := time.Now()
	var all sync.WaitGroup
	for i := range *people {
		all.Go(func() {
			select {
			case <-time.After(*over * time.Duration(i) / time.Duration(*people)):
			case <-ctx.Done():
				return
			}
			jar, _ := cookiejar.New(nil)
			// One connection pool each, as separate browsers have.
			p := &person{strings.TrimRight(*base, "/"), &http.Client{Jar: jar, Transport: &http.Transport{}}, out}
			defer p.http.CloseIdleConnections()
			p.visit(ctx)
		})
	}
	go func() { all.Wait(); close(out) }()

	took, failed, order := map[string][]time.Duration{}, map[string]map[string]int{}, []string{}
	for r := range out {
		if _, ok := took[r.step]; !ok {
			order, took[r.step], failed[r.step] = append(order, r.step), nil, map[string]int{}
		}
		if r.err != nil {
			failed[r.step][r.err.Error()]++
		} else {
			took[r.step] = append(took[r.step], r.took)
		}
	}
	fmt.Printf("%d people in %s\n\n%-18s %6s %8s %8s %8s %8s\n", *people, time.Since(began).Round(time.Second), "step", "ok", "failed", "half", "95%", "slowest")
	bad := false
	for _, step := range order {
		t := took[step]
		slices.Sort(t)
		n := 0
		for _, c := range failed[step] {
			n += c
		}
		bad = bad || n > 0
		fmt.Printf("%-18s %6d %8d %8s %8s %8s\n", step, len(t), n, at(t, 0.5), at(t, 0.95), at(t, 1))
	}
	for step, why := range failed {
		for text, n := range why {
			fmt.Printf("\n%s failed %d times: %s\n", step, n, text)
		}
	}
	if bad {
		os.Exit(1)
	}
}

// at returns the time within which the given share of the steps was done.
func at(sorted []time.Duration, share float64) string {
	if len(sorted) == 0 {
		return "-"
	}
	i := max(int(share*float64(len(sorted))+0.9999)-1, 0)
	return sorted[i].Round(time.Millisecond).String()
}

// step runs one action, records it, and reports whether to go on.
func (p *person) step(name string, do func() error) bool {
	start := time.Now()
	err := do()
	p.out <- result{name, time.Since(start), err}
	return err == nil
}

func (p *person) visit(ctx context.Context) {
	email := fmt.Sprintf("load-%d-%d@example.com", time.Now().UnixNano(), rand.Int())
	const password = "tulip orbit canal"
	day := time.Now().AddDate(0, 0, 30+rand.IntN(60)).Format(time.DateOnly)
	var ids struct {
		Trip string `json:"trip_id"`
		Run  string `json:"run_id"`
	}
	var trip struct {
		Run  struct{ Status string }
		Plan *struct{ ID string }
	}
	open := func() error {
		if err := p.call(ctx, "GET", "/api/trips/"+ids.Trip, nil, &trip); err != nil {
			return err
		}
		if trip.Plan == nil || trip.Run.Status != "succeeded" {
			return fmt.Errorf("the run ended as %q", trip.Run.Status)
		}
		return nil
	}
	plan := func(path string, body any) func() error {
		return func() error {
			if err := p.call(ctx, "POST", path, body, &ids); err != nil {
				return err
			}
			return p.follow(ctx, ids.Run)
		}
	}
	_ = p.step("sign up", func() error {
		return p.call(ctx, "POST", "/api/auth/signup", map[string]string{"name": "Load", "email": email, "password": password}, nil)
	}) && p.step("log in", func() error {
		return p.call(ctx, "POST", "/api/auth/login", map[string]string{"email": email, "password": password}, nil)
	}) && p.step("plan a trip", plan("/api/trips", map[string]string{"request": "3 days in Tokyo from Dhaka starting " + day})) &&
		p.step("open the trip", open) &&
		p.step("change the trip", func() error {
			return plan("/api/plans/"+trip.Plan.ID+"/decision", map[string]string{"action": "revise", "change": "Make it 4 days"})()
		}) &&
		p.step("open the change", open) &&
		p.step("list trips", func() error { return p.call(ctx, "GET", "/api/trips", nil, nil) })
}

func (p *person) call(ctx context.Context, method, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, p.base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	res, err := p.http.Do(req)
	if err != nil {
		return fmt.Errorf("no answer (%T)", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return fmt.Errorf("answer cut off (%T)", err)
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("status %d %s", res.StatusCode, raw)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// follow reads a run's live events until the server ends them, and connects again if the stream is cut off.
func (p *person) follow(ctx context.Context, run string) error {
	for last := "0"; ctx.Err() == nil; {
		req, err := http.NewRequestWithContext(ctx, "GET", p.base+"/api/runs/"+run+"/events?after="+last, nil)
		if err != nil {
			return err
		}
		res, err := p.http.Do(req)
		if err != nil {
			return fmt.Errorf("no answer (%T)", err)
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			return fmt.Errorf("events answered %d", res.StatusCode)
		}
		lines := bufio.NewScanner(res.Body)
		lines.Buffer(nil, 1<<20)
		for lines.Scan() {
			if id, ok := strings.CutPrefix(lines.Text(), "id: "); ok {
				last = id
			} else if lines.Text() == "event: end" {
				res.Body.Close()
				return nil
			}
		}
		res.Body.Close()
	}
	return ctx.Err()
}
