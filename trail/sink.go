package trail

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

// Sink receives every record the trail emits.
//
// This is the extension point. The package ships a file sink and a stdout
// sink; an application that wants a durable audit table implements this
// interface, filters for the records worth keeping (normally those carrying an
// Outcome), and writes its own schema. The package defines no table.
//
// Write must not panic and should not block for long, it runs inline with the
// request that produced the record.
type Sink interface {
	Write(Record) error
	Close() error
}

// WriterSink writes encoded records to any io.Writer.
type WriterSink struct {
	mu  sync.Mutex
	w   io.Writer
	enc Encoder
}

// NewWriterSink wraps w. A nil encoder means the human-readable text format.
func NewWriterSink(w io.Writer, enc Encoder) *WriterSink {
	if enc == nil {
		enc = TextEncoder{}
	}
	return &WriterSink{w: w, enc: enc}
}

func (s *WriterSink) Write(r Record) error {
	buf := s.enc.Encode(nil, r)

	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.w.Write(buf)
	return err
}

func (s *WriterSink) Close() error { return nil }

// StdoutSink is the debug mirror: the same records, same encoding, one extra
// destination.
func StdoutSink(enc Encoder) *WriterSink { return NewWriterSink(os.Stdout, enc) }

// FileSink appends to a file you can grep directly.
//
// Rotation is not implemented here. That wasnt an oopsie. Reopen lets logrotate use its
// `create` mode, rename the file, signal the process, carry on writing which loses no
// writes, unlike `copytruncate`. And, bonus, it also needs no dependencies. YAY.
type FileSink struct {
	mu   sync.Mutex
	f    *os.File
	path string
	enc  Encoder
}

func NewFileSink(path string, enc Encoder) (*FileSink, error) {
	if enc == nil {
		enc = TextEncoder{}
	}
	f, err := openAppend(path)
	if err != nil {
		return nil, fmt.Errorf("trail: open %s: %w", path, err)
	}
	return &FileSink{f: f, path: path, enc: enc}, nil
}

func (s *FileSink) Write(r Record) error {
	buf := s.enc.Encode(nil, r)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return errors.New("trail: file sink is closed")
	}
	_, err := s.f.Write(buf)
	return err
}

// Reopen closes and reopens the file. Wire this to SIGHUP.
func (s *FileSink) Reopen() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var errs []error
	if s.f != nil {
		if err := s.f.Close(); err != nil {
			errs = append(errs, err)
		}
		s.f = nil
	}
	f, err := openAppend(s.path)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	s.f = f
	return errors.Join(errs...)
}

func (s *FileSink) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return nil
	}
	err := s.f.Close()
	s.f = nil
	return err
}

func openAppend(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o640)
}

// FuncSink adapts a plain function, for tests and for small application sinks
// that do not need any state.
type FuncSink func(Record) error

func (f FuncSink) Write(r Record) error { return f(r) }
func (f FuncSink) Close() error         { return nil }
