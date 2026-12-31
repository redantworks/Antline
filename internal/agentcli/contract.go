// Package agentcli adapts each agent CLI to one interface.
// This file is a frozen contract: request changes from the coordinator.
package agentcli

import (
	"context"
	"io"

	"github.com/redantworks/antline/internal/domain"
)

type Status struct {
	State   domain.CLIState
	Path    string
	Version string
	Detail  string
}

// Job is one CLI invocation. The runner writes PromptFile and SchemaFile
// outside Dir.
type Job struct {
	Dir        string
	Prompt     string
	PromptFile string
	Model      string
	SchemaFile string
	Mode       domain.JobMode
	Schema     []byte // nil = none
	MaxSteps   int
}

type Credential struct {
	Method   string `json:"method"` // "token", "api_key", "import"
	Secret   string `json:"secret"`
	Provider string `json:"provider,omitempty"`
}

// Adapter may keep parsing state: New is called once per job.
type Adapter interface {
	Check(ctx context.Context) (Status, error)
	Models(ctx context.Context) ([]string, error)
	Command(j Job) (argv []string, env []string, stdin io.Reader, err error)
	// Parse turns one output line into events. An unknown line gives one raw
	// event and a nil error.
	Parse(line []byte) ([]domain.Event, error)
	Login(ctx context.Context, c Credential) error
	Logout(ctx context.Context) error
	// Isolated reports that repository-supplied configuration cannot take
	// effect. Otherwise the CLI is refused for non-collaborator items.
	Isolated() bool
	Secrets() []string // values to redact
}

type Options struct {
	Path string // "" = search PATH, ~/.local/bin, ~/.opencode/bin
	Home string
	// BinHome is searched for per-user installs; "" = Home.
	BinHome string
}

var Names = []domain.CLIName{domain.CLIClaude, domain.CLICodex, domain.CLIOpenCode, domain.CLIMuse, domain.CLIAgy}
