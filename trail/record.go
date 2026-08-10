package trail

import "time"

// Level orders records by how much they matter. Debug is the default because
// the point of a trail is that the detail is already there when something goes
// wrong, not that it can be switched on afterwards.
type Level int8

const (
	LevelDebug Level = iota
	LevelInfo
	LevelWarn
	LevelError
)

func (l Level) String() string {
	switch l {
	case LevelDebug:
		return "DEBUG"
	case LevelInfo:
		return "INFO"
	case LevelWarn:
		return "WARN"
	case LevelError:
		return "ERROR"
	default:
		return "?"
	}
}

// ParseLevel accepts the names used in configuration. An empty string is
// Debug, deliberately.
func ParseLevel(s string) (Level, bool) {
	switch lower(s) {
	case "", "debug":
		return LevelDebug, true
	case "info":
		return LevelInfo, true
	case "warn", "warning":
		return LevelWarn, true
	case "error":
		return LevelError, true
	default:
		return LevelDebug, false
	}
}

// Actor is who caused the record. Every field is a string because this package
// cannot know how an application identifies people or tenants, an int64 user
// id, a UUID and an email all render the same here.
type Actor struct {
	ID     string
	Tenant string
	Name   string
}

func (a Actor) empty() bool { return a.ID == "" && a.Tenant == "" && a.Name == "" }

// Record kinds. Kind describes the shape of the record; Name describes the
// specific thing that happened.
const (
	KindRequestIn  = "http.in"
	KindRequestOut = "http.out"
	KindStep       = "step"
	KindOpStart    = "op.start"
	KindOpEnd      = "op.end"
	KindClient     = "ui"      // forwarded from a browser or device
	KindMessage    = "message" // application logging routed through the trail
)

// Field is one key/value pair. A slice rather than a map so ordering is stable
// across writes, a log whose columns move around is much harder to read and
// impossible to diff.
type Field struct {
	Key string
	Val any
}

// Record is one line of the trail, and the seam every Sink sees.
//
// An application that wants a durable audit table implements Sink, filters the
// records it cares about (normally those with an Outcome), and writes its own
// schema. This package deliberately defines no table and no outcome
// vocabulary, both are application decisions.
type Record struct {
	Time  time.Time
	Level Level

	// Trace is a 32-hex W3C trace id shared by every record in one logical
	// operation, including across the browser/server boundary. Span is this
	// record's 16-hex id; Parent is the span it happened inside, empty at the
	// root.
	Trace  string
	Span   string
	Parent string

	// Session identifies a browser or app launch, tying together events
	// emitted before anyone signed in.
	Session string

	Actor Actor

	Kind    string
	Name    string
	Outcome string // stable code, ex: AUTH_REJECTED_BAD_PASSWORD

	// Set on http.out only.
	Status int
	Bytes  int

	Duration time.Duration
	Depth    int // nesting, rendered as indentation

	Fields []Field
}

// Short returns the abbreviated trace id used in the human-readable format.
// It is a strict prefix of Trace, so grepping the short form also finds
// anything logged with the full id. Trust me this is a quality of life thing
// for anyone tryign to track down issues.
func (r Record) Short() string {
	if len(r.Trace) < shortTraceLen {
		return r.Trace
	}
	return r.Trace[:shortTraceLen]
}

const shortTraceLen = 8
