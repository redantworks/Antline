package runner

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redantworks/antline/internal/agentcli"
	"github.com/redantworks/antline/internal/domain"
)

func pinned(url string, body []byte) artifact {
	sum := sha256.Sum256(body)
	return artifact{url, int64(len(body)), "sha256:" + hex.EncodeToString(sum[:])}
}

// fakeInstaller installs claude from a fake download server into a temp dir.
func fakeInstaller(t *testing.T, h http.HandlerFunc) (*installer, string) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	i := newInstaller(dir)
	i.http, i.arch, i.backoff = srv.Client(), "test", time.Millisecond
	if err := i.prepare(true); err != nil {
		t.Fatal(err)
	}
	return i, srv.URL
}

func serveBytes(body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }
}

func use(i *installer, r recipe, a artifact) {
	r.artifacts = map[string]artifact{i.arch: a}
	i.recipes = map[domain.CLIName]recipe{domain.CLIClaude: r}
}

func run(t *testing.T, i *installer) Install {
	t.Helper()
	if err := i.start(context.Background(), domain.CLIClaude); err != nil {
		t.Fatal(err)
	}
	i.wg.Wait()
	return i.info(domain.CLIClaude)
}

var claudeRecipe = recipe{version: "1.0", bin: "claude"}

// files lists everything under dir, links with their target.
func files(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		out = append(out, rel)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func program(t *testing.T, i *installer) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(i.dir, "bin", "claude"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestInstallReplacesOldVersion(t *testing.T) {
	var body atomic.Value
	body.Store([]byte("one"))
	i, url := fakeInstaller(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body.Load().([]byte)) })
	use(i, claudeRecipe, pinned(url, []byte("one")))
	v := run(t, i)
	if v.State != InstallDone || v.Installed != "1.0" || program(t, i) != "one" {
		t.Fatalf("%+v", v)
	}
	info, err := os.Stat(filepath.Join(i.dir, "bin", "claude"))
	if err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("%v %v", info, err)
	}
	body.Store([]byte("two"))
	use(i, recipe{version: "2.0", bin: "claude"}, pinned(url, []byte("two")))
	if v = run(t, i); v.Installed != "2.0" || program(t, i) != "two" {
		t.Fatalf("%+v", v)
	}
	// The version a job may still be running stays for one more install.
	if got := files(t, i.dir); len(got) != 3 {
		t.Fatalf("files = %v", got)
	}
	inUse, err := os.Readlink(filepath.Join(i.dir, "bin", "claude"))
	if err != nil {
		t.Fatal(err)
	}
	if v = run(t, i); v.State != InstallDone { // the same version again
		t.Fatalf("%+v", v)
	}
	if raw, err := os.ReadFile(filepath.Join(i.dir, "bin", inUse)); err != nil || string(raw) != "two" {
		t.Fatalf("the version in use is gone: %v", err)
	}
	if got := files(t, i.dir); len(got) != 3 { // the link, the new and the previous
		t.Fatalf("files = %v", got)
	}
}

