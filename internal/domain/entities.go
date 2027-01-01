package domain

import (
	"encoding/json"
	"time"
)

type GitHubConnection struct {
	ID              uint      `json:"id" gorm:"primaryKey"`
	UserID          uint      `json:"user_id" gorm:"uniqueIndex;not null"`
	GitHubUserID    int64     `json:"github_user_id" gorm:"column:github_user_id;uniqueIndex;not null"`
	Login           string    `json:"login" gorm:"not null"`
	TokenCiphertext []byte    `json:"-"` // the user's token, encrypted
	TokenNonce      []byte    `json:"-"`
	Revoked         bool      `json:"revoked" gorm:"not null"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func (GitHubConnection) TableName() string { return "github_connections" }

// Values of Project.AccessError.
const (
	AccessLost    = "the GitHub App was removed or suspended for this repository's account"
	AccessNoWrite = "your GitHub account no longer has write access to this repository"
)

type Project struct {
	ID                   uint        `json:"id" gorm:"primaryKey"`
	UserID               uint        `json:"user_id" gorm:"index;not null"`
	RepoID               int64       `json:"repo_id" gorm:"uniqueIndex;not null"`
	FullName             string      `json:"full_name" gorm:"not null"`
	InstallationID       int64       `json:"installation_id" gorm:"not null"`
	AccessError          string      `json:"access_error" gorm:"not null;default:''"` // why GitHub cannot be used; "" = usable
	DefaultBranch        string      `json:"default_branch" gorm:"not null"`
	VerifyCommands       []string    `json:"verify_commands" gorm:"type:text;serializer:json"`
	AutoProcessFrom      AutoProcess `json:"auto_process_from" gorm:"not null"`
	AutoApproval         bool        `json:"auto_approval" gorm:"not null"`
	AutoApprovalExternal bool        `json:"auto_approval_external" gorm:"not null"`
	DailyTaskLimit       int         `json:"daily_task_limit" gorm:"not null"` // 0 = none
	DailyBudgetUSD       float64     `json:"daily_budget_usd" gorm:"not null"` // 0 = none
	Paused               bool        `json:"paused" gorm:"not null"`
	// Intake switches, stored inverted so that an existing row takes everything.
	SkipIssues   bool      `json:"skip_issues" gorm:"not null;default:false"`
	SkipFeatures bool      `json:"skip_features" gorm:"not null;default:false"`
	SkipPulls    bool      `json:"skip_pulls" gorm:"not null;default:false"` // not made by Antline
	PollSince    time.Time `json:"-"`
	PollETag     string    `json:"-" gorm:"column:poll_etag"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type BoardColumn struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	ProjectID uint      `json:"project_id" gorm:"index;not null"`
	Name      string    `json:"name" gorm:"not null"`
	Position  int       `json:"position" gorm:"not null"`
	Statuses  []Status  `json:"statuses" gorm:"type:text;serializer:json"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CLI is the last detection result of one agent CLI, shared by all users.
type CLI struct {
	ID         uint      `json:"id" gorm:"primaryKey"`
	Name       CLIName   `json:"name" gorm:"uniqueIndex;not null"`
	Path       string    `json:"path"`
	ManualPath string    `json:"manual_path"`
	Version    string    `json:"version"`
	Detail     string    `json:"detail"`
	Status     CLIState  `json:"status" gorm:"not null"`
	Models     []string  `json:"models" gorm:"type:text;serializer:json"`
	Isolated   bool      `json:"isolated" gorm:"not null"`
	CheckedAt  time.Time `json:"checked_at"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type Agent struct {
	ID           uint        `json:"id" gorm:"primaryKey"`
	ProjectID    uint        `json:"project_id" gorm:"index;not null"`
	Name         string      `json:"name" gorm:"not null"`
	CLI          CLIName     `json:"cli" gorm:"not null"`
	Model        string      `json:"model"`
	Roles        []AgentRole `json:"roles" gorm:"type:text;serializer:json"`
	Instructions string      `json:"instructions"`
	Concurrency  int         `json:"concurrency" gorm:"not null;check:concurrency >= 1"`
	Enabled      bool        `json:"enabled" gorm:"not null"`
	CreatedAt    time.Time   `json:"created_at"`
	UpdatedAt    time.Time   `json:"updated_at"`
}

// Item is a board card: one GitHub issue or PR.
type Item struct {
	ID               uint       `json:"id" gorm:"primaryKey"`
	ProjectID        uint       `json:"project_id" gorm:"uniqueIndex:idx_items_number,priority:1;not null"`
	Kind             ItemKind   `json:"kind" gorm:"uniqueIndex:idx_items_number,priority:2;not null"`
	Number           int        `json:"number" gorm:"uniqueIndex:idx_items_number,priority:3;not null"`
	Type             ItemType   `json:"type"`
	Status           Status     `json:"status" gorm:"not null"`
	ManualColumnID   *uint      `json:"manual_column_id"`
	Snapshot         Snapshot   `json:"snapshot" gorm:"type:text;serializer:json"`
	Branch           string     `json:"branch"`
	PRNumber         int        `json:"pr_number" gorm:"not null"`
	HeadSHA          string     `json:"head_sha"`
	ReviewRounds     int        `json:"review_rounds" gorm:"not null"`
	Reason           string     `json:"reason"`
	ReplyDraft       string     `json:"reply_draft"`
	PreferredAgentID *uint      `json:"preferred_agent_id"`
	ReviewedSHA      string     `json:"reviewed_sha"` // head with a passing verdict
	ChecksWaitSince  *time.Time `json:"checks_wait_since"`
	ReviewedBaseRef  string     `json:"-" gorm:"not null;default:''"` // base the verdict judged
	ReviewedBaseSHA  string     `json:"-" gorm:"not null;default:''"`
	NotedSHA         string     `json:"-" gorm:"not null;default:''"` // head whose approval note was posted
	MergeAttempts    int        `json:"-" gorm:"not null;default:0"`  // failed automatic merges
	GitHubClosed     bool       `json:"-" gorm:"column:github_closed;not null;default:false"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at" gorm:"index"`
}

type Task struct {
	ID              uint       `json:"id" gorm:"primaryKey"`
	ItemID          uint       `json:"item_id" gorm:"index;uniqueIndex:idx_tasks_review_sha,priority:1,where:kind = 'review';not null"`
	Kind            TaskKind   `json:"kind" gorm:"not null"`
	Seq             int        `json:"seq" gorm:"not null"`
	AgentID         uint       `json:"agent_id" gorm:"index;not null"`
	State           TaskState  `json:"state" gorm:"index:idx_tasks_queue,priority:1;not null"`
	Title           string     `json:"title"`
	Instructions    string     `json:"instructions"`
	HeadSHA         string     `json:"head_sha" gorm:"uniqueIndex:idx_tasks_review_sha,priority:2,where:kind = 'review'"`
	LeaseUntil      *time.Time `json:"lease_until"`
	StartedAt       *time.Time `json:"started_at" gorm:"index"` // last claim; daily task limit
	Attempt         int        `json:"attempt" gorm:"not null"`
	CancelRequested bool       `json:"cancel_requested" gorm:"not null"`
	CreatedAt       time.Time  `json:"created_at" gorm:"index:idx_tasks_queue,priority:2"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type Run struct {
	ID            uint          `json:"id" gorm:"primaryKey"`
	TaskID        uint          `json:"task_id" gorm:"index;not null"`
	AgentSnapshot AgentSnapshot `json:"agent_snapshot" gorm:"type:text;serializer:json"`
	State         RunState      `json:"state" gorm:"not null"`
	ExitCode      int           `json:"exit_code" gorm:"not null"`
	TokensIn      int64         `json:"tokens_in" gorm:"not null"`
	TokensOut     int64         `json:"tokens_out" gorm:"not null"`
	CostUSD       *float64      `json:"cost_usd"`
	Patch         []byte        `json:"-"`
	Result        RunResult     `json:"result" gorm:"type:text;serializer:json"`
	CreatedAt     time.Time     `json:"created_at" gorm:"index"`
	UpdatedAt     time.Time     `json:"updated_at"`
}

type RunEvent struct {
	ID        uint            `json:"id" gorm:"primaryKey"`
	RunID     uint            `json:"run_id" gorm:"uniqueIndex:idx_run_events_seq,priority:1;not null"`
	Seq       int64           `json:"seq" gorm:"uniqueIndex:idx_run_events_seq,priority:2;not null"`
	Type      EventType       `json:"type" gorm:"not null"`
	Payload   json.RawMessage `json:"payload" gorm:"type:text;serializer:json"`
	CreatedAt time.Time       `json:"created_at" gorm:"index"`
}

type Secret struct {
	ID         uint      `json:"id" gorm:"primaryKey"`
	Name       string    `json:"name" gorm:"uniqueIndex;not null"`
	Ciphertext []byte    `json:"-" gorm:"not null"`
	Nonce      []byte    `json:"-" gorm:"not null"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type AuditLog struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	UserID    uint      `json:"user_id" gorm:"index;not null"`    // 0 = system
	ProjectID uint      `json:"project_id" gorm:"index;not null"` // 0 = none
	RunID     uint      `json:"run_id" gorm:"not null"`           // 0 = none; gives the entry its cost
	Action    string    `json:"action" gorm:"not null"`
	Target    string    `json:"target"`
	Detail    string    `json:"detail"`
	CreatedAt time.Time `json:"created_at"`
}

// UserSettings holds the limits that apply across one user's projects.
type UserSettings struct {
	ID             uint      `json:"id" gorm:"primaryKey"`
	UserID         uint      `json:"user_id" gorm:"uniqueIndex;not null"`
	Paused         bool      `json:"paused" gorm:"not null"`
	DailyTaskLimit int       `json:"daily_task_limit" gorm:"not null"`
	DailyBudgetUSD float64   `json:"daily_budget_usd" gorm:"not null"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}
