// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package runbatch

import (
	"context"
	"sync"
)

// serviceScope holds the services started inside a batch (or, for the root scope, anywhere in the run
// outside a batch). The services are stopped when the scope is closed.
type serviceScope struct {
	mu       sync.Mutex
	services []*runningService
	closed   bool
}

type serviceScopeKey struct{}

// withServiceScope returns a context carrying a new service scope, and the scope.
// The caller must close the scope with stopAll when the batch ends.
func withServiceScope(ctx context.Context) (context.Context, *serviceScope) {
	s := &serviceScope{}

	return context.WithValue(ctx, serviceScopeKey{}, s), s
}

// serviceScopeFrom returns the nearest service scope, or the run's root scope when there is none.
func serviceScopeFrom(ctx context.Context) *serviceScope {
	if s, ok := ctx.Value(serviceScopeKey{}).(*serviceScope); ok && s != nil {
		return s
	}

	return runOptionsFrom(ctx).services
}

// add registers a running service. It returns false if the scope is already closed, in which case
// the caller must stop the service itself.
func (s *serviceScope) add(svc *runningService) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return false
	}

	s.services = append(s.services, svc)

	return true
}

// stopAll closes the scope and stops every service in it, concurrently, waiting until all have stopped.
// Each gets SIGTERM, then SIGKILL after the grace period (straight away after a force stop).
// A service that exited on its own before this is marked as failed. Calling it again does nothing.
func (s *serviceScope) stopAll(ctx context.Context) {
	if s == nil {
		return
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()

		return
	}

	s.closed = true
	svcs := s.services
	s.services = nil
	s.mu.Unlock()

	if len(svcs) == 0 {
		return
	}

	// The batch's context may be done (timeout, fail-fast, interrupt); the services must still be stopped.
	ctx = context.WithoutCancel(ctx)

	var wg sync.WaitGroup

	for _, svc := range svcs {
		wg.Go(func() { svc.shutdown(ctx) })
	}

	wg.Wait()
}

// serviceRegistry records every service started in a run, whichever scope it is in, so that
// StopServices can stop them all.
type serviceRegistry struct {
	mu       sync.Mutex
	services []*runningService
	closed   bool
	// starting counts services between beginStart and addStarted, so StopServices can wait for them.
	starting sync.WaitGroup
	// probes counts readiness checks that are running, so StopServices can wait for their cleanup.
	probes sync.WaitGroup
}

// beginProbe must be called before a readiness check starts. It returns false once StopServices
// has run, in which case the check must not start. Otherwise the caller must call probes.Done.
func (r *serviceRegistry) beginProbe() bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return false
	}

	r.probes.Add(1)

	return true
}

// beginStart must be called before a service's process is started. It returns false once
// StopServices has run, in which case the service must not start. Otherwise the caller must call
// addStarted (or endStart, if the process did not start).
func (r *serviceRegistry) beginStart() bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return false
	}

	r.starting.Add(1)

	return true
}

// addStarted records a service whose start began with beginStart. StopServices waits for it.
func (r *serviceRegistry) addStarted(svc *runningService) {
	r.mu.Lock()
	r.services = append(r.services, svc)
	r.mu.Unlock()

	r.starting.Done()
}

// endStart ends a start that began with beginStart but did not start a process.
func (r *serviceRegistry) endStart() {
	r.starting.Done()
}

// StopServices stops every service still running in the run that ctx belongs to. Services stop when
// their batch ends, so after the top-level runnable has returned there is nothing left to stop; porch
// calls it before it exits as a safety net, for example when the TUI returns while the run is still
// going. A service started after it has been called is stopped straight away.
func StopServices(ctx context.Context) {
	o, ok := ctx.Value(runOptionsKey{}).(*RunOptions)
	if !ok || o == nil {
		return
	}

	o.services.stopAll(ctx)

	o.allServices.mu.Lock()
	o.allServices.closed = true
	o.allServices.mu.Unlock()

	// A service whose process is starting is recorded once it has started; wait for it.
	o.allServices.starting.Wait()

	o.allServices.mu.Lock()
	svcs := o.allServices.services
	o.allServices.services = nil
	o.allServices.mu.Unlock()

	ctx = context.WithoutCancel(ctx)

	var wg sync.WaitGroup

	for _, svc := range svcs {
		wg.Go(func() { svc.stop(ctx) })
	}

	wg.Wait()

	// A stopped service cancels its running check, which then kills the check's process tree.
	o.allServices.probes.Wait()

	// Porch is about to exit: release the process trees that commands left processes in. On Linux
	// the processes keep running; on Windows closing the job stops them.
	o.trees.releaseAll()
}
