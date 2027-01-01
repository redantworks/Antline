package domain

import "testing"

func TestIntakeSwitches(t *testing.T) {
	issue := func(labels ...string) Item {
		return Item{Kind: ItemKindIssue, Status: StatusTodo, Snapshot: Snapshot{Labels: labels}}
	}
	pr := Item{Kind: ItemKindPR, Status: StatusTodo}
	noIssues, noFeatures, noPulls := Project{SkipIssues: true}, Project{SkipFeatures: true}, Project{SkipPulls: true}

	for name, c := range map[string]struct {
		p    Project
		item Item
		off  bool
	}{
		"all on by default":            {Project{}, issue("enhancement"), false},
		"issues off":                   {noIssues, issue("bug"), true},
		"issues off, unlabeled":        {noIssues, issue(), true},
		"issues off, feature stays":    {noIssues, issue("feature"), false},
		"issues off, pull stays":       {noIssues, pr, false},
		"features off, enhancement":    {noFeatures, issue("bug", "Enhancement"), true},
		"features off, feature":        {noFeatures, issue("FEATURE"), true},
		"features off, two words":      {noFeatures, issue("Feature Request"), true},
		"features off, unlabeled":      {noFeatures, issue(), false},
		"features off, similar label":  {noFeatures, issue("feature-flag"), false},
		"pulls off":                    {noPulls, pr, true},
		"pulls off, harness issue too": {noPulls, issue(), false},
	} {
		if got := c.p.SwitchedOff(&c.item); got != c.off {
			t.Errorf("%s: off = %v, want %v", name, got, c.off)
		}
	}
}

// Given a switched-off card, then it is hidden only while nothing is happening.
func TestHiddenCards(t *testing.T) {
	p := Project{SkipIssues: true}
	for status, hidden := range map[Status]bool{
		StatusTodo: true, StatusDone: true,
		StatusInProgress: false, StatusReview: false, StatusNeedsHuman: false,
	} {
		it := Item{Kind: ItemKindIssue, Status: status}
		if got := p.Hidden(&it); got != hidden {
			t.Errorf("%s: hidden = %v, want %v", status, got, hidden)
		}
	}
	on := Project{}
	if on.Hidden(&Item{Kind: ItemKindIssue, Status: StatusTodo}) {
		t.Error("a switched-on card is hidden")
	}
}
