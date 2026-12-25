package applock

import (
	"time"

	"github.com/Licoy/sshyard/internal/totp"
)

// Time-based one-time codes (RFC 6238) as authenticator apps make them by
// default: HMAC-SHA1, six digits, a new code every 30 seconds.
const Digits = totp.Digits

// NewSecret is a random secret for a new authenticator.
func NewSecret() []byte { return totp.NewSecret() }

// EncodeSecret is secret as it is typed into an authenticator app.
func EncodeSecret(secret []byte) string { return totp.EncodeSecret(secret) }

// URI is the otpauth URI a QR code gives an authenticator app.
func URI(secret []byte, issuer, account string) string { return totp.URI(secret, issuer, account) }

// Step is the time step of t.
func Step(t time.Time) int64 { return totp.Step(t) }

// Code is the code of secret at time step step.
func Code(secret []byte, step int64) string { return totp.Code(secret, step) }

// Verify reports whether code is secret's at t, within the skew, and at a
// step after last, which no code may be taken at again; step is the one
// it was taken at.
func Verify(secret []byte, code string, t time.Time, last int64) (step int64, ok bool) {
	return totp.Verify(secret, code, t, last)
}
