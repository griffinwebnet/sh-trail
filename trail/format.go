package trail

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Encoder turns a record into bytes, including the trailing newline.
// Implementations must guarantee exactly one line per record.
// See appendValue.
type Encoder interface {
	Encode(buf []byte, r Record) []byte
}

const timeLayout = "2006-01-02 15:04:05.000"

// Fixed column widths keep the message column aligned so the file stays
// scannable. Values wider than this push the line out rather than being
// truncated and a cut-off user id is worse than a ragged column becasue
// youd be missing important data which is what we call "sub-optimal" in
// the biz. We never want  to be sub-optimal.
const (
	widthLevel  = 5
	widthTrace  = shortTraceLen
	widthActor  = 8
	widthTenant = 6
)

// TextEncoder produces the human-readable format:
//
//	2026-08-07 19:18:37.344 INFO  trace=a1b2c3d4 user=1234     tenant=7       auth.login AUTH_OK took=68.2ms
//	2026-08-07 19:18:37.345 DEBUG trace=a1b2c3d4 user=1234     tenant=7       ├─ store.user_lookup ok rows=1
//
// You can change this format if you like, I based it off the debug trail
// from a software I used to support for an MSP customer and found it's audit
// trailing ot be some of the best I'd ever seen so I modeled this library
// after that format. It's not for everyone but it's OSS so feel free to
// tinker with it to suit your layout preferences if you're so inclined.
type TextEncoder struct{}

func (TextEncoder) Encode(buf []byte, r Record) []byte {
	buf = r.Time.AppendFormat(buf, timeLayout)
	buf = append(buf, ' ')
	buf = appendPad(buf, r.Level.String(), widthLevel)

	buf = append(buf, " trace="...)
	buf = appendPad(buf, orDash(r.Short()), widthTrace)
	buf = append(buf, " user="...)
	buf = appendPad(buf, orDash(r.Actor.ID), widthActor)
	buf = append(buf, " tenant="...)
	buf = appendPad(buf, orDash(r.Actor.Tenant), widthTenant)
	if r.Session != "" {
		buf = append(buf, " ses="...)
		buf = appendValue(buf, r.Session)
	}

	buf = append(buf, "  "...)
	buf = append(buf, indent(r.Depth)...)
	buf = appendMessage(buf, r.Name)
	if r.Outcome != "" {
		buf = append(buf, ' ')
		buf = appendMessage(buf, r.Outcome)
	}

	if r.Status != 0 {
		buf = appendKV(buf, "status", r.Status)
	}
	if r.Bytes != 0 {
		buf = appendKV(buf, "bytes", r.Bytes)
	}
	for _, f := range r.Fields {
		buf = appendKV(buf, f.Key, f.Val)
	}
	if r.Duration != 0 {
		buf = appendKV(buf, "took", r.Duration)
	}
	return append(buf, '\n')
}

// JSONEncoder emits one JSON object per line, for machine consumption.
// This is hand-rolled rather than encoding/json so the package keeps
// zero dependencies and one allocation path because arbitrary design
// decision reasons. Might change my mind later who knows?
type JSONEncoder struct{}

func (JSONEncoder) Encode(buf []byte, r Record) []byte {
	buf = append(buf, `{"time":`...)
	buf = strconv.AppendQuote(buf, r.Time.Format(time.RFC3339Nano))
	buf = appendJSONString(buf, "level", r.Level.String())
	buf = appendJSONString(buf, "trace", r.Trace)
	buf = appendJSONString(buf, "span", r.Span)
	buf = appendJSONString(buf, "parent", r.Parent)
	buf = appendJSONString(buf, "session", r.Session)
	buf = appendJSONString(buf, "user", r.Actor.ID)
	buf = appendJSONString(buf, "tenant", r.Actor.Tenant)
	buf = appendJSONString(buf, "kind", r.Kind)
	buf = appendJSONString(buf, "name", r.Name)
	buf = appendJSONString(buf, "outcome", r.Outcome)
	if r.Status != 0 {
		buf = append(buf, `,"status":`...)
		buf = strconv.AppendInt(buf, int64(r.Status), 10)
	}
	if r.Duration != 0 {
		buf = append(buf, `,"took_ms":`...)
		buf = strconv.AppendFloat(buf, float64(r.Duration)/float64(time.Millisecond), 'f', 3, 64)
	}
	for _, f := range r.Fields {
		buf = appendJSONString(buf, f.Key, valueString(f.Val))
	}
	return append(buf, '}', '\n')
}

