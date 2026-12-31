package domain

import "time"

type ItemKind string

const (
	ItemKindIssue ItemKind = "issue"
	ItemKindPR    ItemKind = "pr"
)

// ItemType is empty until the orchestrator has classified the item.
type ItemType string

const (
	ItemTypeNone     ItemType = ""
	ItemTypeBug      ItemType = "bug"
	ItemTypeFeature  ItemType = "feature"
	ItemTypeQuestion ItemType = "question"
	ItemTypeUnclear  ItemType = "unclear"
)

type Status string

const (
	StatusTodo       Status = "todo"
	StatusInProgress Status = "in_progress"
	StatusReview     Status = "review"
	StatusNeedsHuman Status = "needs_human"
	StatusDone       Status = "done"
)

type TaskKind string

const (
	TaskKindPlan      TaskKind = "plan"
	TaskKindImplement TaskKind = "implement"
	TaskKindReview    TaskKind = "review"
)

type TaskState string

const (
	TaskStateQueued    TaskState = "queued"
	TaskStateRunning   TaskState = "running"
	TaskStateSucceeded TaskState = "succeeded"
	TaskStateFailed    TaskState = "failed"
	TaskStateCanceled  TaskState = "canceled"
)

type RunState string

const (
	RunStateRunning   RunState = "running"
	RunStateSucceeded RunState = "succeeded"
	RunStateFailed    RunState = "failed"
	RunStateCanceled  RunState = "canceled"
)

type AgentRole string

const (
	RoleOrchestrator   AgentRole = "orchestrator"
	RoleBugFixer       AgentRole = "bug_fixer"
	RoleFeatureBuilder AgentRole = "feature_builder"
	RoleReviewer       AgentRole = "reviewer"
)

type CLIName string

const (
	CLIClaude   CLIName = "claude"
	CLICodex    CLIName = "codex"
	CLIOpenCode CLIName = "opencode"
	CLIMuse     CLIName = "muse"
	CLIAgy      CLIName = "agy"
)

// HasReadOnly reports whether the CLI can run a read-only job, which planning
// and review require. agy documents no such mode.
func (c CLIName) HasReadOnly() bool { return c != CLIAgy }

type CLIState string

const (
	CLIStateReady        CLIState = "ready"
	CLIStateNotLoggedIn  CLIState = "not_logged_in"
	CLIStateError        CLIState = "error"
	CLIStateNotInstalled CLIState = "not_installed"
)

type AutoProcess string

const (
	AutoProcessCollaborators AutoProcess = "collaborators"
	AutoProcessEveryone      AutoProcess = "everyone"
)

type JobMode string

const (
	JobModeReadOnly JobMode = "read_only"
	JobModeWrite    JobMode = "write"
)

const (
	AgentRunTimeout  = 30 * time.Minute
	VerifyTimeout    = 15 * time.Minute
	LeaseDuration    = 2 * time.Minute
	MaxVerifyRetries = 2
	MaxReviewRounds  = 2
	MaxMergeAttempts = 3
	MaxPlanTasks     = 5
	MaxSteps         = 100
	MaxPatchBytes    = 5 << 20
	ChecksGrace      = 2 * time.Minute
	EventRetention   = 30 * 24 * time.Hour
)
