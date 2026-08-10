package trail

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// capture installs a trail whose only sink collects records, and returns an
// accessor. Tests are serial by nature because the trail is process-wide.
func capture(t *testing.T) func() []Record {
	t.Helper()
	rec := NewRecorder()
	prev := std.Load()
	tr, err := Init(Options{Service: "test", Sinks: []Sink{rec}})
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() {
		_ = tr.Close()
		std.Store(prev)
	})
	return rec.Records
}

func TestRefNeverExposesTheSecret(t *testing.T) {
	const secret = "FiWjYjf2qUUfsBzNvHbB2mNDS17bfLFBH7BLmgvCyHQ"

	ref := Ref(secret)
	if len(ref) != 8 {
		t.Errorf("Ref has length %d, want 8", len(ref))
	}
	if strings.Contains(secret, ref) {
		t.Errorf("Ref %q is a substring of the secret; it must be a digest", ref)
	}
	if again := Ref(secret); again != ref {
		t.Errorf("Ref is not stable: %q then %q", ref, again)
	}
	if Ref("") != "" {
		t.Error("Ref of empty should be empty, not a digest of nothing")
	}
}

// A newline in a field value would let a caller forge an entire record
// including a fake AUTH_OK attributed to someone else.
func TestFieldValuesCannotForgeARecord(t *testing.T) {
	forged := "evil\n2026-01-01 00:00:00.000 INFO  trace=00000000 user=1 tenant=1  http.out AUTH_OK"

	out := TextEncoder{}.Encode(nil, Record{
		Time:   time.Now(),
		Level:  LevelInfo,
		Name:   "auth.login",
		Fields: []Field{{Key: "identifier", Val: forged}},
	})

	if n := bytes.Count(out, []byte("\n")); n != 1 {
		t.Errorf("one record produced %d newlines, want 1:\n%s", n, out)
	}
	if !bytes.Contains(out, []byte(`\n`)) {
		t.Errorf("newline was not escaped:\n%s", out)
	}
}

// Request paths reach the record name unescaped, so names need the same
// defence even though they are not quoted merely for containing spaces.
func TestNamesWithControlCharactersAreQuoted(t *testing.T) {
	out := TextEncoder{}.Encode(nil, Record{
		Time:  time.Now(),
		Level: LevelInfo,
		Name:  "GET /api/v1/\nforged",
	})
	if n := bytes.Count(out, []byte("\n")); n != 1 {
		t.Errorf("control character in a name broke the line:\n%q", out)
	}
}

func TestNamesAreNotQuotedForSpaces(t *testing.T) {
	out := string(TextEncoder{}.Encode(nil, Record{
		Time:    time.Now(),
		Level:   LevelInfo,
		Name:    "POST /api/v1/auth/login",
		Outcome: "AUTH_OK",
	}))
	if !strings.Contains(out, "POST /api/v1/auth/login AUTH_OK") {
		t.Errorf("name or outcome was mangled:\n%s", out)
	}
}

func TestTraceparentRoundTrip(t *testing.T) {
	traceID, spanID := NewTrace()
	h := FormatTraceparent(traceID, spanID)

	gotTrace, gotSpan, ok := ParseTraceparent(h)
	if !ok {
		t.Fatalf("ParseTraceparent(%q) rejected our own output", h)
	}
	if gotTrace != traceID || gotSpan != spanID {
		t.Errorf("round trip gave %s/%s, want %s/%s", gotTrace, gotSpan, traceID, spanID)
	}
}