func appendJSONString(buf []byte, key, val string) []byte {
	if val == "" {
		return buf
	}
	buf = append(buf, ',')
	buf = strconv.AppendQuote(buf, key)
	buf = append(buf, ':')
	return strconv.AppendQuote(buf, val)
}

func appendKV(buf []byte, key string, val any) []byte {
	buf = append(buf, ' ')
	buf = append(buf, key...)
	buf = append(buf, '=')
	return appendValue(buf, valueString(val))
}

func valueString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case time.Duration:
		return formatDuration(t)
	case time.Time:
		return t.Format(timeLayout)
	case error:
		return t.Error()
	case bool:
		return strconv.FormatBool(t)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		return strconv.FormatFloat(t, 'g', -1, 64)
	case nil:
		return ""
	default:
		return fmt.Sprint(v)
	}
}

// formatDuration cuts Go's precision down to something you can actually read at a
// glance. 4.1ms, not 4.106482ms. Nobody has ever needed those extra digits.
//
// I can' put this reasoning any more succinctly then Data did to Cmdr Riker in TNG S4E10:
// "I have discovered, sir, a certain level of impatience when I calculate a
// lengthy time interval to the nearest second."
//
// Anything over a minute falls back to Go's own notation, because 2592000.00s
// is a session TTL that took me an embarrassingly long time to recognise as
// 720h0m0s. Damn you Data if you werent spot on.
func formatDuration(d time.Duration) string {
	switch {
	case d < time.Microsecond:
		return d.String()
	case d < time.Millisecond:
		return strconv.FormatFloat(float64(d)/float64(time.Microsecond), 'f', 1, 64) + "µs"
	case d < time.Second:
		return strconv.FormatFloat(float64(d)/float64(time.Millisecond), 'f', 1, 64) + "ms"
	case d < time.Minute:
		return strconv.FormatFloat(d.Seconds(), 'f', 2, 64) + "s"
	default:
		return d.Truncate(time.Second).String()
	}
}

// appendValue quotes anything that could break one-record-per-line.
//
// I can't emphasize this enough: DONT "simplify" this. Seriously.
// Usernames, user agents and button labels all come from outside the logger,
// and a raw newline in any of them lets somebody write their own log line.
// Including a very convincing AUTH_OK with your name on it. Sub-Optimal.
// There's a test for it. Leave it alone.
func appendValue(buf []byte, s string) []byte {
	if s == "" {
		return append(buf, `""`...)
	}
	if needsQuote(s) {
		return strconv.AppendQuote(buf, s)
	}
	return append(buf, s...)
}

func needsQuote(s string) bool {
	for i := range len(s) {
		c := s[i]
		if c <= ' ' || c == '"' || c == '=' || c == '\\' || c == 0x7f {
			return true
		}
	}
	return false
}

// appendMessage writes a name or outcome. Unlike a value it is not quoted for
// containing spaces. These read as prose but anything that could break the
// line still forces quoting. Request paths reach here, so this is not
// theoretical.
func appendMessage(buf []byte, s string) []byte {
	for i := range len(s) {
		if c := s[i]; c < ' ' || c == '"' || c == 0x7f {
			return strconv.AppendQuote(buf, s)
		}
	}
	return append(buf, s...)
}

func appendPad(buf []byte, s string, width int) []byte {
	buf = append(buf, s...)
	for i := len(s); i < width; i++ {
		buf = append(buf, ' ')
	}
	return buf
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// indent renders nesting: depth 1 is a child of the record above it.
func indent(depth int) string {
	switch {
	case depth <= 0:
		return ""
	case depth == 1:
		return "├─ "
	default:
		return strings.Repeat("│  ", depth-1) + "├─ "
	}
}
