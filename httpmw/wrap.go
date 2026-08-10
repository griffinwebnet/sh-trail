// Package httpmw instruments an entire net/http router in one call.
//
// This is the core of the design: you wrap the router, not the handler. Every
// route registered on the wrapped mux, including every route added later, by
// anyone, without reading any documentation, produces a correlated trail.
// There is no per-handler call to forget.
//
//	mux := http.NewServeMux()
//	mux.HandleFunc("GET /api/v1/health", h.Health)   // untouched
//	srv := &http.Server{Handler: httpmw.Wrap(mux)}   // all of it instrumented
//
// It works with any router, not just ServeMux, because it only requires an
// http.Handler.
package httpmw

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/griffinwebnet/sh-trail/trail"
)

// Headers carrying correlation across the browser/server boundary.
//
// HeaderTraceparent aliases the constant in trail rather than restating it:
// the W3C header name belongs next to the code that parses and formats it, and
// two independent declarations of one wire constant is exactly the kind of
// duplication that drifts silently.
const (
	HeaderTraceparent = trail.HeaderTraceparent
	HeaderTraceID     = "X-Trace-Id"
	HeaderSession     = "X-Trail-Session"
)

const maxSessionLen = 64

// Options tune the middleware. The zero value is correct for most callers.
type Options struct {
	// Actor resolves who is making this request, before the handler runs.
	// Optional: most applications call trail.SetActor from their own auth
	// middleware instead, which also covers routes that authenticate lazily.
	Actor func(*http.Request) trail.Actor

	// Skip suppresses instrumentation for a request, health checks polled
	// once a second, say. Returning true still serves the request normally.
	Skip func(*http.Request) bool

	// RecordIn emits a record when the request arrives, in addition to the one
	// on completion. Off by default: for fast handlers it doubles the volume
	// to say the same thing. Worth turning on when requests hang and you need
	// to see what started but never finished.
	RecordIn bool
}

// Wrap instruments handler with correlation, timing and outcome reporting.
func Wrap(handler http.Handler, opts ...Options) http.Handler {
	var o Options
	if len(opts) > 0 {
		o = opts[0]
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o.Skip != nil && o.Skip(r) {
			handler.ServeHTTP(w, r)
			return
		}

		traceID, parentSpan := inboundTrace(r)
		ctx := trail.Start(r.Context(), traceID, parentSpan, sessionOf(r))
		if o.Actor != nil {
			trail.SetActor(ctx, o.Actor(r))
		}
		// The handler runs one level in, so everything it records indents
		// beneath its request rather than sitting alongside it.
		r = r.WithContext(trail.Nest(ctx))

		// Echo before the handler runs: headers cannot be set once a status
		// line is on the wire. A user reporting a problem can read this off
		// the network tab and hand you the exact string to grep.
		w.Header().Set(HeaderTraceID, trail.TraceID(ctx))
		w.Header().Set(HeaderTraceparent, trail.Traceparent(ctx))

		if o.RecordIn {
			in := trail.NewRecord(ctx)
			in.Level = trail.LevelInfo
			in.Kind = trail.KindRequestIn
			in.Name = r.Method + " " + r.URL.Path
			in.Depth = 0 // the request is the outermost operation
			trail.Emit(in)
		}

		start := time.Now()
		rec := &recorder{ResponseWriter: w}
		handler.ServeHTTP(rec, r)
		if rec.status == 0 {
			rec.status = http.StatusOK // handler wrote nothing at all
		}

		// r.Pattern is populated by ServeMux during ServeHTTP, so it is only
		// readable after the handler returns. Using it means records group by
		// route template rather than by every distinct path, which is what
		// makes "how often does this endpoint fail" answerable.
		trail.Emit(outRecord(r.Context(), r, rec, time.Since(start)))
	})
}

func outRecord(ctx context.Context, r *http.Request, rec *recorder, took time.Duration) trail.Record {
	out := trail.NewRecord(ctx)
	out.Level = levelForStatus(rec.status)
	out.Kind = trail.KindRequestOut
	out.Name = r.Method + " " + route(r)
	// Whatever the handler recorded via trail.Outcome, surfaced here without
	// the handler having to thread it back out.
	out.Outcome = trail.CurrentOutcome(ctx)
	out.Status = rec.status
	out.Bytes = rec.bytes
	out.Duration = took
	out.Depth = 0 // the request is the outermost operation
	return out
}

// route uses the matched pattern rather than the raw path, so /sites/42 and
// /sites/97 are one row in your head instead of two thousand.
func route(r *http.Request) string {
	if r.Pattern != "" {
		// ServeMux patterns may include the method; it is already reported.
		if _, rest, found := strings.Cut(r.Pattern, " "); found {
			return rest
		}
		return r.Pattern
	}
	return r.URL.Path
}

func levelForStatus(status int) trail.Level {
	switch {
	case status >= 500:
		return trail.LevelError
	case status >= 400:
		return trail.LevelWarn
	default:
		return trail.LevelInfo
	}
}

// inboundTrace picks up a caller's trace if they offered one.
//
// Validated, obviously. The id gets printed on every line of this request, so
// "whatever the client sent" is an invitation to write your own log entries.
//
// Honouring it at all is the whole trick though: it's what makes a click in a
// browser and the request it fired off share one id.
func inboundTrace(r *http.Request) (traceID, parentSpan string) {
	if tp := r.Header.Get(HeaderTraceparent); tp != "" {
		if t, s, ok := trail.ParseTraceparent(tp); ok {
			return t, s
		}
	}
	return "", ""
}

func sessionOf(r *http.Request) string {
	s := strings.TrimSpace(r.Header.Get(HeaderSession))
	if len(s) > maxSessionLen {
		s = s[:maxSessionLen]
	}
	return s
}

// recorder exists because http.ResponseWriter, in its wisdom, gives you no way
// to ask what status you just wrote.
type recorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (rec *recorder) WriteHeader(code int) {
	if rec.status == 0 {
		rec.status = code
	}
	rec.ResponseWriter.WriteHeader(code)
}

func (rec *recorder) Write(b []byte) (int, error) {
	if rec.status == 0 {
		rec.status = http.StatusOK // first Write implies 200
	}
	n, err := rec.ResponseWriter.Write(b)
	rec.bytes += n
	return n, err
}

// Unwrap lets http.ResponseController reach the underlying writer, so
// streaming handlers can still flush and hijack through the wrapper.
func (rec *recorder) Unwrap() http.ResponseWriter { return rec.ResponseWriter }
