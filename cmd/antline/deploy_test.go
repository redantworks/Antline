package main

import (
	"bytes"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func deployFile(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "deploy", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestWarnsWhenIsolationIsOff(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	warnIsolation(t.TempDir())
	if got := strings.Count(out.String(), "warning: runner isolation is off"); got != 2 {
		t.Errorf("warnings = %d: %s", got, out.String())
	}
}

// The deployment half of runner isolation; only a real systemd can run it.
func TestDeployKeepsJobsAwayFromSocketAndPrograms(t *testing.T) {
	tmpfiles := deployFile(t, "tmpfiles.d/antline.conf")
	for _, role := range []string{"agent", "verify"} {
		if !regexp.MustCompile(`(?m)^d /run/antline/` + role + `\s+0750 root antline `).MatchString(tmpfiles) {
			t.Errorf("%s: socket directory is not root-owned", role)
		}
		if !regexp.MustCompile(`(?m)^d /var/lib/antline-` + role + `\s+0750 root `).MatchString(tmpfiles) {
			t.Errorf("%s: home is not root-owned", role)
		}
		socket := deployFile(t, "systemd/antline-runner-"+role+".socket")
		for _, want := range []string{"ListenStream=/run/antline/" + role + "/runner.sock", "SocketUser=root", "SocketGroup=antline", "SocketMode=0660"} {
			if !strings.Contains(socket, want+"\n") {
				t.Errorf("%s socket lacks %s", role, want)
			}
		}
		unit := deployFile(t, "systemd/antline-runner-"+role+".service")
		if !strings.Contains(unit, "Requires=antline-runner-"+role+".socket") || strings.Contains(unit, "/run/antline") {
			t.Errorf("%s service: must use the socket unit and not write its directory", role)
		}
		env := deployFile(t, "env/runner-"+role+".env.example")
		if regexp.MustCompile(`(?m)^PATH=.*/var/lib/`).MatchString(env) {
			t.Errorf("%s: PATH holds a directory in the runner's home", role)
		}
	}
}

func TestInstallKeepsSecretsOutOfArguments(t *testing.T) {
	script := deployFile(t, "install.sh")
	start := strings.Index(script, "fill_secret() {")
	end := start + strings.Index(script[start:], "\n}\n") + 3
	dir := t.TempDir()
	argv := filepath.Join(dir, "argv")
	const secret = "generated+secret/value0123456789="
	// Every program the function could call logs its arguments first.
	for _, name := range []string{"grep", "sed", "awk", "cat", "mv", "cp", "tee", "install"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		stub := "#!/bin/sh\necho \"$0 $*\" >> " + argv + "\nexec " + path + " \"$@\"\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(stub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "openssl"), []byte("#!/bin/sh\necho '"+secret+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(dir, "env")
	if err := os.WriteFile(env, []byte("A=1\nJWT_SECRET=\nB=a\\b $x\nLAST="), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-euo", "pipefail", "-c", script[start:end]+`fill_secret "$1" JWT_SECRET`, "bash", env)
	cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH")}
	if out, err := cmd.CombinedOutput(); err != nil || strings.Contains(string(out), secret) {
		t.Fatalf("%v %s", err, out)
	}
	got, err := os.ReadFile(env)
	if err != nil || string(got) != "A=1\nJWT_SECRET="+secret+"\nB=a\\b $x\nLAST=\n" {
		t.Errorf("env file: %q %v", got, err)
	}
	logged, err := os.ReadFile(argv)
	if err != nil || strings.Contains(string(logged), secret) {
		t.Errorf("secret in program arguments: %s %v", logged, err)
	}
}

// Only the installer may write installed CLIs, and only the API may reach it.
func TestDeployIsolatesTheInstaller(t *testing.T) {
	tmpfiles := deployFile(t, "tmpfiles.d/antline.conf")
	for _, want := range []string{
		`d /run/antline/install\s+0750 root antline `,
		`d /opt/antline/cli\s+0755 antline-installer antline-installer `,
		`d /opt/antline/cli/bin\s+0755 antline-installer antline-installer `,
	} {
		if !regexp.MustCompile(`(?m)^` + want).MatchString(tmpfiles) {
			t.Errorf("tmpfiles lacks %s", want)
		}
	}
	socket := deployFile(t, "systemd/antline-installer.socket")
	for _, want := range []string{"ListenStream=/run/antline/install/installer.sock", "SocketUser=root", "SocketGroup=antline", "SocketMode=0660"} {
		if !strings.Contains(socket, want+"\n") {
			t.Errorf("installer socket lacks %s", want)
		}
	}
	unit := deployFile(t, "systemd/antline-installer.service")
	for _, want := range []string{
		"User=antline-installer", "Group=antline-installer", "NoNewPrivileges=yes", "ProtectSystem=strict",
		"ReadWritePaths=/opt/antline/cli", "EnvironmentFile=/etc/antline/runner-install.env",
		"SystemCallFilter=@system-service",
	} {
		if !strings.Contains(unit, want+"\n") {
			t.Errorf("installer unit lacks %s", want)
		}
	}
	for _, other := range []string{"api", "worker", "runner-agent", "runner-verify"} {
		if strings.Contains(deployFile(t, "systemd/antline-"+other+".service"), "/opt/antline") {
			t.Errorf("%s may write the CLI directory", other)
		}
	}
	env := deployFile(t, "env/runner-install.env.example")
	if regexp.MustCompile(`(?m)^(DATABASE_URL|ANTLINE_MASTER_KEY|JWT_SECRET|OIDC_|ANTLINE_ALLOW_INSECURE)`).MatchString(env) {
		t.Error("installer environment holds secrets or turns isolation off")
	}
	// The installer writes it, the unit allows it, the agent runner searches it.
	for _, name := range []string{"env/runner-install.env.example", "env/runner-agent.env.example"} {
		if !strings.Contains(deployFile(t, name), "\nANTLINE_CLI_DIR=/opt/antline/cli\n") {
			t.Errorf("%s does not set ANTLINE_CLI_DIR to the unit's ReadWritePaths", name)
		}
	}
}
