package orchestrator

import (
	"context"
	"testing"

	"github.com/redantworks/antline/internal/domain"
)

// agy has no read-only mode, so it must never plan or review, even when it is
// the only agent with that role, the preferred one, or the only ready CLI.
func TestAgyNeverPlansOrReviews(t *testing.T) {
	mk := func(id uint, cli domain.CLIName) domain.Agent {
		return domain.Agent{ID: id, CLI: cli, Enabled: true, Roles: []domain.AgentRole{
			domain.RoleOrchestrator, domain.RoleReviewer, domain.RoleBugFixer,
		}}
	}
	agy, claude := mk(1, domain.CLIAgy), mk(2, domain.CLIClaude)
	preferred := uint(1)
	it := &domain.Item{Snapshot: domain.Snapshot{AuthorIsCollaborator: true}, PreferredAgentID: &preferred}
	tm := team{agents: []domain.Agent{agy, claude}, clis: map[domain.CLIName]domain.CLI{
		domain.CLIAgy:    {Status: domain.CLIStateReady},
		domain.CLIClaude: {Status: domain.CLIStateNotLoggedIn},
	}}
	for _, kind := range []domain.TaskKind{domain.TaskKindPlan, domain.TaskKindReview} {
		if a, ok, _ := tm.forKind(context.Background(), nil, kind, it, nil); !ok || a.ID != claude.ID {
			t.Errorf("%s: agent %d, %v", kind, a.ID, ok)
		}
	}
	if a, ok, _ := tm.forKind(context.Background(), nil, domain.TaskKindImplement, it, nil); !ok || a.ID != agy.ID {
		t.Errorf("implement: agent %d, %v", a.ID, ok)
	}
	tm.agents = []domain.Agent{agy}
	for _, kind := range []domain.TaskKind{domain.TaskKindPlan, domain.TaskKindReview} {
		if a, ok, _ := tm.forKind(context.Background(), nil, kind, it, nil); ok {
			t.Errorf("%s: picked agent %d", kind, a.ID)
		}
	}
}
