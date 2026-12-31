package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ErrConflictUnsupported is a merge conflict that editing markers cannot solve,
// or that the agent may not touch: a person has to resolve it.
var ErrConflictUnsupported = errors.New("merge conflict needs a person")

// marker is a line git writes around a conflict; nested ones are longer.
var marker = regexp.MustCompile(`(?m)^(?:(?:<{7,}|>{7,})(?: .*)?|={7,})\r?$`)

// Merge implements Mirrors. The result keeps a ref, so that no git maintenance
// removes it, and a fixed author and date, so that merging the same two commits
// again gives the same sha.
func (m *mirrors) Merge(ctx context.Context, projectID uint, head, base string) (string, []string, error) {
	dir, err := m.existing(projectID)
	if err != nil {
		return "", nil, err
	}
	for _, sha := range []string{head, base} {
		if err := checkSHA(sha); err != nil {
			return "", nil, err
		}
	}
	defer m.lock(projectID)()
	// The repository's .gitattributes must not pick a merge driver or marker
	// size, so attributes are read from the empty tree.
	empty, err := revision(git(ctx, gitOpts{stdin: strings.NewReader("")},
		"-C", dir, "hash-object", "-t", "tree", "--stdin"))
	if err != nil {
		return "", nil, err
	}
	var out bytes.Buffer
	_, err = git(ctx, gitOpts{stdout: &out}, "--attr-source="+empty, "-C", dir,
		"merge-tree", "--write-tree", "-z", "--messages", head, base)
	var exit *exec.ExitError // status 1 means conflicts
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return "", nil, err
	}
	tree, conflicted, err := parseMerge(out.String(), err != nil)
	if err != nil {
		return "", nil, err
	}
	env := []string{
		"GIT_AUTHOR_NAME=Antline", "GIT_AUTHOR_EMAIL=antline@localhost", "GIT_AUTHOR_DATE=@0 +0000",
		"GIT_COMMITTER_NAME=Antline", "GIT_COMMITTER_EMAIL=antline@localhost", "GIT_COMMITTER_DATE=@0 +0000",
	}
	sha, err := revision(git(ctx, gitOpts{env: env}, "-C", dir,
		"commit-tree", tree, "-p", head, "-p", base, "-m", "Merge for conflict resolution"))
	if err != nil {
		return "", nil, err
	}
	if _, err := git(ctx, gitOpts{}, "-C", dir, "update-ref", "refs/antline/merge/"+sha, sha); err != nil {
		return "", nil, err
	}
	return sha, conflicted, nil
}

// parseMerge reads "git merge-tree -z": the tree, one "mode oid stage\tpath" per
// conflicted stage, an empty field, then messages as "n, n paths, type, text".
// Only content conflicts between two regular files are accepted.
func parseMerge(out string, conflict bool) (tree string, conflicted []string, err error) {
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	tree = fields[0]
	if err := checkSHA(tree); err != nil {
		return "", nil, fmt.Errorf("merge-tree: %w", err)
	}
	modes := map[string]*[3]string{}
	i := 1
	for ; i < len(fields) && fields[i] != ""; i++ {
		meta, name, ok := strings.Cut(fields[i], "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 3 || len(f[2]) != 1 || f[2] < "1" || f[2] > "3" {
			return "", nil, fmt.Errorf("merge-tree: unexpected entry %q", fields[i])
		}
		if modes[name] == nil {
			modes[name] = &[3]string{}
			conflicted = append(conflicted, name)
		}
		modes[name][f[2][0]-'1'] = f[0]
	}
	for i++; i < len(fields); {
		n, err := strconv.Atoi(fields[i])
		if err != nil || n < 0 || n > len(fields)-i-3 {
			return "", nil, errors.New("merge-tree: unexpected message")
		}
		if kind := fields[i+n+1]; strings.HasPrefix(kind, "CONFLICT") && kind != "CONFLICT (contents)" {
			return "", nil, fmt.Errorf("%w: %s in %q", ErrConflictUnsupported, kind, fields[i+1:i+n+1])
		}
		i += n + 3
	}
	if conflict && len(conflicted) == 0 {
		return "", nil, fmt.Errorf("%w: no conflicted file reported", ErrConflictUnsupported)
	}
	for _, name := range conflicted {
		if err := checkPath(name); err != nil {
			return "", nil, fmt.Errorf("%w: %w", ErrConflictUnsupported, err)
		}
		before, ours, theirs := modes[name][0], modes[name][1], modes[name][2]
		regular := func(mode string) bool { return mode == "100644" || mode == "100755" }
		// Two regular modes that differ are settled by git when there is a base.
		if !regular(ours) || !regular(theirs) || (before == "" && ours != theirs) {
			return "", nil, fmt.Errorf("%w: deleted file, link, submodule or mode in %q", ErrConflictUnsupported, name)
		}
	}
	slices.Sort(conflicted)
	return tree, conflicted, nil
}

