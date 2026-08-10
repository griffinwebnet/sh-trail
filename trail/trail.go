// Package trail is a zero-dependency correlated logging and audit trail.
//
// The goal is a causal story you can grep. Every record carries the trace that
// produced it and the actor who caused it, so one grep reconstructs a complete
// action across the browser/server boundary:
//
//	19:18:37.290 INFO  trace=a1b2c3d4 user=-    ses=9f21aa  ui.press id=btn-signin label="Sign in"
//	19:18:37.344 INFO  trace=a1b2c3d4 user=-    ses=9f21aa  http.in POST /api/v1/auth/login
//	19:18:37.345 DEBUG trace=a1b2c3d4 user=-    ses=9f21aa  ├─ store.user_lookup ok rows=1
//	19:18:37.412 INFO  trace=a1b2c3d4 user=1234 ses=9f21aa  http.out AUTH_OK status=200 took=68.2ms
//
// Baseline coverage requires no per-handler code: wrap the router once with
// httpmw.Wrap and every route that exists, or ever will, is instrumented.
// Step and Outcome are opt-in, for flows where "a request happened" is not
// enough.
//
// The package owns correlation, the record format, sinks and the debug mirror.
// It deliberately owns no audit schema and no outcome vocabulary: those are
// application decisions, reached by implementing Sink.
package trail

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// Options configure the process-wide trail.
type Options struct {
	// Service names the emitting process, for when several write to one place.
	Service string

	// Level defaults to LevelDebug, the detail should already be there.
	Level Level

	// File, when set, appends records to a path you can grep.
	File string

	// JSON switches both the file and the debug mirror to one JSON object per
	// line, for machine consumption.
	JSON bool

	// Debug mirrors every record to stdout as well. Also enabled by DEBUG=true
	// or SH_TRAIL_DEBUG=1 in the environment, and toggleable at runtime with
	// SetDebug.
	Debug bool

	// Sinks receive every record alongside the built-in ones. This is where an
	// application plugs in its own audit table.
	Sinks []Sink
}

// Trail owns the sinks and the lifecycle. Init returns one; the caller closes
// it, and wires Reopen to SIGHUP if a file is configured. Everything else goes
// through the package-level functions.
type Trail struct {
	service string

	mu     sync.RWMutex
	file   *FileSink
	stdout Sink
	extra  []Sink
}

// Threshold and debug mirroring are process-wide rather than per-Trail.
//
// There is exactly one installed trail and every accessor for these is already
// a package-level function, so holding them on the struct implied a
// per-instance setting that never existed and made SetLevel and Enabled
// obtain the whole pipeline just to read an atomic.
var (
	std         atomic.Pointer[Trail]
	logLevel    atomic.Int32
	debugMirror atomic.Bool
)

func init() {
	// A usable default before Init, so a library that logs during package
	// initialisation does not lose records or panic.
	logLevel.Store(int32(LevelDebug))
	debugMirror.Store(false)
	std.Store(&Trail{service: "app", stdout: StdoutSink(TextEncoder{})})
}

// Init installs the process-wide trail and returns it. The caller is
// responsible for Close, and for wiring Reopen to SIGHUP if File is set.
func Init(opts Options) (*Trail, error) {
	var enc Encoder = TextEncoder{}
	if opts.JSON {
		enc = JSONEncoder{}
	}

	logLevel.Store(int32(opts.Level))
	debugMirror.Store(opts.Debug || envDebug())

	t := &Trail{service: opts.Service, extra: opts.Sinks, stdout: StdoutSink(enc)}

	if opts.File != "" {
		f, err := NewFileSink(opts.File, enc)
		if err != nil {
			return nil, err
		}
		t.file = f
	}

	std.Store(t)
	return t, nil
}

// envDebug honours DEBUG=true, the name most projects already use, as well as
// the namespaced SH_TRAIL_DEBUG for when DEBUG means something else.
func envDebug() bool {
	for _, k := range []string{"SH_TRAIL_DEBUG", "DEBUG"} {
		switch lower(os.Getenv(k)) {
		case "1", "true", "yes", "on":
			return true
		}
	}
	return false
}

// SetDebug turns the stdout mirror on or off at runtime, without a restart and
// without touching the file sink.
func SetDebug(on bool) { debugMirror.Store(on) }

// Debugging reports whether the stdout mirror is on.
func Debugging() bool { return debugMirror.Load() }

