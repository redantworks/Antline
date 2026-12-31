package agentcli

import (
	"fmt"

	"github.com/redantworks/antline/internal/domain"
)

// Flow is a CLI's own OAuth login that works on a server without a browser:
// the user opens a link elsewhere and either types a code there or pastes one
// back. No flow listens for a localhost callback, which a remote browser could
// not reach.
type Flow struct {
	Argv, Env []string
	// Hosts are the only hosts whose https links may be shown.
	Hosts []string
	// PastePrompt, when set, is printed by a CLI that then reads the code the
	// browser showed from stdin. Otherwise the CLI prints a device code.
	PastePrompt string
	// Credential holds the files, relative to HOME, of which a successful
	// login changes at least one.
	Credential []string
	// Supersedes are files that would override the new login.
	Supersedes []string
}

// OAuther is implemented by adapters whose CLI has such a flow.
type OAuther interface {
	OAuth(provider string) (Flow, error)
}

func (b base) flow(env, hosts []string, args ...string) (Flow, error) {
	bin, err := b.find()
	if err != nil {
		return Flow{}, err
	}
	return Flow{Argv: append([]string{bin}, args...), Env: env, Hosts: hosts, Credential: CredentialFiles(b.name)}, nil
}

func (b base) noProvider(provider string) error {
	if provider != "" {
		return fmt.Errorf("%s: login takes no provider: %w", b.name, domain.ErrInvalidInput)
	}
	return nil
}

// OAuth signs in with a Claude subscription. The stored token or API key is
// left out of the environment and removed on success, since it would win over
// the new login.
func (c *claude) OAuth(provider string) (Flow, error) {
	if err := c.noProvider(provider); err != nil {
		return Flow{}, err
	}
	f, err := c.flow(c.env("BROWSER=false"), []string{"claude.ai", "claude.com"}, "auth", "login", "--claudeai")
	f.PastePrompt = "Paste code here"
	f.Credential = []string{".claude/.credentials.json"}
	f.Supersedes = []string{".antline/claude_credential.json"}
	return f, err
}

// OAuth signs in with ChatGPT by device code, which the account or workspace
// must allow in its security settings.
func (c *codex) OAuth(provider string) (Flow, error) {
	if err := c.noProvider(provider); err != nil {
		return Flow{}, err
	}
	return c.flow(c.environ(), []string{"auth.openai.com"}, "login", "--device-auth")
}

// OAuth signs in with a Meta account by device code.
func (m *muse) OAuth(provider string) (Flow, error) {
	if err := m.noProvider(provider); err != nil {
		return Flow{}, err
	}
	return m.flow(m.environ(), []string{"auth.meta.com"}, "login")
}

// OAuth signs in with a Google account: the browser ends on a page that shows a
// code to paste back. The stored API key is left out of the environment and
// removed on success, since it would win over the new login. An earlier sign-in
// is removed from this HOME, so that no stale file of it outlives the new one.
func (a *agy) OAuth(provider string) (Flow, error) {
	if err := a.noProvider(provider); err != nil {
		return Flow{}, err
	}
	if err := a.removeTokens(); err != nil {
		return Flow{}, err
	}
	env := a.env("AGY_CLI_DISABLE_AUTO_UPDATE=true", agyFileStorage)
	f, err := a.flow(env, []string{"accounts.google.com"}, "login", "--no-browser")
	f.PastePrompt = "Paste the authorization code"
	f.Credential = agyTokenFiles
	f.Supersedes = []string{".antline/agy_credential.json"}
	return f, err
}

// openCodeOAuth are the providers whose OpenCode 2.5.1 method needs neither a
// terminal nor a localhost callback.
var openCodeOAuth = map[string]struct {
	method, host string
	answers      []string
}{
	"openai":         {method: "chatgpt-headless", host: "auth.openai.com"},
	"github-copilot": {method: "device", host: "github.com", answers: []string{"--answer", "deploymentType=github.com"}},
	"xai":            {method: "device", host: "accounts.x.ai"},
	"opencode":       {method: "device", host: "opencode.ai"},
}

func (o *openCode) OAuth(provider string) (Flow, error) {
	p, ok := openCodeOAuth[provider]
	if !ok {
		return Flow{}, fmt.Errorf("opencode: no headless login for provider %q: %w", provider, domain.ErrInvalidInput)
	}
	args := append([]string{"auth", "login", provider, "--method", p.method, "--standalone"}, p.answers...)
	return o.flow(o.environ(), []string{p.host}, args...)
}