// LeftoverMarkers lists the files that still hold conflict markers after patch
// is applied to mergeSHA (from Mirrors.Merge) of bundle. It looks at the
// conflicted files and those the patch changes: one is listed when it has more
// marker-like lines than it had on either side of the merge. It writes no
// working tree.
func LeftoverMarkers(ctx context.Context, bundle io.Reader, mergeSHA string, patch []byte, conflicted []string) ([]string, error) {
	if err := checkSHA(mergeSHA); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "markers-")
	if err != nil {
		return nil, fmt.Errorf("marker dir: %w", err)
	}
	defer os.RemoveAll(dir) // best effort: holds no secret of ours
	j := &JobDir{dir: dir}
	if err := writeFile(j.bundlePath(), bundle); err != nil {
		return nil, fmt.Errorf("bundle: %w", err)
	}
	if err := j.fetchBundle(ctx, j.Dir()); err != nil {
		return nil, err
	}
	o := gitOpts{env: []string{"GIT_LITERAL_PATHSPECS=1"}}
	base := []string{"--git-dir=" + filepath.Join(j.Dir(), ".git")}
	run := func(o gitOpts, args ...string) ([]byte, error) {
		return git(ctx, o, append(slices.Clip(base), args...)...)
	}
	if _, err := run(o, "read-tree", mergeSHA); err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(patch)) > 0 {
		apply := gitOpts{stdin: bytes.NewReader(patch)}
		if _, err := run(apply, "apply", "--cached", "--binary", "--whitespace=nowarn", "-"); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrApply, err)
		}
	}
	changed, err := run(o, "diff", "--cached", "--name-only", "-z", "--no-renames", mergeSHA, "--")
	if err != nil {
		return nil, err
	}
	resolved, err := revision(run(o, "write-tree"))
	if err != nil {
		return nil, err
	}
	total := 0
	count := func(rev, name string) (int, error) {
		entry, err := run(o, "ls-tree", "-z", rev, "--", name)
		if err != nil {
			return 0, err
		}
		meta := strings.Fields(strings.SplitN(string(entry), "\t", 2)[0])
		if len(meta) != 3 || meta[1] != "blob" { // deleted, or not a file
			return 0, nil
		}
		size, err := revision(run(o, "cat-file", "-s", meta[2]))
		if err != nil {
			return 0, err
		}
		n, err := strconv.Atoi(size)
		if err != nil || n > maxScan-total {
			return 0, fmt.Errorf("%w: file contents", ErrPatchTooLarge)
		}
		total += n
		data, err := run(o, "cat-file", "blob", meta[2])
		return len(marker.FindAllIndex(data, -1)), err
	}
	names := slices.Concat(conflicted, strings.Split(strings.TrimSuffix(string(changed), "\x00"), "\x00"))
	slices.Sort(names)
	var left []string
	for _, name := range slices.Compact(names) {
		if name == "" {
			continue
		}
		have, err := count(resolved, name)
		if err != nil {
			return nil, err
		}
		if have == 0 {
			continue
		}
		ours, err := count(mergeSHA+"^1", name)
		if err != nil {
			return nil, err
		}
		theirs, err := count(mergeSHA+"^2", name)
		if err != nil {
			return nil, err
		}
		if have > max(ours, theirs) {
			left = append(left, name)
		}
	}
	return left, nil
}
