package runner

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/redantworks/antline/internal/agentcli"
	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/pkg/redact"
)

// An OAuth login outlives the request that starts it. Its CLI runs in a fresh
// HOME with stdin held open; only a successful one reaches the credential
// store. Its output is parsed for a link and a code and is never logged.

const (
	oauthLimit = 15 * time.Minute // how long a Codex device code lasts
	// oauthIdle ends a login nobody polls. Browsers slow the timers of hidden
	// tabs to once a minute, and the user is in another tab while authorizing.
	oauthIdle   = 5 * time.Minute
	maxInput    = 4 << 10
	maxLoginOut = 64 << 10
	maxMessage  = 300
	minMessage  = 20
)

var (
	errAbandoned = errors.New("login was abandoned")
	errCanceled  = errors.New("login was canceled")
	errAmbiguous = errors.New("login printed more than one link or code")

	// ansi matches terminal control sequences: OSC, CSI and two-byte escapes.
	ansi       = regexp.MustCompile(`\x1b(?:\][^\x07\x1b]*(?:\x07|\x1b\\)?|\[[0-?]*[ -/]*[@-~]|.)`)
	linkText   = regexp.MustCompile(`(?i)\bhttps?://[^\s"'<>\x00-\x1f]+`)
	deviceCode = regexp.MustCompile(`\b[A-Z0-9]{4}-[A-Z0-9]{4,5}\b`)
)

type loginSession struct {
	flow   agentcli.Flow
	stdin  *os.File // write end
	cancel context.CancelCauseFunc
	idle   *time.Timer
	done   chan struct{}

	mu     sync.Mutex
	view   LoginSession
	out    []byte // the last output, never logged
	from   int    // output before this predates the last input
	typed  []string
	ending bool // the process is gone; only the result is left
	// forged: the output held two links or codes, so neither is shown.
	forged bool
}

// Write collects the CLI's output and takes the link and code out of it.
func (l *loginSession) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.out = append(l.out, p...)
	if over := len(l.out) - maxLoginOut; over > 0 {
		l.out = append(l.out[:0], l.out[over:]...)
		l.from = max(0, l.from-over)
	}
	text := clean(l.out)
	// A word not yet followed by space may still be arriving.
	text = text[:strings.LastIndexAny(text, " \n")+1]
	var codes []string
	if l.flow.PastePrompt == "" {
		codes = deviceCode.FindAllString(linkText.ReplaceAllString(text, " "), -1)
	}
	if l.forged || !only(&l.view.URL, allowedLinks(text, l.flow.Hosts)) || !only(&l.view.Code, codes) {
		l.forged = true
		l.view.URL, l.view.Code, l.view.NeedsInput = "", "", false
		l.cancel(errAmbiguous)
		return len(p), nil
	}
	if l.flow.PastePrompt != "" {
		l.view.NeedsInput = l.view.URL != "" && strings.Contains(text, l.flow.PastePrompt)
	}
	if l.view.URL != "" {
		l.view.State = LoginWaiting
	}
	return len(p), nil
}

// clean strips terminal control sequences.
func clean(out []byte) string {
	s := ansi.ReplaceAllString(string(out), "")
	return strings.ReplaceAll(s, "\r", "\n")
}

// only keeps the one value found, and reports false when there is another.
func only(kept *string, found []string) bool {
	for _, v := range found {
		if *kept == "" {
			*kept = v
		}
		if v != *kept {
			return false
		}
	}
	return true
}

// allowedLinks returns the https links to one of hosts, with no user, port or
// backslash, which browsers and Go read differently.
func allowedLinks(text string, hosts []string) (links []string) {
	for _, raw := range linkText.FindAllString(text, -1) {
		raw = strings.TrimRight(raw, ".,;:)]")
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.User != nil || !slices.Contains(hosts, u.Host) ||
			strings.ContainsFunc(raw, func(r rune) bool { return r == '\\' || r > unicode.MaxASCII }) {
			continue
		}
		links = append(links, raw)
	}
	return links
}

