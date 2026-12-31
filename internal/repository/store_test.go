package repository

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

// Given the same event read twice at once, there is only one card.
func TestSameItemTwiceIsOneCard(t *testing.T) {
	f := newFixture(t)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for n := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[n] = f.s.SaveItem(ctx, &domain.Item{ProjectID: f.project.ID, Kind: domain.ItemKindPR, Number: 7, Status: domain.StatusTodo})
		}()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), domain.ErrConflict) {
		t.Fatalf("errs = %v, want one success and one conflict", errs)
	}
	items, err := f.s.Items(ctx, 1, f.project.ID, time.Time{})
	must(t, err)
	if len(items) != 2 { // the fixture issue and one PR card
		t.Fatalf("got %d items", len(items))
	}
}

func TestOneReviewTaskPerHead(t *testing.T) {
	f := newFixture(t)
	review := func(sha string) error {
		return f.s.Enqueue(ctx, &domain.Task{ItemID: f.item.ID, Kind: domain.TaskKindReview, AgentID: f.agent.ID, HeadSHA: sha})
	}
	must(t, review("aaa"))
	if err := review("aaa"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("err = %v", err)
	}
	must(t, review("bbb"))
	for range 2 { // only review tasks are unique
		must(t, f.s.Enqueue(ctx, &domain.Task{ItemID: f.item.ID, Kind: domain.TaskKindImplement, AgentID: f.agent.ID, HeadSHA: "aaa"}))
	}
}

func TestUniqueKeysAndMissingRows(t *testing.T) {
	f := newFixture(t)
	if err := f.s.SaveProject(ctx, &domain.Project{UserID: 2, RepoID: 100}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("repo twice: %v", err)
	}
	must(t, f.s.SaveConnection(ctx, &domain.GitHubConnection{UserID: 1, GitHubUserID: 5, Login: "l"}))
	err := f.s.SaveConnection(ctx, &domain.GitHubConnection{UserID: 2, GitHubUserID: 5, Login: "l"})
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("GitHub account twice: %v", err)
	}
	agent := f.agent
	agent.ID, agent.Concurrency = 0, 0
	if err := f.s.SaveAgent(ctx, &agent); err == nil {
		t.Fatal("concurrency 0 accepted")
	}

	// A save must not bring a deleted row back.
	must(t, f.s.DeleteAgent(ctx, f.agent.ID))
	if err := f.s.SaveAgent(ctx, &f.agent); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("save after delete: %v", err)
	}
	for name, err := range map[string]error{
		"agent":   second(f.s.Agent(ctx, f.agent.ID)),
		"item":    second(f.s.Item(ctx, 999)),
		"project": second(f.s.Project(ctx, 999)),
		"secret":  second(f.s.Secret(ctx, "nope")),
		"pr 0":    second(f.s.ItemByPR(ctx, f.project.ID, 0)),
		"pr":      second(f.s.ItemByPR(ctx, f.project.ID, 4)),
		"event":   f.s.AppendEvent(ctx, 999, domain.Event{Type: domain.EventTypeRaw}),
	} {
		if !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func second[T any](_ T, err error) error { return err }

// Given user B, reading user A's project, item, run, or agent finds nothing.
func TestOwnerScoping(t *testing.T) {
	f := newFixture(t)
	task := f.enqueue(t, f.item.ID)
	run := domain.Run{TaskID: task.ID, State: domain.RunStateRunning}
	must(t, f.s.SaveRun(ctx, &run))

	read := func(user uint) []error {
		return []error{
			second(f.s.ProjectFor(ctx, user, f.project.ID)),
			second(f.s.AgentFor(ctx, user, f.agent.ID)),
			second(f.s.ItemFor(ctx, user, f.item.ID)),
			second(f.s.RunFor(ctx, user, run.ID)),
		}
	}
	for _, err := range read(1) {
		must(t, err)
	}
	for _, err := range read(2) {
		if !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("err = %v", err)
		}
	}
	for user, want := range map[uint]int{0: 1, 1: 1, 2: 0} {
		p, err := f.s.Projects(ctx, user)
		must(t, err)
		if len(p) != want || p == nil {
			t.Errorf("user %d: %#v", user, p)
		}
	}
	agents, err := f.s.Agents(ctx, f.project.ID)
	must(t, err)
	if len(agents) != 1 || agents[0].ID != f.agent.ID {
		t.Fatalf("agents: %+v", agents)
	}
	items, err := f.s.Items(ctx, 2, 0, time.Time{})
	must(t, err)
	if items == nil || len(items) != 0 {
		t.Fatalf("user 2: %#v", items)
	}
}

