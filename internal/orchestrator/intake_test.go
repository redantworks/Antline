package orchestrator

import (
	"testing"

	"github.com/redantworks/antline/internal/domain"
)

// Given a switch that is off, when its item arrives and the harness reconciles,
// then nothing is queued; when it is on again, the held card starts once.
func TestSwitchedOffIntakeIsHeld(t *testing.T) {
	for name, c := range map[string]struct {
		kind domain.ItemKind
		off  func(p *domain.Project, v bool)
		see  func(w *world)
	}{
		"issue": {domain.ItemKindIssue, func(p *domain.Project, v bool) { p.SkipIssues = v },
			func(w *world) { w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true))) }},
		"feature request": {domain.ItemKindIssue, func(p *domain.Project, v bool) { p.SkipFeatures = v },
			func(w *world) {
				i := issue(1, true)
				i.Labels = []string{"enhancement"}
				w.ok(w.svc.IssueSeen(ctx, 1, i))
			}},
		"pull request": {domain.ItemKindPR, func(p *domain.Project, v bool) { p.SkipPulls = v },
			func(w *world) { w.seePull(pull(5, "h1", true)) }},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			c.off(&w.store.project, true)
			c.see(w)
			c.see(w)
			w.reconcile()
			w.want(c.kind, domain.StatusTodo, "")
			if q := w.queued(); len(q) != 0 {
				t.Fatalf("queued = %+v", q)
			}
			c.off(&w.store.project, false)
			w.reconcile()
			w.reconcile()
			if q := w.queued(); len(q) != 1 {
				t.Fatalf("queued = %+v, want 1", q)
			}
		})
	}
}

// Given a card held for a missing team, when its switch is turned off, then the
// team becoming ready does not start it.
func TestSwitchBeatsNoTeamRetry(t *testing.T) {
	w := newWorld(t)
	agents := w.store.agents
	w.store.agents = nil
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.want("issue", "todo", reasonNoTeam)
	w.store.agents, w.store.project.SkipIssues = agents, true
	w.reconcile()
	if q := w.queued(); len(q) != 0 {
		t.Fatalf("queued = %+v", q)
	}
}