// lastLine is what the CLI last said, without links or the paste prompt.
func (l *loginSession) lastLine(secrets []string) string {
	text := clean(l.out[l.from:])
	lines := strings.Split(text, "\n")
	said := ""
	for _, line := range slices.Backward(lines) {
		if p := l.flow.PastePrompt; p != "" {
			if _, after, ok := strings.Cut(line, p); ok {
				_, line, _ = strings.Cut(after, ">")
			}
		}
		line = strings.TrimFunc(line, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.' })
		if line == "" {
			continue
		}
		said = strings.TrimSpace(line + " " + said)
		if len(said) >= minMessage {
			break // a bare "Failed" needs the line before it
		}
	}
	said = linkText.ReplaceAllString(said, "[link]")
	said = string(redact.New(append(secrets, l.typed...)...).Bytes([]byte(said)))
	return strings.ToValidUTF8(said[:min(len(said), maxMessage)], "")
}

func (s *server) loggingIn(name domain.CLIName) bool {
	s.mu.Lock()
	l := s.logins[name]
	s.mu.Unlock()
	if l == nil {
		return false
	}
	select {
	case <-l.done:
		return false
	default:
		return true
	}
}

func (s *server) waitLogins() {
	s.mu.Lock()
	logins := make([]*loginSession, 0, len(s.logins))
	for _, l := range s.logins {
		logins = append(logins, l)
	}
	s.mu.Unlock()
	for _, l := range logins {
		<-l.done
	}
}

func (s *server) startOAuth(w http.ResponseWriter, r *http.Request) {
	var in startLogin
	if err := json.NewDecoder(io.LimitReader(r.Body, maxInput)).Decode(&in); err != nil {
		fail(w, invalid("login request"))
		return
	}
	l, err := s.startSession(domain.CLIName(r.PathValue("name")), in.Provider)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, l.snapshot())
}

// startSession seeds a fresh HOME and starts the CLI's login in it.
func (s *server) startSession(name domain.CLIName, provider string) (_ *loginSession, err error) {
	if !slices.Contains(agentcli.Names, name) {
		return nil, fmt.Errorf("CLI %q: %w", name, domain.ErrNotFound)
	}
	s.manage.Lock()
	defer s.manage.Unlock()
	if s.loggingIn(name) {
		return nil, fmt.Errorf("%s: a login is already in progress: %w", name, domain.ErrConflict)
	}
	s.mu.Lock()
	path := s.paths[name]
	s.mu.Unlock()

	signedIn, first, err := s.startSignIn()
	if err != nil {
		return nil, err
	}
	// Releases run in reverse, on failure here or when the login ends.
	release := []func(){signedIn}
	free := func() {
		for _, f := range slices.Backward(release) {
			f()
		}
	}
	defer func() {
		if err != nil {
			free()
		}
	}()
	release = append(release, s.enter())
	if first {
		if err := s.sweepStrays(); err != nil {
			return nil, err
		}
	}
	home, remove, err := s.tempHome()
	if err != nil {
		return nil, err
	}
	release = append(release, remove)
	was, err := s.seed(home, name)
	if err != nil {
		return nil, err
	}
	a, err := s.adapter(name, path, home)
	if err != nil {
		return nil, err
	}
	oauth, ok := a.(agentcli.OAuther)
	if !ok {
		return nil, invalid("%s has no OAuth login that works here", name)
	}
	flow, err := oauth.OAuth(provider)
	if err != nil {
		return nil, err
	}
	read, write, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("login stdin: %w", err)
	}
	release = append(release, func() {
		// The process is gone, so nothing is lost if closing fails.
		_ = read.Close()
		_ = write.Close()
	})
	run := command{argv: flow.Argv, dir: home, env: append(flow.Env, "TMPDIR="+tmpDir(home)), stdin: read}
	if s.cgroup != "" {
		group, done, err := jobCgroup(s.cgroup)
		if err != nil {
			log.Printf("warning: runner: %s login: no cgroup of its own: %v", name, err)
		} else {
			run.cgroup = group
			release = append(release, done)
		}
	}

	ctx, cancel := context.WithCancelCause(s.ctx)
	ctx, stop := context.WithTimeoutCause(ctx, s.loginTTL, errTimeout)
	release = append(release, stop, func() { cancel(nil) })
	l := &loginSession{
		flow: flow, stdin: write, cancel: cancel, done: make(chan struct{}),
		idle: time.AfterFunc(s.loginIdle, func() { cancel(errAbandoned) }),
		view: LoginSession{ID: rand.Text(), State: LoginStarting, ExpiresAt: time.Now().Add(s.loginTTL).UTC()},
	}
	run.stdout, run.stderr = l, l // one pipe: keeps the order
	s.mu.Lock()
	s.logins[name] = l
	s.mu.Unlock()
	go func() {
		defer close(l.done)
		defer free()
		defer l.idle.Stop()
		s.finishLogin(ctx, l, name, home, was, run)
	}()
	return l, nil
}

