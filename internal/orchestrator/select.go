package orchestrator

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/repository"
)

// SelectAgent picks the least busy eligible agent; ties go to the lowest ID.
// An eligible preferred agent wins.
func SelectAgent(agents []domain.Agent, role domain.AgentRole, ready map[domain.CLIName]bool,
	running map[uint]int, exclude map[uint]bool, preferred *uint,
) (domain.Agent, bool) {
	var best domain.Agent
	found := false
	for _, a := range agents {
		if !a.Enabled || !ready[a.CLI] || exclude[a.ID] || !slices.Contains(a.Roles, role) {
			continue
		}
		if preferred != nil && a.ID == *preferred {
			return a, true
		}
		if !found || running[a.ID] < running[best.ID] || (running[a.ID] == running[best.ID] && a.ID < best.ID) {
			best, found = a, true
		}
	}
	return best, found
}

type team struct {
	agents []domain.Agent
	clis   map[domain.CLIName]domain.CLI
	load   map[uint]int // queued and running tasks
}

func loadTeam(ctx context.Context, tx repository.Store, projectID uint) (team, error) {
	agents, err := tx.Agents(ctx, projectID)
	if err != nil {
		return team{}, fmt.Errorf("agents: %w", err)
	}
	clis, err := tx.CLIs(ctx)
	if err != nil {
		return team{}, fmt.Errorf("clis: %w", err)
	}
	load, err := tx.LoadByAgent(ctx, projectID)
	if err != nil {
		return team{}, fmt.Errorf("agent load: %w", err)
	}
	byName := map[domain.CLIName]domain.CLI{}
	for _, c := range clis {
		byName[c.Name] = c
	}
	return team{agents: agents, clis: byName, load: load}, nil
}

// allowed reports whether the CLI may work on the item at all: one that loads
// repository configuration only serves collaborators.
func (t team) allowed(name domain.CLIName, it *domain.Item) bool {
	return it.Snapshot.AuthorIsCollaborator || t.clis[name].Isolated
}

// pick prefers a ready CLI. Without one the task waits on an allowed agent.
func (t team) pick(role domain.AgentRole, it *domain.Item, exclude map[uint]bool) (domain.Agent, bool) {
	// Planning and review run read-only, which some CLIs cannot do.
	if role == domain.RoleOrchestrator || role == domain.RoleReviewer {
		exclude = maps.Clone(exclude)
		if exclude == nil {
			exclude = map[uint]bool{}
		}
		for _, a := range t.agents {
			if !a.CLI.HasReadOnly() {
				exclude[a.ID] = true
			}
		}
	}
	ready, allowed := map[domain.CLIName]bool{}, map[domain.CLIName]bool{}
	for _, a := range t.agents {
		allowed[a.CLI] = t.allowed(a.CLI, it)
		ready[a.CLI] = allowed[a.CLI] && t.clis[a.CLI].Status == domain.CLIStateReady
	}
	if a, ok := SelectAgent(t.agents, role, ready, t.load, exclude, it.PreferredAgentID); ok {
		return a, true
	}
	return SelectAgent(t.agents, role, allowed, t.load, exclude, it.PreferredAgentID)
}

func (t team) implementer(it *domain.Item) (domain.Agent, bool) {
	first, second := domain.RoleBugFixer, domain.RoleFeatureBuilder
	if it.Type == domain.ItemTypeFeature {
		first, second = second, first
	}
	if a, ok := t.pick(first, it, nil); ok {
		return a, true
	}
	return t.pick(second, it, nil)
}

// implementers never review the item. Run history keeps an agent excluded after
// its task moved to another one.
func implementers(ctx context.Context, tx repository.Store, tasks []domain.Task) (map[uint]bool, error) {
	out := map[uint]bool{}
	for _, t := range tasks {
		if t.Kind != domain.TaskKindImplement {
			continue
		}
		out[t.AgentID] = true
		runs, err := tx.Runs(ctx, t.ID)
		if err != nil {
			return nil, err
		}
		for _, r := range runs {
			out[r.AgentSnapshot.AgentID] = true
		}
	}
	return out, nil
}

// forKind picks the agent for a task of this kind.
func (t team) forKind(ctx context.Context, tx repository.Store, kind domain.TaskKind, it *domain.Item,
	tasks []domain.Task,
) (a domain.Agent, ok bool, err error) {
	switch kind {
	case domain.TaskKindPlan:
		a, ok = t.pick(domain.RoleOrchestrator, it, nil)
	case domain.TaskKindImplement:
		a, ok = t.implementer(it)
	default:
		wrote, err := implementers(ctx, tx, tasks)
		if err != nil {
			return a, false, err
		}
		a, ok = t.pick(domain.RoleReviewer, it, wrote)
	}
	return a, ok, nil
}
