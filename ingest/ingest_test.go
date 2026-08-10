package ingest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/griffinwebnet/sh-trail/httpmw"
	"github.com/griffinwebnet/sh-trail/trail"
)

func capture(t *testing.T) func() []trail.Record {
	t.Helper()
	rec := trail.NewRecorder()
	tr, err := trail.Init(trail.Options{Sinks: []trail.Sink{rec}})
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	return rec.Records
}

// post sends a batch through the real middleware stack, as a browser would.
func post(t *testing.T, body string, opts Options) *httptest.ResponseRecorder {
	t.Helper()
	h := httpmw.Wrap(Handler(opts))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/events", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// The most valuable events happen before anyone signs in.
func TestBatchAcceptedWithoutAuthentication(t *testing.T) {
	records := capture(t)

	body := `{"session":"9f21aa","events":[
		{"seq":1,"type":"ui.press","screen":"/","target":"btn-signin","label":"Sign in"},
		{"seq":2,"type":"ui.permission","screen":"/","fields":{"reason":"PERMISSION_DENIED_CAMERA"}}
	]}`
	if rec := post(t, body, Options{}); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}

	var ui []trail.Record
	for _, r := range records() {
		if r.Kind == trail.KindClient && strings.HasPrefix(r.Name, "ui.") {
			ui = append(ui, r)
		}
	}
	if len(ui) != 2 {
		t.Fatalf("got %d ui records, want 2", len(ui))
	}
	if ui[0].Name != "ui.press" {
		t.Errorf("name = %q, want ui.press", ui[0].Name)
	}
	if ui[1].Level != trail.LevelWarn {
		t.Errorf("a refused permission logged at %v, want Warn", ui[1].Level)
	}
}

// A press and the request it triggers must land on one trace.
func TestBrowserTraceIsContinued(t *testing.T) {
	records := capture(t)

	traceID, spanID := trail.NewTrace()
	body := `{"events":[{"seq":1,"type":"ui.press","target":"btn","traceparent":"` +
		trail.FormatTraceparent(traceID, spanID) + `"}]}`
	post(t, body, Options{})

	for _, r := range records() {
		if r.Name == "ui.press" {
			if r.Trace != traceID {
				t.Errorf("trace = %q, want the browser's %q", r.Trace, traceID)
			}
			if r.Parent != spanID {
				t.Errorf("parent = %q, want %q", r.Parent, spanID)
			}
			return
		}
	}
	t.Fatal("no ui.press record was emitted")
}

func TestHostileTraceparentIsIgnored(t *testing.T) {
	records := capture(t)

	body := `{"events":[{"seq":1,"type":"ui.press","traceparent":"00-zz-\nforged-01"}]}`
	post(t, body, Options{})

	for _, r := range records() {
		if strings.Contains(r.Trace, "forged") {
			t.Errorf("hostile traceparent was accepted: %q", r.Trace)
		}
	}
}

// A frontend must never break because its telemetry was rejected.
func TestMalformedInputNeverFailsTheClient(t *testing.T) {
	bodies := map[string]string{
		"malformed json":   `{not json`,
		"empty object":     `{}`,
		"null events":      `{"events":null}`,
		"empty batch":      `{"events":[]}`,
		"wrong field type": `{"events":"nope"}`,
		"missing fields":   `{"events":[{}]}`,
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			capture(t)
			if rec := post(t, body, Options{}); rec.Code != http.StatusNoContent {
				t.Errorf("status = %d, want 204", rec.Code)
			}
		})
	}
}

// An unknown type must not extend the trail's own vocabulary.
func TestUnknownEventTypeIsNormalised(t *testing.T) {
	records := capture(t)

	post(t, `{"events":[{"seq":1,"type":"http.out"}]}`, Options{})

	for _, r := range records() {
		if r.Kind == trail.KindClient && r.Name == "http.out" {
			t.Error("a client event impersonated a server record type")
		}
	}
}

func TestClientFieldsAreNamespaced(t *testing.T) {
	records := capture(t)

	post(t, `{"events":[{"seq":1,"type":"ui.press","fields":{"status":"forged"}}]}`, Options{})

	for _, r := range records() {
		if r.Name != "ui.press" {
			continue
		}
		for _, f := range r.Fields {
			if f.Key == "status" {
				t.Error("a client field collided with a package field name")
			}
		}
	}
}

func TestOversizedBatchIsTruncatedAndReported(t *testing.T) {
	records := capture(t)

	var sb strings.Builder
	sb.WriteString(`{"events":[`)
	for i := range DefaultMaxEvents + 50 {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`{"seq":1,"type":"ui.press","target":"t"}`)
	}
	sb.WriteString(`]}`)

	if rec := post(t, sb.String(), Options{}); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}

	ui, truncated := 0, false
	for _, r := range records() {
		if r.Name == "ui.press" {
			ui++
		}
		if r.Outcome == "EVENTS_TRUNCATED" {
			truncated = true
		}
	}
	if ui != DefaultMaxEvents {
		t.Errorf("kept %d events, want the %d cap", ui, DefaultMaxEvents)
	}
	// Silent truncation would read as "we saw everything", which is worse
	// than seeing nothing.
	if !truncated {
		t.Error("truncation was not reported")
	}
}

func TestClientDroppedIsReported(t *testing.T) {
	records := capture(t)

	post(t, `{"dropped":17,"events":[]}`, Options{})

	for _, r := range records() {
		if r.Outcome == "EVENTS_CLIENT_DROPPED" {
			return
		}
	}
	t.Error("a client-side buffer overflow was not reported")
}

func TestActorHookAttributesEvents(t *testing.T) {
	records := capture(t)

	post(t, `{"events":[{"seq":1,"type":"ui.press"}]}`, Options{
		Actor: func(*http.Request) trail.Actor { return trail.Actor{ID: "1234"} },
	})

	for _, r := range records() {
		if r.Name == "ui.press" && r.Actor.ID != "1234" {
			t.Errorf("actor = %q, want 1234", r.Actor.ID)
		}
	}
}

func TestAllowHookRejectsBatch(t *testing.T) {
	records := capture(t)

	rec := post(t, `{"events":[{"seq":1,"type":"ui.press"}]}`, Options{
		Allow: func(*http.Request) bool { return false },
	})
	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204 even when refused", rec.Code)
	}
	for _, r := range records() {
		if r.Name == "ui.press" {
			t.Error("events were ingested despite Allow returning false")
		}
	}
}
