package runner

// The installer role installs agent CLIs from the pinned recipes into a
// directory that only its own user can write. It runs no program at all: it
// downloads, verifies, unpacks and renames. A client can name a CLI and
// nothing else.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/redantworks/antline/internal/agentcli"
	"github.com/redantworks/antline/internal/domain"
)

const (
	installLimit     = 20 * time.Minute
	downloadAttempts = 3
	downloadBackoff  = 2 * time.Second
	maxUnpacked      = 2 << 30
	maxEntries       = 1000
	maxLogLines      = 100
	stagingPrefix    = ".staging-"
)

// InstallState is where the latest install of one CLI stands.
type InstallState string

const (
	InstallIdle    InstallState = "idle" // none since the installer started
	InstallRunning InstallState = "running"
	InstallDone    InstallState = "done"
	InstallFailed  InstallState = "failed"
)

// Install describes one recipe and its latest run.
type Install struct {
	Name         domain.CLIName `json:"name"`
	Version      string         `json:"version"`
	Source       string         `json:"source"`   // vendor documentation
	Download     string         `json:"download"` // the exact artifact
	Verification string         `json:"verification"`
	Manual       string         `json:"manual"`
	Supported    bool           `json:"supported"` // a recipe for this platform
	Installed    string         `json:"installed"` // managed version, "" = none
	State        InstallState   `json:"state"`
	Log          []string       `json:"log"`
	Error        string         `json:"error"`
}

type Installs struct {
	Isolated bool      `json:"isolated"` // false in development
	CLIs     []Install `json:"clis"`
}

// InstallerClient talks to the installer service.
type InstallerClient interface {
	Installs(ctx context.Context) (Installs, error)
	Install(ctx context.Context, name domain.CLIName) (Install, error) // starts one
}

// NewInstallerClient talks to the installer on socketPath.
func NewInstallerClient(socketPath string) InstallerClient {
	return &client{backoff: 200 * time.Millisecond, http: NewClient(socketPath).(*client).http}
}

func (c *client) Installs(ctx context.Context) (Installs, error) {
	var out Installs
	err := c.call(ctx, writeLimit, http.MethodGet, "/installs", nil, &out)
	return out, err
}

func (c *client) Install(ctx context.Context, name domain.CLIName) (Install, error) {
	var out Install
	err := c.call(ctx, writeLimit, http.MethodPost, "/installs/"+url.PathEscape(string(name)), nil, &out)
	return out, err
}

type installRun struct {
	state InstallState
	log   []string
	err   string
}

type installer struct {
	dir     string
	arch    string // "" = this platform has no recipes
	recipes map[domain.CLIName]recipe
	http    *http.Client
	backoff time.Duration

	mu   sync.Mutex
	runs map[domain.CLIName]*installRun
	wg   sync.WaitGroup
}

