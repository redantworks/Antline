package orchestrator

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/redantworks/antline/internal/pkg/redact"
	"github.com/redantworks/antline/internal/runner"
	"github.com/redantworks/antline/internal/workspace"
)

// Given a repository that already holds sample credentials, when the agent's
// patch is checked with the real redactor and git, then only a secret that the
// old contents of the changed files do not hold stops the push.
func TestPatchSecretScan(t *testing.T) {
	// Assembled here so that secret scanners ignore this file.
	url := func(password string) string { return "postgres://app:" + password + "@db/x" }
	token := func(c string) string { return "ghp_" + strings.Repeat(c, 30) }
	key := func(body string) string {
		return "-----BEGIN RSA " + "PRIVATE KEY-----\nProc-Type: 4,ENCRYPTED\n\n" + body +
			"\n-----END RSA " + "PRIVATE KEY-----\n"
	}
	write := func(name, content string) func(string) error {
		return func(dir string) error { return os.WriteFile(dir+"/"+name, []byte(content), 0o600) }
	}
	base := map[string]string{
		"db_test.go": "dsn := \"" + url("fixture") + "\"\n",
		"env.sample": "TOKEN=" + token("a") + "\n",
		"key.pem":    key("b2xkZml4dHVyZQ=="),
	}
	for _, c := range []struct {
		name   string
		change []func(string) error
		pushed bool
	}{
		{"line with a fixture is edited", []func(string) error{
			write("db_test.go", "dsn := \""+url("fixture")+"\" // edited\n")}, true},
		{"new secret", []func(string) error{write("new.go", url("hunter2")+"\n")}, false},
		{"password of a fixture changed", []func(string) error{write("db_test.go", url("real")+"\n")}, false},
		{"secret copied from an untouched file", []func(string) error{write("new.go", url("fixture")+"\n")}, false},
		{"secret moved, its file edited too", []func(string) error{
			write("db_test.go", "// moved\n"), write("new.go", url("fixture")+"\n")}, true},
		{"new known token", []func(string) error{write("env.sample", "TOKEN="+token("z")+"\n")}, false},
		{"token copied from an untouched file", []func(string) error{write("new.go", token("a")+"\n")}, false},
		{"token copied from a touched file", []func(string) error{
			write("env.sample", "TOKEN="+token("a")+"\n# more\n"), write("new.go", token("a")+"\n")}, true},
		{"token as a new file name", []func(string) error{write(token("z"), "x\n")}, false},
		{"token as a renamed file name", []func(string) error{
			func(dir string) error { return os.Rename(dir+"/db_test.go", dir+"/"+token("z")) }}, false},
		{"token as a symlink target", []func(string) error{
			func(dir string) error { return os.Symlink(token("z"), dir+"/link") }}, false},
		{"encrypted key replaced", []func(string) error{write("key.pem", key("bmV3c2VjcmV0"))}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			git := func(args ...string) []byte {
				t.Helper()
				cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
				cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("git %v: %v", args, err)
				}
				return out
			}
			git("init", "-q", "-b", "main")
			w := newWorld(t)
			for name, content := range base {
				w.ok(write(name, content)(dir))
			}
			git("add", "-A")
			git("commit", "-q", "-m", "base")
			sha := strings.TrimSpace(string(git("rev-parse", "HEAD")))
			bundle := git("bundle", "create", "--quiet", "-", "main")
			for _, change := range c.change {
				w.ok(change(dir))
			}
			git("add", "-A")
			patch := git("diff", "--cached", "--binary", "--full-index")

			w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
			w.steps("plan")
			w.mirrors.sha, w.mirrors.bundle = sha, bundle
			w.svc.Redact = redact.New()
			w.svc.validatePatch, w.svc.patchLeaks = workspace.ValidatePatch, workspace.PatchLeaks
			w.agents.run = func(runner.JobRequest) (runner.JobResult, error) {
				return runner.JobResult{Patch: patch}, nil
			}
			_, _ = w.step()
			if c.pushed {
				w.want("issue", "review", "")
			} else {
				w.want("issue", "needs_human", "the patch contains a secret")
			}
			if got := len(w.mirrors.commits) == 1; got != c.pushed {
				t.Fatalf("pushed = %v, want %v", got, c.pushed)
			}
		})
	}
}
