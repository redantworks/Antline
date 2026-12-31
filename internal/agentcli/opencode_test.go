package agentcli

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/redantworks/antline/internal/domain"
)

// openCodeFake lists the given logins, and only free models in an empty data
// directory.
func openCodeFake(t *testing.T, logins string) fake {
	t.Helper()
	return newFake(t, `case "$1" in
--version) echo v1 ;;
auth) echo '`+logins+`' ;;
models) echo opencode/big-pickle; [ -n "$XDG_DATA_HOME" ] || echo opencode/paid ;;
esac`)
}

const (
	oldConsole = `{"id":"opencode","connections":[{"type":"credential","id":"a","status":{"status":"needs_auth"}}]}`
	goodOpenAI = `{"id":"openai","connections":[{"type":"credential","id":"b"}]}`
)

func TestOpenCodeLogins(t *testing.T) {
	free, all := []string{"opencode/big-pickle"}, []string{"opencode/big-pickle", "opencode/paid"}
	tests := []struct {
		name, logins, detail string
		models               []string
		ignored              map[string]bool // by job model
	}{
		{"none", `[]`, "Free models only", all, map[string]bool{"": false}},
		{"working", `[` + goodOpenAI + `]`, "", all, map[string]bool{"": false, "opencode/big-pickle": false}},
		{"expired", `[` + oldConsole + `]`, "expired", free,
			map[string]bool{"": true, "opencode/big-pickle": true, "opencode/paid": false}},
		{"console expired, other works", `[` + oldConsole + `,` + goodOpenAI + `]`, "expired", all,
			map[string]bool{"": false, "opencode/big-pickle": true, "openai/x": false}},
	}
	ctx := context.Background()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := openCodeFake(t, tt.logins)
			f.write(t, ".local/share/opencode/opencode.db", "db")
			a := f.adapter(t, domain.CLIOpenCode)
			s, err := a.Check(ctx)
			if err != nil || s.State != domain.CLIStateReady || !strings.Contains(s.Detail, tt.detail) || (tt.detail == "") != (s.Detail == "") {
				t.Errorf("check: %+v %v", s, err)
			}
			// Without $XDG_DATA_HOME the fake also lists a paid model.
			if got, err := a.Models(ctx); err != nil || !slices.Equal(got, tt.models) {
				t.Errorf("models: %v %v", got, err)
			}
			for model, want := range tt.ignored {
				_, env, stdin, err := a.Command(Job{Prompt: "p", Model: model, Mode: domain.JobModeReadOnly})
				if err != nil {
					t.Fatal(err)
				}
				got := slices.ContainsFunc(env, func(e string) bool { return strings.HasPrefix(e, "XDG_DATA_HOME="+f.home) })
				if got != want {
					t.Errorf("model %q: login ignored = %v, want %v", model, got, want)
				}
				if in, err := io.ReadAll(stdin); err != nil || string(in) != "p" {
					t.Errorf("stdin = %q %v", in, err)
				}
			}
		})
	}
}

func TestOpenCodeCommandWithoutStoredLoginRunsNothing(t *testing.T) {
	f := openCodeFake(t, `[`+oldConsole+`]`)
	_, env, _, err := f.adapter(t, domain.CLIOpenCode).Command(Job{Mode: domain.JobModeWrite})
	if err != nil || len(f.calls(t)) != 0 || slices.ContainsFunc(env, func(e string) bool { return strings.HasPrefix(e, "XDG_DATA_HOME=") }) {
		t.Errorf("env = %q, calls = %v, err = %v", env, f.calls(t), err)
	}
}