func TestParseTraceparentRejectsHostileInput(t *testing.T) {
	valid := FormatTraceparent(NewTrace())

	bad := []string{
		"",
		"garbage",
		"00-tooshort-0000000000000001-01",
		"01-" + strings.Repeat("a", 32) + "-" + strings.Repeat("b", 16) + "-01", // bad version
		"00-" + strings.Repeat("0", 32) + "-" + strings.Repeat("b", 16) + "-01", // all-zero trace
		"00-" + strings.Repeat("a", 32) + "-" + strings.Repeat("0", 16) + "-01", // all-zero span
		"00-" + strings.Repeat("A", 32) + "-" + strings.Repeat("b", 16) + "-01", // uppercase
		"00-" + strings.Repeat("a", 32) + "-" + strings.Repeat("b", 16) + "-01\nforged",
	}
	for _, in := range bad {
		if _, _, ok := ParseTraceparent(in); ok {
			t.Errorf("accepted hostile traceparent %q", in)
		}
	}
	if _, _, ok := ParseTraceparent(valid); !ok {
		t.Error("rejected a valid traceparent")
	}
}

func TestShortTracePrefix(t *testing.T) {
	traceID, _ := NewTrace()
	r := Record{Trace: traceID}
	if !strings.HasPrefix(traceID, r.Short()) {
		t.Errorf("short form %q is not a prefix of %q", r.Short(), traceID)
	}
}

func TestStepNestsUnderItsOperation(t *testing.T) {
	records := capture(t)

	ctx := Start(context.Background(), "", "", "")
	ctx, op := Begin(ctx, "auth.login")
	Step(ctx, "store.user_lookup ok", "rows", 1)

	_, inner := Begin(ctx, "session.create")
	inner.OK("SESSION_CREATED")

	op.OK("AUTH_OK")

	got := records()
	want := []struct {
		name  string
		depth int
	}{
		{"auth.login started", 0},
		{"store.user_lookup ok", 1},
		{"session.create started", 1},
		{"session.create", 1},
		{"auth.login", 0},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d records, want %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i].Name != w.name {
			t.Errorf("record %d name = %q, want %q", i, got[i].Name, w.name)
		}
		if got[i].Depth != w.depth {
			t.Errorf("record %d depth = %d, want %d", i, got[i].Depth, w.depth)
		}
		if got[i].Trace == "" {
			t.Errorf("record %d lost the trace id", i)
		}
	}
}

// An operation that returns early must still close, or the trail shows an
// action starting and never finishing.
func TestOpEndClosesAnUnfinishedOperation(t *testing.T) {
	records := capture(t)

	func() {
		ctx := Start(context.Background(), "", "", "")
		_, op := Begin(ctx, "auth.login")
		defer op.End()
	}()

	got := records()
	last := got[len(got)-1]
	if last.Outcome != "INCOMPLETE" {
		t.Errorf("outcome = %q, want INCOMPLETE", last.Outcome)
	}
}

func TestOpEndAfterOutcome(t *testing.T) {
	records := capture(t)

	ctx := Start(context.Background(), "", "", "")
	_, op := Begin(ctx, "auth.login")
	op.OK("AUTH_OK")
	op.End()

	got := records()
	if len(got) != 2 {
		t.Fatalf("got %d records, want 2 (start + one close)", len(got))
	}
	if got[1].Outcome != "AUTH_OK" {
		t.Errorf("End overwrote the recorded outcome: %q", got[1].Outcome)
	}
}

// Identity is learned part-way through a request. Because state is shared by
// pointer, records emitted after SetActor carry it.
func TestActorAppearsOnRecordsAfterItIsKnown(t *testing.T) {
	records := capture(t)

	ctx := Start(context.Background(), "", "", "")
	Step(ctx, "before")
	SetActor(ctx, Actor{ID: "42", Tenant: "7"})
	Step(ctx, "after")

	got := records()
	if got[0].Actor.ID != "" {
		t.Errorf("actor appeared before it was known: %q", got[0].Actor.ID)
	}
	if got[1].Actor.ID != "42" || got[1].Actor.Tenant != "7" {
		t.Errorf("actor = %+v, want ID 42 tenant 7", got[1].Actor)
	}
}

