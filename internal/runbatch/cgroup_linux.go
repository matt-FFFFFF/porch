// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build linux

package runbatch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"golang.org/x/sys/unix"
)

// Linux tracks each command in its own cgroup (v2) when porch can create one. A process can't leave
// its cgroup without privileges, so every process a command starts, including one that starts its
// own session, is signalled and waited for. The cgroups are created under porch's own cgroup, in
// porch-<pid>/cmd-<n>, which needs write access to porch's cgroup (a delegated cgroup, as systemd
// gives a user service or a scope with Delegate=yes, or root). When there is none, which is common
// in containers, commands are tracked by their process group (see procalive_linux.go).

// cgroupRoot is where the cgroup v2 hierarchy is mounted. Tests point it elsewhere.
var cgroupRoot = "/sys/fs/cgroup" //nolint:gochecknoglobals

// cgroups finds, once per porch process, the cgroup that command cgroups are created in.
// Tests replace it to start again.
var cgroups = &cgroupSupport{} //nolint:gochecknoglobals

// maxCgroupSignalRounds bounds how often a cgroup's process list is read again to reach processes
// forked while it was being signalled.
const maxCgroupSignalRounds = 5

var (
	errNotCgroup2       = errors.New("no cgroup v2 hierarchy is mounted")
	errNoUnifiedCgroup  = errors.New("porch's cgroup v2 path is unknown")
	errNoPopulatedField = errors.New("cgroup.events has no populated field")
)

type cgroupSupport struct {
	once     sync.Once
	parent   string // the directory command cgroups are created in; empty when cgroups are not available
	disabled atomic.Bool
	seq      atomic.Uint64
	// parentMu makes removing the parent (write) wait for a command cgroup being created in it
	// (read), so a run ending can't remove the parent from under another run's new command.
	parentMu sync.RWMutex
}

// parentDir returns the directory to create command cgroups in, or "" when there is none.
func (s *cgroupSupport) parentDir(ctx context.Context) string {
	s.once.Do(func() {
		parent, err := findCgroupParent()
		if err != nil {
			ctxlog.Logger(ctx).Debug("cgroups not available, tracking commands by process group", "reason", err)

			return
		}

		// finishProcTrees reads parent without going through once.
		s.parentMu.Lock()
		s.parent = parent
		s.parentMu.Unlock()
	})

	if s.disabled.Load() {
		return ""
	}

	return s.parent
}

// findCgroupParent checks that porch can create cgroups under its own, and creates porch-<pid> there.
func findCgroupParent() (string, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(cgroupRoot, &st); err != nil {
		return "", fmt.Errorf("%s: %w", cgroupRoot, err)
	}

	if uint64(st.Type) != unix.CGROUP2_SUPER_MAGIC {
		return "", errNotCgroup2
	}

	b, err := os.ReadFile(filepath.Join(procRoot, "self", "cgroup"))
	if err != nil {
		return "", fmt.Errorf("reading porch's cgroup: %w", err)
	}

	own := ""

	for line := range strings.SplitSeq(string(b), "\n") {
		if rel, ok := strings.CutPrefix(line, "0::"); ok {
			own = filepath.Join(cgroupRoot, rel)

			break
		}
	}

	if own == "" {
		return "", errNoUnifiedCgroup
	}

	// Moving a process into a child cgroup needs write access to the common ancestor's cgroup.procs.
	if err := unix.Access(filepath.Join(own, "cgroup.procs"), unix.W_OK); err != nil {
		return "", fmt.Errorf("porch's cgroup %s is not writable: %w", own, err)
	}

	parent := filepath.Join(own, "porch-"+strconv.Itoa(os.Getpid()))
	if err := mkdirCgroup(parent); err != nil {
		return "", err
	}

	return parent, nil
}

func mkdirCgroup(dir string) error {
	if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) { //nolint:mnd
		return fmt.Errorf("creating cgroup: %w", err)
	}

	return nil
}

// disableTracking stops porch putting commands in cgroups, after the kernel refused to start a
// process in one (for example, clone3 blocked by a seccomp profile).
func disableTracking(ctx context.Context, err error) {
	if cgroups.disabled.CompareAndSwap(false, true) {
		ctxlog.Logger(ctx).Debug("cgroups not usable, tracking commands by process group", "reason", err)
	}
}

// finishProcTrees removes porch's own cgroup directory once its command cgroups are gone.
// It fails, harmlessly, while another run in the process has command cgroups in it.
func finishProcTrees() {
	s := cgroups

	s.parentMu.Lock()
	defer s.parentMu.Unlock()

	if s.parent != "" {
		_ = unix.Rmdir(s.parent)
	}
}

// cgroup is the cgroup of one command.
type cgroup struct {
	dir string
	fd  int // open until the process has started in it; -1 after
}

