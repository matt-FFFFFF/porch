// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

package ctxlog

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
)

// WithMask returns a context whose logger masks messages and attribute values with mask before
// they are formatted. Attributes bound with With are masked when each record is logged, so values
// registered with the mask after they were bound are masked too.
func WithMask(ctx context.Context, mask func(string) string) context.Context {
	return context.WithValue(ctx, loggerKey{}, slog.New(NewMaskingHandler(Logger(ctx).Handler(), mask)))
}

// boundAttrs are attributes bound with WithAttrs, in the groups open at the time.
type boundAttrs struct {
	groups []string
	attrs  []slog.Attr
}

// MaskingHandler is a slog.Handler that masks the message and every string attribute value of a
// record, then passes it to the handler underneath. It keeps bound attributes and groups itself,
// so they are masked when each record is logged.
type MaskingHandler struct {
	inner  slog.Handler
	mask   func(string) string
	groups []string
	bound  []boundAttrs
}

// NewMaskingHandler returns a handler that masks records with mask before passing them to inner.
func NewMaskingHandler(inner slog.Handler, mask func(string) string) *MaskingHandler {
	return &MaskingHandler{inner: inner, mask: mask}
}

// Enabled implements slog.Handler.
func (h *MaskingHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

// WithAttrs implements slog.Handler.
func (h *MaskingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}

	c := *h
	c.bound = append(slices.Clip(h.bound), boundAttrs{groups: slices.Clone(h.groups), attrs: slices.Clone(attrs)})

	return &c
}

// WithGroup implements slog.Handler.
func (h *MaskingHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}

	c := *h
	c.groups = append(slices.Clip(h.groups), name)

	return &c
}

// Handle implements slog.Handler.
func (h *MaskingHandler) Handle(ctx context.Context, r slog.Record) error {
	nr := slog.NewRecord(r.Time, r.Level, h.mask(r.Message), r.PC)

	var attrs []slog.Attr

	for _, b := range h.bound {
		attrs = append(attrs, nest(b.groups, h.maskAttrs(b.attrs))...)
	}

	own := make([]slog.Attr, 0, r.NumAttrs())

	r.Attrs(func(a slog.Attr) bool {
		own = append(own, a)

		return true
	})

	if len(own) > 0 {
		attrs = append(attrs, nest(h.groups, h.maskAttrs(own))...)
	}

	// Attributes bound in a group and the record's own in the same group end up in one group.
	nr.AddAttrs(mergeGroups(attrs)...)

	return h.inner.Handle(ctx, nr) //nolint:wrapcheck // the handler underneath reports its own errors
}

func (h *MaskingHandler) maskAttrs(attrs []slog.Attr) []slog.Attr {
	out := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		out[i] = h.maskAttr(a)
	}

	return out
}

func (h *MaskingHandler) maskAttr(a slog.Attr) slog.Attr {
	v := a.Value.Resolve()

	switch v.Kind() {
	case slog.KindString:
		return slog.String(a.Key, h.mask(v.String()))
	case slog.KindGroup:
		return slog.Attr{Key: a.Key, Value: slog.GroupValue(h.maskAttrs(v.Group())...)}
	case slog.KindAny:
		s := fmt.Sprint(v.Any())
		if m := h.mask(s); m != s {
			return slog.String(a.Key, m)
		}
	default:
	}

	return slog.Attr{Key: a.Key, Value: v}
}

// nest puts attrs inside the groups, outermost first.
func nest(groups []string, attrs []slog.Attr) []slog.Attr {
	for i := len(groups) - 1; i >= 0; i-- {
		anys := make([]any, len(attrs))
		for j, a := range attrs {
			anys[j] = a
		}

		attrs = []slog.Attr{slog.Group(groups[i], anys...)}
	}

	return attrs
}

// mergeGroups merges groups with the same key, recursively, keeping the order of first appearance.
func mergeGroups(attrs []slog.Attr) []slog.Attr {
	out := make([]slog.Attr, 0, len(attrs))
	index := map[string]int{}

	for _, a := range attrs {
		if a.Value.Kind() != slog.KindGroup || a.Key == "" {
			out = append(out, a)

			continue
		}

		i, ok := index[a.Key]
		if !ok {
			index[a.Key] = len(out)
			out = append(out, slog.Attr{Key: a.Key, Value: slog.GroupValue(mergeGroups(a.Value.Group())...)})

			continue
		}

		merged := mergeGroups(append(slices.Clone(out[i].Value.Group()), a.Value.Group()...))
		out[i] = slog.Attr{Key: a.Key, Value: slog.GroupValue(merged...)}
	}

	return out
}
