// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package signalbroker

import (
	"context"
	"os"
	"sync"
)

type interruptKey struct{}

type interruptNotifier struct {
	ch   chan struct{}
	once sync.Once
	sig  os.Signal // written before ch is closed

	force     chan struct{}
	forceOnce sync.Once
}

// WithInterruptNotifier returns a context that can carry the first-interrupt notification.
// Watch closes the channel returned by Interrupted on the first signal it receives,
// so work that has not started yet can be cancelled while running commands stop gracefully.
func WithInterruptNotifier(ctx context.Context) context.Context {
	return context.WithValue(ctx, interruptKey{}, &interruptNotifier{ch: make(chan struct{}), force: make(chan struct{})})
}

// Interrupted returns a channel that is closed after the first interrupt signal.
// It returns nil, which blocks forever, if the context has no interrupt notifier.
func Interrupted(ctx context.Context) <-chan struct{} {
	if n, ok := ctx.Value(interruptKey{}).(*interruptNotifier); ok {
		return n.ch
	}

	return nil
}

// IsInterrupted reports whether the first interrupt signal has been received.
func IsInterrupted(ctx context.Context) bool {
	select {
	case <-Interrupted(ctx):
		return true
	default:
		return false
	}
}

// InterruptSignal returns the signal that caused the first interrupt,
// or nil if there has been no interrupt yet.
func InterruptSignal(ctx context.Context) os.Signal {
	n, ok := ctx.Value(interruptKey{}).(*interruptNotifier)
	if !ok {
		return nil
	}

	select {
	case <-n.ch:
		return n.sig
	default:
		return nil
	}
}

// ForceStopped returns a channel that is closed when a second interrupt asks porch to stop
// everything at once. It returns nil, which blocks forever, if the context has no notifier.
func ForceStopped(ctx context.Context) <-chan struct{} {
	if n, ok := ctx.Value(interruptKey{}).(*interruptNotifier); ok {
		return n.force
	}

	return nil
}

// IsForceStopped reports whether a second interrupt has asked porch to stop everything at once.
func IsForceStopped(ctx context.Context) bool {
	n, ok := ctx.Value(interruptKey{}).(*interruptNotifier)
	if !ok {
		return false
	}

	select {
	case <-n.force:
		return true
	default:
		return false
	}
}

// notifyForceStop records that porch must stop everything at once, if the context has a notifier.
func notifyForceStop(ctx context.Context) {
	if n, ok := ctx.Value(interruptKey{}).(*interruptNotifier); ok {
		n.forceOnce.Do(func() { close(n.force) })
	}
}

// notifyInterrupted records the signal and closes the interrupt channel, if the context has a notifier.
func notifyInterrupted(ctx context.Context, sig os.Signal) {
	if n, ok := ctx.Value(interruptKey{}).(*interruptNotifier); ok {
		n.once.Do(func() {
			n.sig = sig
			close(n.ch)
		})
	}
}
