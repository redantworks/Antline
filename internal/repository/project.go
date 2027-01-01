package repository

import (
	"context"

	"gorm.io/gorm"

	"github.com/redantworks/antline/internal/domain"
)

const ownedProjects = "SELECT id FROM projects WHERE user_id = ?"

func (s *store) Connection(ctx context.Context, userID uint) (*domain.GitHubConnection, error) {
	return first[domain.GitHubConnection](s.q(ctx).Where("user_id = ?", userID))
}

func (s *store) SaveConnection(ctx context.Context, c *domain.GitHubConnection) error {
	return save(s.q(ctx), c.ID, c)
}

func (s *store) DeleteConnection(ctx context.Context, userID uint) error {
	return s.q(ctx).Where("user_id = ?", userID).Delete(&domain.GitHubConnection{}).Error
}

func (s *store) Projects(ctx context.Context, userID uint) ([]domain.Project, error) {
	q := s.q(ctx).Order("id")
	if userID != 0 {
		q = q.Where("user_id = ?", userID)
	}
	return list[domain.Project](q)
}

func (s *store) Project(ctx context.Context, id uint) (*domain.Project, error) {
	return first[domain.Project](s.q(ctx).Where("id = ?", id))
}

func (s *store) ProjectFor(ctx context.Context, userID, id uint) (*domain.Project, error) {
	return first[domain.Project](s.q(ctx).Where("id = ? AND user_id = ?", id, userID))
}

func (s *store) SaveProject(ctx context.Context, p *domain.Project) error {
	return save(s.q(ctx), p.ID, p)
}

func (s *store) SetProjectAccess(ctx context.Context, id uint, accessError string) error {
	return s.q(ctx).Model(&domain.Project{}).Where("id = ?", id).Update("access_error", accessError).Error
}

func (s *store) SetProjectInstallation(ctx context.Context, id uint, installationID int64) error {
	return s.q(ctx).Model(&domain.Project{}).Where("id = ?", id).
		Updates(map[string]any{"installation_id": installationID, "access_error": ""}).Error
}

func (s *store) DeleteProject(ctx context.Context, id uint) error {
	return s.q(ctx).Transaction(func(tx *gorm.DB) error {
		const tasks = "SELECT t.id FROM tasks t JOIN items i ON i.id = t.item_id WHERE i.project_id = ?"
		for _, stmt := range []string{
			"DELETE FROM run_events WHERE run_id IN (SELECT id FROM runs WHERE task_id IN (" + tasks + "))",
			"DELETE FROM runs WHERE task_id IN (" + tasks + ")",
			"DELETE FROM tasks WHERE item_id IN (SELECT id FROM items WHERE project_id = ?)",
			"DELETE FROM notifications WHERE link IN (SELECT '/items/' || id FROM items WHERE project_id = ?)",
			"DELETE FROM notification_marks WHERE item_id IN (SELECT id FROM items WHERE project_id = ?)",
			"DELETE FROM items WHERE project_id = ?",
			"DELETE FROM agents WHERE project_id = ?",
			"DELETE FROM board_columns WHERE project_id = ?",
			"DELETE FROM projects WHERE id = ?",
		} {
			if err := tx.Exec(stmt, id).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *store) Columns(ctx context.Context, projectID uint) ([]domain.BoardColumn, error) {
	return list[domain.BoardColumn](s.q(ctx).Where("project_id = ?", projectID).Order("position, id"))
}

func (s *store) ReplaceColumns(ctx context.Context, projectID uint, cols []domain.BoardColumn) error {
	return s.q(ctx).Transaction(func(tx *gorm.DB) error {
		var old []uint
		if err := tx.Model(&domain.BoardColumn{}).Where("project_id = ?", projectID).Pluck("id", &old).Error; err != nil {
			return err
		}
		removed := map[uint]bool{}
		for _, id := range old {
			removed[id] = true
		}
		for i := range cols {
			c := &cols[i]
			if c.ID != 0 {
				if !removed[c.ID] { // unknown, foreign, or repeated
					return domain.ErrNotFound
				}
				delete(removed, c.ID)
			}
			c.ProjectID, c.Position = projectID, i
			if err := save(tx, c.ID, c); err != nil {
				return err
			}
		}
		for id := range removed {
			err := tx.Model(&domain.Item{}).Where("manual_column_id = ?", id).Update("manual_column_id", nil).Error
			if err != nil {
				return err
			}
			if err := tx.Delete(&domain.BoardColumn{}, id).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *store) Agents(ctx context.Context, projectID uint) ([]domain.Agent, error) {
	return list[domain.Agent](s.q(ctx).Where("project_id = ?", projectID).Order("id"))
}

func (s *store) Agent(ctx context.Context, id uint) (*domain.Agent, error) {
	return first[domain.Agent](s.q(ctx).Where("id = ?", id))
}

func (s *store) AgentFor(ctx context.Context, userID, id uint) (*domain.Agent, error) {
	return first[domain.Agent](s.q(ctx).Where("id = ? AND project_id IN ("+ownedProjects+")", id, userID))
}

func (s *store) SaveAgent(ctx context.Context, a *domain.Agent) error {
	return save(s.q(ctx), a.ID, a)
}

func (s *store) DeleteAgent(ctx context.Context, id uint) error {
	return s.q(ctx).Delete(&domain.Agent{}, id).Error
}

func (s *store) RunningByAgent(ctx context.Context, projectID uint) (map[uint]int, error) {
	return s.tasksByAgent(ctx, projectID, domain.TaskStateRunning)
}

func (s *store) LoadByAgent(ctx context.Context, projectID uint) (map[uint]int, error) {
	return s.tasksByAgent(ctx, projectID, domain.TaskStateQueued, domain.TaskStateRunning)
}

func (s *store) tasksByAgent(ctx context.Context, projectID uint, states ...domain.TaskState) (map[uint]int, error) {
	var rows []struct {
		AgentID uint
		N       int
	}
	err := s.q(ctx).Model(&domain.Task{}).Select("agent_id, count(*) AS n").
		Where("state IN ? AND item_id IN (SELECT id FROM items WHERE project_id = ?)", states, projectID).
		Group("agent_id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := map[uint]int{}
	for _, r := range rows {
		out[r.AgentID] = r.N
	}
	return out, nil
}
