package http

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/redantworks/antline/internal/domain"
)

// reviewing adds a review task in the given state to the seeded card.
func (e *env) reviewing(s seeded, state domain.TaskState) domain.Task {
	task := domain.Task{ItemID: s.item.ID, Kind: domain.TaskKindReview, AgentID: s.agent.ID, HeadSHA: "abc", Seq: 9}
	must(e.t, e.store.Enqueue(bg, &task))
	task.State = state
	must(e.t, e.store.SaveTask(bg, &task))
	return task
}

func TestNoApprovalWhileTheReviewRuns(t *testing.T) {
	e := newEnv(t)
	s := e.seed()
	for _, state := range []domain.TaskState{domain.TaskStateQueued, domain.TaskStateRunning} {
		must(t, e.store.CancelTasks(bg, s.item.ID))
		task := domain.Task{ItemID: s.item.ID, Kind: domain.TaskKindImplement, AgentID: s.agent.ID}
		must(t, e.store.Enqueue(bg, &task))
		task.State = state
		must(t, e.store.SaveTask(bg, &task))
		contains(t, e.ok(200, ann, "GET", "/items", ""), `"actions":["cancel","send-back"]`)
		task.State = domain.TaskStateSucceeded
		must(t, e.store.SaveTask(bg, &task))
	}
	contains(t, e.ok(200, ann, "GET", "/items", ""), `"actions":["cancel","approve","send-back"]`)
}

func TestIncompleteDiffCannotBeApproved(t *testing.T) {
	e := newEnv(t)
	s := e.seed()
	item := fmt.Sprintf("/items/%d", s.item.ID)
	approve := func(status int) {
		t.Helper()
		e.ok(status, ann, "POST", item+"/approve", `{"head_sha":"abc"}`)
	}
	for name, set := range map[string]func(){
		"cut":    func() { e.gh.diff, e.gh.diffErr = strings.Repeat("x", 1<<20+1), nil },
		"failed": func() { e.gh.diffErr = domain.ErrUnavailable },
	} {
		set()
		got := e.ok(200, ann, "GET", item, "")
		if !strings.Contains(got, `"diff_complete":false`) || strings.Contains(got, `"approve"`) {
			t.Fatalf("%s: %.300s", name, got[:300])
		}
		approve(409)
	}
	if len(e.orch.calls) != 0 {
		t.Fatalf("calls = %v", e.orch.calls)
	}
	e.gh.diff, e.gh.diffErr = "whole", nil
	contains(t, e.ok(200, ann, "GET", item, ""), `"diff_complete":true`, `"approve"`)
	// The card's head, not the client's, is what may be approved.
	e.ok(409, ann, "POST", item+"/approve", `{"head_sha":"old"}`)
	approve(200)
}

func TestSecretsInStoredPatchesAreMasked(t *testing.T) {
	e := newEnv(t)
	s := e.seed()
	key := "ghp_" + strings.Repeat("a", 30)
	s.run.Patch = []byte(" token=" + key + "\n")
	must(t, e.store.SaveRun(bg, &s.run))
	e.gh.diffErr = domain.ErrUnavailable
	for _, path := range []string{fmt.Sprintf("/runs/%d", s.run.ID), fmt.Sprintf("/items/%d", s.item.ID)} {
		got := e.ok(200, ann, "GET", path, "")
		if strings.Contains(got, key) {
			t.Fatalf("%s leaks: %s", path, got)
		}
		contains(t, got, "[REDACTED]")
	}
}

func TestCardSaysWhyItDoesNotStart(t *testing.T) {
	e := newEnv(t)
	s := e.seed()
	e.reviewing(s, domain.TaskStateQueued)
	contains(t, e.ok(200, ann, "GET", "/items", ""), `"blocked":"the claude CLI is not ready"`)
}

func TestRunChangesReachTheBoardStream(t *testing.T) {
	e := newEnv(t)
	s := e.seed()
	res := e.stream(ann, "/events", "")
	time.Sleep(300 * time.Millisecond)
	cost := 7.5
	must(t, e.store.SaveRun(bg, &domain.Run{TaskID: s.task.ID, State: domain.RunStateRunning, CostUSD: &cost}))
	readUntil(t, res.Body, `"cost_usd":7.75`)
}

func TestDeletingAManualColumnResumesItsCards(t *testing.T) {
	e := newEnv(t)
	s := e.seed()
	path := fmt.Sprintf("/projects/%d/columns", s.project.ID)
	board := `{"columns":[{"name":"A","statuses":["todo","in_progress","review","needs_human","done"]}`
	var cols []domain.BoardColumn
	must(t, json.Unmarshal([]byte(e.ok(200, ann, "PUT", path, board+`,{"name":"Later","statuses":[]}]}`)), &cols))
	s.todo.ManualColumnID = &cols[1].ID
	must(t, e.store.SaveItem(bg, &s.todo))
	e.ok(200, ann, "PUT", path, board+"]}")
	if want := fmt.Sprintf("[column %d 0]", s.todo.ID); fmt.Sprint(e.orch.calls) != want {
		t.Fatalf("calls = %v, want %s", e.orch.calls, want)
	}
}

func TestSessionEndsWhenTheEmailIsRemoved(t *testing.T) {
	e := newEnv(t)
	e.ok(200, ann, "GET", "/projects", "")
	e.users.emails[ann] = "ann@gone.io"
	e.ok(401, ann, "GET", "/projects", "")
	delete(e.users.emails, ann)
	e.ok(401, ann, "GET", "/projects", "")
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProviderCallsAtSignInHaveADeadline(t *testing.T) {
	h, _ := authRouter(t, &oneUser{}, nil)
	bounded := false
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		_, bounded = r.Context().Deadline()
		return http.DefaultTransport.RoundTrip(r)
	})}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/callback?code=c&state=s", nil)
	req = req.WithContext(context.WithValue(req.Context(), oauth2.HTTPClient, client))
	req.AddCookie(&http.Cookie{Name: "oauth_state", Value: "s"})
	h.ServeHTTP(httptest.NewRecorder(), req)
	if !bounded {
		t.Fatal("the code exchange has no timeout")
	}
}
