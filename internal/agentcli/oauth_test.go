package agentcli

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/redantworks/antline/internal/domain"
)

func TestOAuthFlows(t *testing.T) {
	f := newFake(t, "")
	f.write(t, ".antline/claude_credential.json", `{"method":"api_key","secret":"sk-stored-000000"}`)
	for _, tc := range []struct {
		cli      domain.CLIName
		provider string
		args     string
		hosts    []string
	}{
		{domain.CLIClaude, "", "auth login --claudeai", []string{"claude.ai", "claude.com"}},
		{domain.CLICodex, "", "login --device-auth", []string{"auth.openai.com"}},
		{domain.CLIMuse, "", "login", []string{"auth.meta.com"}},
		{domain.CLIOpenCode, "openai", "auth login openai --method chatgpt-headless --standalone", []string{"auth.openai.com"}},
		{domain.CLIOpenCode, "github-copilot", "auth login github-copilot --method device --standalone --answer deploymentType=github.com", []string{"github.com"}},
		{domain.CLIOpenCode, "xai", "auth login xai --method device --standalone", []string{"accounts.x.ai"}},
		{domain.CLIOpenCode, "opencode", "auth login opencode --method device --standalone", []string{"opencode.ai"}},
	} {
		flow, err := f.adapter(t, tc.cli).(OAuther).OAuth(tc.provider)
		if err != nil {
			t.Fatalf("%s %s: %v", tc.cli, tc.provider, err)
		}
		if got := strings.Join(flow.Argv[1:], " "); got != tc.args || !slices.Equal(flow.Hosts, tc.hosts) || len(flow.Credential) == 0 {
			t.Errorf("%s: %q %v", tc.cli, got, flow.Hosts)
		}
		if env := strings.Join(flow.Env, "\n"); !strings.Contains(env, "HOME="+f.home) || strings.Contains(env, "sk-stored") {
			t.Errorf("%s: env %v", tc.cli, flow.Env)
		}
	}
}

func TestOAuthRefused(t *testing.T) {
	f := newFake(t, "")
	for name, provider := range map[domain.CLIName]string{
		domain.CLIClaude: "openai", domain.CLICodex: "x", domain.CLIMuse: "x", domain.CLIOpenCode: "anthropic",
	} {
		if _, err := f.adapter(t, name).(OAuther).OAuth(provider); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s %q: %v", name, provider, err)
		}
	}
	if _, ok := f.adapter(t, domain.CLIAgy).(OAuther); ok {
		t.Error("agy must have no OAuth flow")
	}
}
