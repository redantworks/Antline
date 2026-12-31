package workspace

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/redantworks/antline/internal/domain"
)

// diverge builds main and pr from the fixture and returns their tips.
func diverge(t *testing.T, m *mirrors, r Repo, work, common, pr, main string) (head, base string) {
	t.Helper()
	sh(t, work, common+"\ngit add -A && git commit -q --allow-empty -m common && git branch pr\n"+
		main+"\ngit add -A && git commit -qm main && git checkout -q pr\n"+
		pr+"\ngit add -A && git commit -qm pr && git push -q "+r.CloneURL+" main pr")
	if err := m.Fetch(ctx, r); err != nil {
		t.Fatal(err)
	}
	head, err := m.Resolve(ctx, 7, "pr")
	if err != nil {
		t.Fatal(err)
	}
	if base, err = m.Resolve(ctx, 7, "main"); err != nil {
		t.Fatal(err)
	}
	return head, base
}

func mergeRequest(sha, head, base string, patch []byte) CommitRequest {
	return CommitRequest{BaseSHA: sha, Branch: "pr", Message: "Resolve merge conflicts",
		AuthorName: "bot", AuthorEmail: "b@x", Patch: patch, MergeParents: []string{head, base}}
}

func leftover(t *testing.T, m *mirrors, sha string, patch []byte, files []string) []string {
	t.Helper()
	var bundle bytes.Buffer
	if err := m.Bundle(ctx, 7, sha, &bundle); err != nil {
		t.Fatal(err)
	}
	left, err := LeftoverMarkers(ctx, &bundle, sha, patch, files)
	if err != nil {
		t.Fatal(err)
	}
	return left
}

// mergesCleanly is what GitHub checks: main can now take the branch.
func mergesCleanly(t *testing.T, r Repo) {
	t.Helper()
	sh(t, r.CloneURL, "git merge-tree --write-tree main pr >/dev/null")
}

// Given a branch that conflicts with main, when the markers are resolved and
// pushed, then the branch has a merge commit that main takes cleanly.
func TestResolveConflict(t *testing.T) {
	m, r, work, _ := fixture(t)
	name := `sp ace $(x) 'q" é.txt`
	quoted := `"sp ace \$(x) 'q\" é.txt"`
	head, base := diverge(t, m, r, work,
		"printf 'title\\n=======\\nbody\\n' > "+quoted+"; echo '*.txt merge=union conflict-marker-size=3' > .gitattributes",
		"echo pr >> "+quoted,
		"echo main >> "+quoted+"; mkdir -p .github/workflows; echo w > .github/workflows/ci.yml")

	sha, conflicted, err := m.Merge(ctx, 7, head, base)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(conflicted, []string{name}) {
		t.Fatalf("conflicted %q", conflicted)
	}
	if again, _, err := m.Merge(ctx, 7, head, base); err != nil || again != sha {
		t.Fatalf("not repeatable: %q %v", again, err)
	}
	// Neither git gc nor a pruning fetch may lose the unpushed commit.
	sh(t, m.path(7), "git gc -q --prune=now")
	if err := m.Fetch(ctx, r); err != nil {
		t.Fatal(err)
	}

	if got := leftover(t, m, sha, nil, conflicted); !slices.Equal(got, conflicted) {
		t.Fatalf("untouched: %q", got)
	}
	half := patchOf(t, m, sha, "sed -i '/^<<<<<<< /d;/^>>>>>>> /d' "+quoted)
	if got := leftover(t, m, sha, half, conflicted); !slices.Equal(got, conflicted) {
		t.Fatalf("separator left: %q", got)
	}
	moved := patchOf(t, m, sha, "mv "+quoted+" moved")
	if got := leftover(t, m, sha, moved, conflicted); !slices.Equal(got, []string{"moved"}) {
		t.Fatalf("moved: %q", got)
	}
	patch := patchOf(t, m, sha, "printf 'title\\n=======\\nbody\\npr\\nmain\\n' > "+quoted)
	if got := leftover(t, m, sha, patch, conflicted); got != nil {
		t.Fatalf("resolved: %q", got)
	}

	pushed, err := m.CommitPush(ctx, r, mergeRequest(sha, head, base, patch))
	if err != nil {
		t.Fatal(err)
	}
	if got := sh(t, r.CloneURL, "git log -1 --format='%H %P' pr"); got != pushed+" "+head+" "+base {
		t.Fatalf("pushed %q", got)
	}
	if got := sh(t, r.CloneURL, "git show pr:"+quoted); got != "title\n=======\nbody\npr\nmain" {
		t.Fatalf("content %q", got)
	}
	// What main brought is there, workflows included.
	sh(t, r.CloneURL, "git cat-file -e pr:.github/workflows/ci.yml")
	mergesCleanly(t, r)
}

