package workspace

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const maxLinkHops = 40

// applyPatch applies a validated patch to a clean clone checked out at the
// base, then checks what really changed.
func applyPatch(ctx context.Context, repo string, patch []byte) error {
	before, err := escapingLinks(ctx, repo)
	if err != nil {
		return err
	}
	if _, err := git(ctx, gitOpts{stdin: bytes.NewReader(patch)},
		"-C", repo, "apply", "--index", "--binary", "--whitespace=nowarn", "-"); err != nil {
		return fmt.Errorf("%w: %w", ErrApply, err)
	}
	raw, err := git(ctx, gitOpts{}, "-C", repo, "diff", "--cached", "--raw", "-z", "--no-renames", "HEAD", "--")
	if err != nil {
		return err
	}
	after, err := escapingLinks(ctx, repo)
	if err != nil {
		return err
	}
	// Records alternate: ":oldmode newmode oldsha newsha status", path.
	fields := strings.Split(string(raw), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		meta, name := strings.Fields(fields[i]), fields[i+1]
		if err := checkPath(name); err != nil {
			return err
		}
		if len(meta) > 1 && (meta[1] == modeGitlink || meta[0] == ":"+modeGitlink) {
			return fmt.Errorf("%w: submodule %q", ErrUnsafePath, name)
		}
		if after[name] {
			return fmt.Errorf("%w: %q", ErrUnsafeSymlink, name)
		}
	}
	// A new link can make an untouched one lead outside.
	for name := range after {
		if !before[name] {
			return fmt.Errorf("%w: %q", ErrUnsafeSymlink, name)
		}
	}
	return nil
}

// escapingLinks lists tracked symlinks that resolve outside the tree.
func escapingLinks(ctx context.Context, repo string) (map[string]bool, error) {
	out, err := git(ctx, gitOpts{}, "-C", repo, "ls-files", "-s", "-z")
	if err != nil {
		return nil, err
	}
	links := map[string]bool{}
	for _, entry := range strings.Split(string(out), "\x00") {
		meta, name, ok := strings.Cut(entry, "\t")
		if ok && strings.HasPrefix(meta, modeSymlink+" ") && escapes(repo, name) {
			links[name] = true
		}
	}
	return links, nil
}

// escapes follows a link the way the kernel would, one component at a time.
func escapes(root, link string) bool {
	var stack []string
	if dir := path.Dir(link); dir != "." {
		stack = strings.Split(dir, "/")
	}
	queue := []string{path.Base(link)}
	for hops := 0; len(queue) > 0; {
		part := queue[0]
		queue = queue[1:]
		switch {
		case part == "" || part == ".":
			continue
		case part == "..":
			if len(stack) == 0 {
				return true
			}
			stack = stack[:len(stack)-1]
			continue
		case isDotGit(part):
			return true
		}
		target, err := os.Readlink(filepath.Join(root, filepath.Join(stack...), part))
		if err != nil { // not a link, or missing
			stack = append(stack, part)
			continue
		}
		if hops++; hops > maxLinkHops || path.IsAbs(target) {
			return true
		}
		queue = append(strings.Split(target, "/"), queue...)
	}
	return false
}
