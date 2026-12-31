package orchestrator

import (
	"strings"
	"testing"
	"time"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
)

func TestEvaluateMerge(t *testing.T) {
	yes, no := true, false
	base := MergeInput{
		Harness: true, AutoApproval: true, Verified: true, HeadSHA: "a", ReviewedSHA: "a", Mergeable: &yes,
		Checks: github.CheckSummary{Total: 1}, WaitedFor: domain.ChecksGrace,
	}
	external := func(in *MergeInput) { in.Harness, in.Verified, in.AutoApprovalExternal = false, false, true }
	cases := []struct {
		name string
		edit func(*MergeInput)
		want MergeAction
	}{
		{"all conditions met", func(*MergeInput) {}, MergeNow},
		{"auto approval off", func(in *MergeInput) { in.AutoApproval = false }, MergeAwaitHuman},
		{"external off", func(in *MergeInput) { in.Harness = false }, MergeAwaitHuman},
		{"external on, unverified is fine", external, MergeNow},
		{"fork is never harness", func(in *MergeInput) { in.Fork = true }, MergeAwaitHuman},
		{"external fork with CI", func(in *MergeInput) { external(in); in.Fork = true }, MergeNow},
		{"paused", func(in *MergeInput) { in.Paused = true }, MergeNeedsHuman},
		{"no head", func(in *MergeInput) { in.HeadSHA, in.ReviewedSHA = "", "" }, MergeReview},
		{"new commit after pass", func(in *MergeInput) { in.HeadSHA = "b" }, MergeReview},
		{"verification missing", func(in *MergeInput) { in.Verified = false }, MergeNeedsHuman},
		{"workflows touched", func(in *MergeInput) { in.TouchesWorkflows = true }, MergeNeedsHuman},
		{"conflicts", func(in *MergeInput) { in.Mergeable = &no }, MergeNeedsHuman},
		{"CI red", func(in *MergeInput) { in.Checks = github.CheckSummary{Total: 1, Failed: 1, Names: []string{"ci"}} }, MergeNeedsHuman},
		{"CI red before grace", func(in *MergeInput) { in.Checks.Failed, in.WaitedFor = 1, 0 }, MergeNeedsHuman},
		{"within grace", func(in *MergeInput) { in.WaitedFor = domain.ChecksGrace - time.Second }, MergeWait},
		{"checks running", func(in *MergeInput) { in.Checks.Pending = 1 }, MergeWait},
		{"checks running too long", func(in *MergeInput) { in.Checks.Pending, in.WaitedFor = 1, domain.AgentRunTimeout }, MergeNeedsHuman},
		{"mergeability unknown", func(in *MergeInput) { in.Mergeable = nil }, MergeWait},
		{"mergeability unknown too long", func(in *MergeInput) { in.Mergeable, in.WaitedFor = nil, domain.AgentRunTimeout }, MergeNeedsHuman},
		{"no checks, harness", func(in *MergeInput) { in.Checks = github.CheckSummary{} }, MergeNow},
		{"no checks, external", func(in *MergeInput) { external(in); in.Checks = github.CheckSummary{} }, MergeNeedsHuman},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := base
			c.edit(&in)
			got, reason := EvaluateMerge(in)
			if got != c.want || (got != MergeNow && reason == "") {
				t.Fatalf("got %s %q, want %s", got, reason, c.want)
			}
		})
	}
}

func TestParsePlan(t *testing.T) {
	task := `{"title":"t","instructions":"i"}`
	plan := func(class, draft string, n int) string {
		tasks := strings.TrimSuffix(strings.Repeat(task+",", n), ",")
		return `{"classification":"` + class + `","summary":"s","reply_draft":"` + draft + `","tasks":[` + tasks + `]}`
	}
	cases := []struct {
		name, raw string
		ok        bool
	}{
		{"one task", plan("bug", "", 1), true},
		{"five tasks", plan("feature", "", 5), true},
		{"fenced", "```json\n" + plan("bug", "", 1) + "\n```", true},
		{"question", plan("question", "reply", 0), true},
		{"unclear", plan("unclear", "reply", 0), true},
		{"empty", "", false},
		{"null", "null", false},
		{"broken", "{", false},
		{"six tasks", plan("bug", "", 6), false},
		{"no tasks", plan("bug", "", 0), false},
		{"blank task", `{"classification":"bug","tasks":[{"title":" ","instructions":"i"}]}`, false},
		{"question with task", plan("question", "r", 1), false},
		{"question without draft", plan("question", "", 0), false},
		{"unknown class", plan("chore", "", 1), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ParsePlan([]byte(c.raw)); (err == nil) != c.ok {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestParseVerdict(t *testing.T) {
	cases := []struct{ name, raw, want string }{
		{"pass", pass, verdictPass},
		{"changes", changes, verdictChanges},
		{"pass with blocker", `{"verdict":"pass","findings":[{"severity":"blocker"}]}`, verdictChanges},
		{"pass with minor", `{"verdict":"pass","findings":[{"severity":"minor"}]}`, verdictPass},
		{"unknown verdict", `{"verdict":"ok"}`, ""},
		{"unknown severity", `{"verdict":"pass","findings":[{"severity":"critical"}]}`, ""},
		{"broken", "no", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v, err := ParseVerdict([]byte(c.raw))
			if v.Verdict != c.want || (err == nil) != (c.want != "") {
				t.Fatalf("got %q, %v", v.Verdict, err)
			}
		})
	}
}

func TestSelectAgent(t *testing.T) {
	role := domain.RoleReviewer
	off := agent(1, role)
	off.Enabled = false
	other := agent(2, role)
	other.CLI = domain.CLICodex
	agents := []domain.Agent{off, other, agent(4, role), agent(3, role), agent(5, domain.RoleBugFixer)}
	ready := map[domain.CLIName]bool{domain.CLIClaude: true}
	four, five := uint(4), uint(5)
	cases := []struct {
		name      string
		running   map[uint]int
		exclude   map[uint]bool
		preferred *uint
		want      uint
	}{
		{"tie goes to lowest ID", nil, nil, nil, 3},
		{"least busy", map[uint]int{3: 1}, nil, nil, 4},
		{"excluded", nil, map[uint]bool{3: true}, nil, 4},
		{"preferred wins", map[uint]int{4: 9}, nil, &four, 4},
		{"ineligible preferred ignored", nil, nil, &five, 3},
		{"none", nil, map[uint]bool{3: true, 4: true}, nil, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := SelectAgent(agents, role, ready, c.running, c.exclude, c.preferred)
			if got.ID != c.want || ok != (c.want != 0) {
				t.Fatalf("got %d %v", got.ID, ok)
			}
		})
	}
}

func TestPromptAndRedacted(t *testing.T) {
	a := domain.Agent{Instructions: "be brief"}
	got := prompt(a, "do", [2]string{"body", ""})
	if !strings.Contains(got, "(empty)") || !strings.Contains(got, "be brief") || got == prompt(a, "do", [2]string{"body", ""}) {
		t.Fatalf("prompt = %q", got)
	}
	s := New(Deps{}).(*service)
	if s.redacted("ab€", 3) != "ab" {
		t.Fatal("cut inside a rune")
	}
}
