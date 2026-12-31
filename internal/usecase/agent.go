package usecase

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/redantworks/antline/internal/agentcli"
	"github.com/redantworks/antline/internal/domain"
)

const (
	maxInstructions = 8000
	maxConcurrency  = 16
)

var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)

var roles = []domain.AgentRole{
	domain.RoleOrchestrator, domain.RoleBugFixer, domain.RoleFeatureBuilder, domain.RoleReviewer,
}

func readOnlyRole(r domain.AgentRole) bool {
	return r == domain.RoleOrchestrator || r == domain.RoleReviewer
}

// AgentInput is the body of agent create and update; nil fields are unchanged.
type AgentInput struct {
	Name         *string             `json:"name"`
	CLI          *domain.CLIName     `json:"cli"`
	Model        *string             `json:"model"`
	Roles        *[]domain.AgentRole `json:"roles"`
	Instructions *string             `json:"instructions"`
	Concurrency  *int                `json:"concurrency"`
	Enabled      *bool               `json:"enabled"`
}

func (a *App) ListAgents(ctx context.Context, userID, projectID uint) ([]domain.Agent, error) {
	if _, err := a.Store.ProjectFor(ctx, userID, projectID); err != nil {
		return nil, err
	}
	agents, err := a.Store.Agents(ctx, projectID)
	if err != nil {
		return nil, err
	}
	for i := range agents {
		if agents[i].Roles == nil {
			agents[i].Roles = []domain.AgentRole{}
		}
	}
	return agents, nil
}

func (a *App) CreateAgent(ctx context.Context, userID, projectID uint, in AgentInput) (*domain.Agent, error) {
	if _, err := a.Store.ProjectFor(ctx, userID, projectID); err != nil {
		return nil, err
	}
	agent := &domain.Agent{ProjectID: projectID, Concurrency: 1, Enabled: true}
	if err := a.saveAgent(ctx, agent, in); err != nil {
		return nil, err
	}
	a.audit(ctx, domain.AuditLog{UserID: userID, ProjectID: projectID, Action: "agent.created", Target: agent.Name})
	return agent, nil
}

func (a *App) UpdateAgent(ctx context.Context, userID, id uint, in AgentInput) (*domain.Agent, error) {
	agent, err := a.Store.AgentFor(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if err := a.saveAgent(ctx, agent, in); err != nil {
		return nil, err
	}
	a.audit(ctx, domain.AuditLog{UserID: userID, ProjectID: agent.ProjectID, Action: "agent.updated", Target: agent.Name})
	return agent, nil
}

func (a *App) saveAgent(ctx context.Context, agent *domain.Agent, in AgentInput) error {
	set(&agent.Name, in.Name)
	set(&agent.CLI, in.CLI)
	set(&agent.Model, in.Model)
	set(&agent.Roles, in.Roles)
	set(&agent.Instructions, in.Instructions)
	set(&agent.Concurrency, in.Concurrency)
	set(&agent.Enabled, in.Enabled)

	agent.Name = strings.TrimSpace(agent.Name)
	switch {
	case agent.Name == "" || utf8.RuneCountInString(agent.Name) > maxNameLen:
		return invalid("name is required (at most 80 characters)")
	case !slices.Contains(agentcli.Names, agent.CLI):
		return invalid("unknown CLI")
	case utf8.RuneCountInString(agent.Instructions) > maxInstructions:
		return invalid("instructions are too long")
	case agent.Concurrency < 1 || agent.Concurrency > maxConcurrency:
		return invalid("concurrency must be 1 to 16")
	case len(agent.Roles) == 0:
		return invalid("at least one role is required")
	case slices.ContainsFunc(agent.Roles, func(r domain.AgentRole) bool { return !slices.Contains(roles, r) }):
		return invalid("unknown role")
	case !agent.CLI.HasReadOnly() && slices.ContainsFunc(agent.Roles, readOnlyRole):
		return invalid(string(agent.CLI) + " has no read-only mode: it cannot be an orchestrator or reviewer")
	}
	slices.Sort(agent.Roles)
	agent.Roles = slices.Compact(agent.Roles)
	// An unchanged model stays valid even if the detected list changed since.
	if in.CLI != nil || in.Model != nil {
		if err := a.checkModel(ctx, agent.CLI, agent.Model); err != nil {
			return err
		}
	}
	return a.Store.SaveAgent(ctx, agent)
}

// checkModel accepts "" (CLI default), and requires a detected model when the
// list is known. Claude takes free text.
func (a *App) checkModel(ctx context.Context, name domain.CLIName, model string) error {
	if model == "" {
		return nil
	}
	if !modelName.MatchString(model) {
		return invalid("invalid model name")
	}
	if name == domain.CLIClaude {
		return nil
	}
	cli, err := a.storedCLI(ctx, name)
	if err != nil {
		return err
	}
	if len(cli.Models) > 0 && !slices.Contains(cli.Models, model) {
		return invalid("model is not available for this CLI")
	}
	return nil
}

func (a *App) DeleteAgent(ctx context.Context, userID, id uint) error {
	agent, err := a.Store.AgentFor(ctx, userID, id)
	if err != nil {
		return err
	}
	running, err := a.Store.RunningByAgent(ctx, agent.ProjectID)
	if err != nil {
		return err
	}
	if running[id] > 0 {
		return &PublicError{Kind: domain.ErrConflict, Msg: "the agent has a running task"}
	}
	if err := a.Store.DeleteAgent(ctx, id); err != nil {
		return err
	}
	a.audit(ctx, domain.AuditLog{UserID: userID, ProjectID: agent.ProjectID, Action: "agent.deleted", Target: agent.Name})
	return nil
}
