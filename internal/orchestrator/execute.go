package orchestrator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/repository"
	"github.com/redantworks/antline/internal/runner"
	"github.com/redantworks/antline/internal/workspace"
)

var (
	errJobCanceled = errors.New("job was canceled")
	// errNotStarted: the worker stopped while the runner was refusing the job.
	errNotStarted = errors.New("the job did not start")

	busyWait = 10 * time.Second // between tries while a CLI sign-in runs
)

// job is one claimed task while it executes.
type job struct {
	task  *domain.Task
	item  *domain.Item
	proj  *domain.Project
	agent domain.Agent
	cli   domain.CLI
	ref   github.Ref
	run   *domain.Run // nil until a CLI is started
	// base of the pull request a review judges
	baseRef, baseSHA string
	// parents of the merge commit a conflict resolution pushes
	mergeParents []string
}

type apply func(repository.Store, *domain.Item, *domain.Project) error

func expected(kind domain.TaskKind) domain.Status {
	if kind == domain.TaskKindReview {
		return domain.StatusReview
	}
	return domain.StatusInProgress
}

// Execute runs a claimed task. Failures move the card to needs_human and are
// returned for the worker's log; nothing is replayed.
func (s *service) Execute(ctx context.Context, t *domain.Task) error {
	it, err := s.Store.Item(ctx, t.ItemID)
	if err != nil {
		return fmt.Errorf("item %d: %w", t.ItemID, err)
	}
	p, err := s.Store.Project(ctx, it.ProjectID)
	if err != nil {
		return fmt.Errorf("project %d: %w", it.ProjectID, err)
	}
	j := &job{task: t, item: it, proj: p}
	if it.Status != expected(t.Kind) || (t.Kind == domain.TaskKindReview && t.HeadSHA != it.HeadSHA) {
		return s.finish(ctx, j, domain.TaskStateCanceled, nil)
	}
	if err := s.prepare(ctx, j); err != nil {
		return s.abort(ctx, j, err)
	}
	switch t.Kind {
	case domain.TaskKindPlan:
		return s.plan(ctx, j)
	case domain.TaskKindImplement:
		return s.implement(ctx, j)
	case domain.TaskKindReview:
		return s.review(ctx, j)
	}
	return s.abort(ctx, j, fmt.Errorf("unknown task kind %q", t.Kind))
}

// prepare resolves the agent, its CLI, and the GitHub connection.
func (s *service) prepare(ctx context.Context, j *job) error {
	tm, err := loadTeam(ctx, s.Store, j.proj.ID)
	if err != nil {
		return err
	}
	tasks, err := s.Store.Tasks(ctx, j.item.ID)
	if err != nil {
		return err
	}
	wrote := map[uint]bool{}
	if j.task.Kind == domain.TaskKindReview {
		if wrote, err = implementers(ctx, s.Store, tasks); err != nil {
			return err
		}
	}
	i := slices.IndexFunc(tm.agents, func(a domain.Agent) bool { return a.ID == j.task.AgentID })
	if i >= 0 && tm.agents[i].Enabled && tm.allowed(tm.agents[i].CLI, j.item) && !wrote[j.task.AgentID] &&
		(j.task.Kind == domain.TaskKindImplement || tm.agents[i].CLI.HasReadOnly()) {
		j.agent = tm.agents[i]
	} else {
		a, ok, err := tm.forKind(ctx, s.Store, j.task.Kind, j.item, tasks)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("no usable agent for this task")
		}
		j.agent, j.task.AgentID = a, a.ID
	}
	j.cli = tm.clis[j.agent.CLI]
	j.ref, err = s.connection(ctx, j.proj)
	return err
}

