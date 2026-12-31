package domain

type PlanTask struct {
	Title        string `json:"title"`
	Instructions string `json:"instructions"`
}

// Plan is the orchestrator output (TECH_SPEC section 7).
type Plan struct {
	Classification ItemType   `json:"classification"`
	Summary        string     `json:"summary"`
	ReplyDraft     string     `json:"reply_draft"`
	Tasks          []PlanTask `json:"tasks"`
}

type Finding struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Severity string `json:"severity"`
	Note     string `json:"note"`
}

// Verdict is the reviewer output.
type Verdict struct {
	Verdict  string    `json:"verdict"`
	Summary  string    `json:"summary"`
	Findings []Finding `json:"findings"`
}

type CheckResult struct {
	Command  string `json:"command"`
	ExitCode int    `json:"exit_code"`
	Output   string `json:"output"` // last 64 KiB
}

type RunResult struct {
	Plan    *Plan         `json:"plan,omitempty"`
	Verdict *Verdict      `json:"verdict,omitempty"`
	Checks  []CheckResult `json:"checks,omitempty"`
}

// Snapshot is the GitHub issue or PR as last seen. Its text is untrusted.
type Snapshot struct {
	Title                string   `json:"title"`
	Body                 string   `json:"body"`
	Author               string   `json:"author"`
	URL                  string   `json:"url"`
	Labels               []string `json:"labels"`
	AuthorIsCollaborator bool     `json:"author_is_collaborator"`
	Fork                 bool     `json:"fork"`
	BaseRef              string   `json:"base_ref"`
}

// AgentSnapshot is the agent configuration a run used.
type AgentSnapshot struct {
	AgentID      uint        `json:"agent_id"`
	Name         string      `json:"name"`
	CLI          CLIName     `json:"cli"`
	Model        string      `json:"model"`
	Roles        []AgentRole `json:"roles"`
	Instructions string      `json:"instructions"`
}
