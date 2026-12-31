package workspace

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

var ctx = context.Background()

func sh(t *testing.T, dir, script string) string {
	t.Helper()
	cmd := exec.Command("sh", "-ec", script)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
	return strings.TrimSpace(string(out))
}

// fixture is a remote repository and a mirror of it.
func fixture(t *testing.T) (m *mirrors, r Repo, work, base string) {
	t.Helper()
	root := t.TempDir()
	work = filepath.Join(root, "work")
	origin := filepath.Join(root, "origin.git")
	sh(t, root, "git init -q -b main work && git init -q --bare -b main origin.git")
	sh(t, work, "echo one > a.txt && mkdir d && echo x > d/f && git add -A && git commit -qm base && git push -q "+origin+" main")
	m = NewMirrors(filepath.Join(root, "data")).(*mirrors)
	m.backoff = time.Millisecond
	if err := os.MkdirAll(m.root, 0o700); err != nil {
		t.Fatal(err)
	}
	r = Repo{ProjectID: 7, CloneURL: origin}
	if err := m.Fetch(ctx, r); err != nil {
		t.Fatal(err)
	}
	base, err := m.Resolve(ctx, 7, "main")
	if err != nil {
		t.Fatal(err)
	}
	return m, r, work, base
}

func job(t *testing.T, m *mirrors, base string, patch []byte) (*JobDir, error) {
	t.Helper()
	var bundle bytes.Buffer
	if err := m.Bundle(ctx, 7, base, &bundle); err != nil {
		t.Fatal(err)
	}
	j, err := PrepareJob(ctx, t.TempDir(), &bundle, base, patch)
	if j != nil {
		t.Cleanup(func() { _ = j.Close() })
	}
	return j, err
}

