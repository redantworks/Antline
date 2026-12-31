package workspace

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/redantworks/antline/internal/pkg/redact"
)

// maxScan bounds the file contents read to scan one patch: a small compressed
// patch can expand to far more than itself.
const maxScan = 128 << 20

// PatchLeaks reports whether applying patch to baseSHA of bundle brings in
// something r masks, judged by the resulting file contents and names. It is the
// check for a patch received from a runner: the patch text hides what a binary
// file holds. It writes no working tree.
func PatchLeaks(ctx context.Context, bundle io.Reader, baseSHA string, patch []byte, r *redact.Redactor) (bool, error) {
	if err := checkSHA(baseSHA); err != nil {
		return false, err
	}
	dir, err := os.MkdirTemp("", "scan-")
	if err != nil {
		return false, fmt.Errorf("scan dir: %w", err)
	}
	defer os.RemoveAll(dir) // best effort: holds no secret of ours
	j := &JobDir{dir: dir}
	if err := writeFile(j.bundlePath(), bundle); err != nil {
		return false, fmt.Errorf("bundle: %w", err)
	}
	repo := j.Dir()
	if err := j.fetchBundle(ctx, repo); err != nil {
		return false, err
	}
	base := []string{"--git-dir=" + filepath.Join(repo, ".git")}
	if _, err := git(ctx, gitOpts{}, append(base, "read-tree", baseSHA)...); err != nil {
		return false, err
	}
	if _, err := git(ctx, gitOpts{stdin: bytes.NewReader(patch)},
		append(base, "apply", "--cached", "--binary", "--whitespace=nowarn", "-")...); err != nil {
		return false, fmt.Errorf("%w: %w", ErrApply, err)
	}
	return introduces(ctx, base, baseSHA, r)
}

// introduces compares the index of the repository named by base with baseSHA.
// Everything the changed files held before counts as already there, so that
// moving or editing a file with a sample credential is not a leak.
func introduces(ctx context.Context, base []string, baseSHA string, r *redact.Redactor) (bool, error) {
	with := func(args ...string) []string { return append(append([]string{}, base...), args...) }
	raw, err := git(ctx, gitOpts{}, with("diff", "--cached", "--raw", "-z", "--no-renames", "--no-abbrev", baseSHA, "--")...)
	if err != nil {
		return false, err
	}
	// Records alternate: ":oldmode newmode oldsha newsha status", path.
	var olds, news []string
	var before, names bytes.Buffer
	fields := strings.Split(string(raw), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		meta := strings.Fields(fields[i])
		if len(meta) < 5 {
			return false, fmt.Errorf("unexpected diff record %q", fields[i])
		}
		if meta[0] != ":000000" && meta[0] != ":"+modeGitlink {
			olds = append(olds, meta[2])
			before.WriteString(fields[i+1] + "\x00")
		}
		if meta[1] != "000000" && meta[1] != modeGitlink {
			news = append(news, meta[3])
			names.WriteString(fields[i+1] + "\x00")
		}
	}
	total := 0
	blob := func(sha string) ([]byte, error) {
		out, err := git(ctx, gitOpts{}, with("cat-file", "-s", sha)...)
		if err != nil {
			return nil, err
		}
		size, err := strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil || size > maxScan-total {
			return nil, fmt.Errorf("%w: file contents", ErrPatchTooLarge)
		}
		total += size
		return git(ctx, gitOpts{}, with("cat-file", "blob", sha)...)
	}
	for _, sha := range olds {
		data, err := blob(sha)
		if err != nil {
			return false, err
		}
		before.Write(data)
		before.WriteByte(0)
	}
	if r.Introduces(before.Bytes(), names.Bytes()) {
		return true, nil
	}
	for _, sha := range news {
		data, err := blob(sha)
		if err != nil {
			return false, err
		}
		if r.Introduces(before.Bytes(), data) {
			return true, nil
		}
	}
	return false, nil
}