// finish records the outcome and applies the transition, unless the task was
// canceled or the card moved on while it ran.
func (s *service) finish(ctx context.Context, j *job, state domain.TaskState, fn apply) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	return s.mutate(ctx, j.item.ID, func(tx repository.Store, it *domain.Item, p *domain.Project) error {
		tasks, err := tx.Tasks(ctx, it.ID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(tasks, func(t domain.Task) bool { return t.ID == j.task.ID })
		stale := i < 0 || tasks[i].State != domain.TaskStateRunning || tasks[i].CancelRequested ||
			it.Status != expected(j.task.Kind)
		save := i >= 0 && tasks[i].State == domain.TaskStateRunning
		if stale {
			state, fn = domain.TaskStateCanceled, nil
		}
		j.task.State = state
		if save {
			if err := tx.SaveTask(ctx, j.task); err != nil {
				return err
			}
		}
		if j.run != nil {
			switch {
			case i >= 0 && tasks[i].State == domain.TaskStateFailed && stale:
				j.run.State = domain.RunStateFailed // its lease expired
			case stale || state == domain.TaskStateCanceled:
				j.run.State = domain.RunStateCanceled
			case j.run.State == domain.RunStateRunning:
				j.run.State = domain.RunStateSucceeded
			}
			if err := tx.SaveRun(ctx, j.run); err != nil {
				return err
			}
			detail := string(j.run.State)
			if err := audit(ctx, tx, p, it, "run_"+string(j.task.Kind), detail, 0, j.run.ID); err != nil {
				return err
			}
		}
		if fn == nil {
			return nil
		}
		return fn(tx, it, p)
	})
}

// abort fails the task and stops the card with the cause.
func (s *service) abort(ctx context.Context, j *job, cause error) error {
	if errors.Is(cause, errNotStarted) {
		j.run.State = domain.RunStateCanceled
		j.task.Attempt-- // nothing was tried
		return s.finish(ctx, j, domain.TaskStateQueued, nil)
	}
	state := domain.TaskStateFailed
	reason := cause.Error()
	if errors.Is(cause, errJobCanceled) {
		state, reason = domain.TaskStateCanceled, reasonCanceled
	}
	if j.run != nil {
		j.run.State = domain.RunStateFailed
	}
	write := context.WithoutCancel(ctx)
	err := s.finish(ctx, j, state, func(tx repository.Store, it *domain.Item, _ *domain.Project) error {
		return s.needsHuman(write, tx, it, reason)
	})
	if errors.Is(cause, errJobCanceled) {
		return err
	}
	return errors.Join(cause, err, s.noteRevoked(write, j.proj, cause))
}

// retryOutput requeues a task once after invalid output.
func (s *service) retryOutput(ctx context.Context, j *job, cause error) error {
	if j.task.Attempt >= 2 {
		return s.abort(ctx, j, cause)
	}
	j.run.State = domain.RunStateFailed
	return s.finish(ctx, j, domain.TaskStateQueued, nil)
}

func (s *service) repo(ctx context.Context, j *job) (workspace.Repo, error) {
	token, err := s.GitHub.Token(ctx, j.ref.InstallationID)
	if err != nil {
		return workspace.Repo{}, fmt.Errorf("token: %w", err)
	}
	return workspace.Repo{
		ProjectID: j.proj.ID, CloneURL: "https://github.com/" + j.proj.FullName + ".git", Token: token,
	}, nil
}

// fetch updates the mirror and resolves ref.
func (s *service) fetch(ctx context.Context, j *job, ref string) (string, error) {
	r, err := s.repo(ctx, j)
	if err != nil {
		return "", err
	}
	if err := s.Mirrors.Fetch(ctx, r, ref); err != nil {
		return "", fmt.Errorf("fetch %s: %w", ref, err)
	}
	sha, err := s.Mirrors.Resolve(ctx, j.proj.ID, ref)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", ref, err)
	}
	return sha, nil
}

func (s *service) bundle(ctx context.Context, j *job, sha string) ([]byte, error) {
	var b bytes.Buffer
	if err := s.Mirrors.Bundle(ctx, j.proj.ID, sha, &b); err != nil {
		return nil, fmt.Errorf("bundle: %w", err)
	}
	return b.Bytes(), nil
}

