package usecase

import (
	"context"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

const (
	defaultActivityPage = 50
	maxActivityPage     = 200
)

type Settings struct {
	Paused         bool    `json:"paused"`
	DailyTaskLimit int     `json:"daily_task_limit"`
	DailyBudgetUSD float64 `json:"daily_budget_usd"`
}

type SettingsPatch struct {
	DailyTaskLimit *int     `json:"daily_task_limit"`
	DailyBudgetUSD *float64 `json:"daily_budget_usd"`
}

type Activity struct {
	ID        uint      `json:"id"`
	Action    string    `json:"action"`
	Target    string    `json:"target"`
	Detail    string    `json:"detail"`
	ProjectID uint      `json:"project_id"`
	UserID    uint      `json:"user_id"`
	CostUSD   *float64  `json:"cost_usd"`
	CreatedAt time.Time `json:"created_at"`
}

type ActivityPage struct {
	Entries      []Activity `json:"entries"`
	CostTodayUSD float64    `json:"cost_today_usd"`
	NextBefore   *uint      `json:"next_before"`
}

func settingsView(s *domain.UserSettings) Settings {
	return Settings{Paused: s.Paused, DailyTaskLimit: s.DailyTaskLimit, DailyBudgetUSD: s.DailyBudgetUSD}
}

func (a *App) Settings(ctx context.Context, userID uint) (Settings, error) {
	s, err := a.Store.Settings(ctx, userID)
	if err != nil {
		return Settings{}, err
	}
	return settingsView(s), nil
}

func (a *App) changeSettings(ctx context.Context, userID uint, action string, change func(*domain.UserSettings) error) (Settings, error) {
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	s, err := a.Store.Settings(ctx, userID)
	if err != nil {
		return Settings{}, err
	}
	if err := change(s); err != nil {
		return Settings{}, err
	}
	if err := a.Store.SaveSettings(ctx, s); err != nil {
		return Settings{}, err
	}
	a.audit(ctx, domain.AuditLog{UserID: userID, Action: action})
	return settingsView(s), nil
}

func (a *App) UpdateSettings(ctx context.Context, userID uint, in SettingsPatch) (Settings, error) {
	return a.changeSettings(ctx, userID, "settings.updated", func(s *domain.UserSettings) error {
		set(&s.DailyTaskLimit, in.DailyTaskLimit)
		set(&s.DailyBudgetUSD, in.DailyBudgetUSD)
		return validLimits(s.DailyTaskLimit, s.DailyBudgetUSD)
	})
}

// Pause stops or resumes all of the user's projects.
func (a *App) Pause(ctx context.Context, userID uint, paused bool) (Settings, error) {
	action := "settings.resumed"
	if paused {
		action = "settings.paused"
	}
	return a.changeSettings(ctx, userID, action, func(s *domain.UserSettings) error {
		s.Paused = paused
		return nil
	})
}

// Activity returns a page of history, newest first, older than before (0 = newest).
func (a *App) Activity(ctx context.Context, userID, projectID, before uint, limit int) (ActivityPage, error) {
	if projectID != 0 {
		if _, err := a.Store.ProjectFor(ctx, userID, projectID); err != nil {
			return ActivityPage{}, err
		}
	}
	if limit == 0 {
		limit = defaultActivityPage
	}
	if limit < 1 || limit > maxActivityPage {
		return ActivityPage{}, invalid("limit must be 1 to 200")
	}
	rows, err := a.Store.Activity(ctx, userID, projectID, before, limit)
	if err != nil {
		return ActivityPage{}, err
	}
	cost, err := a.Store.CostSince(ctx, userID, projectID, time.Now().UTC().Truncate(24*time.Hour))
	if err != nil {
		return ActivityPage{}, err
	}
	page := ActivityPage{Entries: make([]Activity, 0, len(rows)), CostTodayUSD: cost}
	for _, r := range rows {
		page.Entries = append(page.Entries, Activity{
			ID: r.ID, Action: r.Action, Target: r.Target, Detail: r.Detail, ProjectID: r.ProjectID,
			UserID: r.UserID, CostUSD: r.CostUSD, CreatedAt: r.CreatedAt,
		})
	}
	if len(rows) == limit {
		page.NextBefore = &rows[len(rows)-1].ID
	}
	return page, nil
}
