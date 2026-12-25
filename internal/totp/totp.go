// Package totp implements RFC 6238 time-based one-time passwords.
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Time-based one-time codes (RFC 6238) as authenticator apps make them by
// default: HMAC-SHA1, six digits, a new code every 30 seconds.
const (
	Digits     = 6
	period     = 30
	secretSize = 20
	// skew is how many steps a code may be early or late, for the clocks
	// of the phone and the computer that differ.
	skew = 1
)

// ErrInvalidSecret reports a secret that is empty or not valid Base32 / otpauth TOTP URI.
var ErrInvalidSecret = errors.New("totp: invalid secret")

// NewSecret is a random secret for a new authenticator.
func NewSecret() []byte {
	b := make([]byte, secretSize)
	rand.Read(b)
	return b
}

var encoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// EncodeSecret is secret as it is typed into an authenticator app.
func EncodeSecret(secret []byte) string { return encoding.EncodeToString(secret) }

// ParseSecret parses a Base32 TOTP secret (ignoring spaces, hyphens, case and
// padding) or an otpauth://totp/... URI and returns the decoded secret bytes.
// For otpauth URIs, optional algorithm, digits and period parameters must match
// the RFC 6238 defaults (SHA1, 6 digits, 30s period) when specified.
func ParseSecret(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(s), "otpauth://") {
		u, err := url.Parse(s)
		if err != nil || !strings.EqualFold(u.Host, "totp") {
			return nil, ErrInvalidSecret
		}
		q := u.Query()
		if alg := q.Get("algorithm"); alg != "" && !strings.EqualFold(alg, "SHA1") {
			return nil, ErrInvalidSecret
		}
		if digits := q.Get("digits"); digits != "" && digits != strconv.Itoa(Digits) {
			return nil, ErrInvalidSecret
		}
		if p := q.Get("period"); p != "" && p != strconv.Itoa(period) {
			return nil, ErrInvalidSecret
		}
		s = q.Get("secret")
	}
	s = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '-', '\t', '\r', '\n':
			return -1
		}
		return r
	}, s)
	s = strings.TrimRight(strings.ToUpper(s), "=")
	if s == "" {
		return nil, ErrInvalidSecret
	}
	b, err := encoding.DecodeString(s)
	if err != nil || len(b) == 0 {
		return nil, ErrInvalidSecret
	}
	return b, nil
}

// URI is the otpauth URI a QR code gives an authenticator app.
func URI(secret []byte, issuer, account string) string {
	q := url.Values{}
	q.Set("secret", EncodeSecret(secret))
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", strconv.Itoa(Digits))
	q.Set("period", strconv.Itoa(period))
	u := url.URL{Scheme: "otpauth", Host: "totp", Path: "/" + issuer + ":" + account, RawQuery: q.Encode()}
	return u.String()
}

// Step is the time step of t.
func Step(t time.Time) int64 { return t.Unix() / period }

// StepStart is when time step step starts.
func StepStart(step int64) time.Time { return time.Unix(step*period, 0) }

// Code is the code of secret at time step step.
func Code(secret []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	h := hmac.New(sha1.New, secret)
	h.Write(msg[:])
	sum := h.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	n := binary.BigEndian.Uint32(sum[off:]) & 0x7fffffff
	s := strconv.Itoa(int(n % 1_000_000))
	for len(s) < Digits {
		s = "0" + s
	}
	return s
}

// CodeAt is the code of secret at time t.
func CodeAt(secret []byte, t time.Time) string {
	return Code(secret, Step(t))
}

// Verify reports whether code is secret's at t, within the skew, and at a
// step after last, which no code may be taken at again; step is the one
// it was taken at.
func Verify(secret []byte, code string, t time.Time, last int64) (step int64, ok bool) {
	if len(code) != Digits {
		return 0, false
	}
	now := Step(t)
	for s := now - skew; s <= now+skew; s++ {
		if s <= last {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(Code(secret, s)), []byte(code)) == 1 {
			return s, true
		}
	}
	return 0, false
}