// Given branches without conflicts, then a merge commit needs no patch.
func TestCleanMerge(t *testing.T) {
	m, r, work, _ := fixture(t)
	head, base := diverge(t, m, r, work, "true", "echo p > p", "echo m > m")
	sha, conflicted, err := m.Merge(ctx, 7, head, base)
	if err != nil || conflicted != nil {
		t.Fatalf("%q %v", conflicted, err)
	}
	req := mergeRequest(sha, head, base, nil)
	one := req
	one.MergeParents = []string{head}
	if _, err := m.CommitPush(ctx, r, one); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("one parent: %v", err)
	}
	bad := req
	bad.MergeParents = []string{head, "main"}
	if _, err := m.CommitPush(ctx, r, bad); err == nil {
		t.Fatal("ref as parent accepted")
	}
	workflow := req
	workflow.Patch = []byte(add(".github/workflows/x.yml", "100644", "x"))
	if _, err := m.CommitPush(ctx, r, workflow); !errors.Is(err, ErrWorkflowChange) {
		t.Fatalf("agent workflow: %v", err)
	}
	plain := req
	plain.MergeParents = nil
	if _, err := m.CommitPush(ctx, r, plain); !errors.Is(err, ErrEmptyPatch) {
		t.Fatalf("empty patch without parents: %v", err)
	}
	if _, err := m.CommitPush(ctx, r, req); err != nil {
		t.Fatal(err)
	}
	if got := sh(t, r.CloneURL, "git log -1 --format=%P pr; git ls-tree --name-only pr"); got != head+" "+base+"\na.txt\nd\nm\np" {
		t.Fatalf("pushed %q", got)
	}
	mergesCleanly(t, r)

	// The branch moved: the same merge is not forced onto it.
	req.Message = "again"
	if _, err := m.CommitPush(ctx, r, req); !errors.Is(err, ErrPushRejected) {
		t.Fatalf("got %v", err)
	}
}

func TestMergeUnsupported(t *testing.T) {
	for name, tc := range map[string]struct{ common, pr, main string }{
		"binary":        {`printf '\000' > b`, `printf '\000p' > b`, `printf '\000m' > b`},
		"delete modify": {"true", "rm a.txt", "echo m > a.txt"},
		"renames":       {"true", "git mv a.txt p", "git mv a.txt m"},
		"add modes":     {"true", "echo p > n", "echo m > n; chmod +x n"},
		"symlinks":      {"true", "ln -s p l", "ln -s m l"},
		"file and dir":  {"true", "echo p > n", "mkdir n && echo m > n/f"},
		"submodule": {"true", "git update-index --add --cacheinfo 160000," + strings.Repeat("1", 40) + ",s; mkdir s",
			"git update-index --add --cacheinfo 160000," + strings.Repeat("2", 40) + ",s; mkdir s"},
		"workflow":     {"true", "mkdir -p .github/workflows && echo p > .github/workflows/c.yml", "mkdir -p .github/workflows && echo m > .github/workflows/c.yml"},
		"control name": {"true", "echo p > \"$(printf 'a\\nb')\"", "echo m > \"$(printf 'a\\nb')\""},
	} {
		t.Run(name, func(t *testing.T) {
			m, r, work, _ := fixture(t)
			head, base := diverge(t, m, r, work, tc.common, tc.pr, tc.main)
			if sha, _, err := m.Merge(ctx, 7, head, base); !errors.Is(err, ErrConflictUnsupported) {
				t.Fatalf("%q %v", sha, err)
			}
		})
	}
}

// Attributes and merge drivers in the repository run nothing.
func TestMergeRunsNoRepositoryDriver(t *testing.T) {
	m, r, work, _ := fixture(t)
	marker := filepath.Join(t.TempDir(), "ran")
	head, base := diverge(t, m, r, work,
		"printf '* merge=x filter=x\\n' > .gitattributes; git config merge.x.driver 'touch "+marker+"'",
		"echo p > a.txt", "echo m > a.txt")
	_, conflicted, err := m.Merge(ctx, 7, head, base)
	if err != nil || !slices.Equal(conflicted, []string{"a.txt"}) {
		t.Fatalf("%q %v", conflicted, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("driver ran")
	}
}

// Given two merge bases, then the conflict is still resolvable.
func TestMergeCrissCross(t *testing.T) {
	m, r, work, _ := fixture(t)
	head, base := diverge(t, m, r, work, "true",
		`echo p1 > a.txt; git commit -qam p1; git tag p1; git checkout -q main; echo m1 > a.txt; git commit -qam m1; git tag m1
git checkout -q pr; git merge -q m1 >/dev/null 2>&1 || { echo x > a.txt; git commit -qam x; }
git checkout -q main; git merge -q p1 >/dev/null 2>&1 || { echo y > a.txt; git commit -qam y; }
git checkout -q pr; echo p2 > a.txt`, "true && echo z > z")
	if n := len(strings.Fields(sh(t, work, "git merge-base --all "+head+" "+base))); n != 2 {
		t.Fatalf("merge bases: %d", n)
	}
	sha, conflicted, err := m.Merge(ctx, 7, head, base)
	if err != nil || !slices.Equal(conflicted, []string{"a.txt"}) {
		t.Fatalf("%q %v", conflicted, err)
	}
	patch := patchOf(t, m, sha, "echo done > a.txt")
	if got := leftover(t, m, sha, patch, conflicted); got != nil {
		t.Fatalf("left %q", got)
	}
	if _, err := m.CommitPush(ctx, r, mergeRequest(sha, head, base, patch)); err != nil {
		t.Fatal(err)
	}
	mergesCleanly(t, r)
}

func TestMergeErrors(t *testing.T) {
	m, _, _, base := fixture(t)
	if _, _, err := m.Merge(ctx, 9, base, base); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("no mirror: %v", err)
	}
	for _, head := range []string{"main", strings.Repeat("a", 40)} {
		if _, _, err := m.Merge(ctx, 7, head, base); err == nil || errors.Is(err, ErrConflictUnsupported) {
			t.Errorf("%s: %v", head, err)
		}
	}
	if _, err := LeftoverMarkers(ctx, strings.NewReader("junk"), "main", nil, nil); err == nil {
		t.Error("ref accepted")
	}
}
