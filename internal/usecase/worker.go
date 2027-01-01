package usecase

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/orchestrator"
	"github.com/redantworks/antline/internal/pkg/redact"
	"github.com/redantworks/antline/internal/repository"
	"github.com/redantworks/antline/internal/runner"
)

const (
	pollTimeout = 5 * time.Minute
	callTimeout = 15 * time.Second
)

// Intervals are how often the worker loop does each thing.
type Intervals struct {
	Claim, Heartbeat, Reconcile, Poll, Scan, Prune time.Duration
	// Grace is how long shutdown waits for running tasks.
	Grace time.Duration
}

var DefaultIntervals = Intervals{
	Claim: 2 * time.Second, Heartbeat: 5 * time.Second, Reconcile: 30 * time.Second,
	Poll: time.Minute, Scan: 5 * time.Minute, Prune: 24 * time.Hour, Grace: 15 * time.Second,
}

// Worker claims tasks and runs the periodic jobs.
type Worker struct {
	Store        repository.Store
	Orchestrator orchestrator.Service
	GitHub       github.Client
	Agents       runner.Client
	Verify       runner.Client
	// Poll is github.Poll; tests replace it.
	Poll  func(context.Context, github.Client, uint, github.Ref, time.Time, string, github.Sink) (time.Time, string, error)
	Every Intervals
	// Notifier is optional.
	Notifier *Notifier

	tasks sync.WaitGroup
	// limited holds rate-limit resets by installation; only the poll loop uses it.
	limited map[int64]time.Time
}

func logError(op string, err error) {
	log.Printf("%s: %s", op, redact.New().Bytes([]byte(err.Error())))
}

// Run works until ctx is canceled, then stops the running jobs.
func (w *Worker) Run(ctx context.Context) error {
	type loop struct {
		interval time.Duration
		fn       func(context.Context)
	}
	all := []loop{
		{w.Every.Claim, w.claim},
		{w.Every.Reconcile, w.reconcile},
		{w.Every.Poll, w.pollAll},
		{w.Every.Scan, w.scan},
		{w.Every.Prune, w.prune},
	}
	if w.Notifier != nil {
		// Their own loops: a slow receiver must not hold up the work.
		all = append(all, loop{notifyEvery, w.notifyCards}, loop{versionEvery, w.notifyVersions})
	}
	var loops sync.WaitGroup
	for _, l := range all {
		loops.Go(func() { every(ctx, l.interval, l.fn) })
	}
	loops.Wait()

	done := make(chan struct{})
	go func() { w.tasks.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-time.After(w.Every.Grace):
		return errors.New("worker: tasks still running at shutdown; their leases will expire")
	}
}

// every calls fn now and then each interval; calls never overlap.
func every(ctx context.Context, interval time.Duration, fn func(context.Context)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for ctx.Err() == nil {
		fn(ctx)
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
}

const (
	notifyEvery  = 10 * time.Second
	versionEvery = 24 * time.Hour
)

func (w *Worker) notifyCards(ctx context.Context) {
	if err := w.Notifier.Cards(ctx); err != nil {
		logError("notify", err)
	}
}

func (w *Worker) notifyVersions(ctx context.Context) {
	if err := w.Notifier.CLIVersions(ctx); err != nil {
		logError("cli versions", err)
	}
}

// claim starts every task that may run now; Claim enforces the limits.
func (w *Worker) claim(ctx context.Context) {
	for ctx.Err() == nil {
		t, err := w.Store.Claim(ctx, domain.LeaseDuration)
		if errors.Is(err, domain.ErrNotFound) {
			return
		}
		if err != nil {
			logError("claim", err)
			return
		}
		w.tasks.Go(func() { w.execute(ctx, t) })
	}
}

// execute runs a task while keeping its lease and watching for cancellation.
func (w *Worker) execute(ctx context.Context, t *domain.Task) {
	id := t.ID // Execute may change t
	done := make(chan struct{})
	beat := make(chan struct{})
	go func() {
		defer close(beat)
		w.heartbeat(ctx, id, done)
	}()
	defer func() {
		if p := recover(); p != nil {
			logError("task", fmt.Errorf("task %d panicked: %v", id, p))
		}
		close(done)
		<-beat
	}()
	if err := w.Orchestrator.Execute(ctx, t); err != nil {
		logError(fmt.Sprintf("task %d", id), err)
	}
}

// heartbeat renews the lease. It kills the task's job when cancellation is
// requested, the task is gone, or the worker is shutting down.
func (w *Worker) heartbeat(ctx context.Context, taskID uint, done <-chan struct{}) {
	tick := time.NewTicker(w.Every.Heartbeat)
	defer tick.Stop()
	var runID uint
	bg := context.WithoutCancel(ctx)
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			w.kill(bg, taskID, &runID)
			return
		case <-tick.C:
		}
		cancel, err := w.Store.RenewLease(bg, taskID, domain.LeaseDuration)
		switch {
		case errors.Is(err, domain.ErrNotFound):
			w.kill(bg, taskID, &runID)
		case err != nil:
			logError("renew lease", err)
		case cancel:
			w.kill(bg, taskID, &runID)
		default:
			w.currentRun(bg, taskID, &runID)
		}
	}
}

