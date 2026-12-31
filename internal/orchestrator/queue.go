package orchestrator

import (
	"context"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/repository"
)

func nextSeq(tasks []domain.Task) int {
	seq := 0
	for _, t := range tasks {
		seq = max(seq, t.Seq+1)
	}
	return seq
}

func latestTask(tasks []domain.Task) *domain.Task {
	var last *domain.Task
	for i := range tasks {
		if last == nil || tasks[i].ID > last.ID {
			last = &tasks[i]
		}
	}
	return last
}

// requeue reuses the row with a fresh retry budget.
func requeue(ctx context.Context, tx repository.Store, t *domain.Task, agentID uint) error {
	t.State, t.AgentID, t.Attempt = domain.TaskStateQueued, agentID, 0
	return tx.SaveTask(ctx, t)
}

// start takes an item out of todo.
func (s *service) start(ctx context.Context, tx repository.Store, it *domain.Item, p *domain.Project) error {
	it.ManualColumnID = nil
	if it.Kind == domain.ItemKindPR {
		return s.startReview(ctx, tx, it, p)
	}
	tm, err := loadTeam(ctx, tx, p.ID)
	if err != nil {
		return err
	}
	orch, ok := tm.pick(domain.RoleOrchestrator, it, nil)
	if _, has := tm.implementer(it); !ok || !has {
		setStatus(it, domain.StatusTodo, reasonNoTeam) // Reconcile starts it later
		return nil
	}
	setStatus(it, domain.StatusInProgress, "")
	tasks, err := tx.Tasks(ctx, it.ID)
	if err != nil {
		return err
	}
	return tx.Enqueue(ctx, &domain.Task{
		ItemID: it.ID, Kind: domain.TaskKindPlan, Seq: nextSeq(tasks), AgentID: orch.ID, Title: "Plan",
	})
}

// startReview moves the item to review and queues a review of HeadSHA. Without
// an eligible reviewer the card waits for a human.
func (s *service) startReview(ctx context.Context, tx repository.Store, it *domain.Item, p *domain.Project) error {
	if err := tx.CancelTasks(ctx, it.ID); err != nil {
		return err
	}
	setStatus(it, domain.StatusReview, "")
	it.ChecksWaitSince, it.MergeAttempts = nil, 0
	it.ReviewedSHA, it.ReviewedBaseRef, it.ReviewedBaseSHA = "", "", ""
	tm, err := loadTeam(ctx, tx, p.ID)
	if err != nil {
		return err
	}
	tasks, err := tx.Tasks(ctx, it.ID)
	if err != nil {
		return err
	}
	reviewer, ok, err := tm.forKind(ctx, tx, domain.TaskKindReview, it, tasks)
	if err != nil || !ok {
		return err
	}
	// One review row per head SHA.
	for i := range tasks {
		t := &tasks[i]
		if t.Kind != domain.TaskKindReview || t.HeadSHA != it.HeadSHA {
			continue
		}
		if t.State == domain.TaskStateRunning {
			return nil
		}
		return requeue(ctx, tx, t, reviewer.ID)
	}
	return tx.Enqueue(ctx, &domain.Task{
		ItemID: it.ID, Kind: domain.TaskKindReview, Seq: nextSeq(tasks), AgentID: reviewer.ID,
		HeadSHA: it.HeadSHA, Title: "Review",
	})
}

// enqueueImplement queues one implementation step; later ones follow it, so
// they cannot be claimed out of order.
func (s *service) enqueueImplement(ctx context.Context, tx repository.Store, it *domain.Item,
	p *domain.Project, seq int, title, instructions string,
) error {
	tm, err := loadTeam(ctx, tx, p.ID)
	if err != nil {
		return err
	}
	a, ok := tm.implementer(it)
	if !ok {
		return s.needsHuman(ctx, tx, it, "the team has no usable implementer")
	}
	setStatus(it, domain.StatusInProgress, "")
	return tx.Enqueue(ctx, &domain.Task{
		ItemID: it.ID, Kind: domain.TaskKindImplement, Seq: seq, AgentID: a.ID,
		Title: title, Instructions: instructions,
	})
}
