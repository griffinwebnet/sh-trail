package trail

import (
	"context"
	"log/slog"
)

// SlogHandler routes standard-library logging into the trail.
//
// Applications and their dependencies log through log/slog for things that are
// not requests, startup, migrations, background sweeps. Without this those
// lines go somewhere else and you end up with two files to read. With it there
// is one trail, and a slog call made during a request inherits that request's
// correlation automatically, because slog passes the context through.
//
//	slog.SetDefault(slog.New(trail.SlogHandler(trail.LevelDebug)))
func SlogHandler(level Level) slog.Handler {
	return &slogHandler{level: level}
}

type slogHandler struct {
	level  Level
	attrs  []Field
	groups []string
}

func (h *slogHandler) Enabled(_ context.Context, l slog.Level) bool {
	return fromSlogLevel(l) >= h.level
}

func (h *slogHandler) clone() *slogHandler {
	c := *h
	c.attrs = append([]Field(nil), h.attrs...)
	c.groups = append([]string(nil), h.groups...)
	return &c
}

func (h *slogHandler) WithAttrs(as []slog.Attr) slog.Handler {
	n := h.clone()
	for _, a := range as {
		n.attrs = append(n.attrs, Field{Key: n.qualify(a.Key), Val: a.Value.Resolve().Any()})
	}
	return n
}

func (h *slogHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	n := h.clone()
	n.groups = append(n.groups, name)
	return n
}

func (h *slogHandler) qualify(key string) string {
	for i := len(h.groups) - 1; i >= 0; i-- {
		key = h.groups[i] + "." + key
	}
	return key
}

func (h *slogHandler) Handle(ctx context.Context, rec slog.Record) error {
	// base(ctx) is what makes a slog call inside a request carry that
	// request's trace and actor without the caller doing anything.
	r := base(ctx)
	r.Time = rec.Time
	r.Level = fromSlogLevel(rec.Level)
	r.Kind = KindMessage
	r.Name = rec.Message
	r.Fields = append(r.Fields, h.attrs...)

	rec.Attrs(func(a slog.Attr) bool {
		r.Fields = append(r.Fields, Field{Key: h.qualify(a.Key), Val: a.Value.Resolve().Any()})
		return true
	})

	Emit(r)
	return nil
}

func fromSlogLevel(l slog.Level) Level {
	switch {
	case l >= slog.LevelError:
		return LevelError
	case l >= slog.LevelWarn:
		return LevelWarn
	case l >= slog.LevelInfo:
		return LevelInfo
	default:
		return LevelDebug
	}
}
