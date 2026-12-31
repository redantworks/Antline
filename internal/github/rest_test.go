package github

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

const (
	issuesKey = "GET /repos/acme/app/issues"
	pull2     = "GET /repos/acme/app/pulls/2"
	permKey   = "GET /repos/acme/app/collaborators/ann/permission"
)

const pullJSON = `{"number":2,"title":"P","body":null,"state":"open","html_url":"u2","node_id":"PR_x",
"user":{"login":"ann"},"labels":[{"name":"l"}],"draft":true,"merged":false,"mergeable":null,
"head":{"sha":"abc","ref":"feat","repo":{"full_name":"eve/app"}},"base":{"ref":"main","repo":{"full_name":"acme/app"}}}`

const issuesJSON = `[
{"number":2,"state":"open","user":{"login":"ann"},"updated_at":"2026-01-02T00:00:00Z","pull_request":{}},
{"number":1,"title":"I","body":"b","state":"open","html_url":"u1","user":{"login":"bob"},"updated_at":"2026-01-01T00:00:00Z"}]`

type sink struct {
	issues []Issue
	pulls  []Pull
	err    error
}

func (s *sink) IssueSeen(_ context.Context, _ uint, i Issue) error {
	s.issues = append(s.issues, i)
	return s.err
}

func (s *sink) PullSeen(_ context.Context, _ uint, p Pull) error {
	s.pulls = append(s.pulls, p)
	return s.err
}

func pollFake(t *testing.T) *fake {
	f := newFake(t)
	f.on(issuesKey, reply{status: 200, body: issuesJSON, header: map[string]string{"ETag": `W/"v1"`}})
	f.on(pull2, ok(pullJSON))
	f.on(permKey, ok(`{"permission":"write"}`))
	return f
}

func TestPollDeliversAndAdvances(t *testing.T) {
	f := pollFake(t)
	s := &sink{}
	cur, etag, err := Poll(ctx, f.c, 9, ref, time.Time{}, "", s)
	if err != nil {
		t.Fatal(err)
	}
	if !cur.Equal(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)) || etag != `W/"v1"` {
		t.Fatalf("cursor %v etag %q", cur, etag)
	}
	if len(s.issues) != 1 || len(s.pulls) != 1 || s.issues[0].AuthorIsCollaborator {
		t.Fatalf("issues %+v pulls %+v", s.issues, s.pulls)
	}
	p := s.pulls[0]
	if !p.AuthorIsCollaborator || !p.Fork || !p.Draft || p.HeadSHA != "abc" || p.BaseRef != "main" || p.Mergeable != nil || p.Labels[0] != "l" {
		t.Fatalf("pull = %+v", p)
	}
	// First pass must not import closed history.
	first := f.calls(issuesKey)[0]
	if !strings.Contains(first.query, "state=open") || strings.Contains(first.query, "since=") {
		t.Fatalf("query = %s", first.query)
	}

	f.on(issuesKey, reply{status: 304})
	s2 := &sink{}
	cur2, etag2, err := Poll(ctx, f.c, 9, ref, cur, etag, s2)
	if err != nil || !cur2.Equal(cur) || etag2 != etag || len(s2.issues)+len(s2.pulls) != 0 {
		t.Fatalf("304: %v %q %v", cur2, etag2, err)
	}
	last := f.calls(issuesKey)[1]
	if last.header.Get("If-None-Match") != etag || !strings.Contains(last.query, "state=all") || !strings.Contains(last.query, "since=2026-01-02T00%3A00%3A00Z") {
		t.Fatalf("conditional request = %+v", last)
	}
}

func TestPollDropsDuplicateEventsAcrossPages(t *testing.T) {
	f := pollFake(t)
	one := `{"number":1,"state":"open","user":{"login":"bob"},"updated_at":"2026-01-01T00:00:00Z"}`
	f.on(issuesKey, ok("["+strings.Repeat(one+",", perPage-1)+one+"]"), ok("["+one+"]"))
	s := &sink{}
	if _, _, err := Poll(ctx, f.c, 9, ref, time.Time{}, "", s); err != nil {
		t.Fatal(err)
	}
	if len(s.issues) != 1 || len(f.calls(issuesKey)) != 2 {
		t.Fatalf("issues = %d", len(s.issues))
	}
}

