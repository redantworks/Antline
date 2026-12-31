package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/repository"
)

// EvaluateMerge is the merge policy of TECH_SPEC section 8. A harness PR must
// also be verified; checks get ChecksGrace to appear and AgentRunTimeout to end.
func EvaluateMerge(in MergeInput) (MergeAction, string) {
	harness := in.Harness && !in.Fork
	switch {
	case !in.AutoApproval:
		return MergeAwaitHuman, "auto approval is off"
	case !harness && !in.AutoApprovalExternal:
		return MergeAwaitHuman, "auto approval of external pull requests is off"
	case in.Paused:
		return MergeNeedsHuman, "paused"
	case in.HeadSHA == "" || in.HeadSHA != in.ReviewedSHA:
		return MergeReview, "no passing review of the current commit"
	case in.BaseRef != in.ReviewedBaseRef || in.BaseSHA != in.ReviewedBaseSHA:
		return MergeReview, "the base changed since the review"
	case in.BaseRef != in.DefaultBranch:
		return MergeAwaitHuman, "the pull request does not target the default branch"
	case harness && !in.Verified:
		return MergeNeedsHuman, "harness verification has not passed for this commit"
	case in.TouchesWorkflows:
		return MergeNeedsHuman, "the pull request changes .github/workflows or .github/actions"
	case in.Mergeable != nil && !*in.Mergeable:
		return MergeNeedsHuman, "the pull request has conflicts"
	case in.Checks.Failed > 0:
		return MergeNeedsHuman, "checks failed: " + strings.Join(in.Checks.Names, ", ")
	case in.WaitedFor < domain.ChecksGrace:
		return MergeWait, "waiting for checks to appear"
	case in.Checks.Pending > 0 || in.Mergeable == nil:
		if in.WaitedFor >= domain.AgentRunTimeout {
			return MergeNeedsHuman, "timed out waiting for checks or mergeability"
		}
		return MergeWait, "waiting for checks or mergeability"
	case in.Checks.Total == 0 && !harness:
		return MergeNeedsHuman, "no checks ran on this pull request"
	}
	return MergeNow, ""
}

// rebased reports that the passing verdict judged another base than the pull
// request now has.
func rebased(it *domain.Item, pull github.Pull) bool {
	return it.ReviewedSHA != "" && (pull.BaseRef != it.ReviewedBaseRef || pull.BaseSHA != it.ReviewedBaseSHA)
}

// merge approves and merges one commit. note records the approval on a harness
// PR, which GitHub does not let its author approve. It is posted once per head,
// however often the merge is retried.
func (s *service) merge(ctx context.Context, ref github.Ref, it *domain.Item, pull github.Pull, note string) error {
	if it.NotedSHA != it.HeadSHA {
		var err error
		if it.Kind == domain.ItemKindPR {
			err = s.GitHub.Review(ctx, ref, it.PRNumber, it.HeadSHA, "APPROVE", note)
		} else {
			err = s.GitHub.Comment(ctx, ref, it.PRNumber, note)
		}
		if err != nil {
			return fmt.Errorf("approve: %w", err)
		}
		err = s.mutate(ctx, it.ID, func(_ repository.Store, cur *domain.Item, _ *domain.Project) error {
			cur.NotedSHA = it.HeadSHA
			return nil
		})
		if err != nil {
			return err
		}
	}
	if pull.Draft {
		if err := s.GitHub.MarkReady(ctx, ref, pull.NodeID); err != nil {
			return fmt.Errorf("mark ready: %w", err)
		}
	}
	if err := s.GitHub.Merge(ctx, ref, it.PRNumber, it.HeadSHA); err != nil {
		return fmt.Errorf("merge: %w", err)
	}
	return nil
}

// merged moves the card to done, then comments on and closes its issue. A
// failure there is recorded: the merge itself cannot be undone or repeated.
func (s *service) merged(ctx context.Context, p *domain.Project, itemID uint, detail string, userID uint) error {
	var it domain.Item
	err := s.mutate(ctx, itemID, func(tx repository.Store, cur *domain.Item, p *domain.Project) error {
		if err := s.closeItem(ctx, tx, cur, reasonMerged); err != nil {
			return err
		}
		it = *cur
		return audit(ctx, tx, p, cur, "merge", detail, userID, 0)
	})
	if err != nil || it.Kind != domain.ItemKindIssue {
		return err
	}
	ref, err := s.connection(ctx, p)
	if err == nil {
		body := fmt.Sprintf("Antline: resolved by #%d.", it.PRNumber)
		commented := s.GitHub.Comment(ctx, ref, it.Number, body)
		closed := s.GitHub.CloseIssue(ctx, ref, it.Number)
		if closed == nil {
			// Only an issue seen closed can later be reopened.
			closed = s.mutate(ctx, it.ID, func(_ repository.Store, cur *domain.Item, _ *domain.Project) error {
				cur.GitHubClosed = true
				return nil
			})
		}
		err = errors.Join(commented, closed)
	}
	if err == nil {
		return nil
	}
	return audit(ctx, s.Store, p, &it, "close_issue_failed", s.redacted(err.Error(), maxReason), 0, 0)
}

// verified reports whether harness verification passed for the item's head.
func verified(ctx context.Context, tx repository.Store, it *domain.Item, tasks []domain.Task) (bool, error) {
	for _, t := range tasks {
		if t.Kind != domain.TaskKindImplement || t.HeadSHA == "" || t.HeadSHA != it.HeadSHA {
			continue
		}
		runs, err := tx.Runs(ctx, t.ID)
		if err != nil {
			return false, err
		}
		for _, r := range slices.Backward(runs) {
			if len(r.Result.Checks) > 0 {
				return passed(r.Result.Checks), nil
			}
		}
	}
	return false, nil
}

func passed(checks []domain.CheckResult) bool {
	return !slices.ContainsFunc(checks, func(c domain.CheckResult) bool { return c.ExitCode != 0 })
}
