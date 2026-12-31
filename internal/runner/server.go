package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/redantworks/antline/internal/agentcli"
	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/pkg/redact"
	"github.com/redantworks/antline/internal/workspace"
)

const (
	roleAgent   = "agent"
	roleVerify  = "verify"
	roleInstall = "install"

	maxJSON     = 8 << 20
	maxBundle   = 2 << 30
	maxTimeout  = 2 * time.Hour
	checkLimit  = 90 * time.Second
	loginLimit  = 2 * time.Minute
	writeLimit  = 30 * time.Second
	killLimit   = 15 * time.Second
	shutdownCap = 20 * time.Second
)

var (
	idPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	modelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)

	errKilled  = errors.New("job was killed")
	errTimeout = errors.New("job timed out")
)

type running struct {
	cancel context.CancelCauseFunc
	done   chan struct{}
}

type server struct {
	role, home, jobs string
	newAdapter       func(domain.CLIName, agentcli.Options) (agentcli.Adapter, error)

	isolated bool   // see isolation.go; set before serving
	cgroup   string // the service's cgroup, "" when unknown

	store  sync.Mutex // credential files in home
	manage sync.Mutex // one login or logout at a time

	busy   sync.Mutex // held while sweeping, so that nothing starts meanwhile
	active int
	// Jobs and sign-ins exclude each other; both are guarded by busy.
	jobCount, signIns int

	checks sync.RWMutex // held for reading while a CLI status check runs

	mu      sync.Mutex
	running map[string]running
	paths   map[domain.CLIName]string        // manual CLI paths last seen, for login
	logins  map[domain.CLIName]*loginSession // the latest OAuth login of each CLI

	ctx                 context.Context // ends OAuth logins with the server
	cliDir              string          // where the installer puts CLIs
	allowUnisolated     bool            // installer only
	installer           *installer      // install role only
	loginTTL, loginIdle time.Duration
}

func newServer(c ServerConfig) *server {
	s := &server{
		cliDir: c.CLIDir, allowUnisolated: c.AllowUnisolatedInstall,
		role: c.Role, home: c.HomeDir,
		// Per role: in development both runners may share a home.
		jobs:       filepath.Join(c.HomeDir, "antline-jobs", c.Role),
		newAdapter: agentcli.New,
		running:    map[string]running{}, paths: map[domain.CLIName]string{},
		logins: map[domain.CLIName]*loginSession{}, ctx: context.Background(),
		loginTTL: oauthLimit, loginIdle: oauthIdle,
	}
	if c.Role == roleInstall {
		s.installer = newInstaller(c.CLIDir)
	}
	return s
}

// Serve listens on the unix socket until ctx ends, then kills all jobs.
func Serve(ctx context.Context, c ServerConfig) error {
	if c.Role != roleAgent && c.Role != roleVerify && c.Role != roleInstall {
		return fmt.Errorf("%w: runner role %q", domain.ErrInvalidInput, c.Role)
	}
	return newServer(c).serve(ctx, c.SocketPath)
}

func (s *server) serve(ctx context.Context, socket string) error {
	// Before isolation, which drops the directory if jobs could write it.
	if s.role == roleAgent && s.cliDir != "" {
		path := os.Getenv("PATH") + string(os.PathListSeparator) + filepath.Join(s.cliDir, "bin")
		if err := os.Setenv("PATH", path); err != nil {
			return fmt.Errorf("runner: %w", err)
		}
	}
	ln, err := s.listener(ctx, socket)
	if err != nil {
		return fmt.Errorf("runner: %w: %w", domain.ErrUnavailable, err)
	}
	if s.installer != nil {
		err = s.installer.prepare(s.isolated)
	} else {
		// Job directories left by a crash are removed once the socket is ours.
		err = workspace.RemoveAll(s.jobs)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("runner: prepare: %w", err), ln.Close())
	}
	logins, stopLogins := context.WithCancel(ctx)
	defer func() {
		stopLogins()
		s.waitLogins()
		if s.installer != nil {
			s.installer.wg.Wait()
		}
	}()
	s.ctx = logins
	srv := &http.Server{
		Handler:           s.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx }, // cancels jobs
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	select {
	case err := <-failed:
		return fmt.Errorf("runner: serve: %w", err)
	case <-ctx.Done():
	}
	stop, cancel := context.WithTimeout(context.Background(), shutdownCap)
	defer cancel()
	if err := srv.Shutdown(stop); err != nil {
		return errors.Join(fmt.Errorf("runner: shutdown: %w", err), srv.Close())
	}
	return nil
}

