package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

const (
	perPage  = 100
	maxPages = 100
)

var (
	segment   = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	commitSHA = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
)

// pages reads until a short page. A list that never ends is an error, never a
// silently truncated result.
func pages[T any](fetch func(page int) ([]T, error)) ([]T, error) {
	var all []T
	for page := 1; page <= maxPages; page++ {
		items, err := fetch(page)
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		if len(items) < perPage {
			return all, nil
		}
	}
	return nil, fmt.Errorf("github: list exceeds %d items", perPage*maxPages)
}

func (c *client) repoURL(r Ref, path string) (string, error) {
	owner, name, _ := strings.Cut(r.FullName, "/")
	for _, s := range []string{owner, name} {
		if !segment.MatchString(s) || s == "." || s == ".." {
			return "", fmt.Errorf("github: repository name %q: %w", r.FullName, domain.ErrInvalidInput)
		}
	}
	return c.api + "/repos/" + r.FullName + path, nil
}

// repo calls a repository endpoint and decodes the response into out.
// Only GET and PATCH (which sets absolute values) are repeated on failure.
func (c *client) repo(ctx context.Context, r Ref, op, method, path string, body, out any) error {
	u, err := c.repoURL(r, path)
	if err != nil {
		return err
	}
	res, err := c.asInstallation(ctx, r.InstallationID, request{
		op: op, method: method, url: u, body: body,
		retry: method == http.MethodGet || method == http.MethodPatch,
	})
	if err != nil {
		return err
	}
	return decode(op, res.body, out)
}

type wireUser struct {
	Login string `json:"login"`
}

type wireIssue struct {
	Number  int      `json:"number"`
	Title   string   `json:"title"`
	Body    string   `json:"body"`
	State   string   `json:"state"`
	HTMLURL string   `json:"html_url"`
	User    wireUser `json:"user"`
	Labels  []struct {
		Name string `json:"name"`
	} `json:"labels"`
	UpdatedAt   time.Time `json:"updated_at"`
	PullRequest *struct{} `json:"pull_request"`
}

func (w wireIssue) issue(collaborator bool) Issue {
	labels := make([]string, len(w.Labels))
	for i, l := range w.Labels {
		labels[i] = l.Name
	}
	return Issue{
		Number: w.Number, Title: w.Title, Body: w.Body, Author: w.User.Login, State: w.State,
		URL: w.HTMLURL, Labels: labels, AuthorIsCollaborator: collaborator, UpdatedAt: w.UpdatedAt,
	}
}

type wireBranch struct {
	SHA  string `json:"sha"`
	Ref  string `json:"ref"`
	Repo *struct {
		FullName string `json:"full_name"`
	} `json:"repo"` // null once a fork is deleted
}

type wirePull struct {
	wireIssue
	NodeID    string     `json:"node_id"`
	Draft     bool       `json:"draft"`
	Merged    bool       `json:"merged"`
	Mergeable *bool      `json:"mergeable"`
	Head      wireBranch `json:"head"`
	Base      wireBranch `json:"base"`
}

func (w wirePull) pull(collaborator bool) Pull {
	return Pull{
		Issue: w.issue(collaborator), NodeID: w.NodeID, Draft: w.Draft, Merged: w.Merged, Mergeable: w.Mergeable,
		HeadSHA: w.Head.SHA, HeadRef: w.Head.Ref, BaseRef: w.Base.Ref, BaseSHA: w.Base.SHA,
		Fork: w.Head.Repo == nil || w.Base.Repo == nil || !strings.EqualFold(w.Head.Repo.FullName, w.Base.Repo.FullName),
	}
}

// collaborator reports write permission or higher ("maintain" reads as "write").
func (c *client) collaborator(ctx context.Context, r Ref, login string, known map[string]bool) (bool, error) {
	if v, ok := known[login]; ok || login == "" {
		return v, nil
	}
	var out struct {
		Permission string `json:"permission"`
	}
	err := c.repo(ctx, r, "get collaborator permission", http.MethodGet,
		"/collaborators/"+url.PathEscape(login)+"/permission", nil, &out)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return false, err
	}
	v := out.Permission == "admin" || out.Permission == "write"
	if known != nil {
		known[login] = v
	}
	return v, nil
}

