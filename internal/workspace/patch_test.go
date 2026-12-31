package workspace

import (
	"errors"
	"strings"
	"testing"
)

// add is a git-format section creating a file.
func add(name, mode, content string) string {
	return "diff --git a/" + name + " b/" + name + "\nnew file mode " + mode +
		"\nindex 0000000..1111111\n--- /dev/null\n+++ b/" + name + "\n@@ -0,0 +1 @@\n+" + content + "\n"
}

func TestValidatePatch(t *testing.T) {
	ok := add("a.txt", "100644", "hi")
	tests := []struct {
		name, patch string
		want        error
	}{
		{"empty", "", ErrEmptyPatch},
		{"blank", " \n\n", ErrEmptyPatch},
		{"plain", ok, nil},
		{"two files", ok + add("dir/b c.txt", "100755", "x"), nil},
		{"git dir", add(".git/config", "100644", "x"), ErrUnsafePath},
		{"nested git dir", add("sub/.GIT/hooks/pre-commit", "100755", "x"), ErrUnsafePath},
		{"git dir alias", add("git~1/config", "100644", "x"), ErrUnsafePath},
		{"git dir trailing dot", add(".git./config", "100644", "x"), ErrUnsafePath},
		{"traversal", add("../x", "100644", "x"), ErrUnsafePath},
		{"inner traversal", add("a/../../x", "100644", "x"), ErrUnsafePath},
		{"absolute", add("/etc/passwd", "100644", "x"), ErrUnsafePath},
		{"quoted git dir", `diff --git "a/\056git/config" "b/\056git/config"` + "\nold mode 100644\nnew mode 100755\n", ErrUnsafePath},
		{"workflow", add(".github/workflows/ci.yml", "100644", "x"), ErrWorkflowChange},
		{"workflow case", add(".GitHub/Workflows/ci.yml", "100644", "x"), ErrWorkflowChange},
		{"github as link", add(".github", "120000", "ci"), ErrWorkflowChange},
		{"other github file", add(".github/CODEOWNERS", "100644", "x"), nil},
		{"rename out of workflows", "diff --git a/.github/workflows/ci.yml b/ci.yml\nsimilarity index 100%\nrename from .github/workflows/ci.yml\nrename to ci.yml\n", ErrWorkflowChange},
		{"rename with spaces", "diff --git a/a b b/c d\nsimilarity index 100%\nrename from a b\nrename to c d\n", nil},
		{"copy", "diff --git a/a b/b\nsimilarity index 100%\ncopy from a\ncopy to b\n", nil},
		{"rename half", "diff --git a/a b/b\nrename from a\n", ErrApply},
		{"submodule", add("lib", "160000", "Subproject commit 1111111"), ErrUnsafePath},
		{"submodule bump", "diff --git a/lib b/lib\nindex 1111111..2222222 160000\n--- a/lib\n+++ b/lib\n@@ -1 +1 @@\n-a\n+b\n", ErrUnsafePath},
		{"safe link", add("d/l", "120000", "../a.txt"), nil},
		{"escaping link", add("l", "120000", "../secret"), ErrUnsafeSymlink},
		{"absolute link", add("l", "120000", "/etc/passwd"), ErrUnsafeSymlink},
		{"link through dir", add("l", "120000", "d/.."), ErrUnsafeSymlink},
		{"link into git", add("l", "120000", ".git/config"), ErrUnsafeSymlink},
		{"empty link", "diff --git a/l b/l\nnew file mode 120000\nindex 0000000..e69de29\n", ErrUnsafeSymlink},
		{"binary link", "diff --git a/l b/l\nnew file mode 120000\nGIT binary patch\nliteral 1\nabc\n\n", ErrUnsafeSymlink},
		{"retargeted link", "diff --git a/l b/l\nindex 1111111..2222222 120000\n--- a/l\n+++ b/l\n@@ -1 +1 @@\n-a\n\\ No newline at end of file\n+../x\n\\ No newline at end of file\n", ErrUnsafeSymlink},
		{"binary", "diff --git a/i b/i\nnew file mode 100644\nindex 0000000..1111111\nGIT binary patch\nliteral 1\nIcmZPo\n\nliteral 0\nHcmV?d\n\n", nil},
		{"binary smuggle", "diff --git a/i b/i\nGIT binary patch\nliteral 1\ndiff --git a/x\n\n", ErrApply},
		{"not git format", "--- a/x\n+++ b/x\n@@ -1 +1 @@\n-a\n+b\n", ErrApply},
		{"hidden second file", ok + "--- a/.git/config\n+++ b/.git/config\n@@ -1 +1 @@\n-a\n+b\n", ErrApply},
		{"names disagree", strings.Replace(ok, "+++ b/a.txt", "+++ b/.git/config", 1), ErrApply},
		{"header disagrees", "diff --git a/x b/y\nold mode 100644\nnew mode 100755\n", ErrApply},
		{"short hunk", strings.Replace(ok, "+1 @@", "+1,5 @@", 1), ErrApply},
		{"bad hunk line", strings.Replace(ok, "+hi", "?hi", 1), ErrApply},
		{"huge count", strings.Replace(ok, "+1 @@", "+1,99999999999999999999 @@", 1), ErrApply},
	}
	for _, tc := range tests {
		if err := ValidatePatch([]byte(tc.patch), 1<<20); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestValidatePatchSizeLimit(t *testing.T) {
	p := []byte(add("a", "100644", "x"))
	if err := ValidatePatch(p, len(p)); err != nil {
		t.Fatalf("at limit: %v", err)
	}
	if err := ValidatePatch(p, len(p)-1); !errors.Is(err, ErrPatchTooLarge) {
		t.Fatalf("over limit: %v", err)
	}
}

func TestActionsAreAsProtectedAsWorkflows(t *testing.T) {
	for _, name := range []string{".github/actions/build/action.yml", ".GitHub/Actions/x.sh", ".github/actions"} {
		if err := ValidatePatch([]byte(add(name, "100644", "x")), 1<<20); !errors.Is(err, ErrWorkflowChange) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
