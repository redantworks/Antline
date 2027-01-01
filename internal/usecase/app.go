package usecase

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/orchestrator"
	"github.com/redantworks/antline/internal/pkg/secretbox"
	"github.com/redantworks/antline/internal/repository"
	"github.com/redantworks/antline/internal/runner"
	"github.com/redantworks/antline/internal/workspace"
)

// PublicError is an error whose message may be shown to the client.
// Kind is a sentinel error that decides the HTTP status.
type PublicError struct {
	Kind error
	Msg  string
}

func (e *PublicError) Error() string { return e.Msg }
func (e *PublicError) Unwrap() error { return e.Kind }

func invalid(msg string) error { return &PublicError{Kind: domain.ErrInvalidInput, Msg: msg} }

// App holds the API use cases. Every method takes the signed-in user's ID and
// reports other users' resources as domain.ErrNotFound.
type App struct {
	Store        repository.Store
	GitHub       github.Client
	Agents       runner.Client
	Orchestrator orchestrator.Service
	Mirrors      workspace.Mirrors
	Box          *secretbox.Box
	Notifier     *Notifier
	Installer    runner.InstallerClient
	InstallPoll  time.Duration // how often a running install is checked; 0 = 2s
	FrontendURL  string        // public base URL, used in the GitHub App manifest

	settingsMu sync.Mutex // serializes read-modify-write of user settings
	tokenMu    sync.Mutex // serializes user token refresh, which spends the old one
}

// audit records an action. A failure is logged, not returned: the action itself
// already happened.
func (a *App) audit(ctx context.Context, e domain.AuditLog) {
	if err := a.Store.Audit(context.WithoutCancel(ctx), &e); err != nil {
		log.Printf("audit %s: %v", e.Action, err)
	}
}

// connection returns the user's usable GitHub connection.
func (a *App) connection(ctx context.Context, userID uint) (*domain.GitHubConnection, error) {
	c, err := a.Store.Connection(ctx, userID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, domain.ErrNotConnected
	}
	if err != nil {
		return nil, err
	}
	if c.Revoked {
		return nil, domain.ErrNotConnected
	}
	return c, nil
}