func TestPollHoldsCursorOnFailure(t *testing.T) {
	since := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	limited := reply{status: 403, header: map[string]string{"Retry-After": "5"}}
	for name, breakIt := range map[string]func(*fake, *sink){
		"rate limit on list": func(f *fake, _ *sink) { f.on(issuesKey, limited) },
		"rate limit on pull": func(f *fake, _ *sink) { f.on(pull2, limited) },
		"rate limit on perm": func(f *fake, _ *sink) { f.on(permKey, limited) },
		"sink error":         func(_ *fake, s *sink) { s.err = errors.New("db down") },
		"bad json":           func(f *fake, _ *sink) { f.on(issuesKey, ok("{")) },
		"revoked": func(f *fake, _ *sink) {
			f.on("POST /app/installations/1/access_tokens", reply{status: 404})
		},
	} {
		f := pollFake(t)
		s := &sink{}
		breakIt(f, s)
		cur, etag, err := Poll(ctx, f.c, 9, ref, since, "old", s)
		if err == nil || !cur.Equal(since) || etag != "old" {
			t.Errorf("%s: cursor %v etag %q err %v", name, cur, etag, err)
		}
	}
	f := pollFake(t)
	s := &sink{err: errors.New("x")}
	f.on(issuesKey, ok(`[{"number":2,"user":{"login":"ann"},"pull_request":{}}]`))
	if _, _, err := Poll(ctx, f.c, 9, ref, since, "", s); err == nil {
		t.Error("pull sink error lost")
	}
}

func TestIssuePullFiles(t *testing.T) {
	f := pollFake(t)
	// A 404 from the permission lookup means "not a collaborator".
	f.on("GET /repos/acme/app/issues/1", ok(`{"number":1,"user":{"login":"dependabot[bot]"}}`))
	i, err := f.c.Issue(ctx, ref, 1)
	if err != nil || i.AuthorIsCollaborator || i.Labels == nil {
		t.Fatalf("issue = %+v, %v", i, err)
	}
	f.on("GET /repos/acme/app/issues/5", ok(`{"number":5,"user":null}`))
	if _, err := f.c.Issue(ctx, ref, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := f.c.Issue(ctx, ref, 404); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing issue: %v", err)
	}
	p, err := f.c.Pull(ctx, ref, 2)
	if err != nil || p.NodeID != "PR_x" {
		t.Fatalf("pull = %+v, %v", p, err)
	}
	f.on("GET /repos/acme/app/pulls/2/files", ok(`[{"filename":"a"},{"filename":"b","previous_filename":".github/workflows/ci.yml"}]`))
	files, err := f.c.PullFiles(ctx, ref, 2)
	if err != nil || !slices.Equal(files, []string{"a", "b", ".github/workflows/ci.yml"}) {
		t.Fatalf("files = %v, %v", files, err)
	}
	full := "[" + strings.Repeat(`{"filename":"a"},`, perPage-1) + `{"filename":"a"}]`
	f.on("GET /repos/acme/app/pulls/2/files", ok(full))
	if _, err := f.c.PullFiles(ctx, ref, 2); err == nil {
		t.Fatal("truncated file list accepted")
	}
	f.on(pull2, ok("diff --git a b"))
	d, err := f.c.PullDiff(ctx, ref, 2)
	if err != nil || string(d) != "diff --git a b" {
		t.Fatalf("diff = %q, %v", d, err)
	}
	if a := f.calls(pull2); a[len(a)-1].header.Get("Accept") != "application/vnd.github.diff" {
		t.Fatal("wrong Accept")
	}
	f.on(pull2, ok(strings.Repeat("x", maxBody+1)))
	if _, err := f.c.PullDiff(ctx, ref, 2); err == nil {
		t.Fatal("oversize diff truncated silently")
	}
}

func TestBadRepoNameSendsNothing(t *testing.T) {
	f := newFake(t)
	for _, name := range []string{"", "a", "a/..", "../b", "a/b/c", "a/b?x=1"} {
		if err := f.c.CloseIssue(ctx, Ref{InstallationID: 1, FullName: name}, 1); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%q: %v", name, err)
		}
	}
	if len(f.log) != 0 {
		t.Fatal("requests were sent")
	}
}