// currentRun remembers the run, so that its job can be killed even after the
// task is deleted.
func (w *Worker) currentRun(ctx context.Context, taskID uint, runID *uint) {
	runs, err := w.Store.Runs(ctx, taskID)
	if err != nil {
		logError("task runs", err)
		return
	}
	if len(runs) > 0 {
		*runID = runs[len(runs)-1].ID
	}
}

func (w *Worker) kill(ctx context.Context, taskID uint, runID *uint) {
	w.currentRun(ctx, taskID, runID)
	if *runID == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	// The job runs on one of the two runners; the other does not know it.
	for _, c := range []runner.Client{w.Agents, w.Verify} {
		if err := c.Kill(ctx, fmt.Sprintf("run-%d", *runID)); err != nil && !errors.Is(err, domain.ErrNotFound) {
			logError("kill job", err)
		}
	}
}

func (w *Worker) reconcile(ctx context.Context) {
	if err := w.Orchestrator.Reconcile(ctx); err != nil {
		logError("reconcile", err)
	}
}

// scan retries with backoff: at boot the runner may not be listening yet, and
// waiting for the next interval would leave no CLI ready until then.
func (w *Worker) scan(ctx context.Context) {
	for delay := w.Every.Claim; ; delay *= 2 {
		err := ScanCLIs(ctx, w.Store, w.Agents)
		if err == nil {
			return
		}
		logError("scan", err)
		if delay <= 0 || delay >= w.Every.Scan {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (w *Worker) prune(ctx context.Context) {
	if err := w.Store.PruneEvents(ctx, time.Now().Add(-domain.EventRetention)); err != nil {
		logError("prune events", err)
	}
}

func (w *Worker) pollAll(ctx context.Context) {
	projects, err := w.Store.Projects(ctx, 0)
	if err != nil {
		logError("poll", err)
		return
	}
	for _, p := range projects {
		if ctx.Err() != nil {
			return
		}
		if err := w.pollProject(ctx, p); err != nil {
			logError("poll "+p.FullName, err)
		}
	}
}

// pollProject first checks that the owner still has write access through the
// project's installation: without it nothing is read or queued.
func (w *Worker) pollProject(ctx context.Context, p domain.Project) error {
	c, err := w.Store.Connection(ctx, p.UserID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if c.Revoked || time.Now().Before(w.limited[p.InstallationID]) {
		return nil
	}
	pctx, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()
	ref := github.Ref{InstallationID: p.InstallationID, FullName: p.FullName}
	write, err := w.GitHub.CanWrite(pctx, ref, c.Login)
	if err != nil {
		return w.pollError(ctx, p, err)
	}
	if !write {
		return w.setAccess(ctx, p, domain.AccessNoWrite)
	}
	if err := w.setAccess(ctx, p, ""); err != nil {
		return err
	}
	p.AccessError = ""
	since, etag, err := w.Poll(pctx, w.GitHub, p.ID, ref, p.PollSince, p.PollETag, w.Orchestrator)
	if err != nil {
		return w.pollError(ctx, p, err)
	}
	if since.Equal(p.PollSince) && etag == p.PollETag {
		return nil
	}
	// Reload under the lock, so that settings saved meanwhile survive.
	unlock, err := w.Store.LockProject(ctx, p.ID)
	if err != nil {
		return err
	}
	defer unlock()
	fresh, err := w.Store.Project(ctx, p.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	fresh.PollSince, fresh.PollETag = since, etag
	return w.Store.SaveProject(ctx, fresh)
}

// pollError holds back a rate-limited installation and marks a refused project.
func (w *Worker) pollError(ctx context.Context, p domain.Project, err error) error {
	var limit *github.RateLimitError
	switch {
	case errors.As(err, &limit):
		if w.limited == nil {
			w.limited = map[int64]time.Time{}
		}
		w.limited[p.InstallationID] = limit.Reset
	case errors.Is(err, github.ErrRevoked):
		return errors.Join(err, w.setAccess(ctx, p, domain.AccessLost))
	}
	return err
}

func (w *Worker) setAccess(ctx context.Context, p domain.Project, accessError string) error {
	if p.AccessError == accessError {
		return nil
	}
	if err := w.Store.SetProjectAccess(ctx, p.ID, accessError); err != nil {
		return fmt.Errorf("set project access: %w", err)
	}
	action := "project.access_lost"
	if accessError == "" {
		action = "project.access_restored"
	}
	e := &domain.AuditLog{UserID: p.UserID, ProjectID: p.ID, Action: action, Target: p.FullName, Detail: accessError}
	if err := w.Store.Audit(ctx, e); err != nil {
		log.Printf("audit %s: %v", action, err)
	}
	return nil
}