// listener takes systemd's socket, or else creates one without isolation.
func (s *server) listener(ctx context.Context, socket string) (net.Listener, error) {
	ln, err := inherited(os.Getenv, listenFD, socket, protectedDir)
	if err != nil {
		return nil, err
	}
	if ln == nil {
		if s.role == roleInstall && !s.allowUnisolated {
			return nil, errors.New("refusing to install without isolation: the jobs could change the programs. Use the systemd units, or set ANTLINE_ALLOW_INSECURE_INSTALL=1 for development")
		}
		log.Print("warning: runner isolation is off: jobs can reach the runner socket and credentials (development only)")
		return listen(ctx, socket)
	}
	if err := s.isolate(); err != nil {
		return nil, errors.Join(err, ln.Close())
	}
	return peerListener{ln, os.Getuid()}, nil
}

// listen replaces a stale socket, but not one another runner answers on. The
// socket's mode and group come from the unit's umask and the setgid directory,
// so they are left alone. What keeps other users out is the directory, which
// therefore must be closed to them.
func listen(ctx context.Context, socket string) (net.Listener, error) {
	dir, err := os.Stat(filepath.Dir(socket))
	if err != nil {
		return nil, fmt.Errorf("socket directory: %w", err)
	}
	if dir.Mode().Perm()&0o007 != 0 {
		return nil, fmt.Errorf("socket directory %s is open to other users (want mode 0750)", filepath.Dir(socket))
	}
	info, err := os.Lstat(socket)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	case info.Mode()&fs.ModeSocket == 0:
		return nil, fmt.Errorf("%s exists and is not a socket", socket)
	default:
		d := net.Dialer{Timeout: time.Second}
		if conn, err := d.DialContext(ctx, "unix", socket); err == nil {
			return nil, errors.Join(fmt.Errorf("%s is in use", socket), conn.Close())
		}
		if err := os.Remove(socket); err != nil {
			return nil, err
		}
	}
	var lc net.ListenConfig
	return lc.Listen(ctx, "unix", socket)
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	if s.role == roleInstall {
		mux.HandleFunc("GET /installs", s.getInstalls)
		mux.HandleFunc("POST /installs/{name}", s.postInstall)
		return mux
	}
	mux.HandleFunc("POST /jobs", s.postJob)
	mux.HandleFunc("DELETE /jobs/{id}", s.deleteJob)
	if s.role == roleAgent {
		mux.HandleFunc("GET /clis", s.getCLIs)
		mux.HandleFunc("POST /clis/{name}/login", s.login)
		mux.HandleFunc("POST /clis/{name}/logout", s.logout)
		mux.HandleFunc("POST /clis/{name}/oauth", s.startOAuth)
		mux.HandleFunc("GET /clis/{name}/oauth/{id}", s.getOAuth)
		mux.HandleFunc("POST /clis/{name}/oauth/{id}/input", s.inputOAuth)
		mux.HandleFunc("DELETE /clis/{name}/oauth/{id}", s.cancelOAuth)
	}
	return s.tracked(mux)
}

// tracked sweeps leftover processes once no request is being served and no
// OAuth login is running.
func (s *server) tracked(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer s.enter()()
		h.ServeHTTP(w, r)
	})
}

// enter marks work in progress until the returned function is called.
func (s *server) enter() (leave func()) {
	s.busy.Lock()
	s.active++
	s.busy.Unlock()
	return func() {
		s.busy.Lock()
		defer s.busy.Unlock()
		if s.active--; s.active == 0 && s.cgroup != "" {
			sweep(s.cgroup)
		}
	}
}

// startJob admits a job unless a sign-in is in progress.
func (s *server) startJob() (done func(), err error) {
	s.busy.Lock()
	defer s.busy.Unlock()
	if s.signIns > 0 {
		return nil, ErrBusy
	}
	s.jobCount++
	return func() {
		s.busy.Lock()
		defer s.busy.Unlock()
		s.jobCount--
	}, nil
}

// startSignIn admits a sign-in unless a job runs. first: no other sign-in is in
// progress, so every other process left in the service is a stray.
func (s *server) startSignIn() (done func(), first bool, err error) {
	s.busy.Lock()
	defer s.busy.Unlock()
	if s.jobCount > 0 {
		return nil, false, ErrBusy
	}
	s.signIns++
	return func() {
		s.busy.Lock()
		defer s.busy.Unlock()
		s.signIns--
	}, s.signIns == 1, nil
}