func (c *client) CanWrite(ctx context.Context, r Ref, login string) (bool, error) {
	return c.collaborator(ctx, r, login, nil)
}

func (c *client) Issue(ctx context.Context, r Ref, number int) (Issue, error) {
	var w wireIssue
	if err := c.repo(ctx, r, "get issue", http.MethodGet, fmt.Sprintf("/issues/%d", number), nil, &w); err != nil {
		return Issue{}, err
	}
	ok, err := c.collaborator(ctx, r, w.User.Login, nil)
	if err != nil {
		return Issue{}, err
	}
	return w.issue(ok), nil
}

func (c *client) Pull(ctx context.Context, r Ref, number int) (Pull, error) {
	return c.pullWith(ctx, r, number, nil)
}

func (c *client) rawPull(ctx context.Context, r Ref, number int) (wirePull, error) {
	var w wirePull
	err := c.repo(ctx, r, "get pull request", http.MethodGet, fmt.Sprintf("/pulls/%d", number), nil, &w)
	return w, err
}

func (c *client) pullWith(ctx context.Context, r Ref, number int, known map[string]bool) (Pull, error) {
	w, err := c.rawPull(ctx, r, number)
	if err != nil {
		return Pull{}, err
	}
	var ok bool
	// A single pull by an App, as Antline's own are, is read often: its author
	// is no collaborator, so the request for that is saved.
	if known != nil || !strings.HasSuffix(w.User.Login, "[bot]") {
		if ok, err = c.collaborator(ctx, r, w.User.Login, known); err != nil {
			return Pull{}, err
		}
	}
	return w.pull(ok), nil
}

// Updated lists what changed since the cursor, oldest first. Newest-first
// paging means a concurrent update can repeat an entry but not hide one, and
// any change shows on page 1, so its ETag covers the whole list.
func (c *client) Updated(ctx context.Context, r Ref, since time.Time, etag string) (Updates, error) {
	q := url.Values{"sort": {"updated"}, "direction": {"desc"}, "state": {"open"}}
	if !since.IsZero() {
		q.Set("state", "all")
		q.Set("since", since.UTC().Format(time.RFC3339))
	}
	base, err := c.repoURL(r, "/issues?"+q.Encode())
	if err != nil {
		return Updates{}, err
	}
	out := Updates{Cursor: since, ETag: etag}
	list, err := pages(func(page int) ([]wireIssue, error) {
		const op = "list updated issues"
		req := request{op: op, method: http.MethodGet, retry: true, url: fmt.Sprintf("%s&per_page=%d&page=%d", base, perPage, page)}
		if page == 1 {
			req.etag = etag
		}
		res, err := c.asInstallation(ctx, r.InstallationID, req)
		if err != nil {
			return nil, err
		}
		if res.status == http.StatusNotModified {
			out.NotModified = true
			return nil, nil
		}
		if page == 1 {
			out.ETag = res.header.Get("ETag")
		}
		var items []wireIssue
		return items, decode(op, res.body, &items)
	})
	if err != nil {
		return Updates{}, err
	}
	seen := map[int]bool{}
	unique := list[:0]
	for _, w := range list {
		if !seen[w.Number] {
			seen[w.Number] = true
			unique = append(unique, w)
		}
	}
	known := map[string]bool{}
	for _, w := range slices.Backward(unique) {
		if w.UpdatedAt.After(out.Cursor) {
			out.Cursor = w.UpdatedAt
		}
		if w.PullRequest != nil {
			p, err := c.pullWith(ctx, r, w.Number, known)
			if err != nil {
				return Updates{}, err
			}
			out.Pulls = append(out.Pulls, p)
			continue
		}
		ok, err := c.collaborator(ctx, r, w.User.Login, known)
		if err != nil {
			return Updates{}, err
		}
		out.Issues = append(out.Issues, w.issue(ok))
	}
	return out, nil
}

