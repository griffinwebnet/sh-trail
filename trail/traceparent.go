package trail

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
)

// W3C Trace Context. The header format is:
//
//	traceparent: 00-<32 hex trace-id>-<16 hex span-id>-<2 hex flags>
//
// Ids are generated in this format from the outset so that adopting
// OpenTelemetry later is a matter of adding an exporter, not rewriting every
// call site. Nothing here depends on OpenTelemetry being present. I just figured
// someone out there might be using it and there's no reason these can't be wired
// together.
const (
	HeaderTraceparent = "traceparent"

	traceIDLen = 32
	spanIDLen  = 16
	tpVersion  = "00"
	tpSampled  = "01"
)

// NewTrace starts a new trace (obviously) and returns its root span.
func NewTrace() (traceID, spanID string) {
	return randomHex(traceIDLen / 2), randomHex(spanIDLen / 2)
}

// NewSpan returns a fresh span id within an existing trace.
func NewSpan() string { return randomHex(spanIDLen / 2) }

// ParseTraceparent extracts the trace and span ids from an inbound header.
//
// Malformed values are rejected rather than repaired: the trace id is printed
// on every line of the request, so accepting arbitrary text would let a caller
// inject newlines and forge records. An all-zero id is invalid per the spec
// and is also refused.
func ParseTraceparent(h string) (traceID, spanID string, ok bool) {
	parts := strings.Split(strings.TrimSpace(h), "-")
	if len(parts) != 4 {
		return "", "", false
	}
	if parts[0] != tpVersion {
		return "", "", false
	}
	if !validHex(parts[1], traceIDLen) || !validHex(parts[2], spanIDLen) {
		return "", "", false
	}
	// The flags field is validated even though its value is unused: without
	// this, anything at all could ride along after the final dash and the
	// header would still be accepted. Sub-Optimal.
	if !validHex(parts[3], 2) {
		return "", "", false
	}
	if isZero(parts[1]) || isZero(parts[2]) {
		return "", "", false
	}
	return parts[1], parts[2], true
}

// FormatTraceparent renders a header value for propagation downstream.
func FormatTraceparent(traceID, spanID string) string {
	return tpVersion + "-" + traceID + "-" + spanID + "-" + tpSampled
}

// validHex reports whether s is exactly n lowercase hex characters.
func validHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func isZero(s string) bool {
	for i := range len(s) {
		if s[i] != '0' {
			return false
		}
	}
	return true
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand does not fail in practice; a fixed value is still
		// preferable to panicking inside a logging call.
		for i := range b {
			b[i] = 0x11
		}
	}
	return hex.EncodeToString(b)
}

func lower(s string) string { return strings.ToLower(s) }
