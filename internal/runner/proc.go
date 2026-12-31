package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
)

const (
	maxLine = 1 << 20
	// cutMargin is dropped from a truncated line, so that a secret split by
	// the cut cannot survive redaction as a prefix.
	cutMargin  = 4 << 10
	pipeGrace  = 2 * time.Second
	maxCheck   = 64 << 10
	exitFailed = -1
)

// verifyEnv is all a verification command inherits from the runner; HOME is
// set separately. CLI jobs get exactly the environment their adapter builds.
var verifyEnv = []string{"PATH", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "USER", "LOGNAME"}

func environ(home string) []string {
	env := []string{"HOME=" + home, "TMPDIR=" + tmpDir(home)}
	for _, k := range verifyEnv {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

type command struct {
	argv           []string
	dir            string
	env            []string
	stdin          io.Reader
	stdout, stderr io.Writer
	cgroup         *os.File // nil = stay in the runner's
}

// runGroup runs argv in its own process group and returns the exit code. The
// whole group dies when ctx ends, and again when the leader exits, so that
// nothing it left behind keeps running.
func runGroup(ctx context.Context, c command) (int, error) {
	if len(c.argv) == 0 || c.argv[0] == "" {
		return exitFailed, errors.New("empty command")
	}
	cmd := exec.CommandContext(ctx, c.argv[0], c.argv[1:]...)
	// A nil Env would hand the child everything the runner has.
	cmd.Dir, cmd.Env, cmd.Stdin = c.dir, append([]string{}, c.env...), c.stdin
	cmd.Stdout, cmd.Stderr = c.stdout, c.stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if c.cgroup != nil {
		cmd.SysProcAttr.UseCgroupFD, cmd.SysProcAttr.CgroupFD = true, int(c.cgroup.Fd())
	}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = pipeGrace
	if err := cmd.Start(); err != nil {
		return exitFailed, fmt.Errorf("start: %w", err)
	}
	err := cmd.Wait()
	if killErr := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); killErr != nil && !errors.Is(killErr, syscall.ESRCH) {
		return exitFailed, fmt.Errorf("kill process group: %w", killErr)
	}
	var exit *exec.ExitError
	// ErrWaitDelay: the leader succeeded but a child held its output open.
	if err != nil && !errors.As(err, &exit) && !errors.Is(err, exec.ErrWaitDelay) {
		return cmd.ProcessState.ExitCode(), fmt.Errorf("wait: %w", err)
	}
	return cmd.ProcessState.ExitCode(), nil
}

// lines splits output into lines of at most maxLine bytes.
type lines struct {
	buf  []byte
	skip bool // discarding the rest of a long line
	emit func(line []byte, truncated bool)
}

func (l *lines) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		chunk, rest, ended := bytes.Cut(p, []byte("\n"))
		p = rest
		if !l.skip {
			if len(l.buf)+len(chunk) > maxLine {
				l.buf = append(l.buf, chunk[:maxLine-len(l.buf)]...)
				l.emit(l.buf[:maxLine-cutMargin], true)
				l.buf, l.skip = l.buf[:0], true
			} else {
				l.buf = append(l.buf, chunk...)
			}
		}
		if ended {
			l.flush()
			l.skip = false
		}
	}
	return n, nil
}

// flush emits an unterminated last line.
func (l *lines) flush() {
	if len(l.buf) > 0 {
		l.emit(l.buf, false)
		l.buf = l.buf[:0]
	}
}

// tail keeps the last max bytes written.
type tail struct {
	buf []byte
	max int
	cut bool
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - t.max; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
		t.cut = true
	}
	return len(p), nil
}