// sweepStrays kills what jobs left behind, once no status check is running.
func (s *server) sweepStrays() error {
	s.checks.Lock()
	defer s.checks.Unlock()
	if s.cgroup != "" && !sweep(s.cgroup) {
		return fmt.Errorf("processes of earlier jobs are still running: %w", domain.ErrUnavailable)
	}
	return nil
}

type errorBody struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("runner: write response: %v", err)
	}
}

// statusOf maps domain errors to a status, and the client maps them back.
var statusOf = map[error]int{
	domain.ErrInvalidInput: http.StatusBadRequest,
	domain.ErrForbidden:    http.StatusForbidden,
	domain.ErrNotFound:     http.StatusNotFound,
	domain.ErrConflict:     http.StatusConflict,
	domain.ErrUnavailable:  http.StatusServiceUnavailable,
	ErrBusy:                http.StatusLocked,
}

func fail(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	for target, code := range statusOf {
		if errors.Is(err, target) {
			status = code
		}
	}
	writeJSON(w, status, errorBody{err.Error()})
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{domain.ErrInvalidInput}, args...)...)
}

// checkCLIPath allows only an absolute path to a file named like the CLI.
func checkCLIPath(name domain.CLIName, path string) error {
	if path != "" && (!filepath.IsAbs(path) || filepath.Base(path) != string(name)) {
		return invalid("CLI path")
	}
	return nil
}

func (s *server) getCLIs(w http.ResponseWriter, r *http.Request) {
	manual := map[domain.CLIName]string{}
	for _, name := range agentcli.Names {
		path := r.URL.Query().Get(string(name))
		if err := checkCLIPath(name, path); err != nil {
			fail(w, err)
			return
		}
		manual[name] = path
	}
	s.mu.Lock()
	s.paths = manual
	s.mu.Unlock()

	infos := make([]CLIInfo, len(agentcli.Names))
	var wg sync.WaitGroup
	for i, name := range agentcli.Names {
		wg.Go(func() { infos[i] = s.detect(r.Context(), name, manual[name]) })
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, infos)
}

func (s *server) detect(ctx context.Context, name domain.CLIName, path string) CLIInfo {
	s.checks.RLock()
	defer s.checks.RUnlock()
	ctx, cancel := context.WithTimeout(ctx, checkLimit)
	defer cancel()
	info := CLIInfo{Name: name, Status: domain.CLIStateError, Models: []string{}}
	home, remove, err := s.tempHome()
	if err != nil {
		info.Detail = err.Error()
		return info
	}
	defer remove()
	was, err := s.seed(home, name)
	if err != nil {
		info.Detail = err.Error()
		return info
	}
	a, err := s.adapter(name, path, home)
	if err != nil {
		info.Detail = err.Error()
		return info
	}
	// A status check may refresh a token.
	defer func() {
		if err := s.keep(home, name, was, false); err != nil {
			log.Printf("runner: %v", err)
		}
	}()
	st, err := a.Check(ctx)
	info.Path, info.Version, info.Detail, info.Isolated = st.Path, st.Version, st.Detail, a.Isolated()
	if err != nil {
		info.Detail = err.Error()
	} else {
		info.Status = st.State
	}
	if info.Status == domain.CLIStateReady {
		models, err := a.Models(ctx)
		if err != nil {
			info.Detail = "models: " + err.Error()
		} else if models != nil {
			info.Models = models
		}
	}
	info.Detail = string(redact.New(s.secrets(s.home, home)...).Bytes([]byte(info.Detail)))
	return info
}

// withCLI runs a login or logout of the CLI in the URL in a fresh HOME and
// keeps what it did to the credential files.
func (s *server) withCLI(r *http.Request, do func(ctx context.Context, a agentcli.Adapter, secrets []string) error) error {
	name := domain.CLIName(r.PathValue("name"))
	if !slices.Contains(agentcli.Names, name) {
		return fmt.Errorf("CLI %q: %w", name, domain.ErrNotFound)
	}
	s.mu.Lock()
	path := s.paths[name]
	s.mu.Unlock()
	s.manage.Lock()
	defer s.manage.Unlock()
	if s.loggingIn(name) {
		return fmt.Errorf("%s: a login is in progress: %w", name, domain.ErrConflict)
	}
	home, remove, err := s.tempHome()
	if err != nil {
		return err
	}
	defer remove()
	was, err := s.seed(home, name)
	if err != nil {
		return err
	}
	a, err := s.adapter(name, path, home)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), loginLimit)
	defer cancel()
	// Collected first: after a logout the credential is gone.
	secrets := s.secrets(s.home)
	err = do(ctx, a, secrets)
	return errors.Join(err, s.keep(home, name, was, true))
}

