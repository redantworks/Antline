package usecase

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/redantworks/antline/internal/agentcli"
	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/pkg/redact"
	"github.com/redantworks/antline/internal/repository"
	"github.com/redantworks/antline/internal/runner"
)

const (
	scanTimeout   = time.Minute
	loginTimeout  = time.Minute
	testTimeout   = 90 * time.Second // below the server's write deadline
	testMaxSteps  = 5
	maxSecret     = 64 << 10
	maxLoginInput = 4 << 10
	maxOutput     = 4000
)

var (
	providerName = regexp.MustCompile(`^[A-Za-z0-9._-]{0,64}$`)
	loginID      = regexp.MustCompile(`^[A-Z2-7]{26}$`) // crypto/rand.Text
)

type CLI struct {
	Name       domain.CLIName  `json:"name"`
	Status     domain.CLIState `json:"status"`
	Path       string          `json:"path"`
	ManualPath string          `json:"manual_path"`
	Version    string          `json:"version"`
	Detail     string          `json:"detail"`
	Models     []string        `json:"models"`
	Isolated   bool            `json:"isolated"`
	CheckedAt  *time.Time      `json:"checked_at"`
}

type TestResult struct {
	OK         bool   `json:"ok"`
	Output     string `json:"output"`
	DurationMS int64  `json:"duration_ms"`
}

// ScanCLIs asks the agent runner what is installed and stores the answer,
// keeping the manual paths.
func ScanCLIs(ctx context.Context, store repository.Store, agents runner.Client) error {
	rows, err := store.CLIs(ctx)
	if err != nil {
		return err
	}
	manual := map[domain.CLIName]string{}
	for _, c := range rows {
		if c.ManualPath != "" {
			manual[c.Name] = c.ManualPath
		}
	}
	sctx, cancel := context.WithTimeout(ctx, scanTimeout)
	defer cancel()
	found, err := agents.CLIs(sctx, manual)
	if err != nil {
		return fmt.Errorf("scan CLIs: %w", errors.Join(domain.ErrUnavailable, err))
	}
	// Reload: a manual path may have changed during the scan.
	if rows, err = store.CLIs(ctx); err != nil {
		return err
	}
	for _, f := range found {
		if !slices.Contains(agentcli.Names, f.Name) {
			continue
		}
		c := domain.CLI{Name: f.Name}
		if n := slices.IndexFunc(rows, func(c domain.CLI) bool { return c.Name == f.Name }); n >= 0 {
			c = rows[n]
		}
		c.Status, c.Path, c.Version, c.Detail = f.Status, f.Path, f.Version, f.Detail
		c.Models, c.Isolated, c.CheckedAt = f.Models, f.Isolated, time.Now().UTC()
		if err := store.SaveCLI(ctx, &c); err != nil {
			return err
		}
	}
	return nil
}

// storedCLI returns the last detection, or a not_installed placeholder.
func (a *App) storedCLI(ctx context.Context, name domain.CLIName) (domain.CLI, error) {
	if !slices.Contains(agentcli.Names, name) {
		return domain.CLI{}, domain.ErrNotFound
	}
	rows, err := a.Store.CLIs(ctx)
	if err != nil {
		return domain.CLI{}, err
	}
	if n := slices.IndexFunc(rows, func(c domain.CLI) bool { return c.Name == name }); n >= 0 {
		return rows[n], nil
	}
	return domain.CLI{Name: name, Status: domain.CLIStateNotInstalled}, nil
}

func (a *App) cli(ctx context.Context, name domain.CLIName) (CLI, error) {
	c, err := a.storedCLI(ctx, name)
	if err != nil {
		return CLI{}, err
	}
	v := CLI{
		Name: c.Name, Status: c.Status, Path: c.Path, ManualPath: c.ManualPath, Version: c.Version,
		Detail: c.Detail, Models: c.Models, Isolated: c.Isolated,
	}
	if v.Models == nil {
		v.Models = []string{}
	}
	if !c.CheckedAt.IsZero() {
		v.CheckedAt = &c.CheckedAt
	}
	return v, nil
}