func (c *client) PullFiles(ctx context.Context, r Ref, number int) ([]string, error) {
	type file struct {
		Filename string `json:"filename"`
		Previous string `json:"previous_filename"`
	}
	// GitHub stops at 3000 files; a full last page means the list may be cut.
	const limit = 3000
	count := 0
	files, err := pages(func(page int) ([]file, error) {
		var out []file
		err := c.repo(ctx, r, "list pull request files", http.MethodGet,
			fmt.Sprintf("/pulls/%d/files?per_page=%d&page=%d", number, perPage, page), nil, &out)
		if count += len(out); err == nil && count >= limit {
			err = fmt.Errorf("github: pull request has %d or more files", limit)
		}
		return out, err
	})
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, f.Filename)
		if f.Previous != "" {
			names = append(names, f.Previous)
		}
	}
	return names, nil
}

func (c *client) PullDiff(ctx context.Context, r Ref, number int) ([]byte, error) {
	u, err := c.repoURL(r, fmt.Sprintf("/pulls/%d", number))
	if err != nil {
		return nil, err
	}
	res, err := c.asInstallation(ctx, r.InstallationID, request{
		op: "get pull request diff", method: http.MethodGet, url: u, retry: true, accept: "application/vnd.github.diff",
	})
	if err != nil {
		return nil, err
	}
	return res.body, nil
}

func (c *client) Compare(ctx context.Context, r Ref, base, head string) ([]byte, error) {
	if !commitSHA.MatchString(base) || !commitSHA.MatchString(head) {
		return nil, fmt.Errorf("github: compare %q with %q: %w", base, head, domain.ErrInvalidInput)
	}
	u, err := c.repoURL(r, "/compare/"+base+"..."+head)
	if err != nil {
		return nil, err
	}
	res, err := c.asInstallation(ctx, r.InstallationID, request{
		op: "compare commits", method: http.MethodGet, url: u, retry: true, accept: "application/vnd.github.diff",
	})
	if err != nil {
		return nil, err
	}
	return res.body, nil
}

func (c *client) FindPull(ctx context.Context, r Ref, headBranch string) (Pull, error) {
	owner, _, _ := strings.Cut(r.FullName, "/")
	q := url.Values{"state": {"all"}, "head": {owner + ":" + headBranch}}
	var list []struct {
		Number int    `json:"number"`
		State  string `json:"state"`
	}
	if err := c.repo(ctx, r, "find pull request", http.MethodGet, "/pulls?"+q.Encode(), nil, &list); err != nil {
		return Pull{}, err
	}
	if len(list) == 0 {
		return Pull{}, fmt.Errorf("github: pull request for branch %q: %w", headBranch, domain.ErrNotFound)
	}
	number := list[0].Number // newest, unless an open one exists
	for _, p := range list {
		if p.State == "open" {
			number = p.Number
			break
		}
	}
	return c.Pull(ctx, r, number)
}

func (c *client) CreatePull(ctx context.Context, r Ref, p NewPull) (Pull, error) {
	body := map[string]any{"title": p.Title, "body": p.Body, "head": p.Head, "base": p.Base, "draft": p.Draft}
	var w wirePull
	create := func() error { return c.repo(ctx, r, "create pull request", http.MethodPost, "/pulls", body, &w) }
	err := create()
	// A rejected request created nothing, so asking again without draft is safe.
	if p.Draft && rejected(err, "draft pull requests are not supported") {
		body["draft"] = false
		err = create()
	}
	if rejected(err, "pull request already exists") {
		err = fmt.Errorf("%w: %w", domain.ErrConflict, err)
	}
	if err != nil {
		return Pull{}, err
	}
	// The author is this App, which pushes to the repository.
	return w.pull(true), nil
}

func rejected(err error, reason string) bool {
	return statusOf(err) == http.StatusUnprocessableEntity && strings.Contains(strings.ToLower(err.Error()), reason)
}

