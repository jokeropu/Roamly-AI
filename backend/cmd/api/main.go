// Command api runs the Roamly backend: browser API, job workers and web app.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/jokeropu/roamly-ai/backend/internal/agentclient"
	"github.com/jokeropu/roamly-ai/backend/internal/auth"
	"github.com/jokeropu/roamly-ai/backend/internal/config"
	"github.com/jokeropu/roamly-ai/backend/internal/db"
	"github.com/jokeropu/roamly-ai/backend/internal/httpapi"
	"github.com/jokeropu/roamly-ai/backend/internal/mail"
	"github.com/jokeropu/roamly-ai/backend/internal/runs"
	"github.com/jokeropu/roamly-ai/backend/internal/store"
	"github.com/jokeropu/roamly-ai/backend/internal/tracing"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.LoadAPI()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	sendTraces, err := tracing.Start(ctx, "api")
	if err != nil {
		return err
	}
	defer sendTraces()
	front := &waking{}
	srv := &http.Server{Addr: cfg.Addr, Handler: front, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 2 * time.Minute}
	fail := make(chan error, 1)
	go func() { fail <- srv.ListenAndServe() }()
	slog.Info("api listening", "addr", cfg.Addr)
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		return err
	}
	st := &store.Store{Pool: pool}
	workers := river.NewWorkers()
	agents := &agentclient.Client{URL: cfg.AgentURL, Token: cfg.AgentToken, HTTP: &http.Client{}}
	river.AddWorker(workers, &runs.Worker{Store: st, Agents: agents, RetryAfter: 10 * time.Second})
	river.AddWorker(workers, &runs.ForgetWorker{Agents: agents})
	jobs, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Logger:               slog.Default(),
		Queues:               map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: cfg.Workers}},
		RescueStuckJobsAfter: 7 * time.Minute, // picks up runs left behind by a crashed server
		Workers:              workers,
	})
	if err != nil {
		return err
	}
	// Workers get their own context, so shutdown can stop them in order below.
	if err := jobs.Start(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	hub := runs.NewHub()
	go hub.Listen(ctx, pool)

	var sender mail.Sender
	switch {
	case cfg.BrevoKey != "" && cfg.MailFrom != "":
		sender = &mail.Brevo{Key: cfg.BrevoKey, From: cfg.MailFrom, HTTP: &http.Client{}}
	case cfg.DevLogin:
		sender = &mail.Box{}
	default:
		slog.Warn("no emails can be sent, so people cannot confirm their address or reset a password: set BREVO_API_KEY and MAIL_FROM")
	}
	api := &httpapi.API{
		Mail: sender, PublicURL: cfg.PublicURL, IPHeader: cfg.IPHeader, UnconfirmedRuns: cfg.UnconfirmedRuns,
		Store: st, Queue: runs.Queue{Client: jobs, ForgetAfter: time.Minute}, Hub: hub,
		DevLogin: cfg.DevLogin, Limits: store.Limits{Runs: cfg.RunsPerDay, ModelCalls: cfg.ModelCallsPerUser, AllModelCalls: cfg.ModelCallsPerDay}, StaticDir: cfg.StaticDir, MapTiles: cfg.MapTiles, MapCredit: cfg.MapCredit, Done: ctx.Done(),
		Auth: &auth.Auth{Store: st, Secure: cfg.Production, ClientID: cfg.GoogleClientID, ClientSecret: cfg.GoogleClientSecret,
			RedirectURL: cfg.PublicURL + "/api/auth/google/callback"},
	}
	front.open(api.Handler())
	slog.Info("api ready")
	select {
	case err = <-fail:
	case <-ctx.Done():
	}
	end, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if serr := srv.Shutdown(end); serr != nil {
		slog.Warn("http shutdown", "error", serr)
	}
	// Interrupted jobs go back to the queue and continue from their last saved step.
	if serr := jobs.StopAndCancel(end); serr != nil {
		slog.Warn("worker shutdown", "error", serr)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