func (a *App) CLIs(ctx context.Context) ([]CLI, error) {
	out := make([]CLI, 0, len(agentcli.Names))
	for _, n := range agentcli.Names {
		c, err := a.cli(ctx, n)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func (a *App) Scan(ctx context.Context) ([]CLI, error) {
	if err := ScanCLIs(ctx, a.Store, a.Agents); err != nil {
		return nil, err
	}
	return a.CLIs(ctx)
}

// rescan refreshes after a change; the change already happened, so a failure is
// only logged.
func (a *App) rescan(ctx context.Context, name domain.CLIName) (CLI, error) {
	if err := ScanCLIs(ctx, a.Store, a.Agents); err != nil {
		log.Printf("rescan after change to %s: %v", name, err)
	}
	return a.cli(ctx, name)
}

// SetCLIPath sets the manual binary path, which is shared by all users.
func (a *App) SetCLIPath(ctx context.Context, userID uint, name domain.CLIName, path string) (CLI, error) {
	c, err := a.storedCLI(ctx, name)
	if err != nil {
		return CLI{}, err
	}
	if path != "" && (!filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Base(path) != string(name)) {
		return CLI{}, invalid("manual_path must be an absolute path to a file named like the CLI")
	}
	c.ManualPath = path
	if err := a.Store.SaveCLI(ctx, &c); err != nil {
		return CLI{}, err
	}
	a.audit(ctx, domain.AuditLog{UserID: userID, Action: "cli.path", Target: string(name), Detail: path})
	return a.rescan(ctx, name)
}

// runnerError hides runner details from the client and keeps the secret out of
// the log.
func runnerError(op string, name domain.CLIName, err error, secret string) error {
	log.Printf("cli %s %s: %s", op, name, redact.New(secret).Bytes([]byte(err.Error())))
	if errors.Is(err, domain.ErrInvalidInput) {
		return invalid("the CLI rejected the " + op)
	}
	return &PublicError{Kind: domain.ErrUnavailable, Msg: "CLI " + op + " failed"}
}

func (a *App) Login(ctx context.Context, userID uint, name domain.CLIName, c agentcli.Credential) (CLI, error) {
	if _, err := a.storedCLI(ctx, name); err != nil {
		return CLI{}, err
	}
	switch {
	case c.Method != "token" && c.Method != "api_key" && c.Method != "import":
		return CLI{}, invalid("method must be token, api_key, or import")
	case name == domain.CLIOpenCode && c.Method != "import":
		return CLI{}, invalid("opencode only supports the import method")
	case c.Secret == "" || len(c.Secret) > maxSecret:
		return CLI{}, invalid("secret is required (at most 64 KiB)")
	case !providerName.MatchString(c.Provider):
		return CLI{}, invalid("invalid provider")
	}
	lctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()
	if err := a.Agents.Login(lctx, name, c); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return CLI{}, oauthError(name, err, c.Secret)
		}
		return CLI{}, runnerError("login", name, err, c.Secret)
	}
	a.audit(ctx, domain.AuditLog{UserID: userID, Action: "cli.login", Target: string(name), Detail: c.Method})
	return a.rescan(ctx, name)
}

func (a *App) Logout(ctx context.Context, userID uint, name domain.CLIName) (CLI, error) {
	if _, err := a.storedCLI(ctx, name); err != nil {
		return CLI{}, err
	}
	lctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()
	if err := a.Agents.Logout(lctx, name); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return CLI{}, oauthError(name, err, "")
		}
		return CLI{}, runnerError("logout", name, err, "")
	}
	a.audit(ctx, domain.AuditLog{UserID: userID, Action: "cli.logout", Target: string(name)})
	return a.rescan(ctx, name)
}

// StartOAuth begins the CLI's own OAuth login on the runner. The caller polls
// OAuthStatus with the returned ID, which only they receive.
func (a *App) StartOAuth(ctx context.Context, userID uint, name domain.CLIName, provider string) (runner.LoginSession, error) {
	if _, err := a.storedCLI(ctx, name); err != nil {
		return runner.LoginSession{}, err
	}
	if !providerName.MatchString(provider) {
		return runner.LoginSession{}, invalid("invalid provider")
	}
	v, err := a.Agents.StartLogin(ctx, name, provider)
	if err != nil {
		return runner.LoginSession{}, oauthError(name, err, "")
	}
	// Recorded at the start: the login may finish with nobody watching.
	a.audit(ctx, domain.AuditLog{UserID: userID, Action: "cli.login", Target: string(name),
		Detail: strings.TrimSpace("oauth started " + provider)})
	return v, nil
}