// login never logs the body; errors are redacted with the secret it carried.
func (s *server) login(w http.ResponseWriter, r *http.Request) {
	var c agentcli.Credential
	if err := json.NewDecoder(io.LimitReader(r.Body, maxJSON)).Decode(&c); err != nil {
		fail(w, invalid("credential"))
		return
	}
	var failed error // the CLI refused the credential
	err := s.withCLI(r, func(ctx context.Context, a agentcli.Adapter, secrets []string) error {
		if err := a.Login(ctx, c); err != nil {
			failed = errors.New(string(redact.New(append(append(secrets, a.Secrets()...), c.Secret)...).Bytes([]byte(err.Error()))))
		}
		return nil
	})
	switch {
	case failed != nil:
		writeJSON(w, http.StatusBadRequest, errorBody{failed.Error()})
	case err != nil:
		fail(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	err := s.withCLI(r, func(ctx context.Context, a agentcli.Adapter, secrets []string) error {
		if err := a.Logout(ctx); err != nil {
			return errors.New(string(redact.New(secrets...).Bytes([]byte(err.Error()))))
		}
		return nil
	})
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteJob returns once the process group is dead.
func (s *server) deleteJob(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	j, ok := s.running[r.PathValue("id")]
	s.mu.Unlock()
	if !ok {
		fail(w, fmt.Errorf("job: %w", domain.ErrNotFound))
		return
	}
	j.cancel(errKilled)
	select {
	case <-j.done:
		w.WriteHeader(http.StatusNoContent)
	case <-time.After(killLimit):
		fail(w, fmt.Errorf("job did not stop: %w", domain.ErrUnavailable))
	}
}

func (s *server) checkJob(q JobRequest) error {
	switch {
	case !idPattern.MatchString(q.ID):
		return invalid("job id")
	case q.TimeoutSeconds <= 0 || q.TimeoutSeconds > int(maxTimeout/time.Second):
		return invalid("timeout")
	case q.Kind != kindAgent && q.Kind != kindTest && q.Kind != kindVerify:
		return invalid("job kind")
	// Verification runs repository code and must never share the CLI user.
	case (q.Kind == kindVerify) != (s.role == roleVerify):
		return fmt.Errorf("%w: %s job on the %s runner", domain.ErrForbidden, q.Kind, s.role)
	case q.Kind == kindVerify:
		if len(q.Commands) == 0 {
			return invalid("no commands")
		}
		return nil
	case !slices.Contains(agentcli.Names, q.CLI):
		return invalid("CLI name")
	case q.Model != "" && !modelPattern.MatchString(q.Model):
		return invalid("model")
	case q.Mode != domain.JobModeReadOnly && q.Mode != domain.JobModeWrite:
		return invalid("mode")
	case strings.ContainsRune(q.CLIPath, 0):
		return invalid("CLI path")
	}
	return checkCLIPath(q.CLI, q.CLIPath)
}

// register claims the job ID, so that DELETE works while files still upload.
func (s *server) register(id string, cancel context.CancelCauseFunc) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.running[id]; ok {
		return nil, fmt.Errorf("job %s: %w", id, domain.ErrConflict)
	}
	done := make(chan struct{})
	s.running[id] = running{cancel, done}
	return func() {
		s.mu.Lock()
		delete(s.running, id)
		s.mu.Unlock()
		close(done)
	}, nil
}

// upload is the files of a POST /jobs body.
type upload struct {
	bundle *os.File // nil = none
	patch  []byte
}

func (s *server) postJob(w http.ResponseWriter, r *http.Request) {
	parts, err := r.MultipartReader()
	if err != nil {
		fail(w, invalid("multipart body"))
		return
	}
	// The job part comes first.
	var req JobRequest
	part, err := parts.NextPart()
	if err != nil || part.FormName() != "job" || json.NewDecoder(io.LimitReader(part, maxJSON)).Decode(&req) != nil {
		fail(w, invalid("job part"))
		return
	}
	if err := s.checkJob(req); err != nil {
		fail(w, err)
		return
	}
	ctx, cancel := context.WithCancelCause(r.Context())
	defer cancel(nil)
	release, err := s.register(req.ID, cancel)
	if err != nil {
		fail(w, err)
		return
	}
	defer release()

	if err := os.MkdirAll(s.jobs, 0o700); err != nil {
		fail(w, fmt.Errorf("job root: %w", err))
		return
	}
	var up upload
	defer func() {
		if up.bundle == nil {
			return
		}
		// A leftover is swept at the next start.
		if err := errors.Join(up.bundle.Close(), os.Remove(up.bundle.Name())); err != nil {
			log.Printf("runner: job %s: %v", req.ID, err)
		}
	}()
	if err := s.receive(parts, &up); err != nil {
		fail(w, err)
		return
	}
	// The server notices a caller that hangs up only once the body is read to
	// its end, which is past the closing boundary.
	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		fail(w, invalid("multipart body: %v", err))
		return
	}
	done, err := s.startJob()
	if err != nil {
		fail(w, err)
		return
	}
	s.stream(ctx, cancel, w, req, up, done)
}

func (s *server) receive(parts *multipart.Reader, up *upload) error {
	for {
		part, err := parts.NextPart()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return invalid("multipart body: %v", err)
		}
		switch part.FormName() {
		case "bundle":
			if up.bundle != nil {
				return invalid("two bundles")
			}
			if up.bundle, err = os.CreateTemp(s.jobs, "bundle-"); err != nil {
				return fmt.Errorf("bundle: %w", err)
			}
			n, err := io.Copy(up.bundle, io.LimitReader(part, maxBundle+1))
			if err != nil || n > maxBundle {
				return invalid("bundle upload")
			}
			if _, err := up.bundle.Seek(0, io.SeekStart); err != nil {
				return fmt.Errorf("bundle: %w", err)
			}
		case "patch":
			up.patch, err = io.ReadAll(io.LimitReader(part, domain.MaxPatchBytes+1))
			if err != nil || len(up.patch) > domain.MaxPatchBytes {
				return invalid("patch upload")
			}
		default:
			return invalid("unknown part")
		}
	}
}

