package runner

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/redantworks/antline/internal/agentcli"
	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/workspace"
)

// Nothing a job leaves in HOME may reach a later one. Every job and every CLI
// call gets an empty HOME holding only that CLI's credential files; the
// runner's own HOME is just the store they are copied from and back to.

const maxCredential = 256 << 20 // OpenCode's database also holds its logins

// tempHome creates an empty HOME with its own TMPDIR.
func (s *server) tempHome() (home string, remove func(), err error) {
	if err := os.MkdirAll(s.jobs, 0o700); err != nil {
		return "", nil, fmt.Errorf("job root: %w", err)
	}
	home, err = os.MkdirTemp(s.jobs, "home-")
	if err != nil {
		return "", nil, fmt.Errorf("job home: %w", err)
	}
	remove = func() {
		if err := workspace.RemoveAll(home); err != nil {
			log.Printf("runner: %v", err) // swept at the next start
		}
	}
	if err := os.Mkdir(tmpDir(home), 0o700); err != nil {
		remove()
		return "", nil, fmt.Errorf("job home: %w", err)
	}
	return home, remove, nil
}

func tmpDir(home string) string { return filepath.Join(home, "tmp") }

// readRegular reads a file that is not a link and not oversized.
func readRegular(name string) ([]byte, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxCredential {
		return nil, fmt.Errorf("%s is not a regular file of acceptable size", name)
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxCredential))
}

func writeCredential(name string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(name), "tmp-*") // 0600
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	err = errors.Join(werr, tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), name)
	}
	if err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	return nil
}

// seed copies the CLI's credential files into home and returns what it copied.
func (s *server) seed(home string, name domain.CLIName) (map[string][]byte, error) {
	s.store.Lock()
	defer s.store.Unlock()
	was := map[string][]byte{}
	for _, rel := range agentcli.CredentialFiles(name) {
		data, err := readRegular(filepath.Join(s.home, rel))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			err = writeCredential(filepath.Join(home, rel), data)
		}
		if err != nil {
			return nil, fmt.Errorf("%s credential: %w", name, err)
		}
		was[rel] = data
	}
	return was, nil
}

// keep writes changed credentials back. A login or logout (manage) may create
// and delete them. A job may only refresh a JSON file that nobody else changed
// meanwhile, so that it cannot undo a logout or add state. Antline's own
// *_credential.json never rotates. OpenCode's database is not written back
// either: it cannot be checked or merged without SQLite, so a token OpenCode
// rotates during a job is lost (README, "Agent CLIs").
func (s *server) keep(home string, name domain.CLIName, was map[string][]byte, manage bool) error {
	s.store.Lock()
	defer s.store.Unlock()
	var errs []error
	for _, rel := range agentcli.CredentialFiles(name) {
		old, had := was[rel]
		stored := filepath.Join(s.home, rel)
		data, err := readRegular(filepath.Join(home, rel))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if manage && had {
				if err := os.Remove(stored); err != nil && !errors.Is(err, fs.ErrNotExist) {
					errs = append(errs, err)
				}
			}
			continue
		case err != nil:
			errs = append(errs, err)
			continue
		case had && bytes.Equal(old, data):
			continue
		}
		if !manage {
			now, err := readRegular(stored)
			if !had || err != nil || !bytes.Equal(now, old) || !strings.HasSuffix(rel, ".json") ||
				strings.HasSuffix(rel, "_credential.json") || !json.Valid(data) {
				continue
			}
		}
		errs = append(errs, writeCredential(stored, data))
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("keep %s credential: %w", name, err)
	}
	return nil
}

// secrets are the values of every CLI's credentials found in the homes: a job
// can read all of the store, not just its own CLI's files.
func (s *server) secrets(homes ...string) []string {
	var all []string
	for _, home := range homes {
		for _, name := range agentcli.Names {
			a, err := s.newAdapter(name, agentcli.Options{Home: home})
			if err != nil {
				log.Printf("runner: %s secrets: %v", name, err)
				continue
			}
			all = append(all, a.Secrets()...)
		}
	}
	return all
}

// adapter builds the adapter for one CLI working in home.
func (s *server) adapter(name domain.CLIName, path, home string) (agentcli.Adapter, error) {
	o := agentcli.Options{Path: path, Home: home}
	if !s.isolated {
		o.BinHome = s.home // development: the user's own per-user installs
	} else if path != "" && writable(path) {
		return nil, invalid("CLI path %s can be changed by jobs; install it root-owned", path)
	}
	return s.newAdapter(name, o)
}