func (a *App) OAuthStatus(ctx context.Context, name domain.CLIName, id string) (runner.LoginSession, error) {
	if err := checkLogin(name, id); err != nil {
		return runner.LoginSession{}, err
	}
	v, err := a.Agents.LoginStatus(ctx, name, id)
	if err != nil {
		return runner.LoginSession{}, oauthError(name, err, "")
	}
	return v, nil
}

// OAuthInput hands the CLI the code the user's browser showed.
func (a *App) OAuthInput(ctx context.Context, name domain.CLIName, id, input string) error {
	if err := checkLogin(name, id); err != nil {
		return err
	}
	if input == "" || len(input) > maxLoginInput {
		return invalid("the code is required (at most 4 KiB)")
	}
	if err := a.Agents.LoginInput(ctx, name, id, input); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return &PublicError{Kind: domain.ErrConflict, Msg: "the CLI is not waiting for a code"}
		}
		return oauthError(name, err, input)
	}
	return nil
}

func (a *App) CancelOAuth(ctx context.Context, name domain.CLIName, id string) error {
	if err := checkLogin(name, id); err != nil {
		return err
	}
	if err := a.Agents.CancelLogin(ctx, name, id); err != nil {
		return oauthError(name, err, "")
	}
	return nil
}

func checkLogin(name domain.CLIName, id string) error {
	if !slices.Contains(agentcli.Names, name) || !loginID.MatchString(id) {
		return domain.ErrNotFound
	}
	return nil
}

// oauthError is runnerError for the OAuth endpoints, which also answer "busy"
// and "gone".
func oauthError(name domain.CLIName, err error, input string) error {
	switch {
	case errors.Is(err, runner.ErrBusy):
		return &PublicError{Kind: domain.ErrConflict, Msg: "agent jobs are running: sign in when they have finished"}
	case errors.Is(err, domain.ErrConflict):
		return &PublicError{Kind: domain.ErrConflict, Msg: "a login for this CLI is already in progress"}
	case errors.Is(err, domain.ErrNotFound):
		return domain.ErrNotFound
	}
	return runnerError("login", name, err, input)
}

// Test runs a tiny read-only prompt in an empty directory.
func (a *App) Test(ctx context.Context, userID uint, name domain.CLIName, model string) (TestResult, error) {
	c, err := a.storedCLI(ctx, name)
	if err != nil {
		return TestResult{}, err
	}
	if err := checkModel(model); err != nil {
		return TestResult{}, err
	}
	if !name.HasReadOnly() {
		return TestResult{}, invalid(string(name) + " has no read-only mode, so it cannot be tested from here")
	}
	tctx, cancel := context.WithTimeout(ctx, testTimeout+10*time.Second)
	defer cancel()
	start := time.Now()
	res, err := a.Agents.Run(tctx, runner.JobRequest{
		ID: "test-" + uuid.NewString(), Kind: "test", CLI: name, CLIPath: c.Path, Model: model,
		Mode: domain.JobModeReadOnly, Prompt: "Reply with the single word: OK",
		MaxSteps: testMaxSteps, TimeoutSeconds: int(testTimeout.Seconds()),
	}, runner.JobFiles{}, func(domain.Event) {})
	if err != nil {
		if errors.Is(err, runner.ErrBusy) {
			return TestResult{}, &PublicError{Kind: domain.ErrConflict, Msg: "a CLI sign-in is in progress: test when it has finished"}
		}
		return TestResult{}, runnerError("test", name, err, "")
	}
	a.audit(ctx, domain.AuditLog{UserID: userID, Action: "cli.test", Target: string(name)})
	out := res.Text
	if res.Error != "" {
		out = res.Error
	}
	return TestResult{
		OK:         res.ExitCode == 0 && !res.TimedOut && !res.Canceled && res.Error == "",
		Output:     truncate(string(redact.New().Bytes([]byte(out))), maxOutput),
		DurationMS: time.Since(start).Milliseconds(),
	}, nil
}
