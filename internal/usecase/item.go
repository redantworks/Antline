package usecase

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/pkg/redact"
)

const (
	maxNote = 4000
	// maxDiff keeps the card detail response bounded.
	maxDiff = 1 << 20
)

type AgentRef struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

// Progress counts a card's implement tasks. Only Total includes the ones that
// are not queued yet.
type Progress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

type Item struct {
	ID             uint            `json:"id"`
	ProjectID      uint            `json:"project_id"`
	Kind           domain.ItemKind `json:"kind"`
	Number         int             `json:"number"`
	Type           domain.ItemType `json:"type"`
	Status         domain.Status   `json:"status"`
	ManualColumnID *uint           `json:"manual_column_id"`
	Title          string          `json:"title"`
	Author         string          `json:"author"`
	URL            string          `json:"url"`
	PRNumber       int             `json:"pr_number"`
	PRURL          string          `json:"pr_url"`
	Agent          *AgentRef       `json:"agent"`
	CostUSD        *float64        `json:"cost_usd"`
	Reason         string          `json:"reason"`
	Blocked        string          `json:"blocked"` // why queued work does not start
	Actions        []string        `json:"actions"`
	Progress       *Progress       `json:"progress"`   // null without planned tasks
	CreatedAt      time.Time       `json:"created_at"` // when the card was added
	UpdatedAt      time.Time       `json:"updated_at"`
	Hidden         bool            `json:"hidden"` // switched off: the board drops it
}

type RunAgent struct {
	Name  string         `json:"name"`
	CLI   domain.CLIName `json:"cli"`
	Model string         `json:"model"`
}

type Run struct {
	domain.Usage
	ID        uint                 `json:"id"`
	TaskID    uint                 `json:"task_id"`
	State     domain.RunState      `json:"state"`
	ExitCode  int                  `json:"exit_code"`
	Agent     RunAgent             `json:"agent"`
	Plan      *domain.Plan         `json:"plan"`
	Verdict   *domain.Verdict      `json:"verdict"`
	Checks    []domain.CheckResult `json:"checks"`
	CreatedAt time.Time            `json:"created_at"`
	UpdatedAt time.Time            `json:"updated_at"`
}

type RunDetail struct {
	Run
	Patch string `json:"patch"`
}

type Task struct {
	ID      uint             `json:"id"`
	Kind    domain.TaskKind  `json:"kind"`
	Seq     int              `json:"seq"`
	Title   string           `json:"title"`
	AgentID uint             `json:"agent_id"`
	State   domain.TaskState `json:"state"`
	Attempt int              `json:"attempt"`
	Runs    []Run            `json:"runs"`
}

type ItemDetail struct {
	Item
	Body       string `json:"body"`
	Branch     string `json:"branch"`
	HeadSHA    string `json:"head_sha"`
	ReplyDraft string `json:"reply_draft"`
	Fork       bool   `json:"fork"`
	Tasks      []Task `json:"tasks"`
	Diff       string `json:"diff"`
	// DiffComplete is false when Diff is cut or is not the pull request's.
	DiffComplete bool `json:"diff_complete"`
}