// finishLogin waits for the CLI and stores the credential if it succeeded.
func (s *server) finishLogin(ctx context.Context, l *loginSession, name domain.CLIName, home string, was map[string][]byte, run command) {
	// Collected first: a login may replace the stored credential.
	secrets := s.secrets(s.home)
	code, err := runGroup(ctx, run)
	secrets = append(secrets, s.secrets(home)...)

	s.manage.Lock()
	defer s.manage.Unlock()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ending = true
	state, message := LoginFailed, ""
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errTimeout):
		state, message = LoginExpired, "The login timed out."
	case errors.Is(cause, errAmbiguous):
		message = "The CLI printed more than one sign-in link or code, so none can be trusted. Try again."
	case errors.Is(cause, errAbandoned):
		state, message = LoginExpired, "The login was abandoned."
	case cause != nil:
		state = LoginCanceled
	case err != nil:
		log.Printf("runner: %s login: %v", name, err)
		message = "The CLI could not be run."
	case code != 0:
		if message = l.lastLine(secrets); message == "" {
			message = fmt.Sprintf("The CLI exited with code %d.", code)
		}
	default:
		if err := s.commitLogin(home, name, l.flow, was); err != nil {
			log.Printf("runner: %s login: %v", name, err)
			message = "The CLI reported success but no login could be stored."
		} else {
			state = LoginDone
		}
	}
	l.view = LoginSession{ID: l.view.ID, State: state, Message: message, ExpiresAt: l.view.ExpiresAt}
	l.out, l.typed = nil, nil
}

func (s *server) commitLogin(home string, name domain.CLIName, flow agentcli.Flow, was map[string][]byte) error {
	changed := false
	for _, rel := range flow.Credential {
		data, err := readRegular(filepath.Join(home, rel))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		changed = changed || (err == nil && !bytes.Equal(data, was[rel]))
	}
	if !changed {
		return errors.New("the CLI left no new credential")
	}
	for _, rel := range flow.Supersedes {
		if err := os.Remove(filepath.Join(home, rel)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return s.keep(home, name, was, true)
}

// snapshot also reports what the CLI said about a code it did not accept
// without exiting.
func (l *loginSession) snapshot() LoginSession {
	l.mu.Lock()
	defer l.mu.Unlock()
	v := l.view
	if !l.ending && l.from > 0 {
		v.Message = l.lastLine(nil)
	}
	return v
}

// session finds the login the request names; the random ID keeps one user's
// dialog from acting on a later login.
func (s *server) session(r *http.Request) (*loginSession, error) {
	s.mu.Lock()
	l := s.logins[domain.CLIName(r.PathValue("name"))]
	s.mu.Unlock()
	if l == nil || l.snapshot().ID != r.PathValue("id") {
		return nil, fmt.Errorf("login: %w", domain.ErrNotFound)
	}
	return l, nil
}

func (s *server) getOAuth(w http.ResponseWriter, r *http.Request) {
	l, err := s.session(r)
	if err != nil {
		fail(w, err)
		return
	}
	l.idle.Reset(s.loginIdle)
	writeJSON(w, http.StatusOK, l.snapshot())
}

// inputOAuth passes the pasted code to the CLI. It is never logged.
func (s *server) inputOAuth(w http.ResponseWriter, r *http.Request) {
	var in loginInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 2*maxInput)).Decode(&in); err != nil {
		fail(w, invalid("input"))
		return
	}
	text := strings.TrimSpace(in.Input)
	if text == "" || len(text) > maxInput || strings.ContainsFunc(text, unicode.IsControl) {
		fail(w, invalid("the code must be one line"))
		return
	}
	l, err := s.session(r)
	if err != nil {
		fail(w, err)
		return
	}
	l.idle.Reset(s.loginIdle)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ending || !l.view.NeedsInput {
		fail(w, fmt.Errorf("login: not waiting for a code: %w", domain.ErrConflict))
		return
	}
	// The part before "#" is a secret of its own.
	code, state, _ := strings.Cut(text, "#")
	l.typed = append(l.typed, text, code, state)
	l.from = len(l.out)
	// A CLI that stops reading must not hang the request.
	err = l.stdin.SetWriteDeadline(time.Now().Add(writeLimit))
	if err == nil {
		_, err = l.stdin.WriteString(text + "\n")
	}
	if err != nil {
		fail(w, fmt.Errorf("login input: %w: %w", domain.ErrUnavailable, err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// cancelOAuth returns once the process group is dead.
func (s *server) cancelOAuth(w http.ResponseWriter, r *http.Request) {
	l, err := s.session(r)
	if err != nil {
		fail(w, err)
		return
	}
	l.cancel(errCanceled)
	select {
	case <-l.done:
		w.WriteHeader(http.StatusNoContent)
	case <-time.After(killLimit):
		fail(w, fmt.Errorf("login did not stop: %w", domain.ErrUnavailable))
	}
}
