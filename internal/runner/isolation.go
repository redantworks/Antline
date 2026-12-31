package runner

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Jobs run as the runner's own user. Isolation from them is on only when
// systemd hands over the socket (socket activation): its directory belongs to
// root, so a job can neither replace the socket nor connect to it.

const (
	listenFD = 3
	wOK      = 2 // access(2) W_OK
)

// inherited returns the socket systemd passed in, or nil when there is none.
// protected rejects a socket directory the runner itself could change.
func inherited(getenv func(string) string, fd uintptr, socket string, protected func(string) error) (net.Listener, error) {
	if getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) || getenv("LISTEN_FDS") != "1" {
		return nil, nil
	}
	f := os.NewFile(fd, "listen")
	// FileListener duplicates with close-on-exec; the original is closed so
	// that no job inherits the listening socket.
	ln, err := net.FileListener(f)
	if err := errors.Join(err, f.Close()); err != nil {
		return nil, fmt.Errorf("inherited socket: %w", err)
	}
	if ln.Addr().Network() != "unix" || ln.Addr().String() != socket {
		return nil, errors.Join(fmt.Errorf("inherited socket is %s, want %s", ln.Addr(), socket), ln.Close())
	}
	if err := protected(filepath.Dir(socket)); err != nil {
		return nil, errors.Join(err, ln.Close())
	}
	return ln, nil
}

// protectedDir fails if this process owns or can write dir.
func protectedDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("socket directory: %w", err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) == os.Getuid() || syscall.Access(dir, wOK) == nil {
		return fmt.Errorf("socket directory %s can be changed by jobs (want root-owned, mode 0750)", dir)
	}
	return nil
}

// SocketIsolated reports, for a client of the runner, whether the socket is
// protected from the runner's jobs: a root-owned directory that others cannot
// write, used by a client that is not root itself.
func SocketIsolated(socket string) bool {
	info, err := os.Stat(filepath.Dir(socket))
	if err != nil {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0 && info.Mode().Perm()&0o022 == 0 && os.Getuid() != 0
}

// peerListener drops connections from user deny, which is what a job would be.
type peerListener struct {
	net.Listener
	deny int
}

func (l peerListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		uid, err := peerUID(conn)
		if err == nil && uid != l.deny {
			return conn, nil
		}
		log.Printf("runner: rejected a connection from uid %d: %v", uid, errors.Join(err, conn.Close()))
	}
}

func peerUID(conn net.Conn) (int, error) {
	unix, ok := conn.(*net.UnixConn)
	if !ok {
		return -1, errors.New("not a unix connection")
	}
	raw, err := unix.SyscallConn()
	if err != nil {
		return -1, err
	}
	var cred *syscall.Ucred
	var credErr error
	err = raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	if err := errors.Join(err, credErr); err != nil {
		return -1, err
	}
	return int(cred.Uid), nil
}

// writable reports whether this user could replace what path names: it can
// write, or owns (and so can chmod), the file or a directory above it. Links
// are followed, and the link's own directories count too.
func writable(path string) bool {
	paths := []string{path}
	if real, err := filepath.EvalSymlinks(path); err == nil && real != path {
		paths = append(paths, real)
	}
	for _, p := range paths {
		for ; ; p = filepath.Dir(p) {
			info, err := os.Stat(p)
			if err != nil {
				return true // missing: a job may be able to create it
			}
			st, ok := info.Sys().(*syscall.Stat_t)
			sticky := info.IsDir() && info.Mode()&os.ModeSticky != 0
			if !ok || int(st.Uid) == os.Getuid() || (!sticky && syscall.Access(p, wOK) == nil) {
				return true
			}
			if p == filepath.Dir(p) {
				break
			}
		}
	}
	return false
}

// trustedPath keeps the PATH entries jobs cannot put a program into.
func trustedPath(path string) string {
	var keep []string
	for _, dir := range filepath.SplitList(path) {
		if filepath.IsAbs(dir) && !writable(dir) {
			keep = append(keep, dir)
		} else {
			log.Printf("runner: ignoring PATH entry %q: jobs can write it", dir)
		}
	}
	return strings.Join(keep, string(os.PathListSeparator))
}

// isolate turns on everything that relies on jobs being unable to reach the
// socket.
func (s *server) isolate() error {
	s.isolated = true
	// Not dumpable: jobs of the same user cannot ptrace this process, read its
	// memory, or take its descriptors.
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0); errno != 0 {
		return fmt.Errorf("make runner undumpable: %w", errno)
	}
	if err := os.Setenv("PATH", trustedPath(os.Getenv("PATH"))); err != nil {
		return err
	}
	s.cgroup = serviceCgroup()
	if s.cgroup == "" {
		log.Print("warning: runner is not in a service cgroup; escaped job processes are not killed")
	}
	return nil
}
