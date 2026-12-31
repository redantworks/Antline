package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/pkg/redact"
)

// JobDir is one job's clone, on the runner side.
type JobDir struct {
	root, dir, baseSHA string
	repo               os.FileInfo // identity of the tree as cloned
	bundled            bool
}

// PrepareJob clones bundle under root at baseSHA and applies patch. A nil
// bundle gives an empty directory. ".git" in the result must never be used by
// the harness again: a job can write anything into it.
func PrepareJob(ctx context.Context, root string, bundle io.Reader, baseSHA string, patch []byte) (*JobDir, error) {
	if bundle != nil {
		if err := checkSHA(baseSHA); err != nil {
			return nil, err
		}
	} else if len(patch) > 0 {
		return nil, errors.New("a patch needs a bundle")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("job root: %w", err)
	}
	dir, err := os.MkdirTemp(root, "job-")
	if err != nil {
		return nil, fmt.Errorf("job dir: %w", err)
	}
	j := &JobDir{root: root, dir: dir, baseSHA: baseSHA, bundled: bundle != nil}
	if err := j.prepare(ctx, bundle, patch); err != nil {
		return nil, errors.Join(err, j.Close())
	}
	return j, nil
}

func (j *JobDir) prepare(ctx context.Context, bundle io.Reader, patch []byte) (err error) {
	if err := os.Mkdir(j.Dir(), 0o700); err != nil {
		return fmt.Errorf("job tree: %w", err)
	}
	if j.bundled {
		if err := writeFile(j.bundlePath(), bundle); err != nil {
			return fmt.Errorf("bundle: %w", err)
		}
		if err := j.fetchBundle(ctx, j.Dir()); err != nil {
			return err
		}
		if _, err := git(ctx, gitOpts{}, "-C", j.Dir(), "checkout", "--quiet", "--detach", j.baseSHA); err != nil {
			return err
		}
		if len(patch) > 0 {
			if err := ValidatePatch(patch, domain.MaxPatchBytes); err != nil {
				return err
			}
			if err := applyPatch(ctx, j.Dir(), patch); err != nil {
				return err
			}
		}
	}
	if j.repo, err = os.Lstat(j.Dir()); err != nil {
		return fmt.Errorf("job tree: %w", err)
	}
	return nil
}

func writeFile(name string, r io.Reader) error {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	return errors.Join(err, f.Close())
}

func (j *JobDir) bundlePath() string { return filepath.Join(j.dir, "base.bundle") }

// fetchBundle makes repo a repository holding the bundle's commits.
func (j *JobDir) fetchBundle(ctx context.Context, repo string) error {
	bundle, err := filepath.Abs(j.bundlePath())
	if err != nil {
		return err
	}
	if _, err := git(ctx, gitOpts{}, "init", "--quiet", repo); err != nil {
		return err
	}
	_, err = git(ctx, gitOpts{}, "-C", repo, "fetch", "--quiet", "--no-tags", bundle, "+refs/*:refs/bundle/*")
	return err
}

// Dir is the tree the job works in.
func (j *JobDir) Dir() string { return filepath.Join(j.dir, "repo") }

// DiffScan is the binary diff against the base, new files included, and whether
// the new file contents bring in something r (nil = no scan) masks: binary files
// are compressed in the patch itself. git never reads the job's own ".git": it
// uses a fresh git dir outside the job, and the bundle's commits are content
// addressed, so the job cannot alter the base.
func (j *JobDir) DiffScan(ctx context.Context, r *redact.Redactor) (patch []byte, leaked bool, err error) {
	if !j.bundled {
		return nil, false, nil
	}
	info, err := os.Lstat(j.Dir())
	if err != nil || !info.IsDir() || !os.SameFile(info, j.repo) {
		return nil, false, fmt.Errorf("%w: the job tree was replaced", ErrUnsafePath)
	}
	if err := removeGitDirs(j.Dir()); err != nil {
		return nil, false, err
	}
	clean, err := os.MkdirTemp(j.root, "diff-")
	if err != nil {
		return nil, false, fmt.Errorf("diff dir: %w", err)
	}
	defer os.RemoveAll(clean) // best effort: swept at the next start
	if err := j.fetchBundle(ctx, clean); err != nil {
		return nil, false, err
	}
	base := []string{"--git-dir=" + filepath.Join(clean, ".git"), "--work-tree=" + j.Dir()}
	for _, args := range [][]string{{"read-tree", j.baseSHA}, {"add", "--all"}} {
		if _, err := git(ctx, gitOpts{}, append(base, args...)...); err != nil {
			return nil, false, err
		}
	}
	patch, err = diff(ctx, domain.MaxPatchBytes, gitOpts{}, append(base, "diff", "--cached", j.baseSHA)...)
	if err != nil || r == nil {
		return patch, false, err
	}
	leaked, err = introduces(ctx, base, j.baseSHA, r)
	return patch, leaked, err
}

// removeGitDirs deletes every ".git" in the tree. A nested one would make git
// run a child process there, with configuration the job wrote.
func removeGitDirs(tree string) error {
	return filepath.WalkDir(tree, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("job tree: %w", err)
		}
		if p == tree || !strings.EqualFold(d.Name(), ".git") {
			return nil
		}
		if err := os.RemoveAll(p); err != nil {
			return fmt.Errorf("job tree: %w", err)
		}
		if d.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
}

// Close deletes the job directory.
func (j *JobDir) Close() error { return RemoveAll(j.dir) }

// RemoveAll is os.RemoveAll for a tree a job wrote: it may have made parts
// read-only (the Go module cache always is).
func RemoveAll(dir string) error {
	if err := os.RemoveAll(dir); err == nil {
		return nil
	}
	walkErr := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			return os.Chmod(p, 0o700)
		}
		return err
	})
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("remove job dir: %w", errors.Join(err, walkErr))
	}
	return nil
}
