package trace

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

const inbound = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"

func rnd(seed byte) *bytes.Reader {
	return bytes.NewReader(bytes.Repeat([]byte{seed}, 256))
}

func TestValidInboundPreservesTraceIDWithFreshSpanID(t *testing.T) {
	got, err := Derive(inbound, "vendor=abc", rnd(0x11))
	if err != nil {
		t.Fatal(err)
	}
	if got.TraceID() != "0af7651916cd43dd8448eb211c80319c" {
		t.Fatalf("trace id not preserved: %s", got.TraceID())
	}
	if got.SpanID() == "b7ad6b7169203331" {
		t.Fatal("inbound span id must not be reused")
	}
	if got.SpanID() != "1111111111111111" {
		t.Fatalf("expected fresh span id from entropy, got %s", got.SpanID())
	}
	if got.Tracestate != "vendor=abc" {
		t.Fatalf("valid tracestate should be kept, got %q", got.Tracestate)
	}
	if !strings.HasSuffix(got.Traceparent, "-01") {
		t.Fatal("inbound sampling flags should be preserved")
	}
}

func TestInvalidTraceparentStartsNewRoot(t *testing.T) {
	bad := []string{
		"",
		"00-0AF7651916CD43DD8448EB211C80319C-b7ad6b7169203331-01", // uppercase hex
		"ff-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01", // prohibited version
		"00-00000000000000000000000000000000-b7ad6b7169203331-01", // all-zero trace id
		"00-0af7651916cd43dd8448eb211c80319c-0000000000000000-01", // all-zero span id
		"00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01-extra",
		" 00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01",
		"00-0af7651916cd43dd8448eb211c80319-b7ad6b7169203331-01", // short trace id
		"00-0af7651916cd43dd8448eb211c80319c-b7ad6b716920333-01", // short span id
	}
	for _, v := range bad {
		if _, ok := ParseTraceparent(v); ok {
			t.Errorf("ParseTraceparent accepted %q", v)
		}
		got, err := Derive(v, "", rnd(0x22))
		if err != nil {
			t.Fatal(err)
		}
		if got.TraceID() == "0af7651916cd43dd8448eb211c80319c" {
			t.Errorf("invalid input %q must not continue the inbound trace", v)
		}
		if ParseOK(got.Traceparent) == false {
			t.Errorf("derived context must be valid, got %q", got.Traceparent)
		}
	}
}

// ParseOK is a helper so the assertion above reads naturally.
func ParseOK(v string) bool {
	_, ok := ParseTraceparent(v)
	return ok
}

func TestMalformedTracestateIsDroppedIndependently(t *testing.T) {
	got, err := Derive(inbound, "bad state with spaces=x y", rnd(0x33))
	if err != nil {
		t.Fatal(err)
	}
	if got.TraceID() != "0af7651916cd43dd8448eb211c80319c" {
		t.Fatal("valid traceparent must survive malformed tracestate")
	}
	if got.Tracestate != "" {
		t.Fatalf("malformed tracestate must be dropped, got %q", got.Tracestate)
	}
	long := strings.Repeat("a=b,", 200)
	if ValidTracestate(long) {
		t.Fatal("oversized tracestate must be rejected")
	}
}

func TestDeriveFailsWhenEntropyFails(t *testing.T) {
	if _, err := Derive("", "", bytes.NewReader(nil)); err == nil {
		t.Fatal("empty entropy must produce an error")
	}
	if _, err := Derive(inbound, "", errReader{}); err == nil {
		t.Fatal("entropy read errors must propagate")
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("boom") }
