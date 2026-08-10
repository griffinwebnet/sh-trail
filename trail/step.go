package trail

import (
	"context"
	"time"
)

// Step records something that happened inside the current operation, indented
// beneath it.
//
// Opt-in. Baseline coverage comes from wrapping the router; Step is for flows
// where knowing a request happened is not enough, "which of these four
// lookups was slow", "why exactly was this refused".
//
//	trail.Step(ctx, "store.user_lookup ok", "user_id", id, "matched_by", "username")
func Step(ctx context.Context, name string, args ...any) {
	if !Enabled(LevelDebug) {
		return
	}
	r := base(ctx)
	r.Level = LevelDebug
	r.Kind = KindStep
	r.Name = name
	r.Fields = fields(args)
	Emit(r)
}

// Info is Step at a level that survives a raised threshold, for sub-events
// that still matter when the detail is turned down.
func Info(ctx context.Context, name string, args ...any) {
	if !Enabled(LevelInfo) {
		return
	}
	r := base(ctx)
	r.Level = LevelInfo
	r.Kind = KindStep
	r.Name = name
	r.Fields = fields(args)
	Emit(r)
}

// Warn records something notable that isn't a malfunction: a rejection, a
// retry, a degraded path.
func Warn(ctx context.Context, name string, args ...any) {
	r := base(ctx)
	r.Level = LevelWarn
	r.Kind = KindStep
	r.Name = name
	r.Fields = fields(args)
	Emit(r)
}

// Error records something actually breaking.
//
// Reserve it for stuf thats actually broken. Frankie FatFinger typing his
// third wrong password is not an error, it's a problem in the chair not
// the code. Log rejections as Errors for long enough and Error stops meaning
// anything useful when tryign to track down issue.
//
// TLDR: Dont be the boy who cried wolf. Onlt log Errors in the codebase not
// the keyboard operator
func Error(ctx context.Context, name string, err error, args ...any) {
	r := base(ctx)
	r.Level = LevelError
	r.Kind = KindStep
	r.Name = name
	if err != nil {
		args = append(args, "error", err.Error())
	}
	r.Fields = fields(args)
	Emit(r)
}

// Outcome records a stable, greppable result code for the current operation.
//
// The middleware reports it on the closing record, so an outcome set anywhere
// inside a handler surfaces on the http.out line without the handler having to
// thread it back:
//
//	trail.Outcome(ctx, "AUTH_REJECTED_BAD_PASSWORD")
//
// Codes are the application's vocabulary, not this package's. Make them
// specific, "login failed" tells a support call nothing, whereas
// AUTH_REJECTED_BAD_PASSWORD versus AUTH_REJECTED_UNKNOWN_USER answers it
// immediately. One of those options is Optimal when troubleshooting bugs,
// the other is what I liek to call a "dick move" and generally Sub-optimal.
func Outcome(ctx context.Context, code string, args ...any) {
	s := stateFrom(ctx)
	if s != nil {
		s.mu.Lock()
		s.outcome = code
		s.mu.Unlock()
	}
	if len(args) > 0 {
		r := base(ctx)
		r.Level = LevelInfo
		r.Kind = KindStep
		r.Name = "outcome"
		r.Outcome = code
		r.Depth++
		r.Fields = fields(args)
		Emit(r)
	}
}

// CurrentOutcome reads back the code recorded by Outcome, so the middleware
// can report it on the closing record without the handler threading it back.
func CurrentOutcome(ctx context.Context) string {
	s := stateFrom(ctx)
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.outcome
}

// Op is a nested, timed sub-operation, opt-in, for flows worth measuring on
// their own inside a request.
type Op struct {
	// ctx is held rather than a resolved actor so that identity learned
	// mid-operation appears on the closing record too. A login does not know
	// its user until the password verifies; snapshotting at Begin would leave
	// the closing line attributed to nobody. Records attributed to nobody are
	// basically useless so this solves that. An Op is request-scoped and
	// short-lived, which is what makes holding a context here reasonable.
	ctx     context.Context
	name    string
	depth   int
	started time.Time
	done    bool
}

// Begin opens a nested operation. The returned context indents anything
// logged inside it.
//
//	ctx, op := trail.Begin(ctx, "patrol.start")
//	defer op.End()
//	...
//	op.OK("PATROL_STARTED")
func Begin(ctx context.Context, name string, args ...any) (context.Context, *Op) {
	depth := depthOf(ctx)

	op := &Op{ctx: ctx, name: name, depth: depth, started: time.Now()}

	r := base(ctx)
	r.Level = LevelInfo
	r.Kind = KindOpStart
	r.Name = name + " started"
	r.Depth = depth
	r.Fields = fields(args)
	Emit(r)

	return withDepth(ctx, depth+1), op
}

// Step records a sub-step of this operation.
func (o *Op) Step(name string, args ...any) {
	if !Enabled(LevelDebug) {
		return
	}
	o.log(LevelDebug, KindStep, name, "", args...)
}

// OK closes the operation successfully.
func (o *Op) OK(outcome string, args ...any) {
	o.finish(LevelInfo, outcome, args...)
}

// Fail closes the operation with a reason. err may be nil when the outcome is
// a deliberate rejection rather than a malfunction, that logs at Warn, so
// Error keeps meaning "something is broken" not a user rage clicking save with
// a required field waiting, or some equally stupid end-user-ism.
func (o *Op) Fail(outcome string, err error, args ...any) {
	level := LevelWarn
	if err != nil {
		level = LevelError
		args = append(args, "error", err.Error())
	}
	o.finish(level, outcome, args...)
}

// End closes the op if nothing else did. Just defer it after every Begin.
//
// No-op once OK or Fail has run, so it costs nothing. What it buys you is that
// a return path somebody forgot shows up as INCOMPLETE instead of an operation
// that starts and then, as far as the log is concerned, never happens.
func (o *Op) End() {
	if !o.done {
		o.finish(LevelWarn, "INCOMPLETE")
	}
}

func (o *Op) Elapsed() time.Duration { return time.Since(o.started) }

func (o *Op) finish(level Level, outcome string, args ...any) {
	if o.done {
		return
	}
	o.done = true
	// Surface the outcome on the enclosing request's closing record too.
	// Operations close inside-out, so the outermost one writes last and wins,
	// which is the one whose result describes the request.
	if s := stateFrom(o.ctx); s != nil {
		s.mu.Lock()
		s.outcome = outcome
		s.mu.Unlock()
	}
	r := base(o.ctx)
	r.Level = level
	r.Kind = KindOpEnd
	r.Name = o.name
	r.Outcome = outcome
	r.Depth = o.depth
	r.Duration = o.Elapsed()
	r.Fields = fields(args)
	Emit(r)
}

func (o *Op) log(level Level, kind, name, outcome string, args ...any) {
	r := base(o.ctx)
	r.Level = level
	r.Kind = kind
	r.Name = name
	r.Outcome = outcome
	r.Depth = o.depth + 1
	r.Fields = fields(args)
	Emit(r)
}