// SetLevel raises or lowers the threshold at runtime.
func SetLevel(l Level) { logLevel.Store(int32(l)) }

// AddSink registers an extra destination after Init, useful when the audit
// store is opened later in startup than the logger.
func (t *Trail) AddSink(s Sink) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.extra = append(t.extra, s)
}

// Reopen reopens the file sink. Wire this to SIGHUP so logrotate can use its
// `create` mode, which loses no writes.
func (t *Trail) Reopen() error {
	t.mu.RLock()
	f := t.file
	t.mu.RUnlock()
	if f == nil {
		return nil
	}
	return f.Reopen()
}

// Close flushes and releases every sink this trail owns, including the
// application sinks passed to Init.
func (t *Trail) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()

	var firstErr error
	closeOne := func(s Sink) {
		if s == nil {
			return
		}
		if err := s.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if t.file != nil {
		closeOne(t.file)
		t.file = nil
	}
	for _, s := range t.extra {
		closeOne(s)
	}
	t.extra = nil
	return firstErr
}

// Enabled reports whether a record at this level would be emitted, so callers
// can skip building expensive fields.
func Enabled(l Level) bool { return Level(logLevel.Load()) <= l }

// emit fans a record out to every destination.
//
// Sink errors are swallowed on purpose. A logging pipeline that can fail a
// request is worse than one that occasionally loses a line, and there is
// nowhere useful to report the failure to. the reporting channel IS the thing
// that just broke.
func (t *Trail) emit(r Record) {
	if Level(logLevel.Load()) > r.Level {
		return
	}
	if r.Time.IsZero() {
		r.Time = time.Now()
	}

	t.mu.RLock()
	file, stdout, extra := t.file, t.stdout, t.extra
	t.mu.RUnlock()

	if file != nil {
		_ = file.Write(r)
	}
	// Same record, same encoding, one more destination, that is all the
	// debug mirror is.
	if debugMirror.Load() && stdout != nil {
		_ = stdout.Write(r)
	}
	for _, s := range extra {
		_ = s.Write(r)
	}
}

// Emit sends a fully-formed record through the pipeline. Most callers should
// use Step, Outcome or the http middleware instead.
//
// std.Load() is read inline rather than through an accessor. There is no
// exported way to reach the installed trail on purpose: it carries a Close
// method, and closing the shared one would silently stop logging for the whole
// process. Init hands its reference to the single caller that owns the
// lifecycle, and nobody else needs it.
func Emit(r Record) { std.Load().emit(r) }

// ---------------------------------------------------------------- context

type stateKey struct{}
type depthKey struct{}

// state is the correlation data for one logical operation.
//
// Before you "fix" this: yes, it's a pointer in a context, and yes, it gets
// mutated in place. Both of these are done on purpose. Don't freak out.
//
// You almost never know who the user is when the request starts. Auth resolves
// them somewhere in the middle, by which point the outer logging middleware
// has long since built its context, and r.WithContext has handed the inner
// handler a whole different Request that the outer one will never see. One
// shared state is what lets
// the closing record name the actor who turned out to be responsible.
//
// Nesting depth is deliberately not here. It lives in its own context value so
// each nested operation gets an immutable copy instead of racing with its
// siblings.
type state struct {
	mu      sync.RWMutex
	trace   string
	span    string
	parent  string
	session string
	actor   Actor
	outcome string
}

func stateFrom(ctx context.Context) *state {
	s, _ := ctx.Value(stateKey{}).(*state)
	return s
}

// Start attaches a new or inherited trace to ctx. httpmw.Wrap calls this; so
// can a worker or CLI entry point that wants its own correlated trail.
func Start(ctx context.Context, traceID, parentSpan, session string) context.Context {
	if traceID == "" {
		traceID, _ = NewTrace()
	}
	s := &state{
		trace:   traceID,
		span:    NewSpan(),
		parent:  parentSpan,
		session: session,
	}
	return context.WithValue(ctx, stateKey{}, s)
}

// TraceID returns the 32-hex trace id, or "" outside a trace.
func TraceID(ctx context.Context) string {
	s := stateFrom(ctx)
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.trace
}

// SpanID returns this operation's span id.
func SpanID(ctx context.Context) string {
	s := stateFrom(ctx)
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.span
}

// Traceparent renders the W3C header for propagating this trace downstream.
func Traceparent(ctx context.Context) string {
	s := stateFrom(ctx)
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return FormatTraceparent(s.trace, s.span)
}