func TestOutcomeIsReadableByTheMiddleware(t *testing.T) {
	capture(t)

	ctx := Start(context.Background(), "", "", "")
	if got := CurrentOutcome(ctx); got != "" {
		t.Errorf("outcome starts as %q, want empty", got)
	}
	Outcome(ctx, "AUTH_REJECTED_BAD_PASSWORD")
	if got := CurrentOutcome(ctx); got != "AUTH_REJECTED_BAD_PASSWORD" {
		t.Errorf("outcome = %q", got)
	}
}

func TestLevelFiltering(t *testing.T) {
	records := capture(t)
	SetLevel(LevelWarn)
	t.Cleanup(func() { SetLevel(LevelDebug) })

	ctx := Start(context.Background(), "", "", "")
	Step(ctx, "debug detail")
	Warn(ctx, "something odd")

	got := records()
	if len(got) != 1 {
		t.Fatalf("got %d records, want 1 (debug should be filtered)", len(got))
	}
	if got[0].Name != "something odd" {
		t.Errorf("wrong record survived: %q", got[0].Name)
	}
}

// The debug mirror must be an extra destination, not a different code path.
func TestDebugMirrorIsAnExtraSink(t *testing.T) {
	var buf bytes.Buffer

	prev := std.Load()
	tr, err := Init(Options{Service: "test"})
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close(); std.Store(prev) })

	tr.mu.Lock()
	tr.stdout = NewWriterSink(&buf, TextEncoder{})
	tr.mu.Unlock()

	ctx := Start(context.Background(), "", "", "")

	SetDebug(false)
	Info(ctx, "quiet")
	if buf.Len() != 0 {
		t.Errorf("mirror wrote while disabled:\n%s", buf.String())
	}

	SetDebug(true)
	Info(ctx, "loud")
	if !strings.Contains(buf.String(), "loud") {
		t.Errorf("mirror did not write while enabled:\n%s", buf.String())
	}
	if strings.Contains(buf.String(), "quiet") {
		t.Error("mirror retroactively emitted a record from while it was off")
	}
}

func TestSinkErrorsDoNotPropagate(t *testing.T) {
	prev := std.Load()
	tr, err := Init(Options{
		Sinks: []Sink{FuncSink(func(Record) error { return context.Canceled })},
	})
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close(); std.Store(prev) })

	// A failing sink must not panic or block; there is nowhere useful to
	// report a logging failure to.
	ctx := Start(context.Background(), "", "", "")
	Info(ctx, "still fine")
}

func TestConcurrentTraces(t *testing.T) {
	records := capture(t)

	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := Start(context.Background(), "", "", "")
			SetActor(ctx, Actor{ID: "7"})
			Step(ctx, "work")
		}()
	}
	wg.Wait()

	got := records()
	if len(got) != 50 {
		t.Fatalf("got %d records, want 50", len(got))
	}
	seen := make(map[string]struct{}, len(got))
	for _, r := range got {
		if r.Actor.ID != "7" {
			t.Fatalf("record lost its actor: %+v", r.Actor)
		}
		if _, dup := seen[r.Trace]; dup {
			t.Fatalf("two goroutines shared trace %s", r.Trace)
		}
		seen[r.Trace] = struct{}{}
	}
}

func TestOddArgCount(t *testing.T) {
	records := capture(t)

	ctx := Start(context.Background(), "", "", "")
	Step(ctx, "odd", "key_with_no_value")

	got := records()[0]
	if len(got.Fields) != 1 || got.Fields[0].Key != "key_with_no_value" {
		t.Errorf("a dangling key should be kept so the mistake is visible: %+v", got.Fields)
	}
}

func TestParseLevel(t *testing.T) {
	cases := map[string]Level{
		"": LevelDebug, "debug": LevelDebug,
		"info": LevelInfo, "WARN": LevelWarn, "error": LevelError,
	}
	for in, want := range cases {
		got, ok := ParseLevel(in)
		if !ok || got != want {
			t.Errorf("ParseLevel(%q) = %v ok=%v, want %v", in, got, ok, want)
		}
	}
	if _, ok := ParseLevel("chatty"); ok {
		t.Error("accepted an unknown level")
	}
}