func TestFindAndCreatePull(t *testing.T) {
	f := pollFake(t)
	f.on("GET /repos/acme/app/pulls", ok(`[{"number":8,"state":"closed"},{"number":2,"state":"open"}]`))
	p, err := f.c.FindPull(ctx, ref, "antline/issue-1")
	if err != nil || p.Number != 2 {
		t.Fatalf("find = %+v, %v", p, err)
	}
	if q := f.calls("GET /repos/acme/app/pulls")[0].query; !strings.Contains(q, "head=acme%3Aantline%2Fissue-1") {
		t.Fatalf("query = %s", q)
	}
	f.on("GET /repos/acme/app/pulls", ok(`[]`))
	if _, err := f.c.FindPull(ctx, ref, "x"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("none: %v", err)
	}

	key := "POST /repos/acme/app/pulls"
	f.on(key, reply{status: 422, body: `{"message":"Draft pull requests are not supported in this repository."}`},
		reply{status: 201, body: pullJSON})
	p, err = f.c.CreatePull(ctx, ref, NewPull{Title: "t", Head: "h", Base: "main", Draft: true})
	if err != nil || p.Number != 2 {
		t.Fatalf("create = %+v, %v", p, err)
	}
	sent := f.calls(key)
	if len(sent) != 2 || !strings.Contains(sent[0].body, `"draft":true`) || !strings.Contains(sent[1].body, `"draft":false`) {
		t.Fatalf("sent = %+v", sent)
	}
	f.on(key, reply{status: 422, body: `{"message":"Validation Failed","errors":[{"message":"A pull request already exists for acme:h."}]}`})
	if _, err := f.c.CreatePull(ctx, ref, NewPull{Draft: true}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("exists: %v", err)
	}
}

func TestReviewAndMergeDetectMovedHead(t *testing.T) {
	f := pollFake(t)
	review := "POST /repos/acme/app/pulls/2/reviews"
	f.on(review, ok(`{}`))
	if err := f.c.Review(ctx, ref, 2, "abc", "APPROVE", "lgtm"); err != nil {
		t.Fatal(err)
	}
	if b := f.calls(review)[0].body; !strings.Contains(b, `"commit_id":"abc"`) {
		t.Fatalf("body = %s", b)
	}
	if err := f.c.Review(ctx, ref, 2, "old", "APPROVE", "x"); !errors.Is(err, ErrHeadMoved) || len(f.calls(review)) != 1 {
		t.Fatalf("moved: %v", err)
	}
	for _, bad := range [][2]string{{"abc", "DISMISS"}, {"", "COMMENT"}} {
		if err := f.c.Review(ctx, ref, 2, bad[0], bad[1], "x"); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%v: %v", bad, err)
		}
	}

	merge := "PUT /repos/acme/app/pulls/2/merge"
	f.on(merge, ok(`{"merged":true}`))
	if err := f.c.Merge(ctx, ref, 2, "abc"); err != nil {
		t.Fatal(err)
	}
	if b := f.calls(merge)[0].body; b != `{"sha":"abc"}` {
		t.Fatalf("body = %s", b)
	}
	for status, want := range map[int]error{409: ErrHeadMoved, 405: ErrMergeRefused, 403: ErrMergeRefused, 422: ErrMergeRefused} {
		f.on(merge, reply{status: status, body: `{"message":"nope"}`})
		if err := f.c.Merge(ctx, ref, 2, "abc"); !errors.Is(err, want) {
			t.Errorf("%d: %v", status, err)
		}
	}
	if err := f.c.Merge(ctx, ref, 2, ""); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("unpinned merge: %v", err)
	}
}