// runAgent runs the agent CLI on a bundle of sha, storing redacted events. The
// returned output is redacted too.
func (s *service) runAgent(ctx context.Context, j *job, sha string, patch []byte,
	req runner.JobRequest,
) (runner.JobResult, error) {
	var res runner.JobResult
	bundle, err := s.bundle(ctx, j, sha)
	if err != nil {
		return res, err
	}
	run := &domain.Run{
		TaskID: j.task.ID, State: domain.RunStateRunning,
		AgentSnapshot: domain.AgentSnapshot{
			AgentID: j.agent.ID, Name: j.agent.Name, CLI: j.agent.CLI, Model: j.agent.Model,
			Roles: j.agent.Roles, Instructions: j.agent.Instructions,
		},
	}
	if err := s.Store.SaveRun(ctx, run); err != nil {
		return res, fmt.Errorf("save run: %w", err)
	}
	j.run = run
	req.ID, req.Kind = fmt.Sprintf("run-%d", run.ID), "agent"
	req.CLI, req.CLIPath, req.Model = j.agent.CLI, j.cli.Path, j.agent.Model
	req.BaseSHA, req.MaxSteps = sha, domain.MaxSteps
	req.TimeoutSeconds = int(domain.AgentRunTimeout / time.Second)

	var eventErr error
	res, err = s.runWhenFree(ctx, j, req, bundle, patch,
		func(e domain.Event) {
			e.Data = json.RawMessage(s.Redact.Bytes(e.Data))
			// Cost is saved as it is reported, so budgets see running work.
			var u domain.Usage
			if e.Type == domain.EventTypeUsage && json.Unmarshal(e.Data, &u) == nil && u.CostUSD != nil {
				run.CostUSD = u.CostUSD
				if serr := s.Store.SaveRun(context.WithoutCancel(ctx), run); serr != nil && eventErr == nil {
					eventErr = fmt.Errorf("store cost: %w", serr)
				}
			}
			if aerr := s.Store.AppendEvent(context.WithoutCancel(ctx), run.ID, e); aerr != nil && eventErr == nil {
				eventErr = fmt.Errorf("store event: %w", aerr)
			}
		})
	run.ExitCode, run.TokensIn, run.TokensOut = res.ExitCode, res.Usage.TokensIn, res.Usage.TokensOut
	if res.Usage.CostUSD != nil {
		run.CostUSD = res.Usage.CostUSD
	}
	res.Text = string(s.Redact.Bytes([]byte(res.Text)))
	res.Output = json.RawMessage(s.Redact.Bytes(res.Output))
	switch {
	case err != nil:
		err = fmt.Errorf("agent run: %w", err)
	case res.Canceled:
		err = errJobCanceled
	case res.TimedOut:
		err = errors.New("the agent run timed out")
	case res.Error != "":
		err = errors.New("the agent run failed: " + res.Error)
	case res.ExitCode != 0:
		err = fmt.Errorf("the agent exited with code %d", res.ExitCode)
	}
	return res, errors.Join(err, eventErr)
}

// runWhenFree runs the job, first waiting out a CLI sign-in: the runner admits
// no job meanwhile, and that is not the task's failure.
func (s *service) runWhenFree(ctx context.Context, j *job, req runner.JobRequest, bundle, patch []byte,
	onEvent func(domain.Event),
) (runner.JobResult, error) {
	for waited := false; ; waited = true {
		runCtx, cancel := context.WithTimeout(ctx, domain.AgentRunTimeout+writeTimeout)
		res, err := s.Agents.Run(runCtx, req, runner.JobFiles{Bundle: bytes.NewReader(bundle), Patch: patch}, onEvent)
		cancel()
		if waited && err != nil && ctx.Err() != nil {
			return res, errNotStarted
		}
		if !errors.Is(err, runner.ErrBusy) {
			return res, err
		}
		if !waited {
			data, err := json.Marshal(domain.MessageData{Text: "Waiting for a CLI sign-in to finish."})
			if err != nil {
				return res, err
			}
			onEvent(domain.Event{Type: domain.EventTypeRaw, At: s.Now(), Data: data})
		}
		select {
		case <-ctx.Done():
			return res, errNotStarted
		case <-time.After(busyWait):
		}
		stop, err := s.canceled(ctx, j.task)
		if err != nil {
			return res, err
		}
		if stop {
			return res, errJobCanceled
		}
	}
}

func output(res runner.JobResult) []byte {
	if len(res.Output) > 0 && string(res.Output) != "null" {
		return res.Output
	}
	return []byte(res.Text)
}
