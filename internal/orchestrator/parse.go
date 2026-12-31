package orchestrator

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/redantworks/antline/internal/domain"
)

var errInvalidOutput = errors.New("invalid model output")

const (
	verdictPass    = "pass"
	verdictChanges = "changes_requested"
	severityBlock  = "blocker"
)

var severities = []string{severityBlock, "major", "minor"}

const planSchema = `{"type":"object","additionalProperties":false,
"required":["classification","summary","reply_draft","tasks"],
"properties":{"classification":{"enum":["bug","feature","question","unclear"]},
"summary":{"type":"string"},"reply_draft":{"type":"string"},
"tasks":{"type":"array","maxItems":5,"items":{"type":"object","additionalProperties":false,
"required":["title","instructions"],"properties":{"title":{"type":"string"},"instructions":{"type":"string"}}}}}}`

const verdictSchema = `{"type":"object","additionalProperties":false,
"required":["verdict","summary","findings"],
"properties":{"verdict":{"enum":["pass","changes_requested"]},"summary":{"type":"string"},
"findings":{"type":"array","items":{"type":"object","additionalProperties":false,
"required":["file","line","severity","note"],"properties":{"file":{"type":"string"},"line":{"type":"integer"},
"severity":{"enum":["blocker","major","minor"]},"note":{"type":"string"}}}}}}`

// decode reads one JSON value, optionally inside a Markdown code fence.
func decode(raw []byte, v any) error {
	raw = bytes.TrimSpace(raw)
	if rest, ok := bytes.CutPrefix(raw, []byte("```")); ok {
		rest = bytes.TrimPrefix(rest, []byte("json"))
		if rest, ok = bytes.CutSuffix(rest, []byte("```")); ok {
			raw = bytes.TrimSpace(rest)
		}
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("%w: %v", errInvalidOutput, err)
	}
	return nil
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

// ParsePlan validates the orchestrator output.
func ParsePlan(raw []byte) (domain.Plan, error) {
	var p domain.Plan
	if err := decode(raw, &p); err != nil {
		return domain.Plan{}, err
	}
	switch p.Classification {
	case domain.ItemTypeBug, domain.ItemTypeFeature:
		if len(p.Tasks) < 1 || len(p.Tasks) > domain.MaxPlanTasks {
			return domain.Plan{}, fmt.Errorf("%w: %d tasks", errInvalidOutput, len(p.Tasks))
		}
		for _, t := range p.Tasks {
			if blank(t.Title) || blank(t.Instructions) {
				return domain.Plan{}, fmt.Errorf("%w: task without title or instructions", errInvalidOutput)
			}
		}
	case domain.ItemTypeQuestion, domain.ItemTypeUnclear:
		if len(p.Tasks) != 0 || blank(p.ReplyDraft) {
			return domain.Plan{}, fmt.Errorf("%w: %s needs a reply draft and no tasks", errInvalidOutput, p.Classification)
		}
	default:
		return domain.Plan{}, fmt.Errorf("%w: classification %q", errInvalidOutput, p.Classification)
	}
	return p, nil
}

// ParseVerdict turns a pass with a blocker finding into changes_requested.
func ParseVerdict(raw []byte) (domain.Verdict, error) {
	var v domain.Verdict
	if err := decode(raw, &v); err != nil {
		return domain.Verdict{}, err
	}
	if v.Verdict != verdictPass && v.Verdict != verdictChanges {
		return domain.Verdict{}, fmt.Errorf("%w: verdict %q", errInvalidOutput, v.Verdict)
	}
	for _, f := range v.Findings {
		if !slices.Contains(severities, f.Severity) {
			return domain.Verdict{}, fmt.Errorf("%w: severity %q", errInvalidOutput, f.Severity)
		}
		if f.Severity == severityBlock {
			v.Verdict = verdictChanges
		}
	}
	return v, nil
}
