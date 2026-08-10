// Package ingest receives the browser half's event batches and writes them
// into the same trail as everything the server did.
//
// This is what closes the loop. The server can only ever see requests; these
// records are what the user did *between* them, which control they pressed,
// which screen they were on, which permission prompt they refused. Because the
// browser propagates the same trace id it used for the resulting fetch, one
// grep spans both halves.
package ingest

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/griffinwebnet/sh-trail/trail"
)

// Bounds on a batch. The client batches to keep requests cheap; these stop a
// misbehaving or hostile client turning that into a flood.
const (
	DefaultMaxEvents = 200
	maxFieldLen      = 512
	maxFieldsPerItem = 12
	maxSessionLen    = 64
)

// Options configure the handler.
type Options struct {
	// MaxEvents caps a single batch. Defaults to DefaultMaxEvents.
	MaxEvents int

	// Actor optionally attributes events to a signed-in user. The endpoint is
	// reachable without authentication by design, so this is a bonus rather
	// than a requirement, return the zero Actor when nobody is signed in.
	Actor func(*http.Request) trail.Actor

	// Allow rejects a batch entirely, for a rate limiter or a kill switch.
	Allow func(*http.Request) bool
}

type event struct {
	Seq         int            `json:"seq"`
	Type        string         `json:"type"`
	Screen      string         `json:"screen"`
	Target      string         `json:"target"`
	Label       string         `json:"label"`
	Outcome     string         `json:"outcome"`
	Traceparent string         `json:"traceparent"`
	Fields      map[string]any `json:"fields"`
}

type batch struct {
	// Session duplicates the header because sendBeacon, the only send that
	// survives a backgrounded WebView, cannot set headers.
	Session string  `json:"session"`
	Dropped int     `json:"dropped"`
	Events  []event `json:"events"`
}

// Handler returns an http.Handler for the batch endpoint.
//
// It is deliberately safe to mount without authentication. The most valuable
// events happen before anyone signs in, a refused camera permission, a crash
// on the login screen, and requiring a session would discard exactly those.
//
// It never fails the client. A frontend must not break because its telemetry
// was rejected, so malformed input is dropped with a recorded reason and the
// response is always 204.
func Handler(opts Options) http.Handler {
	maxEvents := opts.MaxEvents
	if maxEvents <= 0 {
		maxEvents = DefaultMaxEvents
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		if opts.Allow != nil && !opts.Allow(r) {
			emit(ctx, trail.LevelWarn, "ingest.batch", "EVENTS_REJECTED_NOT_ALLOWED", nil)
			w.WriteHeader(http.StatusNoContent)
			return
		}

		var b batch
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			emit(ctx, trail.LevelWarn, "ingest.batch", "EVENTS_REJECTED_MALFORMED",
				[]trail.Field{{Key: "error", Val: err.Error()}})
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if s := clamp(b.Session, maxSessionLen); s != "" && trail.Session(ctx) == "" {
			ctx = trail.SetSession(ctx, s)
		}
		if opts.Actor != nil {
			trail.SetActor(ctx, opts.Actor(r))
		}

		if b.Dropped > 0 {
			// The client's buffer overflowed. Worth knowing: this session's
			// trail has a hole in it, and a gap you cannot see is worse than
			// no data.
			emit(ctx, trail.LevelWarn, "ingest.batch", "EVENTS_CLIENT_DROPPED",
				[]trail.Field{{Key: "dropped", Val: b.Dropped}})
		}

		truncated := 0
		if len(b.Events) > maxEvents {
			truncated = len(b.Events) - maxEvents
			b.Events = b.Events[:maxEvents]
		}

		for _, e := range b.Events {
			writeEvent(ctx, e)
		}

		if truncated > 0 {
			emit(ctx, trail.LevelWarn, "ingest.batch", "EVENTS_TRUNCATED",
				[]trail.Field{{Key: "dropped", Val: truncated}, {Key: "cap", Val: maxEvents}})
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func writeEvent(ctx context.Context, e event) {
	rec := trail.NewRecord(ctx)
	rec.Level = levelFor(e.Type)
	rec.Kind = trail.KindClient
	rec.Name = normaliseType(e.Type)
	rec.Outcome = clamp(e.Outcome, maxFieldLen)

	// The browser's trace wins when it supplies a valid one: that is what ties
	// the press to the request it caused. It is validated, never trusted, the
	// id is printed on every record, so unvalidated text would allow forgery.
	if t, s, ok := trail.ParseTraceparent(e.Traceparent); ok {
		rec.Trace, rec.Parent = t, s
		rec.Span = trail.NewSpan()
	}

	rec.Fields = append(rec.Fields, trail.Field{Key: "screen", Val: clamp(e.Screen, maxFieldLen)})
	if e.Target != "" {
		rec.Fields = append(rec.Fields, trail.Field{Key: "id", Val: clamp(e.Target, maxFieldLen)})
	}
	if e.Label != "" {
		rec.Fields = append(rec.Fields, trail.Field{Key: "label", Val: clamp(e.Label, maxFieldLen)})
	}

	n := 0
	for k, v := range e.Fields {
		if n >= maxFieldsPerItem {
			break
		}
		// Client-supplied keys share a namespace with the package's own
		// fields; the prefix stops a crafted key impersonating one.
		rec.Fields = append(rec.Fields, trail.Field{
			Key: "f." + clamp(k, 64),
			Val: clampAny(v),
		})
		n++
	}

	trail.Emit(rec)
}

// normaliseType maps a client-declared type onto a closed vocabulary, so the
// trail's own namespace cannot be extended by whatever a page sends.
func normaliseType(t string) string {
	switch t {
	case "ui.press", "ui.nav", "ui.submit", "ui.error", "ui.permission",
		"api.call", "app.lifecycle", "ui.step":
		return t
	default:
		return "ui.unknown"
	}
}

func levelFor(t string) trail.Level {
	switch t {
	case "ui.error":
		return trail.LevelError
	case "ui.permission":
		return trail.LevelWarn
	default:
		return trail.LevelInfo
	}
}

func emit(ctx context.Context, level trail.Level, name, outcome string, f []trail.Field) {
	rec := trail.NewRecord(ctx)
	rec.Level = level
	rec.Kind = trail.KindClient
	rec.Name = name
	rec.Outcome = outcome
	rec.Fields = append(rec.Fields, f...)
	trail.Emit(rec)
}

func clamp(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}

func clampAny(v any) any {
	if s, ok := v.(string); ok {
		return clamp(s, maxFieldLen)
	}
	return v
}
