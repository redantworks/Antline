package workspace

import (
	"slices"
	"testing"
)

// Given a patch with a rename and an edit, then every touched name is listed.
func TestPatchFiles(t *testing.T) {
	patch := "diff --git a/old.go b/new.go\nsimilarity index 100%\nrename from old.go\nrename to new.go\n" +
		"diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-x\n+y\n"
	got, err := PatchFiles([]byte(patch))
	if err != nil || !slices.Equal(got, []string{"a.go", "new.go", "old.go"}) {
		t.Fatalf("files = %q, %v", got, err)
	}
}
