package session

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Licoy/sshyard/internal/sshtest"
	"github.com/Licoy/sshyard/internal/totp"
	"golang.org/x/crypto/ssh"
)

// totpServer asks for the password "secret", then a code of secret.
func totpServer(t *testing.T, secret []byte) *sshtest.Server {
	t.Helper()
	s, err := sshtest.Start("127.0.0.1:0", "demo", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	s.SetKeyboardInteractive(func(_ ssh.ConnMetadata, client ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
		ans, err := client("", "", []string{"Password: "}, []bool{false})
		if err != nil || len(ans) != 1 || ans[0] != "secret" {
			return nil, errors.New("wrong password")
		}
		ans, err = client("", "", []string{"Verification code: "}, []bool{false})
		if err != nil || len(ans) != 1 {
			return nil, errors.New("no code")
		}
		if _, ok := totp.Verify(secret, ans[0], time.Now(), 0); !ok {
			return nil, errors.New("wrong code")
		}
		return nil, nil
	})
	return s
}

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
		{"Code: ", "", "Enter the code from your authenticator app or SMS"},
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
		// What the round says tells a code the server sends.
		{"Code: ", "", "An SMS verification code was sent to your phone"},
		{"Verification code: ", "Email verification", ""},
		{"请输入验证码：", "", "短信验证码已发送至 138****0000"},
		{"验证码：", "邮箱验证", ""},
		// A question for something else in a round about one-time codes.
		{"Username: ", "", "Enter your Google Authenticator code"},
		{"New password: ", "Two-Factor Authentication", "Then enter a verification code"},
		{"Continue? (yes/no) ", "MFA", ""},
	}
	for _, tc := range no {
		if otpPrompt(tc[0], tc[1], tc[2]) {
			t.Errorf("otpPrompt(%q, %q, %q) = true, want false", tc[0], tc[1], tc[2])
		}
	}
}

func TestDialWithAutoOTP(t *testing.T) {
	secret := totp.NewSecret()
	srv := totpServer(t, secret)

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

// TestRefusedOTPAsksUser: a configured secret whose code the server
// refuses leaves the code to the user, in the same login; with no one to
// ask, the login is refused.
func TestRefusedOTPAsksUser(t *testing.T) {
	srv := otpServer(t, "letmein") // never a code of the secret
	var asked []string
	cfg := Config{Addr: srv.Addr, User: "demo", HostKey: trusted(t, srv).Callback(),
		Credentials: func(context.Context) (Credentials, error) {
			return Credentials{Password: "secret", OTPSecret: totp.NewSecret()}, nil
		},
		Ask: func(_ context.Context, ch Challenge) ([]string, error) {
			asked = append(asked, ch.Questions...)
			return []string{"letmein"}, nil
		}}
	c, err := Dial(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if !slices.Equal(asked, []string{"Verification code: "}) {
		t.Fatalf("asked %q", asked)
	}
	// The user's own answer refused ends the login.
	asked = nil
	cfg.Ask = func(_ context.Context, ch Challenge) ([]string, error) {
		asked = append(asked, ch.Questions...)
		return []string{"wrong"}, nil
	}
	if _, err := Dial(context.Background(), cfg); Classify(err) != KindAuth || len(asked) != 1 {
		t.Fatalf("refused twice: %v, asked %q", err, asked)
	}
	cfg.Ask = nil
	if _, err := Dial(context.Background(), cfg); Classify(err) != KindAuth {
		t.Fatalf("unattended: %v", err)
	}
}

// TestReusedOTPWaitsForNext: a refused code another login had sent is
// followed by that of the next time step, with no one asked; a fresh one
// is not.
func TestReusedOTPWaitsForNext(t *testing.T) {
	secret := totp.NewSecret()
	now := time.Unix(1_700_000_005, 0)
	step := totp.Step(now)
	login := func() *responder {
		return &responder{ctx: context.Background(), otpSecret: secret, now: func() time.Time { return now },
			wait: func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil }}
	}
	answer := func(r *responder) string {
		t.Helper()
		got, err := r.answer("", "", []string{"OTP: "}, []bool{false})
		if err != nil {
			t.Fatal(err)
		}
		return got[0]
	}

	first := login()
	if got := answer(first); got != totp.Code(secret, step) {
		t.Fatalf("first code %q", got)
	}
	if first.again() {
		t.Fatal("a fresh code refused is tried again")
	}

	second := login()
	if got := answer(second); got != totp.Code(secret, step) || !now.Equal(time.Unix(1_700_000_005, 0)) {
		t.Fatalf("reconnecting: code %q at %v", got, now)
	}
	if !second.again() {
		t.Fatal("a code sent before is not tried again")
	}
	if got := answer(second); got != totp.Code(secret, step+1) || totp.Step(now) != step+1 {
		t.Fatalf("next code %q at %v", got, now)
	}
	if second.again() {
		t.Fatal("tried again after a fresh code")
	}
	if _, err := second.answer("", "", []string{"OTP: "}, []bool{false}); !errors.Is(err, ErrChallengeUnattended) {
		t.Fatalf("asked again unattended: %v", err)
	}
}

// TestOTPWaitEndsWithLogin: closing the connection ends the wait for the
// next code.
func TestOTPWaitEndsWithLogin(t *testing.T) {
	secret := totp.NewSecret()
	ctx, cancel := context.WithCancel(context.Background())
	r := &responder{ctx: ctx, otpSecret: secret, now: func() time.Time { return time.Unix(1_700_000_005, 0) }}
	sentCodes.reused(secret, totp.Step(r.now()))
	if _, err := r.answer("", "", []string{"OTP: "}, []bool{false}); err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := r.answer("", "", []string{"OTP: "}, []bool{false}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
}