// SetActor names who is responsible. Called from the application's own auth
// middleware, this package cannot know how identity is resolved.
//
// It affects the whole request, not just the returned context; see the note on
// state. The returned context is the same one, for call-site convenience —
// which is why middleware can call it and ignore the result.
//
// Outside a trace there is nothing to mutate, so it starts one and returns it.
// A caller that ignores the result in that situation gets no actor, which is
// the documented cost of mutation-in-place; under httpmw.Wrap, where this is
// meant to be used, a trace always exists.
//
// Blank fields are left alone rather than cleared, so middleware that resolves
// only the user does not wipe a tenant established earlier.
func SetActor(ctx context.Context, a Actor) context.Context {
	s := stateFrom(ctx)
	if s == nil {
		ctx = Start(ctx, "", "", "")
		s = stateFrom(ctx)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if a.ID != "" {
		s.actor.ID = a.ID
	}
	if a.Tenant != "" {
		s.actor.Tenant = a.Tenant
	}
	if a.Name != "" {
		s.actor.Name = a.Name
	}
	return ctx
}

// CurrentActor returns the actor recorded so far.
func CurrentActor(ctx context.Context) Actor {
	s := stateFrom(ctx)
	if s == nil {
		return Actor{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.actor
}

// SetSession attaches the client session id that ties together events emitted
// before anyone signed in.
//
// It starts a trace when there is not one already, rather than discarding the
// id. That path is reachable: a telemetry batch arriving via sendBeacon
// carries its session in the body, and if the endpoint were mounted outside
// httpmw.Wrap the id would otherwise vanish without a word leaving a batch
// of events attributable to nobody and no sign of why which is purpose defeating.
//
// The returned context must be used; that is the difference between this and
// SetActor, which mutates in place.
func SetSession(ctx context.Context, id string) context.Context {
	s := stateFrom(ctx)
	if s == nil {
		return Start(ctx, "", "", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.session = id
	return ctx
}

// Session returns the client session id, or "" so we avoid any null errors
// breaking the error logger. We're not building an irony machine here.
func Session(ctx context.Context) string {
	s := stateFrom(ctx)
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.session
}

func depthOf(ctx context.Context) int {
	d, _ := ctx.Value(depthKey{}).(int)
	return d
}

func withDepth(ctx context.Context, d int) context.Context {
	return context.WithValue(ctx, depthKey{}, d)
}

// Nest returns a context one level deeper, so records emitted with it indent
// beneath whatever is logging at the current level. The http middleware uses
// it so that everything a handler records sits visually inside its request.
func Nest(ctx context.Context) context.Context {
	return withDepth(ctx, depthOf(ctx)+1)
}

// NewRecord returns a record pre-filled with this context's correlation
// fields, for callers assembling one by hand: the http middleware, an ingest
// endpoint, a message bridge. Set Level, Kind and Name, then Emit it.
func NewRecord(ctx context.Context) Record { return base(ctx) }

// base fills the correlation fields shared by every record from this context.
func base(ctx context.Context) Record {
	r := Record{Time: time.Now(), Depth: depthOf(ctx)}
	if s := stateFrom(ctx); s != nil {
		s.mu.RLock()
		r.Trace, r.Span, r.Parent = s.trace, s.span, s.parent
		r.Session, r.Actor = s.session, s.actor
		s.mu.RUnlock()
	}
	return r
}

// ---------------------------------------------------------------- redaction

// Ref squashes a secret into 8 hex characters. Enough to match the same token
// across a hundred lines, useless to anyone reading the file.
//
// This is the *only* way a credential goes in a trail. Not the password, not
// the token, not the Authorization header, not a truncated version of any of
// them. Ref it or leave it out otherwise were just building a hacker's wet dream.
func Ref(secret string) string {
	if secret == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])[:8]
}

// fields converts alternating key/value arguments into Fields. A trailing key
// with no value is kept with an empty value rather than dropped, so a mistake
// is visible in the output instead of silently tossed into the void of nothigness.
func fields(args []any) []Field {
	if len(args) == 0 {
		return nil
	}
	out := make([]Field, 0, (len(args)+1)/2)
	for i := 0; i < len(args); i += 2 {
		key, _ := args[i].(string)
		if key == "" {
			key = valueString(args[i])
		}
		if i+1 < len(args) {
			out = append(out, Field{Key: key, Val: args[i+1]})
		} else {
			out = append(out, Field{Key: key, Val: ""})
		}
	}
	return out
}
