// Package trace validates W3C trace headers and derives the server-side trace
// context used for an accepted task. Trace headers are correlation metadata
// only: they never authenticate a requester or select a tenant.
package trace

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"regexp"
	"strings"
)

// MaxTracestateLen is the W3C limit for the tracestate header value.
const MaxTracestateLen = 512

// Context is a W3C trace context in header form.
type Context struct {
	// Traceparent is the canonical header: 00-<32 hex trace>-<16 hex span>-<2 hex flags>.
	Traceparent string
	// Tracestate is optional and already validated. Empty when absent or dropped.
	Tracestate string
}

// TraceID returns the 32-character trace identifier, or "" for an empty context.
func (c Context) TraceID() string {
	if len(c.Traceparent) != 55 {
		return ""
	}
	return c.Traceparent[3:35]
}

// SpanID returns the 16-character span identifier, or "" for an empty context.
func (c Context) SpanID() string {
	if len(c.Traceparent) != 55 {
		return ""
	}
	return c.Traceparent[36:52]
}

var traceparentRE = regexp.MustCompile(`^00-([0-9a-f]{32})-([0-9a-f]{16})-([0-9a-f]{2})$`)

var tracestateMemberRE = regexp.MustCompile(`^[a-z0-9_*/@-]{1,256}=[\x21-\x2b\x2d-\x3c\x3e-\x7e]{0,255}$`)

// ParseTraceparent validates the W3C traceparent syntax. Only version 00 is
// accepted; version ff is prohibited; all-zero trace or span IDs are rejected.
func ParseTraceparent(value string) (Context, bool) {
	m := traceparentRE.FindStringSubmatch(value)
	if m == nil {
		return Context{}, false
	}
	if m[1] == strings.Repeat("0", 32) || m[2] == strings.Repeat("0", 16) {
		return Context{}, false
	}
	return Context{Traceparent: value}, true
}

// ValidTracestate reports whether a tracestate value is syntactically valid.
// Invalid tracestate is dropped independently of a valid traceparent.
func ValidTracestate(value string) bool {
	if value == "" || len(value) > MaxTracestateLen {
		return false
	}
	members := strings.Split(value, ",")
	if len(members) > 32 {
		return false
	}
	for _, raw := range members {
		member := strings.Trim(raw, " \t")
		if member == "" || !tracestateMemberRE.MatchString(member) {
			return false
		}
	}
	return true
}

// Derive builds the server-side context for an accepted request. A valid
// inbound traceparent keeps its trace ID and receives a fresh local span ID.
// A missing or invalid traceparent starts a new trace root. Tracestate is kept
// only when it is valid. random supplies identifiers; pass nil for crypto/rand.
func Derive(traceparent, tracestate string, random io.Reader) (Context, error) {
	if random == nil {
		random = rand.Reader
	}
	inbound, ok := ParseTraceparent(traceparent)
	flags := "01"
	traceID := ""
	if ok {
		traceID = inbound.TraceID()
		flags = traceparent[53:55]
	} else {
		b := make([]byte, 16)
		if _, err := io.ReadFull(random, b); err != nil {
			return Context{}, err
		}
		traceID = hex.EncodeToString(b)
		if traceID == strings.Repeat("0", 32) {
			return Context{}, errors.New("trace: random source produced zero trace id")
		}
	}
	spanID, err := freshSpanID(random)
	if err != nil {
		return Context{}, err
	}
	out := Context{Traceparent: "00-" + traceID + "-" + spanID + "-" + flags}
	if tracestate != "" && ValidTracestate(tracestate) {
		out.Tracestate = tracestate
	}
	return out, nil
}

func freshSpanID(random io.Reader) (string, error) {
	for i := 0; i < 8; i++ {
		b := make([]byte, 8)
		if _, err := io.ReadFull(random, b); err != nil {
			return "", err
		}
		id := hex.EncodeToString(b)
		if id != strings.Repeat("0", 16) {
			return id, nil
		}
	}
	return "", errors.New("trace: could not generate a non-zero span id")
}
