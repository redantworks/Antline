package workspace

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

const networkAttempts = 3

type mirrors struct {
	root    string
	backoff time.Duration // first retry delay, doubled each time

	mu    sync.Mutex
	locks map[uint]*sync.Mutex
}

// NewMirrors keeps one bare repository per project under dataDir/repos.
func NewMirrors(dataDir string) Mirrors {
	return &mirrors{root: dataDir, backoff: time.Second, locks: map[uint]*sync.Mutex{}}
}

func (m *mirrors) path(id uint) string {
	return filepath.Join(m.root, "repos", strconv.FormatUint(uint64(id), 10)+".git")
}

// lock keeps one writer per mirror; git fails on competing ref locks.
func (m *mirrors) lock(id uint) func() {
	m.mu.Lock()
	l := m.locks[id]
	if l == nil {
		l = &sync.Mutex{}
		m.locks[id] = l
	}
	m.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// existing returns the mirror path, or ErrNotFound before the first fetch.
func (m *mirrors) existing(id uint) (string, error) {
	dir := m.path(id)
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("mirror %d: %w", id, domain.ErrNotFound)
	} else if err != nil {
		return "", fmt.Errorf("mirror %d: %w", id, err)
	}
	return dir, nil
}

// Fetch updates branches or full refs; none means every branch.
func (m *mirrors) Fetch(ctx context.Context, r Repo, refs ...string) error {
	env, err := authEnv(r)
	if err != nil {
		return err
	}
	specs := make([]string, 0, len(refs))
	for _, ref := range refs {
		if !strings.HasPrefix(ref, "refs/") {
			ref = "refs/heads/" + ref
		}
		if err := checkRef(ctx, ref); err != nil {
			return err
		}
		specs = append(specs, "+"+ref+":"+ref)
	}
	args := []string{"-C", m.path(r.ProjectID), "fetch", "--no-tags", "--no-write-fetch-head"}
	if len(specs) == 0 {
		args, specs = append(args, "--prune"), []string{"+refs/heads/*:refs/heads/*"}
	}
	defer m.lock(r.ProjectID)()
	if _, err := git(ctx, gitOpts{}, "init", "--bare", "--quiet", m.path(r.ProjectID)); err != nil {
		return err
	}
	err = m.retry(ctx, func() error {
		_, err := git(ctx, gitOpts{env: env}, append(append(args, "--", r.CloneURL), specs...)...)
		if err != nil && strings.Contains(err.Error(), "couldn't find remote ref") {
			return permanent{fmt.Errorf("%w: %w", domain.ErrNotFound, err)}
		}
		return err
	})
	return scrub(err, r.Token)
}

// permanent marks an error that another attempt cannot fix.
type permanent struct{ error }

func (m *mirrors) retry(ctx context.Context, fn func() error) error {
	delay := m.backoff
	for attempt := 1; ; attempt++ {
		err := fn()
		var p permanent
		if errors.As(err, &p) {
			return p.error
		}
		if err == nil || attempt == networkAttempts {
			return err
		}
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(delay):
		}
		delay *= 2
	}
}