// stream runs the job and answers with NDJSON, the result last.
func (s *server) stream(ctx context.Context, cancel context.CancelCauseFunc, w http.ResponseWriter, req JobRequest, up upload, done func()) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	send := func(line StreamLine) {
		// A reader that stops reading must not stall the job for ever.
		err := rc.SetWriteDeadline(time.Now().Add(writeLimit))
		if err == nil {
			err = enc.Encode(line)
		}
		if err == nil {
			err = rc.Flush()
		}
		if err != nil {
			cancel(fmt.Errorf("client is gone: %w", err))
		}
	}
	res := func() JobResult {
		defer done() // before the result: the caller may sign in next
		return s.execute(ctx, req, up, func(e domain.Event) { send(StreamLine{Event: &e}) })
	}()
	send(StreamLine{Result: &res})
}

func (s *server) execute(ctx context.Context, req JobRequest, up upload, event func(domain.Event)) JobResult {
	ctx, stop := context.WithTimeoutCause(ctx, time.Duration(req.TimeoutSeconds)*time.Second, errTimeout)
	defer stop()
	j := &job{req: req, event: event, redact: redact.New()}

	var bundle io.Reader
	if up.bundle != nil {
		bundle = up.bundle
	}
	home, remove, err := s.tempHome()
	if err != nil {
		return j.finish(err)
	}
	defer remove()
	j.home, j.bundle = home, up.bundle
	if s.cgroup != "" {
		group, release, err := jobCgroup(s.cgroup)
		if err != nil {
			log.Printf("warning: runner: job %s: no cgroup of its own: %v", req.ID, err)
		} else {
			j.cgroup = group
			defer release()
		}
	}
	dir, err := workspace.PrepareJob(ctx, s.jobs, bundle, req.BaseSHA, up.patch)
	if err == nil {
		j.dir = dir
		if req.Kind == kindVerify {
			err = s.runVerify(ctx, j)
		} else {
			err = s.runAgent(ctx, j)
		}
		if closeErr := dir.Close(); closeErr != nil {
			log.Printf("runner: job %s: %v", req.ID, closeErr)
		}
	}
	res := j.finish(err)
	if ctx.Err() != nil {
		res.TimedOut = errors.Is(context.Cause(ctx), errTimeout)
		res.Canceled = !res.TimedOut
		res.Patch = nil
		if res.ExitCode == 0 {
			res.ExitCode = exitFailed
		}
	}
	return res
}
