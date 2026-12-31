package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const (
	gitTimeout = 5 * time.Minute
	maxStderr  = 8 << 10
)

var shaPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// gitOpts are the optional parts of one git call.
type gitOpts struct {
	env    []string
	stdin  io.Reader
	stdout io.Writer // nil = return stdout
}

// git runs git with no system, user, or hook configuration.
func git(ctx context.Context, o gitOpts, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()

	full := []string{
		"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false",
		"-c", "core.excludesFile=/dev/null", "-c", "core.attributesFile=/dev/null",
		"-c", "protocol.ext.allow=never", "-c", "credential.helper=",
		"-c", "commit.gpgSign=false", "-c", "gc.auto=0",
	}
	cmd := exec.CommandContext(ctx, "git", append(full, args...)...)
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"), "HOME=/nonexistent", "LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ATTR_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
	}, o.env...)
	// git starts helpers, so the whole group is killed.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second

	var out bytes.Buffer
	stderr := &capped{max: maxStderr}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = o.stdin, o.stdout, stderr
	if o.stdout == nil {
		cmd.Stdout = &out
	}
	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}
		return nil, fmt.Errorf("git %s: %w: %s", subcommand(args), err, strings.TrimSpace(stderr.buf.String()))
	}
	return out.Bytes(), nil
}

// subcommand names the call in errors without echoing paths or URLs.
func subcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-C" || a == "-c":
			i++
		case !strings.HasPrefix(a, "-"):
			return a
		}
	}
	return ""
}

// capped keeps the first max bytes and drops the rest.
type capped struct {
	buf      bytes.Buffer
	max      int
	overflow bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); len(p) > room {
		c.overflow = true
		c.buf.Write(p[:room])
	} else {
		c.buf.Write(p)
	}
	return len(p), nil
}

// diff runs a diff command whose output may not exceed the patch limit.
func diff(ctx context.Context, max int, o gitOpts, args ...string) ([]byte, error) {
	out := &capped{max: max}
	o.stdout = out
	args = append(args, "--binary", "--full-index", "--no-renames", "--no-ext-diff",
		"--no-textconv", "--no-color", "--src-prefix=a/", "--dst-prefix=b/", "--")
	if _, err := git(ctx, o, args...); err != nil {
		return nil, err
	}
	if out.overflow {
		return nil, ErrPatchTooLarge
	}
	return out.buf.Bytes(), nil
}

func checkSHA(sha string) error {
	if !shaPattern.MatchString(sha) {
		return errors.New("invalid commit id")
	}
	return nil
}
