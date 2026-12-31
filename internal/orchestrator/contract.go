// Package orchestrator owns the item state machine. Only this package writes
// Item.Status, inside Store.Tx together with the next Enqueue.
// This file is a frozen contract: request changes from the coordinator.
package orchestrator

import (
	"context"
	"time"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/pkg/redact"
	"github.com/redantworks/antline/internal/repository"
	"github.com/redantworks/antline/internal/runner"
	"github.com/redantworks/antline/internal/workspace"
)

type Deps struct {
	Store  repository.Store
	GitHub github.Client
	Agents runner.Client
	// Verify is nil in the API process, which never calls Execute.
	Verify  runner.Client
	Mirrors workspace.Mirrors
	Redact  *redact.Redactor
	Now     func() time.Time
}

// Service actions return domain.ErrInvalidState when not allowed.
type Service interface {
	github.Sink
	// Execute runs one claimed task: runs, events, transition.
	Execute(ctx context.Context, t *domain.Task) error
	// Reconcile calls Store.ExpireLeases in the transaction that moves the
	// affected items, and finishes pending merges.
	Reconcile(ctx context.Context) error
	Process(ctx context.Context, itemID uint) error
	Retry(ctx context.Context, itemID uint) error
	Cancel(ctx context.Context, itemID uint) error // needs_human, reason "canceled"
	Approve(ctx context.Context, itemID uint, headSHA string) error
	SendBack(ctx context.Context, itemID uint, note string) error
	ChangeAgent(ctx context.Context, itemID, agentID uint) error
	SetManualColumn(ctx context.Context, itemID uint, columnID *uint) error
}

// MergeInput is everything the merge policy looks at.
type MergeInput struct {
	Harness              bool
	Fork                 bool
	AutoApproval         bool
	AutoApprovalExternal bool
	Paused               bool
	TouchesWorkflows     bool
	Verified             bool
	HeadSHA              string
	ReviewedSHA          string
	DefaultBranch        string
	BaseRef, BaseSHA     string // the pull request's base now
	ReviewedBaseRef      string
	ReviewedBaseSHA      string
	Mergeable            *bool
	Checks               github.CheckSummary
	WaitedFor            time.Duration
}

type MergeAction string

const (
	MergeNow        MergeAction = "merge"
	MergeWait       MergeAction = "wait"
	MergeAwaitHuman MergeAction = "await_human"
	MergeNeedsHuman MergeAction = "needs_human"
	MergeReview     MergeAction = "review_again"
)
