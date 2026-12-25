package session

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Licoy/sshyard/internal/totp"
	"golang.org/x/crypto/ssh"
)

// Challenge is one round of the questions a server asks in a
// keyboard-interactive login that the saved password does not answer: a
// one-time password, a code sent by text message, a password nothing
// saved answers.
type Challenge struct {
	// Hop names the host asking, the target or one of its jump hosts;
	// User is who logs in there.
	Hop, User string
	// Name and Instruction are what the server says about the
	// questions; either may be empty.
	Name, Instruction string
	// Questions are the prompts; Echo says, for each, whether its answer
	// may show as it is typed.
	Questions []string
	Echo      []bool
}

// Ask answers every question of a Challenge, in order. It is called off
// the UI goroutine and blocks until the user answers, or ctx ends.
type Ask func(ctx context.Context, ch Challenge) ([]string, error)

// ErrChallengeCanceled reports a login whose questions the user did not
// answer: they canceled, or took too long.
var ErrChallengeCanceled = errors.New("session: the server's login questions were not answered")

// ErrChallengeUnattended reports a login asking questions, such as a
// one-time password, of a connection no one watches (an automatic
// forward, MCP, a pane restored at launch).
var ErrChallengeUnattended = errors.New("session: the server asks login questions no one is here to answer")

// errPasswordWanted declines a round asking only for a password the
// login has no answer for, or had one refused: the login fails as a
// refused password does, for the caller to ask for one and connect again.
var errPasswordWanted = errors.New("session: unable to authenticate: the server asks for a password")

// askTimeout bounds how long one Challenge waits for the user: servers
// give up on a login within minutes (OpenSSH's LoginGraceTime is two).
const askTimeout = 3 * time.Minute

// responder answers the keyboard-interactive rounds of one login: the
// first question asking for a password with the saved one, one asking
// for a one-time code with otpSecret's when configured (see otpCode), and
// the rest through ask.
type responder struct {
	ctx       context.Context
	password  string
	otpSecret []byte
	// now and wait are the clock of otpSecret's codes; nil is the real one.
	now  func() time.Time
	wait func(ctx context.Context, d time.Duration) error
	// declinePassword fails a round that asks only for passwords the
	// login cannot answer instead of asking them through ask: the caller
	// asks for passwords itself.
	declinePassword bool
	ask             Ask
	hop, user       string
	// stop, when set, is why the login stops before any question: a key
	// file that needs its passphrase.
	stop func() error
	// pause stops the handshake's deadline while the user answers, false
	// when it already passed; resume starts it again.
	pause  func() bool
	resume func()

	used bool  // the password answered a question
	err  error // why a round was not answered

	// otpSent counts the codes of otpSecret sent, the last at step
	// otpStep; otpReused is whether that one had been sent before, by any
	// login, and otpLast whether it, not the user, answered last.
	otpSent            int
	otpStep            int64
	otpReused, otpLast bool

	// trace records each round's questions, never their answers.
	trace  *authTrace
	rounds int
}

func (r *responder) fail(err error) error {
	r.err = err
	r.trace.add("  not answered: %v", err)
	return err
}

// answer is an ssh.KeyboardInteractiveChallenge.
func (r *responder) answer(name, instruction string, questions []string, echos []bool) ([]string, error) {
	r.rounds++
	r.trace.add("keyboard-interactive round %d: name %s; instruction %s; %d question(s)", r.rounds, clip(name), clip(instruction), len(questions))
	if r.stop != nil {
		if err := r.stop(); err != nil {
			return nil, r.fail(err)
		}
	}
	answers := make([]string, len(questions))
	var open []int
	for i, q := range questions {
		echo := i < len(echos) && echos[i]
		if r.password != "" && !r.used && passwordPrompt(q) {
			answers[i], r.used = r.password, true
			r.trace.add("  question %d: %s (echo %v): the saved password answers", i+1, clip(q), echo)
			continue
		}
		if len(r.otpSecret) > 0 && otpPrompt(q, name, instruction) {
			code, err := r.otpCode()
			if err != nil {
				return nil, r.fail(err)
			}
			if code != "" {
				answers[i] = code
				r.trace.add("  question %d: %s (echo %v): the configured OTP answers", i+1, clip(q), echo)
				continue
			}
		}
		r.trace.add("  question %d: %s (echo %v)", i+1, clip(q), echo)
		open = append(open, i)
	}
	if len(open) == 0 {
		// Nothing asked (a round with only an instruction), or all of it
		// answered.
		return answers, nil
	}
	onlyPasswords := true
	for _, i := range open {
		onlyPasswords = onlyPasswords && passwordPrompt(questions[i])
	}
	if onlyPasswords && (r.ask == nil || r.declinePassword) {
		return nil, r.fail(errPasswordWanted)
	}
	if r.ask == nil {
		return nil, r.fail(ErrChallengeUnattended)
	}
	ch := Challenge{Hop: r.hop, User: r.user, Name: name, Instruction: instruction}
	for _, i := range open {
		ch.Questions = append(ch.Questions, questions[i])
		ch.Echo = append(ch.Echo, i < len(echos) && echos[i])
	}
	if r.pause != nil && !r.pause() {
		return nil, r.fail(context.DeadlineExceeded)
	}
	ctx, cancel := context.WithTimeout(r.ctx, askTimeout)
	got, err := r.ask(ctx, ch)
	cancel()
	if r.resume != nil {
		r.resume()
	}
	switch {
	case r.ctx.Err() != nil:
		return nil, r.fail(r.ctx.Err())
	case err != nil:
		if !errors.Is(err, ErrChallengeCanceled) && !errors.Is(err, ErrChallengeUnattended) {
			err = fmt.Errorf("%w: %w", ErrChallengeCanceled, err)
		}
		return nil, r.fail(err)
	case len(got) != len(open):
		return nil, r.fail(fmt.Errorf("%w: %d answers to %d questions", ErrChallengeCanceled, len(got), len(open)))
	}
	for k, i := range open {
		answers[i] = got[k]
	}
	r.otpLast = false
	r.trace.add("  answered by the user")
	return answers, nil
}