func TestChecks(t *testing.T) {
	f := newFake(t)
	f.on("GET /repos/acme/app/commits/abc/check-runs", ok(`{"check_runs":[
	{"name":"a","status":"completed","conclusion":"success"},{"name":"b","status":"completed","conclusion":"skipped"},
	{"name":"c","status":"completed","conclusion":"neutral"},{"name":"d","status":"in_progress","conclusion":null},
	{"name":"e","status":"completed","conclusion":"cancelled"}]}`))
	f.on("GET /repos/acme/app/commits/abc/status", ok(`{"statuses":[
	{"context":"s1","state":"success"},{"context":"s2","state":"pending"},{"context":"s3","state":"error"}]}`))
	got, err := f.c.Checks(ctx, ref, "abc")
	if err != nil || got.Total != 8 || got.Pending != 2 || got.Failed != 2 || !slices.Equal(got.Names, []string{"e", "s3"}) {
		t.Fatalf("checks = %+v, %v", got, err)
	}
	f.on("GET /repos/acme/app/commits/abc/status", reply{status: 404})
	if _, err := f.c.Checks(ctx, ref, "abc"); err == nil {
		t.Fatal("status error ignored")
	}
	if _, err := f.c.Checks(ctx, ref, "none"); err == nil {
		t.Fatal("check-run error ignored")
	}
}

func TestMarkReadyCommentClose(t *testing.T) {
	f := newFake(t)
	f.on("POST /graphql", ok(`{"data":{}}`))
	if err := f.c.MarkReady(ctx, ref, "PR_x"); err != nil {
		t.Fatal(err)
	}
	if b := f.calls("POST /graphql")[0].body; !strings.Contains(b, "markPullRequestReadyForReview") || !strings.Contains(b, `"id":"PR_x"`) {
		t.Fatalf("body = %s", b)
	}
	f.on("POST /graphql", ok(`{"errors":[{"message":"bad node"}]}`))
	if err := f.c.MarkReady(ctx, ref, "x"); err == nil || !strings.Contains(err.Error(), "bad node") {
		t.Fatalf("graphql error: %v", err)
	}
	var rl *RateLimitError
	f.on("POST /graphql", ok(`{"errors":[{"type":"RATE_LIMITED","message":"slow"}]}`))
	if err := f.c.MarkReady(ctx, ref, "x"); !errors.As(err, &rl) {
		t.Fatalf("graphql limit: %v", err)
	}

	f = newFake(t)
	f.on("PATCH /repos/acme/app/issues/3", ok(`{}`))
	if err := f.c.CloseIssue(ctx, ref, 3); err != nil {
		t.Fatal(err)
	}
	if b := f.calls("PATCH ")[0].body; b != `{"state":"closed","state_reason":"completed"}` {
		t.Fatalf("body = %s", b)
	}
	f.on(comment, reply{status: 201, body: `{}`})
	if err := f.c.Comment(ctx, ref, 3, "done"); err != nil {
		t.Fatal(err)
	}
}

func TestCanWrite(t *testing.T) {
	// "maintain" is reported as "write" in the permission field.
	for perm, want := range map[string]bool{"admin": true, "write": true, "read": false, "none": false} {
		f := newFake(t)
		f.on(permKey, reply{status: 502}, ok(`{"permission":"`+perm+`"}`))
		got, err := f.c.CanWrite(ctx, ref, "ann")
		if err != nil || got != want {
			t.Errorf("%s: %v, %v", perm, got, err)
		}
	}
	f := newFake(t)
	if got, err := f.c.CanWrite(ctx, ref, "stranger"); got || err != nil {
		t.Errorf("404: %v, %v", got, err)
	}
	if got, err := f.c.CanWrite(ctx, ref, ""); got || err != nil {
		t.Errorf("empty login: %v, %v", got, err)
	}
	f.on(permKey, reply{status: 403, body: `{"message":"no"}`})
	if got, err := f.c.CanWrite(ctx, ref, "ann"); got || err == nil {
		t.Errorf("403 must be an error: %v, %v", got, err)
	}
}

// Given a pull request opened by an App, when it is read, then no permission
// request is made.
func TestPullByAnAppSkipsThePermissionLookup(t *testing.T) {
	f := pollFake(t)
	f.on(pull2, ok(strings.Replace(pullJSON, `"login":"ann"`, `"login":"antline[bot]"`, 1)))
	p, err := f.c.Pull(ctx, ref, 2)
	if err != nil || p.AuthorIsCollaborator {
		t.Fatalf("pull = %+v, %v", p, err)
	}
	if n := len(f.calls("GET /repos/acme/app/collaborators/antline[bot]/permission")); n != 0 {
		t.Fatalf("lookups = %d", n)
	}
}
