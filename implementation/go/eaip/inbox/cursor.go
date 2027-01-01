// Package inbox implements the authenticated reviewer inbox: notification
// listing, mark-as-read and the materialized unread counter. Tenant and
// subject always come from the verified principal supplied by the API layer.
package inbox

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"eaip/errs"
)

const (
	// CursorTTL is the lifetime of a continuation token.
	CursorTTL = 15 * time.Minute
	// MaxCursorBytes bounds the encoded token before any decoding.
	MaxCursorBytes = 4 << 10
	// MaxCursorKeyBytes bounds the continuation key carried inside a token.
	MaxCursorKeyBytes = 2 << 10
	// MinKeyBytes is the minimum HMAC key length.
	MinKeyBytes   = 32
	cursorVersion = 1
)

// CursorCodec issues and verifies opaque continuation tokens. A token is
// base64url(payload) "." base64url(HMAC-SHA-256(payload)). The payload binds
// the continuation key to one tenant and one subject and carries an expiry.
// Tokens are pagination capabilities only: they are not authentication.
type CursorCodec struct {
	key []byte
	now func() time.Time
}

// NewCursorCodec validates the key and returns the codec. now may be nil.
func NewCursorCodec(key []byte, now func() time.Time) (*CursorCodec, error) {
	if len(key) < MinKeyBytes {
		return nil, fmt.Errorf("inbox: cursor HMAC key must be at least %d bytes", MinKeyBytes)
	}
	if now == nil {
		now = time.Now
	}
	cp := append([]byte(nil), key...)
	return &CursorCodec{key: cp, now: now}, nil
}

type cursorPayload struct {
	Version int               `json:"v"`
	Tenant  string            `json:"tenant"`
	Subject string            `json:"subject"`
	Expiry  int64             `json:"exp"`
	Key     map[string]string `json:"key"`
}

// Encode returns a token for the continuation key. It fails closed when the key
// cannot be carried within the bounds; keys are never truncated.
func (c *CursorCodec) Encode(tenant, subject string, key map[string]string) (string, error) {
	if key == nil || len(key) == 0 {
		return "", errors.New("inbox: empty continuation key")
	}
	raw, err := json.Marshal(key)
	if err != nil || len(raw) > MaxCursorKeyBytes {
		return "", fmt.Errorf("%w: continuation key cannot be carried safely", errs.ErrUnavailable)
	}
	payload, err := json.Marshal(cursorPayload{
		Version: cursorVersion, Tenant: tenant, Subject: subject,
		Expiry: c.now().Add(CursorTTL).Unix(), Key: key,
	})
	if err != nil {
		return "", fmt.Errorf("%w: encode cursor", errs.ErrUnavailable)
	}
	token := c.seal(payload)
	if len(token) > MaxCursorBytes {
		return "", fmt.Errorf("%w: continuation token too large", errs.ErrUnavailable)
	}
	return token, nil
}

func (c *CursorCodec) seal(payload []byte) string {
	mac := c.mac(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac)
}

func (c *CursorCodec) mac(payload []byte) []byte {
	m := hmac.New(sha256.New, c.key)
	m.Write(payload)
	return m.Sum(nil)
}

// Decode verifies a token for exactly this tenant and subject and returns the
// continuation key. Every failure returns errs.ErrCursor, so the client restarts
// pagination. The checks run in this order: size, shape, signature, strict
// single-object JSON, version, expiry, tenant and subject binding, key bounds.
func (c *CursorCodec) Decode(token, tenant, subject string) (map[string]string, error) {
	if token == "" || len(token) > MaxCursorBytes {
		return nil, errs.ErrCursor
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return nil, errs.ErrCursor
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errs.ErrCursor
	}
	mac, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errs.ErrCursor
	}
	if !hmac.Equal(mac, c.mac(payload)) {
		return nil, errs.ErrCursor
	}
	// A verified signature only proves origin; the body must still be exactly one JSON object.
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	var p cursorPayload
	if err := dec.Decode(&p); err != nil {
		return nil, errs.ErrCursor
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errs.ErrCursor
	}
	if p.Version != cursorVersion {
		return nil, errs.ErrCursor
	}
	if c.now().Unix() >= p.Expiry {
		return nil, errs.ErrCursor
	}
	if p.Tenant != tenant || p.Subject != subject {
		return nil, errs.ErrCursor
	}
	if len(p.Key) == 0 {
		return nil, errs.ErrCursor
	}
	raw, err := json.Marshal(p.Key)
	if err != nil || len(raw) > MaxCursorKeyBytes {
		return nil, errs.ErrCursor
	}
	return p.Key, nil
}
