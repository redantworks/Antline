package github

import (
	"context"
	"fmt"
	"time"
)

// Poll runs one pass. On error it returns since and etag unchanged, so the next
// pass reads the same events again; the Sink is idempotent.
func Poll(ctx context.Context, c Client, projectID uint, r Ref, since time.Time, etag string, s Sink) (time.Time, string, error) {
	u, err := c.Updated(ctx, r, since, etag)
	if err != nil {
		return since, etag, err
	}
	if u.NotModified {
		return since, etag, nil
	}
	for _, i := range u.Issues {
		if err := s.IssueSeen(ctx, projectID, i); err != nil {
			return since, etag, fmt.Errorf("github: handle issue %d: %w", i.Number, err)
		}
	}
	for _, p := range u.Pulls {
		if err := s.PullSeen(ctx, projectID, p); err != nil {
			return since, etag, fmt.Errorf("github: handle pull request %d: %w", p.Number, err)
		}
	}
	return u.Cursor, u.ETag, nil
}
