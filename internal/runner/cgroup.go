package runner

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// A process can leave its process group (setsid), but not its cgroup. Each job
// gets a child cgroup of the service (Delegate=yes) that is killed with it. A
// job could move itself to a sibling of that child, never out of the service:
// sweep kills whatever is left in the service whenever the runner is idle.

// serviceCgroup is the directory of the runner's own unit, or "" outside one.
func serviceCgroup() string {
	raw, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return ""
	}
	path, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "0::")
	if !ok || !strings.HasSuffix(path, ".service") || !strings.Contains(path, "antline-runner") {
		return ""
	}
	return filepath.Join("/sys/fs/cgroup", path)
}

// jobCgroup creates a child of parent. release kills everything in it.
func jobCgroup(parent string) (dir *os.File, release func(), err error) {
	path, err := os.MkdirTemp(parent, "job-")
	if err != nil {
		return nil, nil, err
	}
	dir, err = os.Open(path)
	if err != nil {
		return nil, nil, errors.Join(err, os.Remove(path))
	}
	return dir, func() {
		err := errors.Join(os.WriteFile(filepath.Join(path, "cgroup.kill"), []byte("1"), 0o200), dir.Close())
		// The kernel removes processes a moment after the kill.
		rmErr := os.Remove(path)
		for i := 0; rmErr != nil && i < 100; i++ {
			time.Sleep(10 * time.Millisecond)
			rmErr = os.Remove(path)
		}
		if err := errors.Join(err, rmErr); err != nil {
			log.Printf("runner: job cgroup: %v", err)
		}
	}, nil
}

// sweep kills every process of the cgroup tree at dir except this one. It
// reports whether none was left.
func sweep(dir string) bool {
	for range 5 {
		killed := 0
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.Name() != "cgroup.procs" {
				return nil // a child cgroup may vanish while walking
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				return nil
			}
			for _, field := range strings.Fields(string(raw)) {
				pid, err := strconv.Atoi(field)
				if err == nil && pid > 1 && pid != os.Getpid() && syscall.Kill(pid, syscall.SIGKILL) == nil {
					killed++
				}
			}
			return nil
		})
		if err != nil {
			log.Printf("runner: sweep: %v", err)
		}
		if killed == 0 {
			return err == nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}