func (c *client) MarkReady(ctx context.Context, r Ref, nodeID string) error {
	const op = "mark pull request ready"
	res, err := c.asInstallation(ctx, r.InstallationID, request{
		op: op, method: http.MethodPost, url: c.api + "/graphql", retry: true,
		body: map[string]any{
			"query":     "mutation($id:ID!){markPullRequestReadyForReview(input:{pullRequestId:$id}){clientMutationId}}",
			"variables": map[string]string{"id": nodeID},
		},
	})
	if err != nil {
		return err
	}
	var out struct {
		Errors []struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := decode(op, res.body, &out); err != nil {
		return err
	}
	if len(out.Errors) == 0 {
		return nil
	}
	if out.Errors[0].Type == "RATE_LIMITED" {
		// Passing 429 makes rateLimit always produce a reset time.
		reset, _ := c.rateLimit(response{status: http.StatusTooManyRequests, header: res.header})
		return c.limit(r.InstallationID, reset)
	}
	return fmt.Errorf("github: %s: %s", op, out.Errors[0].Message)
}

func (c *client) Comment(ctx context.Context, r Ref, number int, body string) error {
	return c.repo(ctx, r, "create comment", http.MethodPost,
		fmt.Sprintf("/issues/%d/comments", number), map[string]string{"body": body}, nil)
}

// Review refuses a moved head: GitHub would accept a review of an old commit.
func (c *client) Review(ctx context.Context, r Ref, number int, headSHA, event, body string) error {
	if headSHA == "" || !slices.Contains([]string{"APPROVE", "COMMENT", "REQUEST_CHANGES"}, event) {
		return fmt.Errorf("github: review event %q at %q: %w", event, headSHA, domain.ErrInvalidInput)
	}
	w, err := c.rawPull(ctx, r, number)
	if err != nil {
		return err
	}
	if w.Head.SHA != headSHA {
		return fmt.Errorf("github: create review: %w", ErrHeadMoved)
	}
	return c.repo(ctx, r, "create review", http.MethodPost, fmt.Sprintf("/pulls/%d/reviews", number),
		map[string]string{"commit_id": headSHA, "event": event, "body": body}, nil)
}

func (c *client) Checks(ctx context.Context, r Ref, sha string) (CheckSummary, error) {
	type run struct {
		Name       string `json:"name"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
	}
	type status struct {
		Context string `json:"context"`
		State   string `json:"state"`
	}
	ref := "/commits/" + url.PathEscape(sha)
	runs, err := pages(func(page int) ([]run, error) {
		var out struct {
			CheckRuns []run `json:"check_runs"`
		}
		err := c.repo(ctx, r, "list check runs", http.MethodGet,
			fmt.Sprintf("%s/check-runs?per_page=%d&page=%d", ref, perPage, page), nil, &out)
		return out.CheckRuns, err
	})
	if err != nil {
		return CheckSummary{}, err
	}
	statuses, err := pages(func(page int) ([]status, error) {
		var out struct {
			Statuses []status `json:"statuses"`
		}
		err := c.repo(ctx, r, "get commit status", http.MethodGet,
			fmt.Sprintf("%s/status?per_page=%d&page=%d", ref, perPage, page), nil, &out)
		return out.Statuses, err
	})
	if err != nil {
		return CheckSummary{}, err
	}
	sum := CheckSummary{Total: len(runs) + len(statuses)}
	fail := func(name string) {
		sum.Failed++
		sum.Names = append(sum.Names, name)
	}
	for _, x := range runs {
		switch {
		case x.Status != "completed":
			sum.Pending++
		case x.Conclusion != "success" && x.Conclusion != "neutral" && x.Conclusion != "skipped":
			fail(x.Name)
		}
	}
	for _, x := range statuses {
		switch x.State {
		case "success":
		case "pending":
			sum.Pending++
		default:
			fail(x.Context)
		}
	}
	return sum, nil
}

// Merge pins the head SHA and is never repeated.
func (c *client) Merge(ctx context.Context, r Ref, number int, headSHA string) error {
	if headSHA == "" {
		return fmt.Errorf("github: merge without head SHA: %w", domain.ErrInvalidInput)
	}
	err := c.repo(ctx, r, "merge pull request", http.MethodPut,
		fmt.Sprintf("/pulls/%d/merge", number), map[string]string{"sha": headSHA}, nil)
	switch statusOf(err) {
	case http.StatusConflict:
		return fmt.Errorf("%w: %w", ErrHeadMoved, err)
	case http.StatusForbidden, http.StatusMethodNotAllowed, http.StatusUnprocessableEntity:
		if errors.Is(err, ErrRevoked) {
			return err
		}
		return fmt.Errorf("%w: %w", ErrMergeRefused, err)
	}
	return err
}

func (c *client) CloseIssue(ctx context.Context, r Ref, number int) error {
	return c.repo(ctx, r, "close issue", http.MethodPatch, fmt.Sprintf("/issues/%d", number),
		map[string]string{"state": "closed", "state_reason": "completed"}, nil)
}