func runView(r domain.Run) Run {
	v := Run{
		Usage: domain.Usage{TokensIn: r.TokensIn, TokensOut: r.TokensOut, CostUSD: r.CostUSD},
		ID:    r.ID, TaskID: r.TaskID, State: r.State, ExitCode: r.ExitCode,
		Agent: RunAgent{Name: r.AgentSnapshot.Name, CLI: r.AgentSnapshot.CLI, Model: r.AgentSnapshot.Model},
		Plan:  r.Result.Plan, Verdict: r.Result.Verdict, Checks: r.Result.Checks,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	// Lists are never null.
	if v.Checks == nil {
		v.Checks = []domain.CheckResult{}
	}
	if v.Plan != nil && v.Plan.Tasks == nil {
		v.Plan.Tasks = []domain.PlanTask{}
	}
	if v.Verdict != nil && v.Verdict.Findings == nil {
		v.Verdict.Findings = []domain.Finding{}
	}
	return v
}

func (a *App) Run(ctx context.Context, userID, id uint) (RunDetail, error) {
	r, err := a.Store.RunFor(ctx, userID, id)
	if err != nil {
		return RunDetail{}, err
	}
	return RunDetail{Run: runView(*r), Patch: string(redacted(r.Patch))}, nil
}

func prNumber(i domain.Item) int {
	if i.PRNumber == 0 && i.Kind == domain.ItemKindPR {
		return i.Number
	}
	return i.PRNumber
}

// actions lists what the user may do now; the orchestrator has the final word.
// While a review is queued or running there is nothing to approve yet.
func actions(i domain.Item, tasks []domain.Task) []string {
	reviewing := i.Status == domain.StatusReview && slices.ContainsFunc(tasks, func(t domain.Task) bool {
		return t.State == domain.TaskStateQueued || t.State == domain.TaskStateRunning
	})
	out := []string{}
	switch i.Status {
	case domain.StatusTodo:
		out = append(out, "process")
	case domain.StatusInProgress:
		out = append(out, "cancel")
	case domain.StatusReview:
		out = append(out, "cancel")
	case domain.StatusNeedsHuman:
		out = append(out, "retry")
	}
	if (i.Status == domain.StatusReview || i.Status == domain.StatusNeedsHuman) && i.PRNumber > 0 {
		if !reviewing {
			out = append(out, "approve")
		}
		// An external PR has no implementer to send it back to.
		if i.Kind == domain.ItemKindIssue {
			out = append(out, "send-back")
		}
	}
	return out
}

// currentAgent is the agent working on the card: running, else queued, else the
// last one used, else the preferred one.
func currentAgent(i domain.Item, tasks []domain.Task) uint {
	for _, state := range []domain.TaskState{domain.TaskStateRunning, domain.TaskStateQueued} {
		if n := slices.IndexFunc(tasks, func(t domain.Task) bool { return t.State == state }); n >= 0 {
			return tasks[n].AgentID
		}
	}
	if len(tasks) > 0 {
		return tasks[len(tasks)-1].AgentID
	}
	if i.PreferredAgentID != nil {
		return *i.PreferredAgentID
	}
	return 0
}

type projectData struct {
	project  domain.Project
	fullName string
	agents   []domain.Agent
}

func (a *App) projectData(ctx context.Context, p domain.Project) (projectData, error) {
	agents, err := a.Store.Agents(ctx, p.ID)
	return projectData{project: p, fullName: p.FullName, agents: agents}, err
}

// card builds the board view of an item with its tasks and runs.
func (a *App) card(ctx context.Context, p projectData, i domain.Item) (Item, []Task, error) {
	v := Item{
		ID: i.ID, ProjectID: i.ProjectID, Kind: i.Kind, Number: i.Number, Type: i.Type, Status: i.Status,
		ManualColumnID: i.ManualColumnID, Title: i.Snapshot.Title, Author: i.Snapshot.Author, URL: i.Snapshot.URL,
		PRNumber: i.PRNumber, Reason: i.Reason, CreatedAt: i.CreatedAt, UpdatedAt: i.UpdatedAt,
	}
	if n := prNumber(i); n > 0 {
		v.PRURL = fmt.Sprintf("https://github.com/%s/pull/%d", p.fullName, n)
	}
	rows, err := a.Store.Tasks(ctx, i.ID)
	if err != nil {
		return v, nil, err
	}
	v.Actions = actions(i, rows)
	if v.Blocked, err = a.blocked(ctx, i, rows); err != nil {
		return v, nil, err
	}
	id := currentAgent(i, rows)
	if n := slices.IndexFunc(p.agents, func(g domain.Agent) bool { return g.ID == id }); n >= 0 {
		v.Agent = &AgentRef{ID: id, Name: p.agents[n].Name}
	}
	tasks := make([]Task, 0, len(rows))
	var cost float64
	var reported bool
	for _, t := range rows {
		runs, err := a.Store.Runs(ctx, t.ID)
		if err != nil {
			return v, nil, err
		}
		tv := Task{
			ID: t.ID, Kind: t.Kind, Seq: t.Seq, Title: t.Title, AgentID: t.AgentID,
			State: t.State, Attempt: t.Attempt, Runs: []Run{},
		}
		for _, r := range runs {
			// A change of a run or task is a change of the card.
			if r.UpdatedAt.After(v.UpdatedAt) {
				v.UpdatedAt = r.UpdatedAt
			}
			if r.CostUSD != nil {
				cost, reported = cost+*r.CostUSD, true
			}
			tv.Runs = append(tv.Runs, runView(r))
		}
		if t.UpdatedAt.After(v.UpdatedAt) {
			v.UpdatedAt = t.UpdatedAt
		}
		tasks = append(tasks, tv)
	}
	if reported {
		v.CostUSD = &cost
	}
	v.Progress = progress(tasks)
	return v, tasks, nil
}

// progress reads the latest plan. Its step i is the implement task i+1 places
// after the plan task; review fixes and feedback come later and do not count.
func progress(tasks []Task) *Progress {
	var plan *domain.Plan
	var planID uint
	var planSeq int
	for _, t := range tasks {
		if t.Kind != domain.TaskKindPlan || t.ID < planID {
			continue
		}
		for _, r := range t.Runs {
			if r.Plan != nil {
				plan, planID, planSeq = r.Plan, t.ID, t.Seq
			}
		}
	}
	if plan == nil || len(plan.Tasks) == 0 {
		return nil
	}
	p := &Progress{Total: len(plan.Tasks)}
	for _, t := range tasks {
		if step := t.Seq - planSeq; t.Kind == domain.TaskKindImplement && t.State == domain.TaskStateSucceeded &&
			step >= 1 && step <= p.Total {
			p.Done++
		}
	}
	return p
}

// blocked explains a card whose next task is queued and cannot start.
func (a *App) blocked(ctx context.Context, i domain.Item, tasks []domain.Task) (string, error) {
	if i.Status != domain.StatusInProgress && i.Status != domain.StatusReview {
		return "", nil
	}
	if slices.ContainsFunc(tasks, func(t domain.Task) bool { return t.State == domain.TaskStateRunning }) {
		return "", nil
	}
	n := slices.IndexFunc(tasks, func(t domain.Task) bool { return t.State == domain.TaskStateQueued })
	if n < 0 {
		return "", nil
	}
	return a.Store.Blocked(ctx, tasks[n].ID)
}

// Items lists the user's cards, of one project when projectID is not 0.
// changedSince limits to cards updated after it (zero = all).
func (a *App) Items(ctx context.Context, userID, projectID uint, changedSince time.Time) ([]Item, error) {
	if userID == 0 {
		return nil, domain.ErrUnauthorized
	}
	if projectID != 0 {
		if _, err := a.Store.ProjectFor(ctx, userID, projectID); err != nil {
			return nil, err
		}
	}
	rows, err := a.Store.Items(ctx, userID, projectID, changedSince)
	if err != nil {
		return nil, err
	}
	out := make([]Item, 0, len(rows))
	projects := map[uint]projectData{}
	for _, i := range rows {
		p, ok := projects[i.ProjectID]
		if !ok {
			row, err := a.Store.ProjectFor(ctx, userID, i.ProjectID)
			if errors.Is(err, domain.ErrNotFound) {
				continue // deleted meanwhile
			}
			if err != nil {
				return nil, err
			}
			if p, err = a.projectData(ctx, *row); err != nil {
				return nil, err
			}
			projects[i.ProjectID] = p
		}
		v, _, err := a.card(ctx, p, i)
		if err != nil {
			return nil, err
		}
		v.Hidden = p.project.Hidden(&i)
		out = append(out, v)
	}
	return out, nil
}

func (a *App) ownedItem(ctx context.Context, userID, id uint) (*domain.Item, *domain.Project, error) {
	i, err := a.Store.ItemFor(ctx, userID, id)
	if err != nil {
		return nil, nil, err
	}
	p, err := a.Store.ProjectFor(ctx, userID, i.ProjectID)
	if err != nil {
		return nil, nil, err
	}
	return i, p, nil
}

func (a *App) Item(ctx context.Context, userID, id uint) (ItemDetail, error) {
	i, p, err := a.ownedItem(ctx, userID, id)
	if err != nil {
		return ItemDetail{}, err
	}
	data, err := a.projectData(ctx, *p)
	if err != nil {
		return ItemDetail{}, err
	}
	v, tasks, err := a.card(ctx, data, *i)
	if err != nil {
		return ItemDetail{}, err
	}
	diff, complete, err := a.diff(ctx, *p, *i, tasks)
	if err != nil {
		return ItemDetail{}, err
	}
	if !complete {
		v.Actions = slices.DeleteFunc(v.Actions, func(s string) bool { return s == "approve" })
	}
	return ItemDetail{
		Item: v, Body: i.Snapshot.Body, Branch: i.Branch, HeadSHA: i.HeadSHA,
		ReplyDraft: i.ReplyDraft, Fork: i.Snapshot.Fork, Tasks: tasks, Diff: diff, DiffComplete: complete,
	}, nil
}

// diff is the PR diff from GitHub. Without a PR, or if GitHub fails, it is the
// patches of the implement runs in order. complete is false when the text is cut
// or, with a PR, is those patches: they miss commits pushed by others.
func (a *App) diff(ctx context.Context, p domain.Project, i domain.Item, tasks []Task) (string, bool, error) {
	n := prNumber(i)
	// Without access to the repository, its diff is not read with the App's token.
	if n > 0 && p.AccessError == "" {
		_, err := a.connection(ctx, p.UserID)
		if err == nil {
			var d []byte
			d, err = a.GitHub.PullDiff(ctx, github.Ref{InstallationID: p.InstallationID, FullName: p.FullName}, n)
			if err == nil {
				return truncate(string(d), maxDiff), len(d) <= maxDiff, nil
			}
		}
		log.Printf("diff of item %d from GitHub: %v", i.ID, err)
	}
	var out strings.Builder
	for _, t := range tasks {
		if t.Kind != domain.TaskKindImplement || len(t.Runs) == 0 {
			continue
		}
		last := t.Runs[len(t.Runs)-1]
		if last.State != domain.RunStateSucceeded {
			continue
		}
		r, err := a.Store.RunFor(ctx, p.UserID, last.ID)
		if err != nil {
			return "", false, err
		}
		out.Write(redacted(r.Patch))
	}
	return truncate(out.String(), maxDiff), n == 0 && out.Len() <= maxDiff, nil
}

// redacted masks secrets that a patch carries over in unchanged lines.
func redacted(b []byte) []byte { return redact.New().Bytes(b) }

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// reload returns the card after an action and records it.
func (a *App) reload(ctx context.Context, userID, id uint, action string) (Item, error) {
	i, p, err := a.ownedItem(ctx, userID, id)
	if err != nil {
		return Item{}, err
	}
	a.audit(ctx, domain.AuditLog{
		UserID: userID, ProjectID: p.ID, Action: action,
		Target: fmt.Sprintf("%s#%d", p.FullName, i.Number),
	})
	data, err := a.projectData(ctx, *p)
	if err != nil {
		return Item{}, err
	}
	v, _, err := a.card(ctx, data, *i)
	return v, err
}

// Act runs process, retry, or cancel.
func (a *App) Act(ctx context.Context, userID, id uint, action string) (Item, error) {
	run := map[string]func(context.Context, uint) error{
		"process": a.Orchestrator.Process, "retry": a.Orchestrator.Retry, "cancel": a.Orchestrator.Cancel,
	}[action]
	if run == nil {
		return Item{}, domain.ErrNotFound
	}
	if _, _, err := a.ownedItem(ctx, userID, id); err != nil {
		return Item{}, err
	}
	if err := run(ctx, id); err != nil {
		return Item{}, err
	}
	return a.reload(ctx, userID, id, "item."+action)
}

func (a *App) Approve(ctx context.Context, userID, id uint, headSHA string) (Item, error) {
	i, p, err := a.ownedItem(ctx, userID, id)
	if err != nil {
		return Item{}, err
	}
	if headSHA == "" {
		return Item{}, invalid("head_sha is required")
	}
	if headSHA != i.HeadSHA {
		return Item{}, github.ErrHeadMoved
	}
	data, err := a.projectData(ctx, *p)
	if err != nil {
		return Item{}, err
	}
	_, tasks, err := a.card(ctx, data, *i)
	if err != nil {
		return Item{}, err
	}
	_, complete, err := a.diff(ctx, *p, *i, tasks)
	if err != nil {
		return Item{}, err
	}
	if !complete {
		return Item{}, &PublicError{Kind: domain.ErrConflict, Msg: "the diff cannot be shown in full: approve on GitHub"}
	}
	if err := a.Orchestrator.Approve(ctx, id, headSHA); err != nil {
		return Item{}, err
	}
	return a.reload(ctx, userID, id, "item.approve")
}

func (a *App) SendBack(ctx context.Context, userID, id uint, note string) (Item, error) {
	if _, _, err := a.ownedItem(ctx, userID, id); err != nil {
		return Item{}, err
	}
	note = strings.TrimSpace(note)
	if note == "" || utf8.RuneCountInString(note) > maxNote {
		return Item{}, invalid("note must be 1 to 4000 characters")
	}
	if err := a.Orchestrator.SendBack(ctx, id, note); err != nil {
		return Item{}, err
	}
	return a.reload(ctx, userID, id, "item.send_back")
}

// ItemPatch moves a card to a manual column (null removes it) or changes its
// agent. ColumnID stays raw to tell null from omitted.
type ItemPatch struct {
	ColumnID json.RawMessage `json:"manual_column_id"`
	AgentID  *uint           `json:"agent_id"`
}

func (a *App) UpdateItem(ctx context.Context, userID, id uint, in ItemPatch) (Item, error) {
	i, _, err := a.ownedItem(ctx, userID, id)
	if err != nil {
		return Item{}, err
	}
	// Validate everything before changing anything.
	moving := len(in.ColumnID) > 0
	if !moving && in.AgentID == nil {
		return Item{}, invalid("nothing to change")
	}
	var column *uint
	if moving && !bytes.Equal(in.ColumnID, []byte("null")) {
		if err := json.Unmarshal(in.ColumnID, &column); err != nil {
			return Item{}, invalid("invalid manual_column_id")
		}
		if err := a.checkManualColumn(ctx, i, *column); err != nil {
			return Item{}, err
		}
	}
	if in.AgentID != nil {
		agent, err := a.Store.AgentFor(ctx, userID, *in.AgentID)
		if err != nil {
			return Item{}, err
		}
		if agent.ProjectID != i.ProjectID {
			return Item{}, domain.ErrNotFound
		}
	}
	if moving {
		if err := a.Orchestrator.SetManualColumn(ctx, id, column); err != nil {
			return Item{}, err
		}
	}
	if in.AgentID != nil {
		if err := a.Orchestrator.ChangeAgent(ctx, id, *in.AgentID); err != nil {
			return Item{}, err
		}
	}
	return a.reload(ctx, userID, id, "item.updated")
}

func (a *App) checkManualColumn(ctx context.Context, i *domain.Item, columnID uint) error {
	cols, err := a.Store.Columns(ctx, i.ProjectID)
	if err != nil {
		return err
	}
	n := slices.IndexFunc(cols, func(c domain.BoardColumn) bool { return c.ID == columnID })
	if n < 0 {
		return domain.ErrNotFound
	}
	if len(cols[n].Statuses) > 0 {
		return invalid("only columns without a status take cards by hand")
	}
	if i.Status != domain.StatusTodo {
		return domain.ErrInvalidState
	}
	return nil
}
