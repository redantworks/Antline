package agentcli

import (
	"testing"

	"github.com/redantworks/antline/internal/domain"
)

// The orchestrator trusts HasReadOnly, so it must match what each adapter does.
func TestHasReadOnlyMatchesAdapters(t *testing.T) {
	f := newFake(t, "exit 0")
	for _, name := range Names {
		_, _, _, err := f.adapter(t, name).Command(Job{Dir: "/job", Mode: domain.JobModeReadOnly, Prompt: "p", PromptFile: "/p"})
		if (err == nil) != name.HasReadOnly() {
			t.Errorf("%s: HasReadOnly = %v, Command: %v", name, name.HasReadOnly(), err)
		}
	}
}
