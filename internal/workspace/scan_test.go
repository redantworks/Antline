package workspace

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/redantworks/antline/internal/pkg/redact"
)

func TestBinaryContentsAreScanned(t *testing.T) {
	m, r, work, _ := fixture(t)
	// Assembled here so that secret scanners ignore this file.
	old, token := "sk-"+strings.Repeat("old0", 8), "sk-"+strings.Repeat("new1", 8)
	sh(t, work, "echo key="+old+" > sample.txt && git add sample.txt && git commit -qm s && git push -q "+r.CloneURL+" main")
	if err := m.Fetch(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	base := sh(t, work, "git rev-parse HEAD")
	var bundle bytes.Buffer
	if err := m.Bundle(context.Background(), 7, base, &bundle); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, file, content string
		leak                bool
	}{
		{"binary", "logo.bin", "\x00" + token, true},
		{"file name", token + ".txt", "x\n", true},
		{"sample already there", "sample.txt", "key=" + old + "\nmore\n", false},
		{"sample moved", "moved.txt", "key=" + old + "\n", false},
		{"clean", "logo.bin", "\x00plain", false},
	} {
		j, err := job(t, m, base, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tt.name == "sample moved" {
			if err := os.Remove(filepath.Join(j.Dir(), "sample.txt")); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(j.Dir(), tt.file), []byte(tt.content), 0o600); err != nil {
			t.Fatal(err)
		}
		patch, leaked, err := j.DiffScan(context.Background(), redact.New())
		if err != nil || leaked != tt.leak {
			t.Errorf("%s: DiffScan leaked=%v %v", tt.name, leaked, err)
		}
		if tt.name == "binary" && bytes.Contains(patch, []byte(token)) {
			t.Error("the binary patch is not compressed: this test proves nothing")
		}
		got, err := PatchLeaks(context.Background(), bytes.NewReader(bundle.Bytes()), base, patch, redact.New())
		if err != nil || got != tt.leak {
			t.Errorf("%s: PatchLeaks=%v %v", tt.name, got, err)
		}
	}
	_, err := PatchLeaks(context.Background(), bytes.NewReader(bundle.Bytes()), base, []byte("junk"), redact.New())
	if !errors.Is(err, ErrApply) {
		t.Errorf("junk patch: %v", err)
	}
}
