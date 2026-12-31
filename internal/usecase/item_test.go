package usecase

import (
	"reflect"
	"testing"

	"github.com/redantworks/antline/internal/domain"
)

func TestProgress(t *testing.T) {
	task := func(id uint, kind domain.TaskKind, seq int, state domain.TaskState) Task {
		return Task{ID: id, Kind: kind, Seq: seq, State: state}
	}
	plan := func(id uint, seq, steps int) Task {
		v := task(id, domain.TaskKindPlan, seq, domain.TaskStateSucceeded)
		v.Runs = []Run{{Plan: &domain.Plan{Tasks: make([]domain.PlanTask, steps)}}}
		return v
	}
	impl := func(id uint, seq int, state domain.TaskState) Task {
		return task(id, domain.TaskKindImplement, seq, state)
	}
	const ok, running, failed = domain.TaskStateSucceeded, domain.TaskStateRunning, domain.TaskStateFailed

	for name, c := range map[string]struct {
		tasks []Task
		want  *Progress
	}{
		"no tasks":        {nil, nil},
		"still planning":  {[]Task{task(1, domain.TaskKindPlan, 0, running)}, nil},
		"nothing to do":   {[]Task{plan(1, 0, 0)}, nil},
		"not started":     {[]Task{plan(1, 0, 4)}, &Progress{Total: 4}},
		"second running":  {[]Task{plan(1, 0, 4), impl(2, 1, ok), impl(3, 2, running)}, &Progress{Done: 1, Total: 4}},
		"failed not done": {[]Task{plan(1, 0, 2), impl(2, 1, failed)}, &Progress{Total: 2}},
		"review fixes do not count": {
			[]Task{plan(1, 0, 1), impl(2, 1, ok), task(3, domain.TaskKindReview, 2, ok), impl(4, 3, ok)},
			&Progress{Done: 1, Total: 1},
		},
		"latest plan wins": {
			[]Task{plan(1, 0, 3), impl(2, 1, ok), plan(3, 2, 2)},
			&Progress{Total: 2},
		},
	} {
		if got := progress(c.tasks); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: progress = %+v, want %+v", name, got, c.want)
		}
	}
}
