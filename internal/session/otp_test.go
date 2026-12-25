package session

import (
	"context"
	"testing"
	"time"

	"github.com/Licoy/sshyard/internal/totp"
)

func TestOTPPromptMatching(t *testing.T) {
	yes := [][3]string{
		{"Verification code: ", "", ""},
		{"One-time password: ", "", ""},
		{"OTP: ", "", ""},
		{"Enter 2FA token: ", "", ""},
		{"Passcode: ", "", ""},
		{"请输入验证码：", "", ""},
		{"动态口令：", "", ""},
		{"認証コード: ", "", ""},
		{"일회용 비밀번호: ", "", ""},
		{"Code: ", "", ""},
		{"Enter code: ", "", ""},
		{"Response: ", "", "Enter your Google Authenticator code"},
		{"Input: ", "Two-Factor Authentication", ""},
	}
	for _, tc := range yes {
		if !otpPrompt(tc[0], tc[1], tc[2]) {
			t.Errorf("otpPrompt(%q, %q, %q) = false, want true", tc[0], tc[1], tc[2])
		}
	}

	no := [][3]string{
		{"Password: ", "", ""},
		{"密码：", "", ""},
		{"New password: ", "", ""},
		{"Confirm password: ", "", ""},
		{"SMS verification code: ", "", ""},
		{"请输入短信验证码：", "", ""},
		{"Email verification code: ", "", ""},
		{"Decode key: ", "", ""},
		{"Hotspot name: ", "", ""},
		{"Username: ", "", "Error code 42"},
	}
	for _, tc := range no {
		if otpPrompt(tc[0], tc[1], tc[2]) {
			t.Errorf("otpPrompt(%q, %q, %q) = true, want false", tc[0], tc[1], tc[2])
		}
	}
}

func TestDialWithAutoOTP(t *testing.T) {
	secret := []byte("12345678901234567890")
	code := totp.CodeAt(secret, time.Now())
	srv := otpServer(t, code)

	asked := 0
	c, err := Dial(context.Background(), Config{
		Name:    "otp-host",
		Addr:    srv.Addr,
		User:    "demo",
		HostKey: trusted(t, srv).Callback(),
		Credentials: func(context.Context) (Credentials, error) {
			return Credentials{Password: "secret", OTPSecret: secret}, nil
		},
		Ask: func(context.Context, Challenge) ([]string, error) {
			asked++
			return nil, ErrChallengeCanceled
		},
	})
	if err != nil {
		t.Fatalf("Dial with Ask: %v", err)
	}
	c.Close()
	if asked != 0 {
		t.Fatalf("Ask called %d times, want 0", asked)
	}

	// Unattended connection (e.g. MCP, Ask == nil) also succeeds when OTP is configured.
	c2, err := Dial(context.Background(), Config{
		Name:    "otp-mcp",
		Addr:    srv.Addr,
		User:    "demo",
		HostKey: trusted(t, srv).Callback(),
		Credentials: func(context.Context) (Credentials, error) {
			return Credentials{Password: "secret", OTPSecret: secret}, nil
		},
	})
	if err != nil {
		t.Fatalf("Dial unattended: %v", err)
	}
	c2.Close()
}