func TestFailedDownloadKeepsOldVersion(t *testing.T) {
	good := []byte("the old program")
	for name, tt := range map[string]struct {
		serve    http.HandlerFunc
		want     string
		attempts int32
	}{
		"checksum": {serveBytes([]byte("the new prOgram")), "checksum mismatch", 1},
		"partial": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "15")
			_, _ = w.Write([]byte("the new"))
		}, "download failed", downloadAttempts},
		"short":       {serveBytes([]byte("short")), "size is 5", 1},
		"not found":   {http.NotFound, "404", 1},
		"unavailable": {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }, "503", downloadAttempts},
		"too large": {func(w http.ResponseWriter, _ *http.Request) {
			w.(http.Flusher).Flush() // no Content-Length
			_, _ = w.Write(bytes.Repeat([]byte("x"), 100))
		}, "larger than", 1},
		"foreign redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://evil.example/claude", http.StatusFound)
		}, "not allowed", downloadAttempts},
		"plain redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://"+r.Host+"/claude", http.StatusFound)
		}, "not allowed", downloadAttempts},
	} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			var bad atomic.Bool
			i, url := fakeInstaller(t, func(w http.ResponseWriter, r *http.Request) {
				if !bad.Load() {
					serveBytes(good)(w, r)
					return
				}
				calls.Add(1)
				tt.serve(w, r)
			})
			use(i, claudeRecipe, pinned(url, good))
			run(t, i)
			before := files(t, i.dir)
			bad.Store(true)
			use(i, claudeRecipe, pinned(url, []byte("the new program")))
			v := run(t, i)
			if v.State != InstallFailed || !strings.Contains(v.Error, tt.want) || calls.Load() != tt.attempts {
				t.Errorf("state %s after %d calls: %s", v.State, calls.Load(), v.Error)
			}
			if program(t, i) != string(good) || !slices.Equal(files(t, i.dir), before) {
				t.Errorf("old version changed: %v", files(t, i.dir))
			}
		})
	}
}