// patchOf runs script in a fresh job tree and returns the resulting diff.
func patchOf(t *testing.T, m *mirrors, base, script string) []byte {
	t.Helper()
	j, err := job(t, m, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	sh(t, j.Dir(), script)
	p, err := diffOf(j)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestImplementVerifyPush(t *testing.T) {
	m, r, work, base := fixture(t)
	patch := patchOf(t, m, base, `echo two > a.txt; rm d/f; printf '\000\001' > bin; echo n > "new file"; ln -s a.txt link; printf '#!/bin/sh\n' > run; chmod +x run`)
	if err := ValidatePatch(patch, domain.MaxPatchBytes); err != nil {
		t.Fatalf("own diff rejected: %v\n%s", err, patch)
	}
	verify, err := job(t, m, base, patch)
	if err != nil {
		t.Fatal(err)
	}
	if got := sh(t, verify.Dir(), "cat a.txt link; test -x run; test ! -e d/f; wc -c < bin"); got != "two\ntwo\n2" {
		t.Fatalf("applied tree: %q", got)
	}

	req := CommitRequest{BaseSHA: base, Branch: "antline/issue-1", Message: "fix: $(touch pwned)\n", AuthorName: "bot", AuthorEmail: "b@x", Patch: patch}
	sha, err := m.CommitPush(ctx, r, req)
	if err != nil {
		t.Fatal(err)
	}
	got := sh(t, r.CloneURL, "git log -1 --format='%H %an %s' antline/issue-1")
	if got != sha+" bot fix: $(touch pwned)" {
		t.Fatalf("pushed %q", got)
	}
	if err := m.Fetch(ctx, r, "antline/issue-1"); err != nil {
		t.Fatal(err)
	}
	diff, err := m.Diff(ctx, 7, base, sha)
	if err != nil || !bytes.Contains(diff, []byte("+two")) {
		t.Fatalf("diff %v: %s", err, diff)
	}

	// Someone else moves the branch: no force push.
	sh(t, work, "git fetch -q "+r.CloneURL+" antline/issue-1 && git checkout -q FETCH_HEAD && echo y > y && git add y && git commit -qm y && git push -q "+r.CloneURL+" HEAD:antline/issue-1")
	req.Message = "again"
	if _, err := m.CommitPush(ctx, r, req); !errors.Is(err, ErrPushRejected) {
		t.Fatalf("got %v", err)
	}
	if err := m.Remove(ctx, 7); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Resolve(ctx, 7, "main"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("after remove: %v", err)
	}
}

func TestMirrorErrors(t *testing.T) {
	m, r, _, base := fixture(t)
	good := []byte(add("z", "100644", "z"))
	req := CommitRequest{BaseSHA: base, Branch: "b", Message: "m", AuthorName: "a", AuthorEmail: "a@x", Patch: good}
	check := func(name string, err, want error) {
		t.Helper()
		if err == nil || (want != nil && !errors.Is(err, want)) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err := m.Resolve(ctx, 7, "nope")
	check("unknown ref", err, domain.ErrNotFound)
	check("missing remote ref", m.Fetch(ctx, r, "gone"), domain.ErrNotFound)
	check("option as ref", m.Fetch(ctx, r, "a b"), domain.ErrInvalidInput)
	check("option as url", m.Fetch(ctx, Repo{ProjectID: 7, CloneURL: "--upload-pack=x"}), domain.ErrInvalidInput)
	check("plain http", m.Fetch(ctx, Repo{ProjectID: 7, CloneURL: "http://example.com/r"}), domain.ErrInvalidInput)
	check("url credentials", m.Fetch(ctx, Repo{ProjectID: 7, CloneURL: "https://u:p@example.com/r"}), domain.ErrInvalidInput)
	check("ext transport", m.Fetch(ctx, Repo{ProjectID: 7, CloneURL: "ext::sh -c touch% x"}), nil)
	check("bundle sha", m.Bundle(ctx, 7, "main", io.Discard), nil)
	_, err = m.Diff(ctx, 7, "--output=x", base)
	check("diff sha", err, nil)

	for name, change := range map[string]func(*CommitRequest){
		"base":     func(c *CommitRequest) { c.BaseSHA = "main" },
		"unknown":  func(c *CommitRequest) { c.BaseSHA = strings.Repeat("a", 40) },
		"branch":   func(c *CommitRequest) { c.Branch = "a..b" },
		"unsafe":   func(c *CommitRequest) { c.Patch = []byte(add(".git/x", "100644", "x")) },
		"no apply": func(c *CommitRequest) { c.Patch = []byte(add("a.txt", "100644", "x")) },
	} {
		bad := req
		change(&bad)
		_, err := m.CommitPush(ctx, r, bad)
		check(name, err, nil)
	}
	missing := Repo{ProjectID: 9, CloneURL: r.CloneURL}
	_, err = m.CommitPush(ctx, missing, req)
	check("no mirror", err, domain.ErrNotFound)
	check("bundle no mirror", m.Bundle(ctx, 9, base, io.Discard), domain.ErrNotFound)
	_, err = m.Diff(ctx, 9, base, base)
	check("diff no mirror", err, domain.ErrNotFound)
}

func TestTokenInEnvironmentOnlyWithRetryAndScrub(t *testing.T) {
	var calls atomic.Int32
	var auth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		auth.Store(r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	m := NewMirrors(t.TempDir()).(*mirrors)
	m.backoff = time.Millisecond
	const token = "tok-secret-123456"
	err := m.Fetch(ctx, Repo{ProjectID: 1, CloneURL: srv.URL + "/r.git", Token: token})
	if err == nil || strings.Contains(err.Error(), token) {
		t.Fatalf("error: %v", err)
	}
	if calls.Load() != networkAttempts || auth.Load() != "Basic "+basic(token) {
		t.Fatalf("calls %d, auth %v", calls.Load(), auth.Load())
	}
	config, err := os.ReadFile(filepath.Join(m.path(1), "config"))
	if err != nil || bytes.Contains(config, []byte(basic(token))) {
		t.Fatalf("token on disk: %v %s", err, config)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := m.retry(canceled, func() error { return io.EOF }); !errors.Is(err, context.Canceled) {
		t.Fatalf("retry: %v", err)
	}
	if got := scrub(io.EOF, "x"); !errors.Is(got, io.EOF) {
		t.Fatalf("scrub lost the cause: %v", got)
	}
}

// A job writes hooks, config and nested repositories that would run commands.
func TestDiffNeverRunsJobConfiguration(t *testing.T) {
	m, _, _, base := fixture(t)
	marker := filepath.Join(t.TempDir(), "ran")
	j, err := job(t, m, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	sh(t, j.Dir(), `
evil="touch `+marker+`"
printf '#!/bin/sh\n%s\n' "$evil" > .git/hooks/post-index-change; chmod +x .git/hooks/post-index-change
git config core.fsmonitor "$evil"; git config core.hooksPath .git/hooks
git config filter.x.clean "$evil"; echo '* filter=x diff=x' > .gitattributes; git config diff.x.textconv "$evil"
git init -q sub && echo s > sub/s && git -C sub add s && git -C sub commit -qm s && git -C sub config core.fsmonitor "$evil"
rm -f `+marker+`
echo two > a.txt`)
	patch, err := diffOf(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("job configuration was executed")
	}
	if bytes.Contains(patch, []byte("Subproject")) || !bytes.Contains(patch, []byte("sub/s")) {
		t.Fatalf("nested repository: %s", patch)
	}
	if err := ValidatePatch(patch, domain.MaxPatchBytes); err != nil {
		t.Fatal(err)
	}
}

func TestMaliciousAgentTrees(t *testing.T) {
	m, _, _, base := fixture(t)
	for name, tc := range map[string]struct {
		script string
		want   error
	}{
		"workflow":     {"mkdir -p .github/workflows && echo x > .github/workflows/x.yml", ErrWorkflowChange},
		"escape link":  {"ln -s ../../secret l", ErrUnsafeSymlink},
		"link chain":   {"ln -s . here && ln -s here/.. out", ErrUnsafeSymlink},
		"nothing done": {"true", ErrEmptyPatch},
	} {
		patch := patchOf(t, m, base, tc.script)
		if err := ValidatePatch(patch, domain.MaxPatchBytes); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Cases only the applied tree can show.
func TestApplyChecksResult(t *testing.T) {
	m, r, work, _ := fixture(t)
	sh(t, work, "mkdir -p deep/er && ln -s ../../a.txt deep/er/up && ln -s x/.. later && git add -A && git commit -qm links && git push -q "+r.CloneURL+" main")
	if err := m.Fetch(ctx, r); err != nil {
		t.Fatal(err)
	}
	base, err := m.Resolve(ctx, 7, "main")
	if err != nil {
		t.Fatal(err)
	}
	for name, patch := range map[string]string{
		"moved link":      "diff --git a/deep/er/up b/up\nsimilarity index 100%\nrename from deep/er/up\nrename to up\n",
		"activated chain": add("x", "120000", "d") + "\\ No newline at end of file\n" + add("y", "100644", "y"),
	} {
		if name == "activated chain" {
			patch = strings.Replace(add("x", "120000", "."), "+.\n", "+.\n\\ No newline at end of file\n", 1)
		}
		if _, err := job(t, m, base, []byte(patch)); !errors.Is(err, ErrUnsafeSymlink) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := job(t, m, base, []byte(add("a.txt", "100644", "x"))); !errors.Is(err, ErrApply) {
		t.Errorf("conflict: %v", err)
	}
	if _, err := job(t, m, base, []byte(add(".git/x", "100644", "x"))); !errors.Is(err, ErrUnsafePath) {
		t.Errorf("unsafe: %v", err)
	}
}

func TestEscapesLoop(t *testing.T) {
	dir := t.TempDir()
	sh(t, dir, "ln -s b a && ln -s a b && ln -s .git g")
	for _, link := range []string{"a", "g"} {
		if !escapes(dir, link) {
			t.Errorf("%s should be unsafe", link)
		}
	}
}

func TestPrepareJobEdges(t *testing.T) {
	root := t.TempDir()
	if _, err := PrepareJob(ctx, root, strings.NewReader("junk"), "main", nil); err == nil {
		t.Error("ref instead of sha accepted")
	}
	if _, err := PrepareJob(ctx, root, strings.NewReader("junk"), strings.Repeat("a", 40), nil); err == nil {
		t.Error("broken bundle accepted")
	}
	if _, err := PrepareJob(ctx, root, nil, "", []byte("x")); err == nil {
		t.Error("patch without bundle accepted")
	}
	j, err := PrepareJob(ctx, root, nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := diffOf(j); p != nil || err != nil {
		t.Errorf("empty job diff: %q %v", p, err)
	}
	sh(t, j.Dir(), "mkdir -p ro/in && chmod 500 ro/in ro")
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	if left, err := os.ReadDir(root); err != nil || len(left) != 0 {
		t.Fatalf("left behind: %v %v", left, err)
	}
}

func TestDiffRefusesReplacedTreeAndHugeOutput(t *testing.T) {
	m, _, _, base := fixture(t)
	j, err := job(t, m, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	sh(t, j.Dir(), "head -c 7000000 /dev/urandom > big")
	if _, err := diffOf(j); !errors.Is(err, ErrPatchTooLarge) {
		t.Fatalf("huge: %v", err)
	}
	sh(t, j.Dir(), "cd .. && mv repo old && ln -s /etc repo")
	if _, err := diffOf(j); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("replaced: %v", err)
	}
}

func diffOf(j *JobDir) ([]byte, error) {
	patch, _, err := j.DiffScan(context.Background(), nil)
	return patch, err
}
