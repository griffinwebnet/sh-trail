package trail

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

// This file covers the exported surface that has no other caller inside the
// module, the parts consumers use and the package itself does not.
//
// Static analysis reports those as unused, which for a library is expected:
// its whole point is to be called from elsewhere.

func TestSlogHandlerRoutesMessagesIntoTheTrail(t *testing.T) {
	records := capture(t)

	prev := slog.Default()
	slog.SetDefault(slog.New(SlogHandler(LevelDebug)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	slog.Info("applied migration", "version", "0003")

	got := records()
	if len(got) != 1 {
		t.Fatalf("got %d records, want 1", len(got))
	}
	if got[0].Kind != KindMessage {
		t.Errorf("kind = %q, want %q", got[0].Kind, KindMessage)
	}
	if got[0].Name != "applied migration" {
		t.Errorf("name = %q", got[0].Name)
	}
	if len(got[0].Fields) != 1 || got[0].Fields[0].Key != "version" {
		t.Errorf("fields = %+v, want version", got[0].Fields)
	}
}

// The reason the bridge is worth having: a slog call made during a request
// picks up that request's correlation without the caller doing anything.
func TestSlogInheritsRequestCorrelation(t *testing.T) {
	records := capture(t)

	prev := slog.Default()
	slog.SetDefault(slog.New(SlogHandler(LevelDebug)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	ctx := Start(context.Background(), "", "", "")
	SetActor(ctx, Actor{ID: "42"})
	slog.InfoContext(ctx, "store.query ok")

	got := records()[0]
	if got.Trace != TraceID(ctx) {
		t.Errorf("trace = %q, want %q", got.Trace, TraceID(ctx))
	}
	if got.Actor.ID != "42" {
		t.Errorf("actor = %q, want 42", got.Actor.ID)
	}
}

func TestSlogLevelAndGroups(t *testing.T) {
	records := capture(t)

	h := SlogHandler(LevelWarn)
	if h.Enabled(context.Background(), slog.LevelInfo) {
		t.Error("Info passed a Warn threshold")
	}
	if !h.Enabled(context.Background(), slog.LevelError) {
		t.Error("Error was filtered at a Warn threshold")
	}

	log := slog.New(SlogHandler(LevelDebug)).WithGroup("db").With("driver", "sqlite")
	log.Info("connected", "pool", 1)

	got := records()[0]
	keys := map[string]bool{}
	for _, f := range got.Fields {
		keys[f.Key] = true
	}
	if !keys["db.driver"] || !keys["db.pool"] {
		t.Errorf("group prefix missing from fields: %+v", got.Fields)
	}
}

func TestErrorRecordsAtErrorLevelWithTheCause(t *testing.T) {
	records := capture(t)

	ctx := Start(context.Background(), "", "", "")
	Error(ctx, "store.write", errors.New("disk full"), "table", "sessions")

	got := records()[0]
	if got.Level != LevelError {
		t.Errorf("level = %v, want Error", got.Level)
	}
	var found bool
	for _, f := range got.Fields {
		if f.Key == "error" {
			found = true
			if s, _ := f.Val.(string); s != "disk full" {
				t.Errorf("error field = %v, want the cause", f.Val)
			}
		}
	}
	if !found {
		t.Errorf("no error field: %+v", got.Fields)
	}
}

func TestErrorWithNilCauseStillRecords(t *testing.T) {
	records := capture(t)

	ctx := Start(context.Background(), "", "", "")
	Error(ctx, "something.broke", nil)

	if got := records(); len(got) != 1 || got[0].Level != LevelError {
		t.Errorf("a nil cause should still record at Error: %+v", got)
	}
}

func TestCurrentActorReadsBackWhatWasSet(t *testing.T) {
	ctx := Start(context.Background(), "", "", "")

	if got := CurrentActor(ctx); got.ID != "" {
		t.Errorf("actor starts as %+v, want zero", got)
	}
	SetActor(ctx, Actor{ID: "42", Tenant: "7", Name: "kilo"})

	got := CurrentActor(ctx)
	if got.ID != "42" || got.Tenant != "7" || got.Name != "kilo" {
		t.Errorf("actor = %+v", got)
	}

	// Outside a trace it must not panic, background work calls this too.
	if got := CurrentActor(context.Background()); got.ID != "" {
		t.Errorf("actor outside a trace = %+v, want zero", got)
	}
}

// SetActor fills blanks rather than replacing wholesale, so middleware that
// knows only the user does not wipe a tenant resolved earlier.
func TestSetActorPartialUpdate(t *testing.T) {
	ctx := Start(context.Background(), "", "", "")

	SetActor(ctx, Actor{ID: "42", Tenant: "7"})
	SetActor(ctx, Actor{Name: "kilo"})

	got := CurrentActor(ctx)
	if got.ID != "42" || got.Tenant != "7" || got.Name != "kilo" {
		t.Errorf("actor = %+v, want all three retained", got)
	}
}

func TestSpanIDAndTraceparent(t *testing.T) {
	ctx := Start(context.Background(), "", "", "")

	traceID, spanID := TraceID(ctx), SpanID(ctx)
	if len(traceID) != 32 {
		t.Errorf("trace id %q is not 32 hex", traceID)
	}
	if len(spanID) != 16 {
		t.Errorf("span id %q is not 16 hex", spanID)
	}

	gotTrace, gotSpan, ok := ParseTraceparent(Traceparent(ctx))
	if !ok {
		t.Fatalf("Traceparent(ctx) = %q, which does not parse", Traceparent(ctx))
	}
	if gotTrace != traceID || gotSpan != spanID {
		t.Errorf("traceparent carries %s/%s, context holds %s/%s", gotTrace, gotSpan, traceID, spanID)
	}

	// Outside a trace these are empty rather than a panic.
	if TraceID(context.Background()) != "" || SpanID(context.Background()) != "" ||
		Traceparent(context.Background()) != "" {
		t.Error("correlation accessors returned a value outside a trace")
	}
}

func TestSessionRoundTrip(t *testing.T) {
	ctx := Start(context.Background(), "", "", "9f21aa")
	if got := Session(ctx); got != "9f21aa" {
		t.Errorf("session = %q", got)
	}

	SetSession(ctx, "changed")
	if got := Session(ctx); got != "changed" {
		t.Errorf("session after SetSession = %q", got)
	}

	// SetSession outside a trace starts one rather than dropping the id, so a
	// telemetry batch arriving without correlation is still attributable.
	fresh := SetSession(context.Background(), "abc123")
	if got := Session(fresh); got != "abc123" {
		t.Errorf("session on a fresh context = %q", got)
	}
}

func TestDebuggingReflectsSetDebug(t *testing.T) {
	capture(t)

	SetDebug(true)
	if !Debugging() {
		t.Error("Debugging() is false after SetDebug(true)")
	}
	SetDebug(false)
	if Debugging() {
		t.Error("Debugging() is true after SetDebug(false)")
	}
}

func TestNestIncreasesDepth(t *testing.T) {
	records := capture(t)

	ctx := Start(context.Background(), "", "", "")
	Step(ctx, "outer")
	Step(Nest(ctx), "inner")
	Step(Nest(Nest(ctx)), "innermost")

	got := records()
	for i, want := range []int{0, 1, 2} {
		if got[i].Depth != want {
			t.Errorf("record %d depth = %d, want %d", i, got[i].Depth, want)
		}
	}
}

func TestNewRecordCarriesContextCorrelation(t *testing.T) {
	ctx := Start(context.Background(), "", "", "9f21aa")
	SetActor(ctx, Actor{ID: "42", Tenant: "7"})

	r := NewRecord(ctx)
	if r.Trace != TraceID(ctx) || r.Span != SpanID(ctx) {
		t.Errorf("record correlation %s/%s does not match the context", r.Trace, r.Span)
	}
	if r.Actor.ID != "42" || r.Session != "9f21aa" {
		t.Errorf("record = %+v", r)
	}
	if r.Time.IsZero() {
		t.Error("record has no timestamp")
	}
}

func TestRecorderCollectsAndFilters(t *testing.T) {
	rec := NewRecorder()

	prev := std.Load()
	tr, err := Init(Options{Sinks: []Sink{rec}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tr.Close(); std.Store(prev) })

	ctx := Start(context.Background(), "", "", "")
	_, op := Begin(ctx, "auth.login")
	op.OK("AUTH_OK")

	if n := len(rec.Records()); n != 2 {
		t.Fatalf("collected %d records, want 2", n)
	}
	if got := rec.Find("AUTH_OK"); len(got) != 1 {
		t.Errorf("Find(AUTH_OK) returned %d, want 1", len(got))
	}
	if names := strings.Join(rec.Names(), ","); !strings.Contains(names, "auth.login") {
		t.Errorf("Names() = %q", names)
	}

	rec.Reset()
	if n := len(rec.Records()); n != 0 {
		t.Errorf("Reset left %d records", n)
	}
}

func TestJSONEncoderEmitsOneObjectPerLine(t *testing.T) {
	out := JSONEncoder{}.Encode(nil, Record{
		Level:   LevelInfo,
		Trace:   "0123456789abcdef0123456789abcdef",
		Name:    "auth.login",
		Outcome: "AUTH_OK",
		Status:  200,
		Fields:  []Field{{Key: "identifier", Val: "kilo\nforged"}},
	})

	s := string(out)
	if strings.Count(s, "\n") != 1 || !strings.HasSuffix(s, "\n") {
		t.Errorf("not exactly one line:\n%q", s)
	}
	if !strings.Contains(s, `"outcome":"AUTH_OK"`) {
		t.Errorf("outcome missing:\n%s", s)
	}
	if strings.Contains(s, "kilo\nforged") {
		t.Errorf("a newline survived into JSON output:\n%q", s)
	}
}