// otpMax is how many codes of the configured secret one login sends.
const otpMax = 3

// otpCode is the code of otpSecret to answer with, "" to leave the
// question to ask. A server asking again refused the code before: one
// that had been sent already, by this login or another, is followed by
// that of the next time step, waited for, as servers take a code once;
// after a fresh one, another would be refused alike (the wrong secret, a
// clock that is off, a question for something else).
func (r *responder) otpCode() (string, error) {
	if r.otpSent > 0 && (!r.otpReused || r.otpSent >= otpMax) {
		return "", nil
	}
	now := time.Now
	if r.now != nil {
		now = r.now
	}
	step := totp.Step(now())
	if r.otpSent > 0 && step <= r.otpStep {
		wait := sleep
		if r.wait != nil {
			wait = r.wait
		}
		r.trace.add("  the one-time code was sent before: waiting for the next")
		if r.pause != nil && !r.pause() {
			return "", context.DeadlineExceeded
		}
		err := wait(r.ctx, totp.StepStart(r.otpStep+1).Sub(now()))
		if r.resume != nil {
			r.resume()
		}
		if err != nil {
			return "", err
		}
		step = max(r.otpStep+1, totp.Step(now()))
	}
	r.otpStep = step
	r.otpReused = sentCodes.reused(r.otpSecret, r.otpStep)
	r.otpSent++
	r.otpLast = true
	return totp.Code(r.otpSecret, r.otpStep), nil
}

// again reports whether the login, refused after a code of otpSecret,
// is worth another keyboard-interactive try, and readies r for it: with
// the next code, or with the user's.
func (r *responder) again() bool {
	if r.err != nil || !r.otpLast || r.ask == nil && (!r.otpReused || r.otpSent >= otpMax) {
		return false
	}
	r.used, r.otpLast = false, false
	return true
}

// retrying is next, but picks kbd, r's keyboard-interactive login, again
// after the server refused a code of the configured OTP secret.
func (r *responder) retrying(kbd ssh.AuthMethod, next ssh.ClientAuthCallback) ssh.ClientAuthCallback {
	const ki = "keyboard-interactive"
	return func(ctx *ssh.ClientAuthContext) (ssh.AuthMethod, error) {
		if n := len(ctx.TriedMethods); n > 0 && ctx.TriedMethods[n-1] == ki && slices.Contains(ctx.AllowedMethods, ki) && r.again() {
			r.trace.add("the configured OTP was refused: keyboard-interactive once more")
			return kbd, nil
		}
		return next(ctx)
	}
}

// sleep waits for d, or until ctx ends.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// sentCodes notes the codes sent this run.
var sentCodes codeLog

// codeLog is the last time step a code of each secret, by its hash, was
// sent at.
type codeLog struct {
	mu   sync.Mutex
	last map[[sha256.Size]byte]int64
}

// reused notes that the code of secret at step is sent, and reports
// whether it had been before.
func (l *codeLog) reused(secret []byte, step int64) bool {
	k := sha256.Sum256(secret)
	l.mu.Lock()
	defer l.mu.Unlock()
	last, ok := l.last[k]
	if ok && step <= last {
		return true
	}
	if l.last == nil {
		l.last = map[[sha256.Size]byte]int64{}
	}
	l.last[k] = step
	return false
}

// passwordWords name a password in the prompts of servers in common
// languages; notPasswordWords mark a prompt naming one that is not the
// login password: a one-time or new one, or a code.
var (
	passwordWords    = []string{"password", "passwort", "mot de passe", "contraseña", "senha", "wachtwoord", "пароль", "密码", "密碼", "パスワード", "비밀번호", "암호"}
	notPasswordWords = []string{
		"new", "retype", "again", "repeat", "confirm", "one-time", "one time", "otp", "token", "code", "verification", "2fa", "mfa", "sms", "pin",
		"neu", "nouveau", "nueva",
		"新", "动态", "動態", "一次性", "验证", "驗證", "确认", "確認", "再次", "重复", "重複", "短信", "簡訊", "令牌", "權杖",
		"ワンタイム", "認証コード", "再入力",
		"일회용", "인증", "새 ", "확인", "다시",
	}
)