// newCgroup creates a cgroup for a command, or returns nil when cgroups are not available.
func newCgroup(ctx context.Context) *cgroup {
	parent := cgroups.parentDir(ctx)
	if parent == "" {
		return nil
	}

	logger := ctxlog.Logger(ctx)

	// The parent is removed when a run ends; a later run in the same process creates it again.
	// Once the command's cgroup exists, the parent can't be removed until it is gone.
	cgroups.parentMu.RLock()
	defer cgroups.parentMu.RUnlock()

	if err := mkdirCgroup(parent); err != nil {
		logger.Debug("could not create a cgroup, tracking the command by process group", "error", err)

		return nil
	}

	dir := filepath.Join(parent, "cmd-"+strconv.FormatUint(cgroups.seq.Add(1), 10)) //nolint:mnd
	if err := os.Mkdir(dir, 0o755); err != nil {                                     //nolint:mnd
		logger.Debug("could not create a cgroup, tracking the command by process group", "error", err)

		return nil
	}

	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		_ = unix.Rmdir(dir)

		logger.Debug("could not open a cgroup, tracking the command by process group", "error", err)

		return nil
	}

	return &cgroup{dir: dir, fd: fd}
}

// configure makes the process start in the cgroup.
func (c *cgroup) configure(a *syscall.SysProcAttr) {
	if c == nil || c.fd < 0 {
		return
	}

	a.UseCgroupFD = true
	a.CgroupFD = c.fd
}

// closeFD closes the descriptor the process was started with.
func (c *cgroup) closeFD() {
	if c == nil || c.fd < 0 {
		return
	}

	_ = unix.Close(c.fd)
	c.fd = -1
}

// remove removes the cgroup, and any cgroups the command created in it. It reports false if
// processes are still in it.
func (c *cgroup) remove() bool {
	if c == nil {
		return true
	}

	c.closeFD()

	dirs, _ := c.dirs()

	// Deepest first: a cgroup with child cgroups can't be removed.
	for _, d := range slices.Backward(dirs) {
		_ = unix.Rmdir(d)
	}

	_, err := os.Stat(c.dir)

	return errors.Is(err, fs.ErrNotExist)
}

// dirs returns the cgroup and the cgroups below it, parents before their children. A command can
// create cgroups in its own and move processes into them; they are still part of its tree.
// Cgroups removed while they are listed are left out.
func (c *cgroup) dirs() ([]string, error) {
	var dirs []string

	err := filepath.WalkDir(c.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path != c.dir && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipDir
			}

			return err
		}

		if d.IsDir() {
			dirs = append(dirs, path)
		}

		return nil
	})
	if err != nil {
		return dirs, fmt.Errorf("listing cgroups: %w", err)
	}

	return dirs, nil
}

// procs returns the processes in the cgroup and the cgroups below it.
func (c *cgroup) procs() ([]int, error) {
	dirs, err := c.dirs()
	if err != nil {
		return nil, err
	}

	var pids []int

	for _, dir := range dirs {
		b, err := os.ReadFile(filepath.Join(dir, "cgroup.procs"))
		if err != nil {
			// A cgroup removed meanwhile, or a threaded cgroup (EOPNOTSUPP), whose processes
			// are listed by its domain ancestor.
			if dir != c.dir && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.EOPNOTSUPP)) {
				continue
			}

			return nil, fmt.Errorf("reading cgroup processes: %w", err)
		}

		for f := range bytes.FieldsSeq(b) {
			if pid, err := strconv.Atoi(string(f)); err == nil {
				pids = append(pids, pid)
			}
		}
	}

	return pids, nil
}

// signal sends sig to every process in the cgroup and the cgroups below it, once each. The list is
// read again to reach processes forked meanwhile. It returns os.ErrProcessDone when the cgroup is empty.
func (c *cgroup) signal(sig syscall.Signal) error {
	sent := make(map[int]struct{})

	for range maxCgroupSignalRounds {
		pids, err := c.procs()
		if err != nil {
			return err
		}

		n := 0

		for _, pid := range pids {
			if _, ok := sent[pid]; ok {
				continue
			}

			sent[pid] = struct{}{}
			n++

			_ = unix.Kill(pid, sig)
		}

		if n == 0 {
			break
		}
	}

	if len(sent) == 0 {
		// Nothing was listed, but only report the tree as gone if the cgroup agrees, so a stop
		// still escalates to SIGKILL otherwise.
		if populated, err := c.populated(); err != nil || populated {
			return nil
		}

		return os.ErrProcessDone
	}

	return nil
}

// kill kills every process in the cgroup and the cgroups below it. cgroup.kill (Linux 5.14+) does it
// atomically, so a process can't escape by forking; on older kernels each process is sent SIGKILL.
func (c *cgroup) kill() error {
	f, err := os.OpenFile(filepath.Join(c.dir, "cgroup.kill"), os.O_WRONLY, 0)
	if err == nil {
		_, err = f.WriteString("1")
		if cerr := f.Close(); err == nil {
			err = cerr
		}

		if err == nil {
			return nil
		}
	}

	if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("killing cgroup: %w", err)
	}

	for range maxCgroupSignalRounds {
		pids, err := c.procs()
		if err != nil {
			return err
		}

		if len(pids) == 0 {
			return nil
		}

		for _, pid := range pids {
			_ = unix.Kill(pid, unix.SIGKILL)
		}
	}

	return nil
}

// populated reports whether a process (not a zombie) is left in the cgroup or a cgroup below it.
func (c *cgroup) populated() (bool, error) {
	b, err := os.ReadFile(filepath.Join(c.dir, "cgroup.events"))
	if err != nil {
		return false, fmt.Errorf("reading cgroup events: %w", err)
	}

	for line := range strings.SplitSeq(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "populated "); ok {
			return v != "0", nil
		}
	}

	return false, errNoPopulatedField
}