func TestDownloadIsRetried(t *testing.T) {
	var calls atomic.Int32
	i, url := fakeInstaller(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(502)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	use(i, claudeRecipe, pinned(url, []byte("ok")))
	if v := run(t, i); v.State != InstallDone || calls.Load() != 2 {
		t.Fatalf("%+v", v)
	}
}

type entry struct {
	name string
	kind byte
	mode int64
}

func tarball(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.kind, Mode: e.mode}
		if e.kind == tar.TypeReg {
			h.Size = int64(len(e.name))
		}
		if e.kind == tar.TypeSymlink {
			h.Linkname = "/etc/passwd"
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if e.kind == tar.TypeReg {
			if _, err := tw.Write([]byte(e.name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestArchives(t *testing.T) {
	whole := recipe{version: "1", bin: "bin/claude", archive: true}
	member := recipe{version: "1", bin: "claude", archive: true, member: "package/bin/cli"}
	for name, tt := range map[string]struct {
		recipe  recipe
		entries []entry
		want    string // "" = installed
	}{
		"whole":      {whole, []entry{{"bin/", tar.TypeDir, 0o700}, {"bin/claude", tar.TypeReg, 0o755}, {"res/data", tar.TypeReg, 0o400}}, ""},
		"member":     {member, []entry{{"package/package.json", tar.TypeReg, 0o644}, {"package/bin/cli", tar.TypeReg, 0o644}}, ""},
		"traversal":  {whole, []entry{{"../evil", tar.TypeReg, 0o755}}, "unsafe path"},
		"absolute":   {whole, []entry{{"/tmp/evil", tar.TypeReg, 0o755}}, "unsafe path"},
		"symlink":    {whole, []entry{{"bin/claude", tar.TypeSymlink, 0o777}}, "not a regular file"},
		"no program": {whole, []entry{{"other", tar.TypeReg, 0o755}}, "does not hold the program"},
	} {
		t.Run(name, func(t *testing.T) {
			body := tarball(t, tt.entries...)
			i, url := fakeInstaller(t, serveBytes(body))
			use(i, tt.recipe, pinned(url, body))
			v := run(t, i)
			if tt.want != "" {
				if v.State != InstallFailed || !strings.Contains(v.Error, tt.want) || len(files(t, i.dir)) != 0 {
					t.Fatalf("%+v %v", v, files(t, i.dir))
				}
				return
			}
			if v.State != InstallDone || program(t, i) == "" {
				t.Fatalf("%+v", v)
			}
			if name == "member" && len(files(t, i.dir)) != 2 {
				t.Errorf("files = %v", files(t, i.dir))
			}
		})
	}
}

func TestOneInstallAtATimeAndOnlyKnownNames(t *testing.T) {
	release := make(chan struct{})
	i, url := fakeInstaller(t, func(w http.ResponseWriter, _ *http.Request) {
		<-release
		_, _ = w.Write([]byte("ok"))
	})
	use(i, claudeRecipe, pinned(url, []byte("ok")))
	ctx := context.Background()
	if err := i.start(ctx, domain.CLIClaude); err != nil {
		t.Fatal(err)
	}
	if err := i.start(ctx, domain.CLIClaude); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("second start: %v", err)
	}
	for _, name := range []domain.CLIName{"evil", "../claude", domain.CLICodex} {
		if err := i.start(ctx, name); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	i.arch = "other"
	if err := i.start(ctx, domain.CLIClaude); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("unsupported platform: %v", err)
	}
	close(release)
	i.wg.Wait()
}

func TestPrepareGuardsTheDirectory(t *testing.T) {
	dir := t.TempDir()
	left := filepath.Join(dir, stagingPrefix+"crash")
	if err := os.Mkdir(left, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := newInstaller(dir).prepare(true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); !errors.Is(err, fs.ErrNotExist) {
		t.Error("staging not cleared")
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := newInstaller(dir).prepare(true); err == nil {
		t.Error("world-writable directory accepted")
	}
	if err := newInstaller("relative").prepare(false); err == nil {
		t.Error("relative directory accepted")
	}
}

// Over the real socket: the client can name a CLI and nothing else.
func TestInstallerService(t *testing.T) {
	dir := t.TempDir()
	run := filepath.Join(dir, "run")
	if err := os.Mkdir(run, 0o750); err != nil {
		t.Fatal(err)
	}
	c := ServerConfig{Role: roleInstall, SocketPath: filepath.Join(run, "s"), CLIDir: filepath.Join(dir, "cli")}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	if err := Serve(ctx, c); err == nil || !strings.Contains(err.Error(), "ANTLINE_ALLOW_INSECURE_INSTALL") {
		t.Fatalf("unisolated installer started: %v", err)
	}
	c.AllowUnisolatedInstall = true
	s := newServer(c)
	srv := httptest.NewTLSServer(serveBytes([]byte("ok")))
	defer srv.Close()
	s.installer.http, s.installer.arch = srv.Client(), "test"
	use(s.installer, claudeRecipe, pinned(srv.URL, []byte("ok")))
	done := make(chan error, 1)
	go func() { done <- s.serve(ctx, c.SocketPath) }()
	client := NewInstallerClient(c.SocketPath)
	var all Installs
	var err error
	for range 100 {
		if all, err = client.Installs(ctx); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil || all.Isolated || len(all.CLIs) != 1 || all.CLIs[0].State != InstallIdle {
		t.Fatalf("%+v %v", all, err)
	}
	if _, err := client.Install(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown name: %v", err)
	}
	if v, err := client.Install(ctx, domain.CLIClaude); err != nil || v.Version != "1.0" {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := NewClient(c.SocketPath).Run(ctx, JobRequest{ID: "a", TimeoutSeconds: 1}, JobFiles{}, nil); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("installer ran a job: %v", err)
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// Jobs must never be able to write what the installer put there: the agent
// runner only keeps the directory on its PATH when it cannot write it.
func TestAgentRunnerDropsWritableCLIDir(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := trustedPath(bin + ":/usr/bin"); got != "/usr/bin" {
		t.Errorf("PATH = %q", got)
	}
}

func TestEveryCLIHasAPinnedRecipe(t *testing.T) {
	for _, name := range agentcli.Names {
		r, ok := recipes[name]
		if !ok || r.version == "" || r.source == "" || r.manual == "" || r.bin == "" || r.verification == "" {
			t.Errorf("%s: incomplete recipe", name)
		}
		for _, arch := range []string{"amd64", "arm64"} {
			a := r.artifacts[arch]
			sum, want, err := digest(a.hash)
			if err != nil || len(want) != hex.EncodedLen(sum.Size()) || a.size <= 0 ||
				!strings.HasPrefix(a.url, "https://") || strings.Contains(a.url, "latest") {
				t.Errorf("%s %s: %s", name, arch, fmt.Sprintf("%+v %v", a, err))
			}
		}
	}
}