// passwordPrompt reports whether question q asks for the login password,
// which a saved password answers.
func passwordPrompt(q string) bool {
	q = strings.ToLower(q)
	found := false
	for _, w := range passwordWords {
		if strings.Contains(q, w) {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	for _, w := range notPasswordWords {
		if strings.Contains(q, w) {
			return false
		}
	}
	return true
}

var (
	otpWords = []string{
		"one-time", "one time", "two-factor", "two factor",
		"verification code", "authentication code", "auth code",
		"security code", "login code", "one-time code", "onetime code",
		"authenticator", "passcode",
		"验证码", "驗證碼", "动态码", "動態碼", "动态口令", "動態口令",
		"一次性密码", "一次性密碼", "一次性", "令牌", "權杖",
		"两步验证", "兩步驗證", "二次验证", "二次驗證",
		"ワンタイム", "認証コード", "確認コード",
		"일회용", "인증 코드", "인증코드", "보안 코드",
	}
	otpBoundaryWords = []string{"otp", "totp", "2fa", "mfa", "oath", "token"}
	// notOTPWords mark a code the server sends, not one a secret makes.
	notOTPWords = []string{
		"sms", "text message", "email", "e-mail", "sent to", "been sent",
		"短信", "简讯", "簡訊", "邮件", "郵件", "邮箱", "郵箱", "已发送", "已發送", "メール", "送信", "문자", "이메일", "전송",
	}
	totpOnlyWords = []string{"totp", "authenticator", "动态口令", "動態口令", "ワンタイム"}
	// blankQuestions say nothing of what they ask, leaving it to the
	// round's name or instruction.
	blankQuestions = []string{
		"", "response", "your response", "enter response", "enter your response", "answer", "input", "enter", "reply",
		"请输入", "請輸入", "输入", "輸入", "回答", "入力", "応答", "입력", "응답",
	}
)

func isASCIIAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

// containsWord reports whether lowercase s contains lowercase ASCII token w
// as a standalone word (not bounded by another ASCII letter or digit).
func containsWord(s, w string) bool {
	for i := 0; i <= len(s)-len(w); {
		j := strings.Index(s[i:], w)
		if j < 0 {
			return false
		}
		start := i + j
		end := start + len(w)
		leftOK := start == 0 || !isASCIIAlnum(s[start-1])
		rightOK := end == len(s) || !isASCIIAlnum(s[end])
		if leftOK && rightOK {
			return true
		}
		i = start + 1
	}
	return false
}

func containsAny(s string, words []string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

func containsAnyWord(s string, words []string) bool {
	for _, w := range words {
		if containsWord(s, w) {
			return true
		}
	}
	return false
}

// otpPrompt reports whether question q asks for a one-time code that a
// configured TOTP secret makes: it says so, or says nothing while the
// round's name or instruction does. A code the server sends, by what any
// of the three say, is the user's to type.
func otpPrompt(q, name, instruction string) bool {
	if passwordPrompt(q) {
		return false
	}
	q = strings.ToLower(q)
	about := strings.ToLower(name + "\n" + instruction)
	for _, s := range []string{q, about} {
		if containsAny(s, notOTPWords) && !containsAny(s, totpOnlyWords) {
			return false
		}
	}
	asks := func(s string) bool { return containsAny(s, otpWords) || containsAnyWord(s, otpBoundaryWords) }
	if containsWord(q, "code") || asks(q) {
		return true
	}
	blank := strings.TrimFunc(q, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	return slices.Contains(blankQuestions, blank) && asks(about)
}

// handshakeClock bounds an SSH handshake by a deadline that stops while
// the user answers the server's questions, and starts again afterwards, a
// whole timeout from then. Its context ends at the deadline or with the
// parent's.
type handshakeClock struct {
	ctx     context.Context
	cancel  context.CancelFunc
	conn    net.Conn
	timeout time.Duration
	timer   *time.Timer
}

func startClock(parent context.Context, conn net.Conn, deadline time.Time, timeout time.Duration) *handshakeClock {
	ctx, cancel := context.WithCancel(parent)
	conn.SetDeadline(deadline)
	return &handshakeClock{ctx: ctx, cancel: cancel, conn: conn, timeout: timeout, timer: time.AfterFunc(time.Until(deadline), cancel)}
}

// pause stops the deadline; false when it already passed.
func (h *handshakeClock) pause() bool {
	if !h.timer.Stop() {
		return false
	}
	h.conn.SetDeadline(time.Time{})
	return true
}

func (h *handshakeClock) resume() {
	h.conn.SetDeadline(time.Now().Add(h.timeout))
	h.timer.Reset(h.timeout)
}

func (h *handshakeClock) stop() {
	h.timer.Stop()
	h.cancel()
}