func TestItemsAndJSONFields(t *testing.T) {
	f := newFixture(t)
	f.item.Snapshot = domain.Snapshot{Title: "t\x00", Labels: []string{"bug"}, Fork: true}
	f.item.PRNumber = 4
	before := f.item.UpdatedAt
	must(t, f.s.SaveItem(ctx, &f.item))
	must(t, f.s.SaveItem(ctx, &domain.Item{ProjectID: f.project.ID, Kind: domain.ItemKindPR, Number: 4, PRNumber: 4}))

	err := f.s.Tx(ctx, func(tx Store) error {
		got, err := tx.ItemForUpdate(ctx, f.item.ID)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(got.Snapshot, f.item.Snapshot) || !got.UpdatedAt.Equal(f.item.UpdatedAt) {
			t.Errorf("got %+v", got)
		}
		return nil
	})
	must(t, err)
	got, err := f.s.ItemByPR(ctx, f.project.ID, 4)
	must(t, err)
	if got.Kind != domain.ItemKindIssue {
		t.Fatalf("the harness issue owns the PR, got %s", got.Kind)
	}
	got, err = f.s.ItemByNumber(ctx, f.project.ID, domain.ItemKindPR, 4)
	must(t, err)
	changed, err := f.s.Items(ctx, 0, 0, before)
	must(t, err)
	if len(changed) != 2 {
		t.Fatalf("changed since %v: %d", before, len(changed))
	}
	changed, err = f.s.Items(ctx, 0, 0, got.UpdatedAt)
	must(t, err)
	if len(changed) != 0 {
		t.Fatalf("cursor at the newest item returned %d", len(changed))
	}
}

