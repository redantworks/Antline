package usecase

import (
	"maps"
	"testing"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

// Given a switched-off type, when cards are listed, then its idle card is marked
// hidden and its running card is not. A hidden card is still sent, so that an
// open board can drop it.
func TestItemsHidesSwitchedOffCards(t *testing.T) {
	s := testStore(t)
	a := &App{Store: s}
	p := domain.Project{UserID: 1, RepoID: 1, FullName: "o/r", DefaultBranch: "main",
		AutoProcessFrom: domain.AutoProcessCollaborators}
	must(t, s.SaveProject(bg, &p))
	for n, status := range map[int]domain.Status{1: domain.StatusTodo, 2: domain.StatusInProgress} {
		must(t, s.SaveItem(bg, &domain.Item{ProjectID: p.ID, Kind: domain.ItemKindIssue, Number: n, Status: status}))
	}
	must(t, a.applyPatch(bg, &p, ProjectPatch{SkipIssues: new(true)}))
	must(t, s.SaveProject(bg, &p))

	items, err := a.Items(bg, 1, p.ID, time.Time{})
	must(t, err)
	hidden := map[int]bool{}
	for _, i := range items {
		hidden[i.Number] = i.Hidden
	}
	if !maps.Equal(hidden, map[int]bool{1: true, 2: false}) {
		t.Fatalf("hidden = %v", hidden)
	}
	saved, err := s.ProjectFor(bg, 1, p.ID)
	must(t, err)
	if !saved.SkipIssues || saved.SkipFeatures || saved.SkipPulls {
		t.Fatalf("project = %+v", saved)
	}
}