func newInstaller(dir string) *installer {
	arch := runtime.GOARCH
	if runtime.GOOS != "linux" {
		arch = ""
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second
	transport.DisableCompression = true // the digest is of the bytes as published
	return &installer{
		dir: dir, arch: arch, recipes: recipes, backoff: downloadBackoff,
		http: &http.Client{Transport: transport},
		runs: map[domain.CLIName]*installRun{},
	}
}

// prepare checks the CLI directory and drops what a crash left behind. In
// production only this user may be able to write it.
func (i *installer) prepare(isolated bool) error {
	if os.Getuid() == 0 {
		return errors.New("the installer must not run as root")
	}
	if !filepath.IsAbs(i.dir) {
		return fmt.Errorf("CLI directory %q is not absolute", i.dir)
	}
	bin := filepath.Join(i.dir, "bin")
	if err := os.MkdirAll(i.dir, 0o755); err != nil {
		return fmt.Errorf("CLI directory: %w", err)
	}
	switch err := os.Mkdir(bin, 0o755); {
	case err == nil:
		if err := os.Chmod(bin, 0o755); err != nil { // whatever the umask was
			return fmt.Errorf("CLI directory: %w", err)
		}
	case !errors.Is(err, fs.ErrExist):
		return fmt.Errorf("CLI directory: %w", err)
	}
	for _, dir := range []string{i.dir, bin} {
		info, err := os.Lstat(dir)
		if err != nil {
			return fmt.Errorf("CLI directory: %w", err)
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if isolated && (!ok || !info.IsDir() || int(st.Uid) != os.Getuid() || info.Mode().Perm()&0o022 != 0) {
			return fmt.Errorf("%s must be a directory that only the installer can write (mode 0755)", dir)
		}
	}
	left, err := filepath.Glob(filepath.Join(i.dir, stagingPrefix+"*"))
	if err != nil {
		return err
	}
	for _, p := range left {
		if err := os.RemoveAll(p); err != nil {
			return fmt.Errorf("clear staging: %w", err)
		}
	}
	return nil
}

// installed is the version bin/<name> points to.
func (i *installer) installed(name domain.CLIName) string {
	target, err := os.Readlink(filepath.Join(i.dir, "bin", string(name)))
	if err != nil {
		return ""
	}
	// ../<name>/<version>+<random>/...
	parts := strings.Split(target, "/")
	if len(parts) < 3 {
		return ""
	}
	version, _, _ := strings.Cut(parts[2], "+")
	return version
}

func (i *installer) info(name domain.CLIName) Install {
	r := i.recipes[name]
	a, ok := r.artifacts[i.arch]
	v := Install{
		Name: name, Version: r.version, Source: r.source, Download: a.url, Verification: r.verification,
		Manual: r.manual, Supported: ok, Installed: i.installed(name), State: InstallIdle, Log: []string{},
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if run := i.runs[name]; run != nil {
		v.State, v.Error, v.Log = run.state, run.err, slices.Clone(run.log)
	}
	return v
}

func (s *server) getInstalls(w http.ResponseWriter, _ *http.Request) {
	out := Installs{Isolated: s.isolated, CLIs: []Install{}}
	for _, name := range agentcli.Names {
		if _, ok := s.installer.recipes[name]; ok {
			out.CLIs = append(out.CLIs, s.installer.info(name))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// postInstall reads nothing but the name in the path.
func (s *server) postInstall(w http.ResponseWriter, r *http.Request) {
	name := domain.CLIName(r.PathValue("name"))
	if err := s.installer.start(s.ctx, name); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, s.installer.info(name))
}

// start runs one install in the background, one at a time per CLI.
func (i *installer) start(ctx context.Context, name domain.CLIName) error {
	r, ok := i.recipes[name]
	if !ok {
		return fmt.Errorf("CLI %q: %w", name, domain.ErrNotFound)
	}
	a, ok := r.artifacts[i.arch]
	if !ok {
		return invalid("no recipe for this platform; install %s by hand", name)
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if run := i.runs[name]; run != nil && run.state == InstallRunning {
		return fmt.Errorf("%s is being installed: %w", name, domain.ErrConflict)
	}
	run := &installRun{state: InstallRunning}
	i.runs[name] = run
	logf := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		log.Printf("installer: %s: %s", name, line)
		i.mu.Lock()
		defer i.mu.Unlock()
		if len(run.log) < maxLogLines {
			run.log = append(run.log, line)
		}
	}
	i.wg.Go(func() {
		ctx, cancel := context.WithTimeout(ctx, installLimit)
		defer cancel()
		err := i.install(ctx, name, r, a, logf)
		if err != nil {
			logf("failed: %v", err)
		}
		i.mu.Lock()
		defer i.mu.Unlock()
		run.state = InstallDone
		if err != nil {
			run.state, run.err = InstallFailed, err.Error()
		}
	})
	return nil
}

// install builds the new version aside and switches bin/<name> to it with one
// rename, so that a failure leaves the old version in use.
func (i *installer) install(ctx context.Context, name domain.CLIName, r recipe, a artifact, logf func(string, ...any)) (err error) {
	staging, err := os.MkdirTemp(i.dir, stagingPrefix+"*")
	if err != nil {
		return fmt.Errorf("staging: %w", err)
	}
	defer func() {
		if rm := os.RemoveAll(staging); rm != nil {
			log.Printf("installer: %v", rm) // swept at the next start
		}
	}()
	logf("downloading %s %s from %s", name, r.version, a.url)
	file := filepath.Join(staging, "artifact")
	if err := i.download(ctx, r, a, file, logf); err != nil {
		return err
	}
	logf("verified %d bytes, %s", a.size, a.hash)
	tree := filepath.Join(staging, "tree")
	if err := os.Mkdir(tree, 0o700); err != nil {
		return err
	}
	if r.archive {
		logf("unpacking")
		if err := unpack(ctx, file, tree, r.member, r.bin); err != nil {
			return fmt.Errorf("unpack: %w", err)
		}
	} else if err := os.Rename(file, filepath.Join(tree, r.bin)); err != nil {
		return err
	}
	bin := filepath.Join(tree, r.bin)
	if info, err := os.Lstat(bin); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("the artifact does not hold the program %s", r.bin)
	}
	if err := os.Chmod(bin, 0o755); err != nil {
		return err
	}
	if err := openDirs(tree); err != nil {
		return err
	}
	return i.activate(name, r, staging, tree, logf)
}

func (i *installer) activate(name domain.CLIName, r recipe, staging, tree string, logf func(string, ...any)) error {
	versions := filepath.Join(i.dir, string(name))
	if err := os.MkdirAll(versions, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(versions, 0o755); err != nil { // whatever the umask was
		return err
	}
	version := r.version + "+" + rand.Text()[:8]
	if err := os.Rename(tree, filepath.Join(versions, version)); err != nil {
		return err
	}
	// A job may still be running the version in use, so it stays until the next
	// install.
	var previous string
	if was, err := os.Readlink(filepath.Join(i.dir, "bin", string(name))); err == nil {
		if parts := strings.Split(was, "/"); len(parts) >= 3 {
			previous = parts[2]
		}
	}
	link := filepath.Join(staging, "link")
	err := os.Symlink(filepath.Join("..", string(name), version, r.bin), link)
	if err == nil {
		err = os.Rename(link, filepath.Join(i.dir, "bin", string(name)))
	}
	if err != nil {
		return errors.Join(err, os.RemoveAll(filepath.Join(versions, version)))
	}
	logf("installed %s %s", name, r.version)
	old, err := os.ReadDir(versions)
	if err != nil {
		log.Printf("installer: %v", err)
		return nil
	}
	for _, e := range old {
		if e.Name() != version && e.Name() != previous {
			if err := os.RemoveAll(filepath.Join(versions, e.Name())); err != nil {
				log.Printf("installer: remove old version: %v", err)
			}
		}
	}
	return nil
}

// errTransient marks a download failure worth retrying.
var errTransient = errors.New("download failed")

func (i *installer) download(ctx context.Context, r recipe, a artifact, file string, logf func(string, ...any)) error {
	delay := i.backoff
	for attempt := 1; ; attempt++ {
		err := i.fetch(ctx, r, a, file, logf)
		if err == nil || !errors.Is(err, errTransient) || attempt == downloadAttempts {
			return err
		}
		logf("%v; retrying", err)
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(delay):
		}
		delay *= 2
	}
}

func (i *installer) fetch(ctx context.Context, r recipe, a artifact, file string, logf func(string, ...any)) error {
	sum, want, err := digest(a.hash)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url, nil)
	if err != nil {
		return err
	}
	client := *i.http
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		allowed := next.URL.Host == req.URL.Host || slices.Contains(r.redirects, next.URL.Host)
		if next.URL.Scheme != "https" || !allowed || len(via) > 5 {
			return fmt.Errorf("redirect to %s://%s is not allowed", next.URL.Scheme, next.URL.Host)
		}
		return nil
	}
	if req.URL.Scheme != "https" {
		return fmt.Errorf("%s is not https", a.url)
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", errTransient, err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests:
		return fmt.Errorf("%w: %s", errTransient, res.Status)
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("download failed: %s", res.Status)
	case res.ContentLength >= 0 && res.ContentLength != a.size:
		return fmt.Errorf("size is %d, want %d", res.ContentLength, a.size)
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(io.MultiWriter(f, sum, &progress{total: a.size, logf: logf}), io.LimitReader(res.Body, a.size+1))
	synced := f.Sync()
	if closed := errors.Join(synced, f.Close()); closed != nil {
		return closed
	}
	switch got := hex.EncodeToString(sum.Sum(nil)); {
	case err != nil:
		return fmt.Errorf("%w: %w", errTransient, err)
	case n < a.size:
		return fmt.Errorf("%w: got %d of %d bytes", errTransient, n, a.size)
	case n > a.size:
		return fmt.Errorf("download is larger than %d bytes", a.size)
	case got != want:
		return fmt.Errorf("checksum mismatch: got %s, want %s", got, want)
	}
	return nil
}

func digest(pinned string) (hash.Hash, string, error) {
	switch kind, sum, _ := strings.Cut(pinned, ":"); kind {
	case "sha256":
		return sha256.New(), sum, nil
	case "sha512":
		return sha512.New(), sum, nil
	}
	return nil, "", fmt.Errorf("unknown digest %q", pinned)
}

// progress logs every quarter of a download.
type progress struct {
	done, total int64
	quarter     int64
	logf        func(string, ...any)
}

func (p *progress) Write(b []byte) (int, error) {
	p.done += int64(len(b))
	if q := p.done * 4 / max(p.total, 1); q > p.quarter && q <= 4 {
		p.quarter = q
		p.logf("downloaded %d%%", q*25)
	}
	return len(b), nil
}

// unpack writes the files of a tar.gz into dir: all of them, or only member as
// bin. Links and special files are refused.
func unpack(ctx context.Context, archive, dir, member, bin string) (err error) {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	tr := tar.NewReader(gz)
	var total int64
	for entries := 0; ; entries++ {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		name := path.Clean(h.Name)
		total += h.Size
		if entries >= maxEntries || h.Size < 0 || total > maxUnpacked {
			return errors.New("archive is too large")
		}
		if !filepath.IsLocal(name) {
			return fmt.Errorf("unsafe path %q", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeXGlobalHeader:
		case tar.TypeDir:
			if member == "" {
				if err := root.MkdirAll(name, 0o755); err != nil {
					return err
				}
			}
		case tar.TypeReg:
			if member != "" {
				if name != member {
					continue
				}
				name = bin
			}
			if err := root.MkdirAll(path.Dir(name), 0o755); err != nil {
				return err
			}
			if err := writeEntry(root, name, h.FileInfo().Mode(), tr); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%q is not a regular file", h.Name)
		}
	}
}

func writeEntry(root *os.Root, name string, from fs.FileMode, r io.Reader) (err error) {
	mode := fs.FileMode(0o644)
	if from&0o111 != 0 {
		mode = 0o755
	}
	out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	if _, err := io.Copy(out, r); err != nil {
		return err
	}
	return errors.Join(out.Chmod(mode), out.Sync())
}

// openDirs lets the runners read and enter every directory, whatever the umask.
func openDirs(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		return os.Chmod(p, 0o755)
	})
}