func TestTxRollsBack(t *testing.T) {
	f := newFixture(t)
	boom := errors.New("boom")
	err := f.s.Tx(ctx, func(tx Store) error {
		must(t, tx.SaveItem(ctx, &domain.Item{ProjectID: f.project.ID, Kind: domain.ItemKindIssue, Number: 2}))
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if err := second(f.s.ItemByNumber(ctx, f.project.ID, domain.ItemKindIssue, 2)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("row survived rollback: %v", err)
	}
}

func TestLockProject(t *testing.T) {
	f := newFixture(t)
	unlock, err := f.s.LockProject(ctx, f.project.ID)
	must(t, err)

	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := f.s.LockProject(short, f.project.ID); err == nil {
		t.Fatal("second holder got the lock")
	}
	other, err := f.s.LockProject(ctx, f.project.ID+1)
	must(t, err)
	other()

	got := make(chan error, 1)
	go func() {
		// Also usable from inside a transaction.
		got <- f.s.Tx(ctx, func(tx Store) error {
			u, err := tx.LockProject(ctx, f.project.ID)
			if err == nil {
				u()
			}
			return err
		})
	}()
	select {
	case err := <-got:
		t.Fatalf("lock was not held: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	unlock()
	must(t, <-got)
}

func TestColumns(t *testing.T) {
	f := newFixture(t)
	cols := []domain.BoardColumn{
		{Name: "Todo", Statuses: []domain.Status{domain.StatusTodo}},
		{Name: "Later"},
	}
	must(t, f.s.ReplaceColumns(ctx, f.project.ID, cols))
	f.item.ManualColumnID = &cols[1].ID
	must(t, f.s.SaveItem(ctx, &f.item))

	keep := cols[0]
	keep.Name = "Tasks"
	must(t, f.s.ReplaceColumns(ctx, f.project.ID, []domain.BoardColumn{{Name: "New"}, keep}))
	got, err := f.s.Columns(ctx, f.project.ID)
	must(t, err)
	if len(got) != 2 || got[0].Name != "New" || got[1].ID != keep.ID || got[1].Name != "Tasks" ||
		got[1].Statuses[0] != domain.StatusTodo || got[1].Position != 1 {
		t.Fatalf("got %+v", got)
	}
	item, err := f.s.Item(ctx, f.item.ID)
	must(t, err)
	if item.ManualColumnID != nil {
		t.Fatal("removed column still referenced")
	}
	for name, bad := range map[string][]domain.BoardColumn{
		"foreign id":  {{ID: 999, Name: "x"}},
		"repeated id": {keep, keep},
	} {
		if err := f.s.ReplaceColumns(ctx, f.project.ID, bad); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got, err = f.s.Columns(ctx, f.project.ID); err != nil || len(got) != 2 {
		t.Fatalf("failed replace must change nothing: %v %v", got, err)
	}
}

func TestEvents(t *testing.T) {
	f := newFixture(t)
	task := f.enqueue(t, f.item.ID)
	run := domain.Run{
		TaskID: task.ID, State: domain.RunStateRunning, Patch: []byte{0, 1},
		AgentSnapshot: domain.AgentSnapshot{Name: "a", Roles: []domain.AgentRole{domain.RoleReviewer}},
		Result:        domain.RunResult{Checks: []domain.CheckResult{{Command: "go test", ExitCode: 1}}},
	}
	must(t, f.s.SaveRun(ctx, &run))
	runs, err := f.s.Runs(ctx, task.ID)
	must(t, err)
	if !reflect.DeepEqual(runs[0].Result, run.Result) || !reflect.DeepEqual(runs[0].AgentSnapshot, run.AgentSnapshot) ||
		len(runs[0].Patch) != 2 {
		t.Fatalf("got %+v", runs[0])
	}

	old := time.Now().Add(-48 * time.Hour)
	var wg sync.WaitGroup
	for n := range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e := domain.Event{Type: domain.EventTypeMessage, Data: json.RawMessage(`{"text":"hi"}`)}
			if n == 0 {
				e.At = old
			}
			if err := f.s.AppendEvent(ctx, run.ID, e); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	events, err := f.s.Events(ctx, run.ID, 0, 0)
	must(t, err)
	for i, e := range events {
		if e.Seq != int64(i+1) || string(e.Payload) != `{"text":"hi"}` {
			t.Fatalf("event %d: %d %s", i, e.Seq, e.Payload)
		}
	}
	if len(events) != 10 {
		t.Fatalf("got %d events", len(events))
	}
	page, err := f.s.Events(ctx, run.ID, 4, 2)
	must(t, err)
	if len(page) != 2 || page[0].Seq != 5 {
		t.Fatalf("page %+v", page)
	}
	must(t, f.s.PruneEvents(ctx, time.Now().Add(-24*time.Hour)))
	if events, err = f.s.Events(ctx, run.ID, 0, 0); err != nil || len(events) != 9 {
		t.Fatalf("after prune: %d, %v", len(events), err)
	}
}

func TestSettingsSecretsCLIs(t *testing.T) {
	f := newFixture(t)
	v, err := f.s.Settings(ctx, 8)
	must(t, err)
	if v.ID != 0 || v.UserID != 8 || v.Paused {
		t.Fatalf("absent settings: %+v", v)
	}
	must(t, f.s.SaveSettings(ctx, &domain.UserSettings{UserID: 8, Paused: true}))
	must(t, f.s.SaveSettings(ctx, &domain.UserSettings{UserID: 8, DailyTaskLimit: 3}))
	v, err = f.s.Settings(ctx, 8)
	must(t, err)
	if v.Paused || v.DailyTaskLimit != 3 {
		t.Fatalf("got %+v", v)
	}

	for _, value := range []string{"one", "two"} {
		must(t, f.s.PutSecret(ctx, &domain.Secret{Name: "k", Ciphertext: []byte(value), Nonce: []byte("n")}))
	}
	secret, err := f.s.Secret(ctx, "k")
	must(t, err)
	if string(secret.Ciphertext) != "two" {
		t.Fatalf("got %s", secret.Ciphertext)
	}

	must(t, f.s.SaveCLI(ctx, &domain.CLI{Name: domain.CLIClaude, Status: domain.CLIStateError, Models: []string{"m"}}))
	clis, err := f.s.CLIs(ctx)
	must(t, err)
	if len(clis) != 1 || clis[0].Status != domain.CLIStateError || clis[0].Models[0] != "m" {
		t.Fatalf("got %+v", clis)
	}

	must(t, f.s.DeleteConnection(ctx, 1))
	must(t, f.s.SaveConnection(ctx, &domain.GitHubConnection{UserID: 1, GitHubUserID: 5, Login: "l"}))
	c, err := f.s.Connection(ctx, 1)
	must(t, err)
	c.Revoked = true
	must(t, f.s.SaveConnection(ctx, c))
	if c, err = f.s.Connection(ctx, 1); err != nil || !c.Revoked {
		t.Fatalf("got %+v %v", c, err)
	}
	must(t, f.s.DeleteConnection(ctx, 1))
	if err := second(f.s.Connection(ctx, 1)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestActivityAndCost(t *testing.T) {
	f := newFixture(t)
	task := f.enqueue(t, f.item.ID)
	cost := 1.25
	run := domain.Run{TaskID: task.ID, State: domain.RunStateSucceeded, CostUSD: &cost}
	must(t, f.s.SaveRun(ctx, &run))
	must(t, f.s.SaveRun(ctx, &domain.Run{TaskID: task.ID, State: domain.RunStateFailed})) // no cost

	for _, a := range []domain.AuditLog{
		{UserID: 1, Action: "login"},
		{ProjectID: f.project.ID, RunID: run.ID, Action: "run"}, // system
		{UserID: 2, Action: "other user"},
		{ProjectID: 999, Action: "other project"},
	} {
		must(t, f.s.Audit(ctx, &a))
	}
	got, err := f.s.Activity(ctx, 1, 0, 0, 0)
	must(t, err)
	if len(got) != 2 || got[0].Action != "run" || got[0].CostUSD == nil || *got[0].CostUSD != cost ||
		got[1].Action != "login" || got[1].CostUSD != nil {
		t.Fatalf("got %+v", got)
	}
	page, err := f.s.Activity(ctx, 1, 0, got[0].ID, 1)
	must(t, err)
	if len(page) != 1 || page[0].Action != "login" {
		t.Fatalf("page %+v", page)
	}
	if page, err = f.s.Activity(ctx, 1, f.project.ID, 0, 10); err != nil || len(page) != 1 {
		t.Fatalf("by project: %+v %v", page, err)
	}

	for _, c := range []struct {
		user, project uint
		since         time.Time
		want          float64
	}{
		{1, 0, time.Time{}, cost}, {0, f.project.ID, time.Time{}, cost},
		{2, 0, time.Time{}, 0}, {1, 999, time.Time{}, 0}, {1, 0, time.Now().Add(time.Hour), 0},
	} {
		sum, err := f.s.CostSince(ctx, c.user, c.project, c.since)
		must(t, err)
		if sum != c.want {
			t.Errorf("%+v: %v", c, sum)
		}
	}
}

func TestDeleteProject(t *testing.T) {
	f := newFixture(t)
	task := f.enqueue(t, f.item.ID)
	run := domain.Run{TaskID: task.ID, State: domain.RunStateRunning}
	must(t, f.s.SaveRun(ctx, &run))
	must(t, f.s.AppendEvent(ctx, run.ID, domain.Event{Type: domain.EventTypeRaw, Data: json.RawMessage(`{}`)}))
	must(t, f.s.ReplaceColumns(ctx, f.project.ID, []domain.BoardColumn{{Name: "c"}}))

	must(t, f.s.DeleteProject(ctx, f.project.ID))
	for _, table := range []string{"projects", "board_columns", "agents", "items", "tasks", "runs", "run_events"} {
		var n int64
		must(t, f.db.Table(table).Count(&n).Error)
		if n != 0 {
			t.Errorf("%s: %d rows left", table, n)
		}
	}
}

func TestUsers(t *testing.T) {
	users := NewUserRepository(testDB(t))
	u := &domain.User{GoogleSub: "s", Name: "n", Email: "e@x.io"}
	must(t, users.Create(u))
	u.Name = "m"
	must(t, users.Update(u))
	for _, find := range []func() (*domain.User, error){
		func() (*domain.User, error) { return users.FindByID(u.ID) },
		func() (*domain.User, error) { return users.FindByGoogleSub("s") },
	} {
		got, err := find()
		must(t, err)
		if got.Name != "m" {
			t.Fatalf("got %+v", got)
		}
	}
	if err := second(users.FindByID(99)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if err := second(users.FindByGoogleSub("zz")); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}
