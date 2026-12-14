// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build darwin

package runbatch

import "golang.org/x/sys/unix"

// sZomb is the macOS process state of a zombie (SZOMB in sys/proc.h).
const sZomb = 5

// processExited reports whether pid has exited, even if it has not been reaped yet.
func processExited(pid int) bool {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || kp == nil || int(kp.Proc.P_pid) != pid {
		return true
	}

	return kp.Proc.P_stat == sZomb
}
