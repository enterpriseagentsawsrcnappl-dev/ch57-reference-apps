package store

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// goldenInput is the same JSON text used to produce the Python vector with
// durable_execution.request_digest(intent, json.loads(text), requester).
const goldenInput = `{"account_number":9007199254740993,"amount":-0,"ratio":1.5,"big_float":1e16,` +
	`"small":0.00001,"pi":3.141592653589793,"tenth":0.1,` +
	`"unicode":"café 漢字  ","escapes":"quote\" back\\ tab\t nl\n ctl\u0001",` +
	`"nested":{"list":[true,false,null,{"z":1,"a":[]}]},"empty":{}}`

// goldenDigest was produced by running the Python reference once:
//
//	durable_execution.request_digest("classify-case", json.loads(goldenInput), "subject-123")
const goldenDigest = "d8bd63e0c79468c9ac2a658a9d95c765efa7481636cc0b4197ce9d66db8b8573"

const goldenCanon = `{"input":{"account_number":9007199254740993,"amount":0,"big_float":1e+16,"empty":{},` +
	`"escapes":"quote\" back\\ tab\t nl\n ctl\u0001","nested":{"list":[true,false,null,{"a":[],"z":1}]},` +
	`"pi":3.141592653589793,"ratio":1.5,"small":1e-05,"tenth":0.1,"unicode":"café 漢字 ` + " " + `"},` +
	`"intent":"classify-case","requester":"subject-123"}`

func decodeGolden(t *testing.T) map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(goldenInput))
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("decode golden: %v", err)
	}
	return v
}

func TestRequestDigestMatchesPythonGoldenVector(t *testing.T) {
	got, err := RequestDigest("classify-case", decodeGolden(t), "subject-123")
	if err != nil {
		t.Fatal(err)
	}
	if got != goldenDigest {
		t.Fatalf("digest mismatch with Python reference: got %s want %s", got, goldenDigest)
	}
}

func TestCanonicalJSONBytesMatchPython(t *testing.T) {
	raw, err := CanonicalJSON(map[string]any{"intent": "classify-case", "input": decodeGolden(t), "requester": "subject-123"})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != goldenCanon {
		t.Fatalf("canonical bytes differ:\n got %s\nwant %s", raw, goldenCanon)
	}
}

func TestRequestDigestIgnoresKeyOrderAndWhitespace(t *testing.T) {
	a, _ := RequestDigest("i", map[string]any{"x": json.Number("1"), "y": json.Number("2")}, "u")
	b, _ := RequestDigest("i", map[string]any{"y": json.Number("2"), "x": json.Number("1.0")}, "u")
	if a == b {
		t.Fatal("1 and 1.0 are different Python values (int vs float) and must not collide")
	}
	c, _ := RequestDigest("i", map[string]any{"y": json.Number("2"), "x": json.Number("1")}, "u")
	if a != c {
		t.Fatal("digest must not depend on map iteration order")
	}
}

func TestLargeIntegerDigestIsExact(t *testing.T) {
	a, _ := RequestDigest("i", map[string]any{"n": json.Number("9007199254740993")}, "u")
	b, _ := RequestDigest("i", map[string]any{"n": json.Number("9007199254740992")}, "u")
	if a == b {
		t.Fatal("integers above 2^53 must not collapse to the same binary64 value")
	}
}

func TestPyFloatRepr(t *testing.T) {
	cases := map[float64]string{
		1.5: "1.5", 1e16: "1e+16", 1e15: "1000000000000000.0", 0.0001: "0.0001", 0.00001: "1e-05",
		100: "100.0", -2.5: "-2.5", 0: "0.0", 123456789.125: "123456789.125", 1e-300: "1e-300",
	}
	for in, want := range cases {
		got, err := pyFloatRepr(in)
		if err != nil || got != want {
			t.Errorf("pyFloatRepr(%v) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := pyFloatRepr(math.Inf(1)); err == nil {
		t.Error("infinity must be rejected")
	}
}

func TestCanonicalRejectsNonFiniteAndInvalidUTF8(t *testing.T) {
	if _, err := CanonicalJSON(math.NaN()); err == nil {
		t.Error("NaN must be rejected")
	}
	if _, err := CanonicalJSON("\xff"); err == nil {
		t.Error("invalid UTF-8 must be rejected")
	}
}

func TestValidateInputRejectsHugeExponent(t *testing.T) {
	if err := ValidateInput(map[string]any{"n": json.Number("1e99999")}); err == nil {
		t.Fatal("oversized exponent must be rejected")
	}
}

func TestCanonicalBytesAreNotHTMLEscaped(t *testing.T) {
	raw, err := CanonicalJSON(map[string]any{"s": "<a&b>"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, []byte(`{"s":"<a&b>"}`)) {
		t.Fatalf("unexpected escaping: %s", raw)
	}
}
