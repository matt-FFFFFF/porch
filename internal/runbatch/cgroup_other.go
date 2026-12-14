// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

//go:build !linux && !windows

package runbatch

import (
	"context"
	"errors"
	"syscall"
)

// cgroup is a Linux cgroup; other Unix systems have none, so a tree is tracked by its process group.
type cgroup struct{}

func newCgroup(context.Context) *cgroup { return nil }

func (*cgroup) configure(*syscall.SysProcAttr) {}

func (*cgroup) closeFD() {}

func (*cgroup) remove() bool { return true }

func (*cgroup) signal(syscall.Signal) error { return errors.ErrUnsupported }

func (*cgroup) kill() error { return errors.ErrUnsupported }

func (*cgroup) populated() (bool, error) { return false, errors.ErrUnsupported }

func disableTracking(context.Context, error) {}

func finishProcTrees() {}
