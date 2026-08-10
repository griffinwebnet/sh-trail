package httpmw

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

// serve runs one request through a wrapped mux and returns the response.
func serve(t *testing.T, mux http.Handler, req *http.Request, opts ...Options) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	Wrap(mux, opts...).ServeHTTP(rec, req)
	return rec
}

// The whole point of the design: a route nobody instrumented is still covered.
func TestEveryRouteInstrumented(t *testing.T) {
	records := capture(t)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	// Registered later, by someone who never read the docs.
	mux.HandleFunc("POST /api/v1/webhook", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})

	serve(t, mux, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	serve(t, mux, httptest.NewRequest(http.MethodPost, "/api/v1/webhook", nil))

	got := records()
	if len(got) != 2 {
		t.Fatalf("got %d records, want 2, every route must be covered", len(got))
	}
	for _, r := range got {
		if r.Kind != trail.KindRequestOut {
			t.Errorf("kind = %q, want %q", r.Kind, trail.KindRequestOut)
		}
		if r.Trace == "" {
			t.Error("record has no trace id")
		}
	}
	if got[1].Status != http.StatusAccepted {
		t.Errorf("status = %d, want %d", got[1].Status, http.StatusAccepted)
	}
}

// Route templates, not raw paths, otherwise every id is its own line item.
func TestRecordsUseTheRouteTemplate(t *testing.T) {
	records := capture(t)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/sites/{id}", func(w http.ResponseWriter, _ *http.Request) {})

	serve(t, mux, httptest.NewRequest(http.MethodGet, "/api/v1/sites/42", nil))
	serve(t, mux, httptest.NewRequest(http.MethodGet, "/api/v1/sites/97", nil))

	got := records()
	for _, r := range got {
		if !strings.Contains(r.Name, "{id}") {
			t.Errorf("name = %q, want the route template", r.Name)
		}
	}
	if got[0].Name != got[1].Name {
		t.Errorf("two requests to one route produced different names: %q vs %q", got[0].Name, got[1].Name)
	}
}

func TestTraceIsEchoedToTheClient(t *testing.T) {
	capture(t)

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(http.ResponseWriter, *http.Request) {})

	rec := serve(t, mux, httptest.NewRequest(http.MethodGet, "/", nil))

	id := rec.Header().Get(HeaderTraceID)
	if len(id) != 32 {
		t.Errorf("X-Trace-Id = %q, want 32 hex characters", id)
	}
	tp := rec.Header().Get(HeaderTraceparent)
	if _, _, ok := trail.ParseTraceparent(tp); !ok {
		t.Errorf("traceparent %q is not valid", tp)
	}
}

// This is what ties a button press in a browser to the request it caused.
func TestInboundTraceparentIsContinued(t *testing.T) {
	records := capture(t)

	traceID, spanID := trail.NewTrace()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(http.ResponseWriter, *http.Request) {})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(HeaderTraceparent, trail.FormatTraceparent(traceID, spanID))
	serve(t, mux, req)

	got := records()[0]
	if got.Trace != traceID {
		t.Errorf("trace = %q, want the caller's %q", got.Trace, traceID)
	}
	if got.Parent != spanID {
		t.Errorf("parent = %q, want the caller's span %q", got.Parent, spanID)
	}
}

func TestHostileTraceparentIsReplaced(t *testing.T) {
	records := capture(t)

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(http.ResponseWriter, *http.Request) {})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(HeaderTraceparent, "00-not-hex-\n-forged")
	serve(t, mux, req)

	got := records()[0]
	if strings.Contains(got.Trace, "forged") || len(got.Trace) != 32 {
		t.Errorf("hostile traceparent was not replaced: %q", got.Trace)
	}
}

// An outcome set anywhere inside a handler surfaces on the closing record,
// without the handler threading it back out.
func TestHandlerOutcomeSurfacesOnTheClosingRecord(t *testing.T) {
	records := capture(t)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		trail.Outcome(r.Context(), "AUTH_REJECTED_BAD_PASSWORD")
		w.WriteHeader(http.StatusUnauthorized)
	})

	serve(t, mux, httptest.NewRequest(http.MethodPost, "/login", nil))

	got := records()[0]
	if got.Outcome != "AUTH_REJECTED_BAD_PASSWORD" {
		t.Errorf("outcome = %q", got.Outcome)
	}
	if got.Level != trail.LevelWarn {
		t.Errorf("level = %v, want Warn for a 4xx", got.Level)
	}
}

// Identity resolved inside the handler must reach the closing record, the
// reason correlation state is shared by pointer.
func TestActorFromHandler(t *testing.T) {
	records := capture(t)

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		trail.SetActor(r.Context(), trail.Actor{ID: "1234", Tenant: "7"})
	})

	serve(t, mux, httptest.NewRequest(http.MethodGet, "/", nil))

	got := records()[0]
	if got.Actor.ID != "1234" || got.Actor.Tenant != "7" {
		t.Errorf("actor = %+v, want ID 1234 tenant 7", got.Actor)
	}
}

func TestHandlerRecordsNestUnderTheRequest(t *testing.T) {
	records := capture(t)

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		trail.Step(r.Context(), "store.lookup ok")
	})

	serve(t, mux, httptest.NewRequest(http.MethodGet, "/", nil))

	got := records()
	if got[0].Depth != 1 {
		t.Errorf("handler step depth = %d, want 1 (indented under its request)", got[0].Depth)
	}
	if got[1].Depth != 0 {
		t.Errorf("request record depth = %d, want 0", got[1].Depth)
	}
}

func TestStatusLevels(t *testing.T) {
	cases := []struct {
		status int
		want   trail.Level
	}{
		{http.StatusOK, trail.LevelInfo},
		{http.StatusUnauthorized, trail.LevelWarn},
		{http.StatusInternalServerError, trail.LevelError},
	}
	for _, tc := range cases {
		records := capture(t)
		mux := http.NewServeMux()
		mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
		})
		serve(t, mux, httptest.NewRequest(http.MethodGet, "/", nil))

		if got := records()[0].Level; got != tc.want {
			t.Errorf("status %d logged at %v, want %v", tc.status, got, tc.want)
		}
	}
}

func TestSkipSuppressesInstrumentationButStillServes(t *testing.T) {
	records := capture(t)

	mux := http.NewServeMux()
	served := false
	mux.HandleFunc("/health", func(http.ResponseWriter, *http.Request) { served = true })

	serve(t, mux, httptest.NewRequest(http.MethodGet, "/health", nil), Options{
		Skip: func(r *http.Request) bool { return r.URL.Path == "/health" },
	})

	if !served {
		t.Error("skipped request was not served")
	}
	if n := len(records()); n != 0 {
		t.Errorf("got %d records for a skipped request, want 0", n)
	}
}

// A handler that never writes still gets a status.
func TestSilentHandlerRecordsOK(t *testing.T) {
	records := capture(t)

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(http.ResponseWriter, *http.Request) {})
	serve(t, mux, httptest.NewRequest(http.MethodGet, "/", nil))

	if got := records()[0].Status; got != http.StatusOK {
		t.Errorf("status = %d, want 200", got)
	}
}
