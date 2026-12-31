// Package runner executes jobs as an unprivileged user behind a unix socket.
// This file is a frozen contract: request changes from the coordinator.
//
// Wire: POST /jobs is multipart with parts "job" (JSON), "bundle", "patch" and
// answers NDJSON StreamLines, the result last; a stream without a result is an
// error.
// POST /clis/{name}/oauth starts a CLI's own OAuth login; the caller polls
// GET /clis/{name}/oauth/{id}, may POST .../{id}/input, and DELETEs it to
// cancel. The verify role answers 404 on /clis* and rejects non-verify jobs.
// Output lines over 1 MiB are truncated into raw events.
package runner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/redantworks/antline/internal/agentcli"
	"github.com/redantworks/antline/internal/domain"
)

type CLIInfo struct {
	Name     domain.CLIName  `json:"name"`
	Status   domain.CLIState `json:"status"`
	Path     string          `json:"path"`
	Version  string          `json:"version"`
	Detail   string          `json:"detail"`
	Models   []string        `json:"models"`
	Isolated bool            `json:"isolated"`
}

type JobRequest struct {
	ID             string          `json:"id"`   // "run-<runID>"; test jobs "test-<uuid>"
	Kind           string          `json:"kind"` // "agent", "verify", "test"
	CLI            domain.CLIName  `json:"cli,omitempty"`
	CLIPath        string          `json:"cli_path,omitempty"`
	Model          string          `json:"model,omitempty"`
	Mode           domain.JobMode  `json:"mode,omitempty"`
	Prompt         string          `json:"prompt,omitempty"`
	Schema         json.RawMessage `json:"schema,omitempty"`
	MaxSteps       int             `json:"max_steps,omitempty"`
	BaseSHA        string          `json:"base_sha,omitempty"`
	Commands       []string        `json:"commands,omitempty"`
	TimeoutSeconds int             `json:"timeout_seconds"`
}

type JobFiles struct {
	Bundle io.Reader // nil = empty directory (test jobs)
	Patch  []byte
}

type JobResult struct {
	ExitCode int                  `json:"exit_code"`
	Patch    []byte               `json:"patch"`
	Text     string               `json:"text"`
	Output   json.RawMessage      `json:"output,omitempty"`
	Usage    domain.Usage         `json:"usage"`
	TimedOut bool                 `json:"timed_out"`
	Canceled bool                 `json:"canceled"`
	Checks   []domain.CheckResult `json:"checks"`
	Error    string               `json:"error"`
}

type StreamLine struct {
	Event  *domain.Event `json:"event,omitempty"`
	Result *JobResult    `json:"result,omitempty"`
}

// ErrBusy refuses an OAuth login while a job runs, and a job while a login is
// in progress: a job shares the login's user and could forge what it shows.
// Nothing was started, so the request can be repeated.
var ErrBusy = errors.New("agent jobs and CLI sign-ins cannot run at the same time")

// LoginState is where an OAuth login stands.
type LoginState string

const (
	LoginStarting LoginState = "starting" // no link yet
	LoginWaiting  LoginState = "waiting"  // for the user to authorize
	LoginDone     LoginState = "done"     // the credential is stored
	LoginFailed   LoginState = "failed"
	LoginCanceled LoginState = "canceled"
	LoginExpired  LoginState = "expired"
)

// LoginSession is one OAuth login in progress or just ended.
type LoginSession struct {
	ID    string     `json:"id"`
	State LoginState `json:"state"`
	URL   string     `json:"url"`  // https on the CLI's own host, else empty
	Code  string     `json:"code"` // device code to enter at URL
	// NeedsInput: the CLI waits for the code the browser shows.
	NeedsInput bool      `json:"needs_input"`
	Message    string    `json:"message"` // redacted, from the CLI
	ExpiresAt  time.Time `json:"expires_at"`
}

type Client interface {
	CLIs(ctx context.Context, manualPaths map[domain.CLIName]string) ([]CLIInfo, error) // GET /clis?<name>=<abs path>
	Login(ctx context.Context, name domain.CLIName, c agentcli.Credential) error
	Logout(ctx context.Context, name domain.CLIName) error
	StartLogin(ctx context.Context, name domain.CLIName, provider string) (LoginSession, error)
	LoginStatus(ctx context.Context, name domain.CLIName, id string) (LoginSession, error)
	LoginInput(ctx context.Context, name domain.CLIName, id, input string) error
	CancelLogin(ctx context.Context, name domain.CLIName, id string) error
	// Run is never retried.
	Run(ctx context.Context, r JobRequest, f JobFiles, onEvent func(domain.Event)) (JobResult, error)
	Kill(ctx context.Context, jobID string) error
}

type ServerConfig struct {
	Role       string // "agent", "verify" or "install"
	SocketPath string
	HomeDir    string
	CLIDir     string // managed CLI installs
	// AllowUnisolatedInstall lets the installer run without socket activation
	// (development).
	AllowUnisolatedInstall bool
}
