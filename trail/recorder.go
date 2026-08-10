package trail

import "sync"

// Recorder is a Sink that keeps records in memory for assertions.
//
// It exists so applications can test their own instrumentation, that a
// handler really does emit AUTH_REJECTED_BAD_PASSWORD, that a password never
// reaches a record, without each one reinventing a collecting sink. This
// package's own tests use it too.
//
//	rec := trail.NewRecorder()
//	tr, _ := trail.Init(trail.Options{Sinks: []trail.Sink{rec}})
//	defer tr.Close()
//
//	... exercise the code ...
//
//	for _, r := range rec.Records() {
//	    if r.Outcome == "AUTH_OK" { ... }
//	}
type Recorder struct {
	mu      sync.Mutex
	records []Record
}

func NewRecorder() *Recorder { return &Recorder{} }

func (r *Recorder) Write(rec Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, rec)
	return nil
}

func (r *Recorder) Close() error { return nil }

// Records returns a copy, so a caller iterating it cannot race with a
// background goroutine still emitting.
func (r *Recorder) Records() []Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Record(nil), r.records...)
}

// Find returns the records whose Outcome matches, the usual assertion.
func (r *Recorder) Find(outcome string) []Record {
	var out []Record
	for _, rec := range r.Records() {
		if rec.Outcome == outcome {
			out = append(out, rec)
		}
	}
	return out
}

// Names returns each record's name, for a readable failure message when an
// assertion misses.
func (r *Recorder) Names() []string {
	recs := r.Records()
	out := make([]string, 0, len(recs))
	for _, rec := range recs {
		out = append(out, rec.Name)
	}
	return out
}

func (r *Recorder) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = nil
}
