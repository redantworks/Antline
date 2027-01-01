package domain

import (
	"slices"
	"strings"
)

// featureLabels mark an issue as a feature request, in any case.
var featureLabels = []string{"enhancement", "feature", "feature request"}

// SwitchedOff reports whether an intake switch of the project excludes the item.
func (p *Project) SwitchedOff(it *Item) bool {
	switch {
	case it.Kind == ItemKindPR:
		return p.SkipPulls
	case slices.ContainsFunc(it.Snapshot.Labels, func(l string) bool {
		return slices.Contains(featureLabels, strings.ToLower(l))
	}):
		return p.SkipFeatures
	}
	return p.SkipIssues
}

// Hidden reports whether the card is left off the board: a switched-off card
// shows only while it has work or needs a person.
func (p *Project) Hidden(it *Item) bool {
	return p.SwitchedOff(it) && (it.Status == StatusTodo || it.Status == StatusDone)
}
