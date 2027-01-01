package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/redantworks/antline/internal/config"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/orchestrator"
	"github.com/redantworks/antline/internal/pkg/redact"
	"github.com/redantworks/antline/internal/pkg/secretbox"
	"github.com/redantworks/antline/internal/repository"
	"github.com/redantworks/antline/internal/runner"
	"github.com/redantworks/antline/internal/usecase"
	"github.com/redantworks/antline/internal/workspace"
)

// githubTimeout bounds one GitHub request.
const githubTimeout = 30 * time.Second

// services are what the API and the worker both need.
type services struct {
	store  repository.Store
	box    *secretbox.Box
	github github.Client
	agents runner.Client
	deps   orchestrator.Deps // Verify is left nil
}

func newServices(cfg *config.Config, store repository.Store) (services, error) {
	box, err := secretbox.New(cfg.MasterKey)
	if err != nil {
		return services{}, err
	}
	gh := github.NewClient(usecase.AppSource(store, box), &http.Client{Timeout: githubTimeout}, "")
	agents := runner.NewClient(config.AgentSocket(cfg.RunDir))
	return services{
		store: store, box: box, github: gh, agents: agents,
		deps: orchestrator.Deps{
			Store: store, GitHub: gh, Agents: agents, Mirrors: workspace.NewMirrors(cfg.DataDir),
			Redact: redact.New(), Now: func() time.Time { return time.Now().UTC() },
		},
	}, nil
}

func newWorker(cfg *config.Config, s services) *usecase.Worker {
	deps := s.deps
	deps.Verify = runner.NewClient(config.VerifySocket(cfg.RunDir))
	return &usecase.Worker{
		Store: s.store, Orchestrator: orchestrator.New(deps), GitHub: s.github,
		Agents: s.agents, Verify: deps.Verify, Poll: github.Poll, Every: usecase.DefaultIntervals,
		Notifier: usecase.NewNotifier(s.store, s.box, cfg.FrontendURL),
	}
}

// runWorker claims and runs tasks until ctx is canceled.
func runWorker(ctx context.Context) error {
	cfg, err := config.LoadWorker()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	db, err := repository.NewDB(cfg.DatabaseURL, cfg.Env == "development")
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	s, err := newServices(cfg, repository.NewStore(db))
	if err != nil {
		return err
	}
	log.Printf("%s worker started", cfg.AppName)
	return newWorker(cfg, s).Run(ctx)
}
