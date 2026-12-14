// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build windows

package runbatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"github.com/matt-FFFFFF/porch/internal/ctxlog"
	"golang.org/x/sys/windows"
)

var errNoThreadResumed = errors.New("no thread of the process could be resumed")

// procTree tracks a command's processes on Windows with a Job Object. The process starts suspended,
// is put in the job and then resumed, so every process it starts is in the job too. The job is
// created with KILL_ON_JOB_CLOSE: processes left in it when porch closes it, at the end of the run
// or when porch exits, are stopped. The command also starts in a new console process group, so it
// can be sent Ctrl-Break to stop gracefully.
type procTree struct {
	ps  *os.Process
	job windows.Handle // 0 when the process is not in a job; only the process itself is then stopped
}

// jobBasicAccounting is JOBOBJECT_BASIC_ACCOUNTING_INFORMATION.
type jobBasicAccounting struct {
	TotalUserTime             int64
	TotalKernelTime           int64
	ThisPeriodTotalUserTime   int64
	ThisPeriodTotalKernelTime int64
	TotalPageFaultCount       uint32
	TotalProcesses            uint32
	ActiveProcesses           uint32
	TotalTerminatedProcesses  uint32
}

// newProcTree prepares a tree for a process that is about to start.
func newProcTree(ctx context.Context) *procTree {
	job, err := newJob()
	if err != nil {
		ctxlog.Logger(ctx).Debug("could not create a job object, only the command itself can be stopped", "error", err)

		return &procTree{}
	}

	return &procTree{job: job}
}

// newJob creates a job whose processes are stopped when it is closed.
func newJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, fmt.Errorf("creating job object: %w", err)
	}

	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE

	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job)

		return 0, fmt.Errorf("configuring job object: %w", err)
	}

	return job, nil
}

// sysProcAttr returns the attributes to start the process with.
func (t *procTree) sysProcAttr() *syscall.SysProcAttr {
	flags := uint32(windows.CREATE_NEW_PROCESS_GROUP)
	if t.job != 0 {
		// Suspended until it is in the job, so it can't start a process outside it.
		flags |= windows.CREATE_SUSPENDED
	}

	return &syscall.SysProcAttr{CreationFlags: flags}
}

// dropTracking reports false: starting a process in a job does not fail differently from starting it.
func (t *procTree) dropTracking() bool {
	return false
}

// started puts the suspended process in the job and resumes it. An error means the process could
// not be resumed, and must be killed.
func (t *procTree) started(ctx context.Context, ps *os.Process) error {
	t.ps = ps

	if t.job == 0 {
		return nil
	}

	if err := assignToJob(t.job, ps.Pid); err != nil {
		ctxlog.Logger(ctx).Debug("could not put the command in a job object, only the command itself can be stopped",
			"pid", ps.Pid, "error", err)

		_ = windows.CloseHandle(t.job)
		t.job = 0
	}

	return resumeProcess(ps.Pid)
}

func assignToJob(job windows.Handle, pid int) error {
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("opening process: %w", err)
	}

	defer windows.CloseHandle(h) //nolint:errcheck

	if err := windows.AssignProcessToJobObject(job, h); err != nil {
		return fmt.Errorf("assigning process to job object: %w", err)
	}

	return nil
}

// resumeProcess resumes the threads of a process started suspended.
func resumeProcess(pid int) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return fmt.Errorf("listing threads: %w", err)
	}

	defer windows.CloseHandle(snap) //nolint:errcheck

	resumed := false

	te := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}

	for err = windows.Thread32First(snap, &te); err == nil; err = windows.Thread32Next(snap, &te) {
		if te.OwnerProcessID != uint32(pid) {
			continue
		}

		h, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, te.ThreadID)
		if err != nil {
			continue
		}

		if _, err := windows.ResumeThread(h); err == nil {
			resumed = true
		}

		_ = windows.CloseHandle(h)
	}

	if !resumed {
		return errNoThreadResumed
	}

	return nil
}

// signal sends os.Interrupt as Ctrl-Break to the command's process group; any other signal
// stops the tree. If Ctrl-Break can't be sent (porch has no console), the tree is stopped.
func (t *procTree) signal(sig os.Signal) error {
	if sig == os.Interrupt {
		if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(t.ps.Pid)); err == nil {
			return nil
		}
	}

	return t.kill()
}

// terminate asks the tree to stop (Ctrl-Break).
func (t *procTree) terminate() error {
	if !t.alive() && t.job != 0 {
		return os.ErrProcessDone
	}

	return t.signal(os.Interrupt)
}

// kill stops every process in the tree.
func (t *procTree) kill() error {
	if t.job == 0 {
		return t.ps.Kill() //nolint:wrapcheck
	}

	if !t.alive() {
		return os.ErrProcessDone
	}

	if err := windows.TerminateJobObject(t.job, 1); err != nil {
		return fmt.Errorf("terminating job object: %w", err)
	}

	return nil
}

// alive reports whether a process is left in the tree. Without a job only the command itself is
// known, and it has been waited for when this is called, so it reports false.
func (t *procTree) alive() bool {
	return t.activeProcesses() > 0
}

// activeProcesses returns the number of processes running in the job, or 0 without a job.
func (t *procTree) activeProcesses() uint32 {
	if t.job == 0 {
		return 0
	}

	var info jobBasicAccounting

	if err := windows.QueryInformationJobObject(t.job, windows.JobObjectBasicAccountingInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil); err != nil {
		return 0
	}

	return info.ActiveProcesses
}

// release is called when the command has ended. A job with processes left in it is kept open
// until the run ends (r releases it), so they keep running until then.
func (t *procTree) release(r *procTreeRegistry) {
	if t.job == 0 {
		return
	}

	if t.alive() {
		r.add(t)

		return
	}

	t.finalRelease()
}

// finalRelease closes the job, which stops any process left in it.
func (t *procTree) finalRelease() {
	if t.job == 0 {
		return
	}

	_ = windows.CloseHandle(t.job)
	t.job = 0
}

func disableTracking(context.Context, error) {}

func finishProcTrees() {}

// childStdin returns the stdin to give a command.
func childStdin() (*os.File, func()) {
	return os.Stdin, func() {}
}
