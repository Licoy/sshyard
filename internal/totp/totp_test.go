package totp

import (
	"bytes"
	"testing"
	"time"
)

func TestParseSecret(t *testing.T) {
	want := []byte("12345678901234567890")
	cases := []string{
		"GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ",
		"gezd gnbv gy3t qojq gezd gnbv gy3t qojq",
		"GEZD-GNBV-GY3T-QOJQ-GEZD-GNBV-GY3T-QOJQ====",
		"otpauth://totp/SSHYard:demo?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&issuer=SSHYard",
		"otpauth://totp/SSHYard:demo?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&algorithm=SHA1&digits=6&period=30",
	}
	for _, tc := range cases {
		got, err := ParseSecret(tc)
		if err != nil {
			t.Fatalf("ParseSecret(%q): %v", tc, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("ParseSecret(%q) = %x, want %x", tc, got, want)
		}
	}

	invalid := []string{
		"",
		"   ",
		"not-base32!@#",
		"otpauth://hotp/Test:demo?secret=GEZDGNBVGY3TQOJQ",
		"otpauth://totp/Test:demo",
		"otpauth://totp/Test:demo?secret=GEZDGNBVGY3TQOJQ&algorithm=SHA256",
		"otpauth://totp/Test:demo?secret=GEZDGNBVGY3TQOJQ&digits=8",
		"otpauth://totp/Test:demo?secret=GEZDGNBVGY3TQOJQ&period=60",
	}
	for _, tc := range invalid {
		if _, err := ParseSecret(tc); err == nil {
			t.Fatalf("ParseSecret(%q) succeeded, want error", tc)
		}
	}
}

func TestCodeAndVerify(t *testing.T) {
	// RFC 6238 SHA1 test vector secret ("12345678901234567890").
	secret := []byte("12345678901234567890")
	ts := time.Unix(59, 0)
	if got := CodeAt(secret, ts); got != "287082" {
		t.Fatalf("CodeAt(59s) = %q, want 287082", got)
	}
	if step, ok := Verify(secret, "287082", ts, 0); !ok || step != 1 {
		t.Fatalf("Verify = (%d, %v), want (1, true)", step, ok)
	}
}
