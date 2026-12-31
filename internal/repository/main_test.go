package repository

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/redantworks/antline/internal/domain"
)

// testDB gives each test its own schema in TEST_DATABASE_URL.
func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	admin, err := NewDB(dsn, false)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("t_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := NewDB(dsn+sep+"search_path="+schema, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := admin.Exec("DROP SCHEMA " + schema + " CASCADE").Error; err != nil {
			t.Error(err)
		}
		for _, d := range []*gorm.DB{db, admin} {
			if sqlDB, err := d.DB(); err == nil {
				_ = sqlDB.Close()
			}
		}
	})
	return db
}

var ctx = context.Background()

// fixture is one user's project with a ready CLI, one agent, and one item.
type fixture struct {
	s       Store
	db      *gorm.DB
	project domain.Project
	agent   domain.Agent
	item    domain.Item
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db := testDB(t)
	f := &fixture{s: NewStore(db), db: db}
	f.project = domain.Project{UserID: 1, RepoID: 100, FullName: "o/r", DefaultBranch: "main"}
	must(t, f.s.SaveProject(ctx, &f.project))
	must(t, f.s.SaveCLI(ctx, &domain.CLI{Name: domain.CLIClaude, Status: domain.CLIStateReady}))
	f.agent = domain.Agent{ProjectID: f.project.ID, Name: "a", CLI: domain.CLIClaude, Concurrency: 1, Enabled: true}
	must(t, f.s.SaveAgent(ctx, &f.agent))
	f.item = f.newItem(t, 1)
	return f
}

func (f *fixture) newItem(t *testing.T, number int) domain.Item {
	t.Helper()
	i := domain.Item{ProjectID: f.project.ID, Kind: domain.ItemKindIssue, Number: number, Status: domain.StatusTodo}
	must(t, f.s.SaveItem(ctx, &i))
	return i
}

func (f *fixture) enqueue(t *testing.T, itemID uint) domain.Task {
	t.Helper()
	task := domain.Task{ItemID: itemID, Kind: domain.TaskKindPlan, AgentID: f.agent.ID}
	must(t, f.s.Enqueue(ctx, &task))
	return task
}
