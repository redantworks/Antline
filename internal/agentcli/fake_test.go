package agentcli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

// fake is a shell script standing in for a CLI. It logs "argv|stdin" per call to
// $HOME/calls and its environment to $HOME/env, then runs body.
type fake struct{ home, bin string }

func newFake(t *testing.T, body string) fake {
	t.Helper()
	home := t.TempDir()
	bin := filepath.Join(home, "fake-cli")
	script := "#!/bin/sh\nprintf '%s|%s\\n' \"$*\" \"$(cat)\" >> \"$HOME/calls\"\nenv > \"$HOME/env\"\n" + body + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return fake{home, bin}
}

func (f fake) adapter(t *testing.T, name domain.CLIName) Adapter {
	t.Helper()
	a, err := New(name, Options{Path: f.bin, Home: f.home})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (f fake) calls(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.home, "calls"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return slices.Collect(func(yield func(string) bool) {
		for line := range strings.Lines(string(raw)) {
			if !yield(strings.TrimSuffix(line, "\n")) {
				return
			}
		}
	})
}

func (f fake) write(t *testing.T, rel, content string) {
	t.Helper()
	p := filepath.Join(f.home, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// fastRetry shortens the backoff and, if timeout > 0, the probe timeout.
func fastRetry(t *testing.T, timeout time.Duration) {
	t.Helper()
	oldT, oldB := probeTimeout, retryBackoff
	retryBackoff = time.Millisecond
	if timeout > 0 {
		probeTimeout = timeout
	}
	t.Cleanup(func() { probeTimeout, retryBackoff = oldT, oldB })
}