func (m *mirrors) Resolve(ctx context.Context, projectID uint, ref string) (string, error) {
	dir, err := m.existing(projectID)
	if err != nil {
		return "", err
	}
	out, err := git(ctx, gitOpts{}, "-C", dir, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		if ctx.Err() != nil {
			return "", err
		}
		return "", fmt.Errorf("ref %q: %w: %w", ref, domain.ErrNotFound, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Bundle writes the commit and its history to w.
func (m *mirrors) Bundle(ctx context.Context, projectID uint, sha string, w io.Writer) error {
	dir, err := m.existing(projectID)
	if err != nil {
		return err
	}
	if err := checkSHA(sha); err != nil {
		return err
	}
	defer m.lock(projectID)()
	// git bundle needs a ref.
	ref := "refs/antline/bundle/" + sha
	if _, err := git(ctx, gitOpts{}, "-C", dir, "update-ref", ref, sha); err != nil {
		return err
	}
	_, err = git(ctx, gitOpts{stdout: w}, "-C", dir, "bundle", "create", "--quiet", "-", ref)
	// The ref is removed even if the caller gave up.
	_, delErr := git(context.WithoutCancel(ctx), gitOpts{}, "-C", dir, "update-ref", "-d", ref)
	return errors.Join(err, delErr)
}

// Diff is what head adds since it left base.
func (m *mirrors) Diff(ctx context.Context, projectID uint, base, head string) ([]byte, error) {
	dir, err := m.existing(projectID)
	if err != nil {
		return nil, err
	}
	for _, sha := range []string{base, head} {
		if err := checkSHA(sha); err != nil {
			return nil, err
		}
	}
	return diff(ctx, domain.MaxPatchBytes, gitOpts{}, "-C", dir, "diff", base+"..."+head)
}

func (m *mirrors) CommitPush(ctx context.Context, r Repo, c CommitRequest) (string, error) {
	mirror, err := m.existing(r.ProjectID)
	if err != nil {
		return "", err
	}
	env, err := authEnv(r)
	if err != nil {
		return "", err
	}
	if err := checkSHA(c.BaseSHA); err != nil {
		return "", err
	}
	if err := checkRef(ctx, "refs/heads/"+c.Branch); err != nil {
		return "", err
	}
	merge := len(c.MergeParents) > 0
	if merge && len(c.MergeParents) < 2 {
		return "", fmt.Errorf("%w: a merge needs two parents", domain.ErrInvalidInput)
	}
	for _, sha := range c.MergeParents {
		if err := checkSHA(sha); err != nil {
			return "", err
		}
	}
	// A clean merge has nothing to add to BaseSHA.
	patched := !merge || len(bytes.TrimSpace(c.Patch)) > 0
	if patched {
		if err := ValidatePatch(c.Patch, domain.MaxPatchBytes); err != nil {
			return "", err
		}
	}
	tmp, err := os.MkdirTemp(m.root, "commit-")
	if err != nil {
		return "", fmt.Errorf("commit dir: %w", err)
	}
	defer os.RemoveAll(tmp) // best effort: holds no secret
	clone := filepath.Join(tmp, "repo")
	for _, args := range [][]string{
		{"clone", "--quiet", "--no-checkout", "--no-tags", "--", mirror, clone},
		{"-C", clone, "checkout", "--quiet", "--detach", c.BaseSHA},
	} {
		if _, err := git(ctx, gitOpts{}, args...); err != nil {
			return "", err
		}
	}
	if patched {
		if err := applyPatch(ctx, clone, c.Patch); err != nil {
			return "", err
		}
	}
	author := []string{
		"GIT_AUTHOR_NAME=" + c.AuthorName, "GIT_AUTHOR_EMAIL=" + c.AuthorEmail,
		"GIT_COMMITTER_NAME=" + c.AuthorName, "GIT_COMMITTER_EMAIL=" + c.AuthorEmail,
	}
	sha, err := commit(ctx, clone, gitOpts{env: author, stdin: strings.NewReader(c.Message)}, c.MergeParents)
	if err != nil {
		return "", err
	}
	// No "+" and no --force: a branch that moved rejects the push.
	err = m.retry(ctx, func() error {
		_, err := git(ctx, gitOpts{env: env}, "-C", clone, "push", "--no-verify", "--",
			r.CloneURL, sha+":refs/heads/"+c.Branch)
		if err != nil && strings.Contains(err.Error(), "rejected]") {
			return permanent{fmt.Errorf("%w: %w", ErrPushRejected, err)}
		}
		return err
	})
	if err != nil {
		return "", scrub(err, r.Token)
	}
	return sha, nil
}

// commit records the index of clone: on top of HEAD, or with exactly parents.
func commit(ctx context.Context, clone string, o gitOpts, parents []string) (string, error) {
	if len(parents) == 0 {
		if _, err := git(ctx, o, "-C", clone, "commit", "--quiet", "--no-verify", "--file=-"); err != nil {
			return "", err
		}
		return revision(git(ctx, gitOpts{}, "-C", clone, "rev-parse", "HEAD"))
	}
	tree, err := revision(git(ctx, gitOpts{}, "-C", clone, "write-tree"))
	if err != nil {
		return "", err
	}
	args := []string{"-C", clone, "commit-tree", tree, "-F", "-"}
	for _, p := range parents {
		args = append(args, "-p", p)
	}
	return revision(git(ctx, o, args...))
}

// revision trims the object id a git command printed.
func revision(out []byte, err error) (string, error) {
	return strings.TrimSpace(string(out)), err
}

func (m *mirrors) Remove(_ context.Context, projectID uint) error {
	defer m.lock(projectID)()
	if err := os.RemoveAll(m.path(projectID)); err != nil {
		return fmt.Errorf("remove mirror %d: %w", projectID, err)
	}
	return nil
}

func checkRef(ctx context.Context, ref string) error {
	if _, err := git(ctx, gitOpts{}, "check-ref-format", ref); err != nil {
		return fmt.Errorf("%w: ref %q: %w", domain.ErrInvalidInput, ref, err)
	}
	return nil
}

// authEnv passes the token as git config in the environment, scoped to the
// clone URL. It is only sent over TLS, or to this machine.
func authEnv(r Repo) ([]string, error) {
	if r.CloneURL == "" || strings.HasPrefix(r.CloneURL, "-") {
		return nil, fmt.Errorf("%w: clone URL", domain.ErrInvalidInput)
	}
	env := []string{"GIT_ALLOW_PROTOCOL=https:http:file"}
	u, err := url.Parse(r.CloneURL)
	if err != nil {
		return nil, fmt.Errorf("%w: clone URL", domain.ErrInvalidInput)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: credentials in clone URL", domain.ErrInvalidInput)
	}
	if u.Scheme == "http" && !net.ParseIP(u.Hostname()).IsLoopback() {
		return nil, fmt.Errorf("%w: clone URL must use https", domain.ErrInvalidInput)
	}
	if r.Token == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return env, nil
	}
	return append(env,
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=http."+r.CloneURL+".extraHeader",
		"GIT_CONFIG_VALUE_0=Authorization: Basic "+basic(r.Token),
	), nil
}

func basic(token string) string {
	return base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
}

// scrub removes the token from git's messages and keeps the error chain.
func scrub(err error, token string) error {
	if err == nil || token == "" {
		return err
	}
	return scrubbed{strings.NewReplacer(token, "[REDACTED]", basic(token), "[REDACTED]").Replace(err.Error()), err}
}

type scrubbed struct {
	msg   string
	cause error
}

func (s scrubbed) Error() string { return s.msg }
func (s scrubbed) Unwrap() error { return s.cause }
