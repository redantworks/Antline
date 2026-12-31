package usecase

import (
	"context"
	"errors"
	"log"
	"slices"
	"time"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/runner"
)

const (
	installPoll  = 2 * time.Second
	installWatch = 25 * time.Minute // above the installer's own limit
)

// Installs is the installer's report. Available is false when it cannot be
// reached, for example when the service is not set up.
type Installs struct {
	Available bool             `json:"available"`
	Isolated  bool             `json:"isolated"`
	CLIs      []runner.Install `json:"clis"`
}

func (a *App) Installs(ctx context.Context) (Installs, error) {
	v, err := a.Installer.Installs(ctx)
	if errors.Is(err, domain.ErrUnavailable) {
		return Installs{CLIs: []runner.Install{}}, nil
	}
	if err != nil {
		log.Printf("cli installs: %v", err)
		return Installs{}, &PublicError{Kind: domain.ErrUnavailable, Msg: "the installer failed"}
	}
	return Installs{Available: true, Isolated: v.Isolated, CLIs: v.CLIs}, nil
}

// Install starts the pinned install of one CLI and follows it to its end, so
// that the outcome is recorded and the CLIs rescanned with nobody watching.
func (a *App) Install(ctx context.Context, userID uint, name domain.CLIName) (runner.Install, error) {
	if _, err := a.storedCLI(ctx, name); err != nil {
		return runner.Install{}, err
	}
	v, err := a.Installer.Install(ctx, name)
	switch {
	case errors.Is(err, domain.ErrConflict):
		return runner.Install{}, &PublicError{Kind: domain.ErrConflict, Msg: "an install of this CLI is already running"}
	case errors.Is(err, domain.ErrNotFound):
		return runner.Install{}, domain.ErrNotFound
	case err != nil:
		return runner.Install{}, runnerError("install", name, err, "")
	}
	a.audit(ctx, domain.AuditLog{UserID: userID, Action: "cli.install", Target: string(name),
		Detail: v.Version + " from " + v.Download})
	go a.watchInstall(context.WithoutCancel(ctx), userID, name)
	return v, nil
}

func (a *App) watchInstall(ctx context.Context, userID uint, name domain.CLIName) {
	ctx, cancel := context.WithTimeout(ctx, installWatch)
	defer cancel()
	every := a.InstallPoll
	if every == 0 {
		every = installPoll
	}
	for {
		select {
		case <-ctx.Done():
			log.Printf("cli install %s: gave up waiting for the outcome", name)
			return
		case <-time.After(every):
		}
		all, err := a.Installer.Installs(ctx)
		if err != nil {
			log.Printf("cli install %s: %v", name, err)
			continue
		}
		n := slices.IndexFunc(all.CLIs, func(c runner.Install) bool { return c.Name == name })
		if n < 0 || all.CLIs[n].State == runner.InstallRunning {
			continue
		}
		e := domain.AuditLog{UserID: userID, Action: "cli.install_done", Target: string(name), Detail: all.CLIs[n].Version}
		if v := all.CLIs[n]; v.State != runner.InstallDone {
			// "idle" means the installer restarted in the middle.
			e.Action, e.Detail = "cli.install_failed", truncate(v.Error, maxOutput)
		}
		a.audit(ctx, e)
		if err := ScanCLIs(ctx, a.Store, a.Agents); err != nil {
			log.Printf("rescan after install of %s: %v", name, err)
		}
		return
	}
}
