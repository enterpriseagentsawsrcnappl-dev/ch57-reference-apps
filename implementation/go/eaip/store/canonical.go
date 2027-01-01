// Package store owns the durable task record: the Store interface, a
// concurrency-safe in-memory implementation for tests, and the DynamoDB
// adapter that writes the same three-table shape the Python worker reads.
package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"eaip/ddb"
)

const maxDepth = 32

// CanonicalJSON encodes a value exactly as Python's
// json.dumps(v, sort_keys=True, separators=(",", ":"), ensure_ascii=False,
// allow_nan=False).encode("utf-8"). Go and Python must hash identical bytes.
//
// Supported values: nil, bool, string, json.Number, float64, int/int64,
// map[string]any and []any. json.Number integer literals are emitted exactly
// (arbitrary precision); literals with a fraction or exponent are parsed as
// binary64 and written with Python's float repr rules, which matches how
// Python's json module reads the same text.
func CanonicalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := writeCanonical(&buf, v, 0); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// RequestDigest returns the lowercase hex SHA-256 over exactly the canonical
// JSON object {"input":..., "intent":..., "requester":...}.
func RequestDigest(intent string, input map[string]any, requester string) (string, error) {
	body := map[string]any{"intent": intent, "input": input, "requester": requester}
	raw, err := CanonicalJSON(body)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func writeCanonical(buf *bytes.Buffer, v any, depth int) error {
	if depth > maxDepth {
		return errors.New("store: value nesting too deep")
	}
	switch x := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if x {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case string:
		return writePyString(buf, x)
	case json.Number:
		text, err := canonicalNumber(string(x))
		if err != nil {
			return err
		}
		buf.WriteString(text)
	case float64:
		text, err := pyFloatRepr(x)
		if err != nil {
			return err
		}
		buf.WriteString(text)
	case int:
		buf.WriteString(strconv.FormatInt(int64(x), 10))
	case int64:
		buf.WriteString(strconv.FormatInt(x, 10))
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys) // UTF-8 byte order equals Unicode code point order
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writePyString(buf, k); err != nil {
				return err
			}
			buf.WriteByte(':')
			if err := writeCanonical(buf, x[k], depth+1); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	case []any:
		buf.WriteByte('[')
		for i, item := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonical(buf, item, depth+1); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	default:
		return fmt.Errorf("store: unsupported canonical type %T", v)
	}
	return nil
}

// canonicalNumber maps a JSON number literal to the text Python would emit.
func canonicalNumber(lit string) (string, error) {
	if !strings.ContainsAny(lit, ".eE") {
		n, ok := new(big.Int).SetString(lit, 10)
		if !ok {
			return "", fmt.Errorf("store: invalid integer literal %q", lit)
		}
		return n.String(), nil
	}
	f, err := strconv.ParseFloat(lit, 64)
	if err != nil {
		return "", fmt.Errorf("store: invalid number %q: %w", lit, err)
	}
	return pyFloatRepr(f)
}

// pyFloatRepr reproduces Python's repr(float) for finite values.
func pyFloatRepr(f float64) (string, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "", errors.New("store: non-finite number is not canonical JSON")
	}
	if f == 0 {
		if math.Signbit(f) {
			return "-0.0", nil
		}
		return "0.0", nil
	}
	sci := strconv.FormatFloat(f, 'e', -1, 64) // e.g. -1.2345e+06
	sign := ""
	if sci[0] == '-' {
		sign = "-"
		sci = sci[1:]
	}
	epos := strings.IndexByte(sci, 'e')
	mant, expText := sci[:epos], sci[epos+1:]
	exp, err := strconv.Atoi(expText)
	if err != nil {
		return "", err
	}
	digits := strings.Replace(mant, ".", "", 1)
	if exp >= -4 && exp < 16 {
		var out string
		if exp >= 0 {
			intPart := digits
			if len(digits) <= exp+1 {
				intPart = digits + strings.Repeat("0", exp+1-len(digits))
				out = intPart + ".0"
			} else {
				out = digits[:exp+1] + "." + digits[exp+1:]
			}
		} else {
			out = "0." + strings.Repeat("0", -exp-1) + digits
		}
		return sign + out, nil
	}
	m := digits[:1]
	if len(digits) > 1 {
		m += "." + digits[1:]
	}
	es := "+"
	if exp < 0 {
		es = "-"
		exp = -exp
	}
	ed := strconv.Itoa(exp)
	if len(ed) < 2 {
		ed = "0" + ed
	}
	return sign + m + "e" + es + ed, nil
}

// writePyString writes a string with Python json.dumps(ensure_ascii=False) escaping.
func writePyString(buf *bytes.Buffer, s string) error {
	if !utf8.ValidString(s) {
		return errors.New("store: string is not valid UTF-8")
	}
	buf.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		default:
			if r < 0x20 {
				fmt.Fprintf(buf, `\u%04x`, r)
			} else {
				buf.WriteRune(r)
			}
		}
	}
	buf.WriteByte('"')
	return nil
}

// ValidateInput checks a structured task input: objects, arrays, strings,
// booleans, null and valid JSON number literals within the exponent bound.
func ValidateInput(input map[string]any) error {
	if input == nil {
		return errors.New("input must be an object")
	}
	return validateValue(input, 0)
}

func validateValue(v any, depth int) error {
	if depth > maxDepth {
		return errors.New("input nesting too deep")
	}
	switch x := v.(type) {
	case nil, bool, string:
		if s, ok := x.(string); ok && !utf8.ValidString(s) {
			return errors.New("input string is not valid UTF-8")
		}
		return nil
	case json.Number:
		_, err := ddb.Number(string(x))
		return err
	case map[string]any:
		for _, item := range x {
			if err := validateValue(item, depth+1); err != nil {
				return err
			}
		}
		return nil
	case []any:
		for _, item := range x {
			if err := validateValue(item, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	return fmt.Errorf("unsupported input value %T", v)
}
