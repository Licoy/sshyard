package app

import (
	"context"
	"errors"
	"io"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/settings"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/ui"
)

// memStream is an in-memory session.Stream for deterministic cmdWatch tests.
type memStream struct {
	mu       sync.Mutex
	r        *io.PipeReader
	w        *io.PipeWriter
	in       bytesSink
	closed   bool
	closeErr error
}

type bytesSink struct {
	mu  sync.Mutex
	buf []byte
}

func (b *bytesSink) Write(p []byte) (int, error) {
	b.mu.Lock()
	b.buf = append(b.buf, p...)
	b.mu.Unlock()
	return len(p), nil
}

func newMemStream() *memStream {
	r, w := io.Pipe()
	return &memStream{r: r, w: w}
}

func (m *memStream) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	if err != nil {
		m.mu.Lock()
		ce := m.closeErr
		m.mu.Unlock()
		if ce != nil {
			return n, ce
		}
	}
	return n, err
}

func (m *memStream) Write(p []byte) (int, error) { return m.in.Write(p) }
func (m *memStream) Resize(cols, rows int) error { return nil }

func (m *memStream) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	m.mu.Unlock()
	_ = m.w.Close()
	return m.r.Close()
}

func (m *memStream) drop(err error) {
	m.mu.Lock()
	m.closeErr = err
	m.mu.Unlock()
	_ = m.w.CloseWithError(err)
}

type cmdTestPane struct {
	cn       *conn
	tab      *layout.Tab
	mu       sync.Mutex
	stream   *memStream
	changeCh chan struct{}
}

func (p *cmdTestPane) waitState(t *testing.T, want session.State, minConnects int) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		st := p.cn.s.Status()
		if st.State == want && st.Connects >= minConnects {
			return
		}
		select {
		case <-p.changeCh:
		case <-deadline:
			t.Fatalf("timed out waiting for state=%v connects>=%d, got state=%v connects=%d", want, minConnects, st.State, st.Connects)
		}
	}
}

func (p *cmdTestPane) sendEnter(t *testing.T) {
	t.Helper()
	if err := p.cn.s.Send([]byte("\r")); err != nil {
		t.Fatalf("Send Enter: %v", err)
	}
}

func (p *cmdTestPane) disconnect(err error) {
	p.mu.Lock()
	st := p.stream
	p.mu.Unlock()
	if st != nil {
		st.drop(err)
	}
}

func newCmdTestApp(t *testing.T) *App {
	t.Helper()
	a, _ := newTestApp(t)
	a.settings.CommandDoneNotify = true
	a.settings.CommandDoneMinSeconds = settings.CommandDoneMinDefault
	return a
}

func openCmdTestPane(t *testing.T, a *App, name string, at openAt) *cmdTestPane {
	t.Helper()
	p := &cmdTestPane{changeCh: make(chan struct{}, 16)}
	s := session.New(session.Config{Name: name}, session.Options{
		Open: func(ctx context.Context, cols, rows int, term string) (session.Stream, error) {
			ms := newMemStream()
			p.mu.Lock()
			p.stream = ms
			p.mu.Unlock()
			return ms, nil
		},
	}, 80, 24)
	s.OnChange = func() {
		select {
		case p.changeCh <- struct{}{}:
		default:
		}
	}
	a.nextConn++
	cn := &conn{
		id:   a.nextConn,
		kind: layout.Terminal,
		host: assets.Host{ID: "h-" + name, Name: name, Address: "127.0.0.1", User: "demo"},
		s:    s,
		tv:   newTermView(sessTarget{s}, float32(a.settings.TerminalFontSize)),
	}
	a.conns[cn.id] = cn
	if at.pane != 0 {
		_, node := a.ws.Locate(at.pane)
		if node == nil || !a.ws.Place(cn.item(), node.ID, at.edge) {
			t.Fatalf("Place(%d) failed", at.pane)
		}
		p.tab, _ = a.ws.Locate(cn.id)
	} else {
		p.tab = a.ws.Open(cn.item())
	}
	p.cn = cn
	s.Start()
	p.waitState(t, session.Connected, 1)
	return p
}

func TestCmdWatchOSC133(t *testing.T) {
	a := newCmdTestApp(t)
	m := locales.In("en")
	p1 := openCmdTestPane(t, a, "one", openAt{})
	p2 := openCmdTestPane(t, a, "two", openAt{})
	// Active tab is p2; p1 is in background.
	a.ws.Active = 1

	t0 := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

	// Initial login MOTD + stray OSC 133;A/D on connect must not trigger.
	p1.cn.s.Term.WriteString("Welcome!\r\n\x1b]133;D;0\x07\x1b]133;A\x07$ ")
	a.watchCommandsAt(t0, nil)
	if p1.cn.cmd.done || p1.cn.cmd.running {
		t.Fatalf("baseline connect should be idle: %+v", p1.cn.cmd)
	}

	// Stray D without C never triggers.
	p1.cn.s.Term.WriteString("\x1b]133;D;0\x07\x1b]133;A\x07$ ")
	a.watchCommandsAt(t0.Add(5*time.Second), nil)
	if p1.cn.cmd.done {
		t.Fatal("stray OSC 133;D without C triggered done")
	}

	// Background command shorter than minDur (3s) is filtered out.
	p1.cn.s.Term.WriteString("\x1b]133;C\x07")
	a.watchCommandsAt(t0.Add(10*time.Second), nil)
	p1.cn.s.Term.WriteString("fast\r\n\x1b]133;D;0\x07\x1b]133;A\x07$ ")
	a.watchCommandsAt(t0.Add(12*time.Second), nil)
	if p1.cn.cmd.done || p1.cn.cmd.running {
		t.Fatalf("short 2s command should not trigger done: %+v", p1.cn.cmd)
	}

	// Background command >= 3s with exit code 0 triggers done.
	p1.cn.s.Term.WriteString("\x1b]133;C\x07")
	a.watchCommandsAt(t0.Add(20*time.Second), nil)
	p1.cn.s.Term.WriteString("ok\r\n\x1b]133;D;0\x07\x1b]133;A\x07$ ")
	a.watchCommandsAt(t0.Add(23*time.Second), nil)
	if !p1.cn.cmd.done || !p1.cn.cmd.hasExitCode || p1.cn.cmd.exitCode != 0 {
		t.Fatalf("expected done exit 0, got %+v", p1.cn.cmd)
	}
	if got := a.paneCommandDoneText(m, p1.cn); got != m.TabCommandDone() {
		t.Fatalf("exit 0 text = %q, want %q", got, m.TabCommandDone())
	}

	// Re-running a command while done is set clears done.
	p1.cn.s.Term.WriteString("\x1b]133;C\x07")
	a.watchCommandsAt(t0.Add(25*time.Second), nil)
	if p1.cn.cmd.done || !p1.cn.cmd.running {
		t.Fatalf("re-run should clear done and mark running: %+v", p1.cn.cmd)
	}

	// Non-zero exit code reports TabCommandDoneExit.
	p1.cn.s.Term.WriteString("fail\r\n\x1b]133;D;2\x07\x1b]133;A\x07$ ")
	a.watchCommandsAt(t0.Add(29*time.Second), nil)
	if !p1.cn.cmd.done || !p1.cn.cmd.hasExitCode || p1.cn.cmd.exitCode != 2 {
		t.Fatalf("expected done exit 2, got %+v", p1.cn.cmd)
	}
	if got := a.paneCommandDoneText(m, p1.cn); got != m.TabCommandDoneExit("2") {
		t.Fatalf("exit 2 text = %q, want %q", got, m.TabCommandDoneExit("2"))
	}

	// Switching back to p1 immediately clears done.
	a.ws.Active = 0
	a.watchCommandsAt(t0.Add(30*time.Second), nil)
	if p1.cn.cmd.done || p1.cn.cmd.hasExitCode || p1.cn.cmd.exitCode != 0 {
		t.Fatalf("switching back should clear done: %+v", p1.cn.cmd)
	}

	// Foreground command on visible tab p1 is suppressed even when >= minDur.
	p1.cn.s.Term.WriteString("\x1b]133;C\x07")
	a.watchCommandsAt(t0.Add(31*time.Second), nil)
	p1.cn.s.Term.WriteString("fg\r\n\x1b]133;D;0\x07\x1b]133;A\x07$ ")
	a.watchCommandsAt(t0.Add(40*time.Second), nil)
	if p1.cn.cmd.done || p1.cn.cmd.running {
		t.Fatalf("foreground command should not set done: %+v", p1.cn.cmd)
	}

	// Switch back to p2 so p1 is in background for same-frame C+D tests.
	a.ws.Active = 1
	a.watchCommandsAt(t0.Add(41*time.Second), nil)

	// Same-frame D + C while already running must NOT lose the newly started command.
	p1.cn.s.Term.WriteString("\x1b]133;C\x07")
	a.watchCommandsAt(t0.Add(50*time.Second), nil)
	p1.cn.s.Term.WriteString("\x1b]133;D;0\x07\x1b]133;C\x07")
	a.watchCommandsAt(t0.Add(55*time.Second), nil)
	if !p1.cn.cmd.running || p1.cn.cmd.done {
		t.Fatalf("same-frame D+C lost newly started command: %+v", p1.cn.cmd)
	}
	p1.cn.s.Term.WriteString("\x1b]133;D;7\x07")
	a.watchCommandsAt(t0.Add(59*time.Second), nil)
	if !p1.cn.cmd.done || !p1.cn.cmd.hasExitCode || p1.cn.cmd.exitCode != 7 {
		t.Fatalf("newly started command after D+C failed to finish: %+v", p1.cn.cmd)
	}

	// Same-frame C + D while idle: ignored when minDur=3s, triggers when minDur=0.
	a.ws.Active = 0
	a.watchCommandsAt(t0.Add(60*time.Second), nil)
	a.ws.Active = 1
	p1.cn.s.Term.WriteString("\x1b]133;C\x07\x1b]133;D;3\x07")
	a.watchCommandsAt(t0.Add(61*time.Second), nil)
	if p1.cn.cmd.done || p1.cn.cmd.running {
		t.Fatalf("same-frame C+D with minDur=3s should stay idle: %+v", p1.cn.cmd)
	}
	a.settings.CommandDoneMinSeconds = 0
	p1.cn.s.Term.WriteString("\x1b]133;C\x07\x1b]133;D;4\x07")
	a.watchCommandsAt(t0.Add(62*time.Second), nil)
	if !p1.cn.cmd.done || !p1.cn.cmd.hasExitCode || p1.cn.cmd.exitCode != 4 {
		t.Fatalf("same-frame C+D with minDur=0 should mark done exit 4: %+v", p1.cn.cmd)
	}

	_ = p2
}

func TestCmdWatchBracketedPaste(t *testing.T) {
	a := newCmdTestApp(t)
	p1 := openCmdTestPane(t, a, "one", openAt{})
	_ = openCmdTestPane(t, a, "two", openAt{})
	a.ws.Active = 0

	t0 := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

	// Shell enables bracketed paste at initial prompt.
	p1.cn.s.Term.WriteString("\x1b[?2004h$ ")
	a.watchCommandsAt(t0, nil)
	if p1.cn.cmd.done || p1.cn.cmd.running {
		t.Fatalf("initial ?2004h should be baseline only: %+v", p1.cn.cmd)
	}

	// Normal primary-screen flow: Enter -> ?2004l -> switch to background -> ?2004h after 4s.
	p1.sendEnter(t)
	a.watchCommandsAt(t0.Add(1*time.Second), nil)
	if !p1.cn.cmd.running {
		t.Fatal("Enter did not start running state")
	}
	p1.cn.s.Term.WriteString("\x1b[?2004lworking...\r\n")
	a.ws.Active = 1
	a.watchCommandsAt(t0.Add(2*time.Second), nil)
	p1.cn.s.Term.WriteString("\x1b[?2004h$ ")
	a.watchCommandsAt(t0.Add(5*time.Second), nil)
	if !p1.cn.cmd.done || p1.cn.cmd.running {
		t.Fatalf("L2A ?2004h edge should trigger done: %+v", p1.cn.cmd)
	}

	// Clear done by switching back.
	a.ws.Active = 0
	a.watchCommandsAt(t0.Add(6*time.Second), nil)

	// Fast shell turns ?2004l off before the frame sees Enter; later ?2004h still triggers.
	p1.sendEnter(t)
	p1.cn.s.Term.WriteString("\x1b[?2004l")
	a.watchCommandsAt(t0.Add(10*time.Second), nil)
	if !p1.cn.cmd.running || !p1.cn.cmd.wasBracketed {
		t.Fatalf("fast ?2004l after Enter should preserve wasBracketed: %+v", p1.cn.cmd)
	}
	// Interactive mid-command Enter (e.g. sudo password) keeps wasBracketed intact.
	p1.sendEnter(t)
	a.ws.Active = 1
	a.watchCommandsAt(t0.Add(11*time.Second), nil)
	p1.cn.s.Term.WriteString("\x1b[?2004h$ ")
	a.watchCommandsAt(t0.Add(15*time.Second), nil)
	if !p1.cn.cmd.done {
		t.Fatalf("L2A should still trigger after mid-command Enter: %+v", p1.cn.cmd)
	}

	// Clear done, then verify AltScreen and Mouse modes ignore UserEnters.
	a.ws.Active = 0
	a.watchCommandsAt(t0.Add(16*time.Second), nil)

	p1.cn.s.Term.WriteString("\x1b[?1049h") // enter alt-screen (vim/htop)
	a.watchCommandsAt(t0.Add(17*time.Second), nil)
	p1.sendEnter(t)
	a.ws.Active = 1
	a.watchCommandsAt(t0.Add(18*time.Second), nil)
	if p1.cn.cmd.running {
		t.Fatalf("Enter inside AltScreen must not start running: %+v", p1.cn.cmd)
	}
	p1.cn.s.Term.WriteString("\x1b[?1049l") // leave alt-screen
	a.watchCommandsAt(t0.Add(22*time.Second), nil)
	if p1.cn.cmd.done {
		t.Fatalf("leaving AltScreen without shell start must not trigger done: %+v", p1.cn.cmd)
	}

	// Mouse mode on primary screen ignores UserEnters.
	p1.cn.s.Term.WriteString("\x1b[?1000h")
	a.watchCommandsAt(t0.Add(23*time.Second), nil)
	p1.sendEnter(t)
	a.watchCommandsAt(t0.Add(24*time.Second), nil)
	if p1.cn.cmd.running {
		t.Fatalf("Enter in Mouse mode must not start running: %+v", p1.cn.cmd)
	}
}

func TestCmdWatchCwdReports(t *testing.T) {
	a := newCmdTestApp(t)
	p1 := openCmdTestPane(t, a, "one", openAt{})
	_ = openCmdTestPane(t, a, "two", openAt{})
	a.ws.Active = 0

	t0 := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

	// Initial OSC 7 on connect establishes baseline without triggering.
	p1.cn.s.Term.WriteString("\x1b]7;file://box/home/demo\x07$ ")
	a.watchCommandsAt(t0, nil)
	if p1.cn.cmd.done || p1.cn.cmd.running {
		t.Fatalf("baseline OSC 7 should be idle: %+v", p1.cn.cmd)
	}

	// Short command (< 3s) does not trigger.
	p1.sendEnter(t)
	a.ws.Active = 1
	a.watchCommandsAt(t0.Add(1*time.Second), nil)
	p1.cn.s.Term.WriteString("\x1b]7;file://box/tmp\x07$ ")
	a.watchCommandsAt(t0.Add(2*time.Second), nil)
	if p1.cn.cmd.done || p1.cn.cmd.running {
		t.Fatalf("short OSC 7 command should not trigger done: %+v", p1.cn.cmd)
	}

	// Long command (>= 3s) in background triggers done on next OSC 7.
	p1.sendEnter(t)
	a.watchCommandsAt(t0.Add(10*time.Second), nil)
	p1.cn.s.Term.WriteString("\x1b]7;file://box/var\x07$ ")
	a.watchCommandsAt(t0.Add(14*time.Second), nil)
	if !p1.cn.cmd.done || p1.cn.cmd.running {
		t.Fatalf("L2B OSC 7 should trigger done after minDur: %+v", p1.cn.cmd)
	}
}

func TestCmdWatchProcProbe(t *testing.T) {
	a := newCmdTestApp(t)
	p1 := openCmdTestPane(t, a, "one", openAt{})
	_ = openCmdTestPane(t, a, "two", openAt{})
	a.ws.Active = 0

	var clockMu sync.Mutex
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	setNow := func(tm time.Time) {
		clockMu.Lock()
		now = tm
		clockMu.Unlock()
	}
	a.cmdNow = getNow

	type probeResp struct {
		idle bool
		err  error
	}
	var probeMu sync.Mutex
	var responses []probeResp
	probeCalls := 0
	probeDone := make(chan struct{}, 16)
	a.cmdProbe = func(ctx context.Context, cn *conn) (bool, error) {
		probeMu.Lock()
		probeCalls++
		var r probeResp
		if len(responses) > 0 {
			r = responses[0]
			responses = responses[1:]
		}
		probeMu.Unlock()
		defer func() { probeDone <- struct{}{} }()
		return r.idle, r.err
	}
	waitProbe := func() {
		t.Helper()
		select {
		case <-probeDone:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for L3 probe goroutine")
		}
		// Drain posted result on UI thread.
		deadline := time.After(2 * time.Second)
		for p1.cn.cmd.probeGen != 0 {
			a.drain()
			if p1.cn.cmd.probeGen == 0 {
				break
			}
			select {
			case <-deadline:
				t.Fatal("timed out waiting for probe post to drain")
			default:
				runtime.Gosched()
			}
		}
	}

	// Baseline connect.
	a.watchCommandsAt(getNow(), nil)

	// Start command while tab 0 is VISIBLE: no probe should be scheduled.
	p1.sendEnter(t)
	a.watchCommandsAt(getNow(), nil)
	setNow(getNow().Add(2 * time.Second))
	a.watchCommandsAt(getNow(), nil)
	probeMu.Lock()
	calls := probeCalls
	probeMu.Unlock()
	if calls != 0 {
		t.Fatalf("expected 0 probes while visible, got %d", calls)
	}

	// Switch to tab 1 (p1 in background): busy -> idle triggers done.
	a.ws.Active = 1
	probeMu.Lock()
	responses = []probeResp{{idle: false}, {idle: true}}
	probeMu.Unlock()

	var waited time.Duration
	a.watchCommandsAt(getNow(), func(d time.Duration) { waited = d })
	waitProbe()
	if !p1.cn.cmd.procSawBusy || p1.cn.cmd.done {
		t.Fatalf("after busy probe expected procSawBusy=true done=false: %+v", p1.cn.cmd)
	}

	// Before cmdProbeEvery elapses, watcher schedules timer instead of probing.
	waited = 0
	setNow(getNow().Add(500 * time.Millisecond))
	a.watchCommandsAt(getNow(), func(d time.Duration) { waited = d })
	if waited != 1500*time.Millisecond {
		t.Fatalf("expected after(1.5s), got %v", waited)
	}

	// After cmdProbeEvery (total elapsed 4s >= 3s), idle probe marks done.
	setNow(getNow().Add(1500 * time.Millisecond))
	a.watchCommandsAt(getNow(), nil)
	waitProbe()
	if !p1.cn.cmd.done || p1.cn.cmd.running {
		t.Fatalf("expected L3 busy->idle to mark done: %+v", p1.cn.cmd)
	}

	// Short command returning idle at 1s (< minDur=3s) with output stops running
	// without setting done or false-triggering on later frames.
	a.ws.Active = 0
	a.watchCommandsAt(getNow(), nil)
	a.ws.Active = 1
	shortStart := getNow().Add(5 * time.Second)
	setNow(shortStart)
	p1.sendEnter(t)
	a.watchCommandsAt(shortStart, nil)
	p1.cn.s.Term.WriteString("short output\r\n")
	probeMu.Lock()
	responses = []probeResp{{idle: true}}
	probeMu.Unlock()
	setNow(shortStart.Add(cmdProbeInitial))
	a.watchCommandsAt(getNow(), nil)
	waitProbe()
	if p1.cn.cmd.done || p1.cn.cmd.running {
		t.Fatalf("short L3 command should stop running without done: %+v", p1.cn.cmd)
	}

	// Command watched in foreground until >= minDur, then backgrounded: first idle
	// probe without prior busy still triggers done when gen > enterGen.
	a.ws.Active = 0
	fgStart := getNow().Add(5 * time.Second)
	setNow(fgStart)
	p1.sendEnter(t)
	a.watchCommandsAt(fgStart, nil)
	p1.cn.s.Term.WriteString("working...\r\n")
	a.ws.Active = 1
	probeMu.Lock()
	responses = []probeResp{{idle: true}}
	probeMu.Unlock()
	setNow(fgStart.Add(4 * time.Second))
	a.watchCommandsAt(getNow(), nil)
	waitProbe()
	if !p1.cn.cmd.done || p1.cn.cmd.running {
		t.Fatalf("idle probe after elapsed>=max(minDur,1s) with output should mark done: %+v", p1.cn.cmd)
	}

	// Clear done, start new command, and return 3 consecutive ErrNoShellIdle -> fallback to L4.
	a.ws.Active = 0
	a.watchCommandsAt(getNow(), nil)
	a.ws.Active = 1

	startAt := getNow().Add(10 * time.Second)
	setNow(startAt)
	p1.sendEnter(t)
	a.watchCommandsAt(startAt, nil)

	probeMu.Lock()
	responses = []probeResp{
		{err: session.ErrNoShellIdle},
		{err: session.ErrNoShellIdle},
		{err: session.ErrNoShellIdle},
	}
	probeMu.Unlock()

	for i := range cmdProbeTries {
		if i == 0 {
			setNow(startAt.Add(cmdProbeInitial))
		} else {
			setNow(getNow().Add(cmdProbeEvery))
		}
		a.watchCommandsAt(getNow(), nil)
		waitProbe()
	}
	if !p1.cn.cmd.procFailed {
		t.Fatalf("expected procFailed after %d misses: %+v", cmdProbeTries, p1.cn.cmd)
	}

	// No further L3 probes run; L4 takes over and triggers after quiet + prompt.
	probeMu.Lock()
	callsAfterFail := probeCalls
	probeMu.Unlock()
	p1.cn.s.Term.WriteString("finished\r\nuser@host:~$ ")
	promptAt := getNow()
	a.watchCommandsAt(promptAt, func(d time.Duration) { waited = d })
	if waited != cmdQuietWait {
		t.Fatalf("L4 fallback expected after(%v), got %v", cmdQuietWait, waited)
	}
	setNow(promptAt.Add(cmdQuietWait))
	a.watchCommandsAt(getNow(), nil)
	if !p1.cn.cmd.done {
		t.Fatalf("L4 fallback after procFailed should mark done: %+v", p1.cn.cmd)
	}
	probeMu.Lock()
	if probeCalls != callsAfterFail {
		t.Fatalf("unexpected probe after procFailed: %d -> %d", callsAfterFail, probeCalls)
	}
	probeMu.Unlock()
}

func TestCmdWatchQuietPromptFallback(t *testing.T) {
	a := newCmdTestApp(t)
	p1 := openCmdTestPane(t, a, "one", openAt{})
	_ = openCmdTestPane(t, a, "two", openAt{})
	a.ws.Active = 1 // p1 in background

	t0 := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	a.watchCommandsAt(t0, nil)

	// Start command in background.
	p1.sendEnter(t)
	a.watchCommandsAt(t0, nil)

	// Non-prompt streaming output (like tail -f) never triggers, even after long quiet.
	p1.cn.s.Term.WriteString("2026-12-04 INFO listening on :8080\r\n")
	var waited time.Duration
	a.watchCommandsAt(t0.Add(4*time.Second), func(d time.Duration) { waited = d })
	if waited != cmdQuietWait {
		t.Fatalf("expected quiet wait %v, got %v", cmdQuietWait, waited)
	}
	waited = 0
	a.watchCommandsAt(t0.Add(6*time.Second), func(d time.Duration) { waited = d })
	if p1.cn.cmd.done || !p1.cn.cmd.running {
		t.Fatalf("tail -f output must not trigger done: %+v", p1.cn.cmd)
	}
	if waited != 0 {
		t.Fatalf("checked non-prompt should not reschedule busy loop, got %v", waited)
	}

	// Python REPL prompt (>>>) must not trigger.
	p1.cn.s.Term.WriteString(">>> ")
	a.watchCommandsAt(t0.Add(7*time.Second), nil)
	a.watchCommandsAt(t0.Add(9*time.Second), nil)
	if p1.cn.cmd.done {
		t.Fatalf("python >>> prompt must not trigger done: %+v", p1.cn.cmd)
	}

	// Shell prompt appears (with right-aligned prompt separated by two spaces):
	// waits for cmdQuietWait, then triggers done.
	p1.cn.s.Term.WriteString("\r\nuser@box:~$   12:00\x1b[7D")
	a.watchCommandsAt(t0.Add(10*time.Second), func(d time.Duration) { waited = d })
	if p1.cn.cmd.done || waited != cmdQuietWait {
		t.Fatalf("before quiet wait: done=%v waited=%v", p1.cn.cmd.done, waited)
	}
	a.watchCommandsAt(t0.Add(11*time.Second), func(d time.Duration) { waited = d })
	if p1.cn.cmd.done || waited != 500*time.Millisecond {
		t.Fatalf("mid quiet wait: done=%v waited=%v", p1.cn.cmd.done, waited)
	}
	a.watchCommandsAt(t0.Add(11*time.Second+500*time.Millisecond), nil)
	if !p1.cn.cmd.done || p1.cn.cmd.running {
		t.Fatalf("expected L4 prompt after quiet wait to mark done: %+v", p1.cn.cmd)
	}

	// Short command (< minDur) returning to prompt is filtered out.
	a.ws.Active = 0
	a.watchCommandsAt(t0.Add(12*time.Second), nil)
	a.ws.Active = 1
	p1.sendEnter(t)
	a.watchCommandsAt(t0.Add(20*time.Second), nil)
	p1.cn.s.Term.WriteString("\r\nfile.txt\r\nuser@box:~$ ")
	a.watchCommandsAt(t0.Add(21*time.Second), nil)
	a.watchCommandsAt(t0.Add(23*time.Second), nil)
	if p1.cn.cmd.done || p1.cn.cmd.running {
		t.Fatalf("short L4 command (1s < 3s) should not trigger done: %+v", p1.cn.cmd)
	}

	// Command finishing while visible clears running so switching away does not false-trigger.
	a.ws.Active = 0
	p1.sendEnter(t)
	a.watchCommandsAt(t0.Add(30*time.Second), nil)
	p1.cn.s.Term.WriteString("\r\nlisted\r\nuser@box:~$ ")
	a.watchCommandsAt(t0.Add(34*time.Second), nil)
	a.watchCommandsAt(t0.Add(36*time.Second), nil)
	if p1.cn.cmd.running || p1.cn.cmd.done {
		t.Fatalf("foreground quiet prompt should clear running: %+v", p1.cn.cmd)
	}
	a.ws.Active = 1
	a.watchCommandsAt(t0.Add(37*time.Second), nil)
	if p1.cn.cmd.done {
		t.Fatal("switching away after foreground command finished false-triggered done")
	}
}

func TestCmdWatchVisibilityMultiPanePriorityAndMoreTabs(t *testing.T) {
	a := newCmdTestApp(t)
	m := locales.In("en")

	// Tab 0 has two split panes: p1a (focused) and p1b (unfocused).
	p1a := openCmdTestPane(t, a, "p1a", openAt{})
	p1b := openCmdTestPane(t, a, "p1b", openAt{pane: p1a.cn.id, edge: layout.Right})
	tab0 := p1a.tab
	// Make p1a the focused pane of tab0.
	_, n1a := a.ws.Locate(p1a.cn.id)
	tab0.Focus = n1a.ID

	// Tab 1 and Tab 2.
	p2 := openCmdTestPane(t, a, "p2", openAt{})
	p3 := openCmdTestPane(t, a, "p3", openAt{})
	a.ws.Active = 1 // tab1 (p2) is active; tab0 and tab2 are background.

	t0 := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	a.watchCommandsAt(t0, nil)

	// Unfocused pane p1b in tab0 finishes a command -> tab0 shows CommandDone.
	p1b.cn.s.Term.WriteString("\x1b]133;C\x07")
	a.watchCommandsAt(t0.Add(1*time.Second), nil)
	p1b.cn.s.Term.WriteString("\x1b]133;D;0\x07")
	a.watchCommandsAt(t0.Add(5*time.Second), nil)

	if !a.tabCommandDone(tab0) {
		t.Fatal("tabCommandDone should aggregate across all panes in tab0")
	}
	if kind, _ := a.tabDotState(m, p1a.cn, tab0, t0.Add(5*time.Second)); kind != tabDotCommandDone {
		t.Fatalf("expected tabDotCommandDone for connected multi-pane tab, got %v", kind)
	}

	// Disconnecting focused pane p1a: non-Connected state MUST override command-done.
	p1a.disconnect(errors.New("network lost"))
	p1a.waitState(t, session.Disconnected, 1)
	kind, st := a.tabDotState(m, p1a.cn, tab0, t0.Add(6*time.Second))
	if kind != tabDotState || st != session.Disconnected {
		t.Fatalf("disconnected state must override command-done: got kind=%v state=%v", kind, st)
	}

	// Reconnect p1a and verify reconnect resets cmdWatch state cleanly.
	p1a.cn.s.Reconnect()
	p1a.waitState(t, session.Connected, 2)
	p1a.cn.s.Term.WriteString("MOTD\r\n\x1b]133;D;0\x07\x1b]133;A\x07$ ")
	a.watchCommandsAt(t0.Add(7*time.Second), nil)
	if p1a.cn.cmd.done || p1a.cn.cmd.connects != 2 {
		t.Fatalf("reconnect should reset and sync connects=2: %+v", p1a.cn.cmd)
	}

	// Hidden tabs count for moreTabs: make tab2 (p3) also done.
	p3.cn.s.Term.WriteString("\x1b]133;C\x07")
	a.watchCommandsAt(t0.Add(10*time.Second), nil)
	p3.cn.s.Term.WriteString("\x1b]133;D;1\x07")
	a.watchCommandsAt(t0.Add(14*time.Second), nil)

	// Suppose only tab1 (start=1, k=1) is visible in tab bar -> tab0 and tab2 are hidden and done.
	label, doneHidden := a.moreTabsLabel(m, 1, 1)
	wantLabel := m.MoreTabs(2) + " · " + m.TabCommandDoneTabs(2)
	if doneHidden != 2 || label != wantLabel {
		t.Fatalf("moreTabsLabel(1,1) = (%q, %d), want (%q, 2)", label, doneHidden, wantLabel)
	}
	// If tab0 and tab1 are shown (start=0, k=2), only tab2 is hidden and done.
	label, doneHidden = a.moreTabsLabel(m, 0, 2)
	wantLabel = m.MoreTabs(1) + " · " + m.TabCommandDoneTabs(1)
	if doneHidden != 1 || label != wantLabel {
		t.Fatalf("moreTabsLabel(0,2) = (%q, %d), want (%q, 1)", label, doneHidden, wantLabel)
	}
	// If tab0, tab1, tab2 are all shown (start=0, k=3), 0 hidden done.
	if got := a.moreTabsCommandDone(0, 3); got != 0 {
		t.Fatalf("moreTabsCommandDone(0,3) = %d, want 0", got)
	}

	// Settings page makes main window's active tab (tab1 / p2) NOT visible.
	a.main.page = pageSettings
	p2.cn.s.Term.WriteString("\x1b]133;C\x07")
	a.watchCommandsAt(t0.Add(20*time.Second), nil)
	p2.cn.s.Term.WriteString("\x1b]133;D;0\x07")
	a.watchCommandsAt(t0.Add(24*time.Second), nil)
	if !p2.cn.cmd.done {
		t.Fatal("command finishing while Settings page is open should mark active tab done")
	}
	// Returning from Settings immediately clears done on active tab1, while tab0/tab2 stay done.
	a.main.page = pageWorkspace
	a.watchCommandsAt(t0.Add(25*time.Second), nil)
	if p2.cn.cmd.done {
		t.Fatal("returning from Settings should clear done on active tab")
	}
	if !p1b.cn.cmd.done || !p3.cn.cmd.done {
		t.Fatal("background tabs should remain done when returning from Settings")
	}

	// Multi-window visibility: move tab2 (p3) to a second workspace window w2.
	w2 := a.NewWindow()
	if !a.moveTab(p3.tab.ID, w2) {
		t.Fatal("moveTab to w2 failed")
	}
	// Even if main window opens Settings, w2's active tab is visible -> clears p3 done.
	a.main.page = pageSettings
	a.watchCommandsAt(t0.Add(26*time.Second), nil)
	if p3.cn.cmd.done {
		t.Fatal("active tab in open second window must be visible and clear done")
	}
	// Command finishing in visible w2 is suppressed.
	p3.cn.s.Term.WriteString("\x1b]133;C\x07")
	a.watchCommandsAt(t0.Add(30*time.Second), nil)
	p3.cn.s.Term.WriteString("\x1b]133;D;0\x07")
	a.watchCommandsAt(t0.Add(35*time.Second), nil)
	if p3.cn.cmd.done {
		t.Fatal("command in visible second window should not mark done")
	}
	// If w2 is gone (closed during quit), its tabs are not visible.
	w2.gone = true
	p3.cn.s.Term.WriteString("\x1b]133;C\x07")
	a.watchCommandsAt(t0.Add(40*time.Second), nil)
	p3.cn.s.Term.WriteString("\x1b]133;D;0\x07")
	a.watchCommandsAt(t0.Add(45*time.Second), nil)
	if !p3.cn.cmd.done {
		t.Fatal("tab in gone window should not be treated as visible")
	}

	// CommandDoneNotify=false clears existing done state and suppresses new triggers.
	s := a.Settings()
	s.CommandDoneNotify = false
	if err := a.ApplySettings(s); err != nil {
		t.Fatalf("ApplySettings: %v", err)
	}
	if p1b.cn.cmd.done || p3.cn.cmd.done || a.tabCommandDone(tab0) {
		t.Fatal("disabling CommandDoneNotify must clear existing done state")
	}
	p3.cn.s.Term.WriteString("\x1b]133;C\x07")
	a.watchCommandsAt(t0.Add(50*time.Second), nil)
	p3.cn.s.Term.WriteString("\x1b]133;D;0\x07")
	a.watchCommandsAt(t0.Add(55*time.Second), nil)
	if p3.cn.cmd.done || p3.cn.cmd.running {
		t.Fatal("disabled CommandDoneNotify must suppress detection")
	}
}

func TestCmdWatchSettingsSearch(t *testing.T) {
	for _, loc := range []string{"en", "zh-Hans"} {
		m := locales.In(loc)
		got := settingsMatches(m, "command completion")
		foundNotify := false
		for _, h := range flatHits(got) {
			if h.page == prefTerminal && h.label == m.CommandDoneNotify() {
				foundNotify = true
			}
		}
		if !foundNotify {
			t.Errorf("%s: CommandDoneNotify not found in settings search: %+v", loc, got)
		}
		gotMin := settingsMatches(m, "minimum command duration")
		foundMin := false
		for _, h := range flatHits(gotMin) {
			if h.page == prefTerminal && h.label == m.CommandDoneMinTime() {
				foundMin = true
			}
		}
		if !foundMin {
			t.Errorf("%s: CommandDoneMinTime not found in settings search: %+v", loc, gotMin)
		}
	}
}

func TestCmdWatchSameFrameFastCompletions(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

	t.Run("L2A_idle_and_running", func(t *testing.T) {
		a := newCmdTestApp(t)
		p1 := openCmdTestPane(t, a, "one", openAt{})
		_ = openCmdTestPane(t, a, "two", openAt{})
		a.ws.Active = 1

		p1.cn.s.Term.WriteString("\x1b[?2004h$ ")
		a.watchCommandsAt(t0, nil)

		// Idle fast same-frame Enter -> ?2004l -> ?2004h: minDur=3s stays idle, not stuck running.
		p1.sendEnter(t)
		p1.cn.s.Term.WriteString("\x1b[?2004lfast\r\n\x1b[?2004h$ ")
		a.watchCommandsAt(t0.Add(1*time.Second), nil)
		if p1.cn.cmd.running || p1.cn.cmd.done {
			t.Fatalf("fast same-frame L2A with minDur=3s should be idle: %+v", p1.cn.cmd)
		}

		// With minDur=0, same-frame L2A triggers done.
		a.settings.CommandDoneMinSeconds = 0
		p1.sendEnter(t)
		p1.cn.s.Term.WriteString("\x1b[?2004lfast\r\n\x1b[?2004h$ ")
		a.watchCommandsAt(t0.Add(2*time.Second), nil)
		if !p1.cn.cmd.done || p1.cn.cmd.running {
			t.Fatalf("fast same-frame L2A with minDur=0 should mark done: %+v", p1.cn.cmd)
		}

		// Interactive Enter while running (e.g. sudo password) followed in the same
		// frame by ?2004h preserves the original startedAt and triggers done for minDur=3s.
		a.settings.CommandDoneMinSeconds = 3
		a.ws.Active = 0
		a.watchCommandsAt(t0.Add(3*time.Second), nil)
		p1.sendEnter(t)
		p1.cn.s.Term.WriteString("\x1b[?2004lPassword: ")
		a.watchCommandsAt(t0.Add(10*time.Second), nil)
		a.ws.Active = 1
		p1.sendEnter(t)
		p1.cn.s.Term.WriteString("\r\nok\r\n\x1b[?2004h$ ")
		a.watchCommandsAt(t0.Add(14*time.Second), nil)
		if !p1.cn.cmd.done || p1.cn.cmd.running {
			t.Fatalf("running L2A interactive Enter + same-frame ?2004h should mark done: %+v", p1.cn.cmd)
		}
	})

	t.Run("L2B_idle_and_running", func(t *testing.T) {
		a := newCmdTestApp(t)
		p1 := openCmdTestPane(t, a, "one", openAt{})
		_ = openCmdTestPane(t, a, "two", openAt{})
		a.ws.Active = 1

		p1.cn.s.Term.WriteString("\x1b]7;file://box/home\x07$ ")
		a.watchCommandsAt(t0, nil)

		// Idle fast same-frame Enter + OSC 7: minDur=3s stays idle, not stuck running.
		p1.sendEnter(t)
		p1.cn.s.Term.WriteString("ls\r\n\x1b]7;file://box/home\x07$ ")
		a.watchCommandsAt(t0.Add(1*time.Second), nil)
		if p1.cn.cmd.running || p1.cn.cmd.done {
			t.Fatalf("fast same-frame L2B with minDur=3s should be idle: %+v", p1.cn.cmd)
		}

		// With minDur=0, fast same-frame L2B triggers done.
		a.settings.CommandDoneMinSeconds = 0
		p1.sendEnter(t)
		p1.cn.s.Term.WriteString("ls\r\n\x1b]7;file://box/tmp\x07$ ")
		a.watchCommandsAt(t0.Add(2*time.Second), nil)
		if !p1.cn.cmd.done || p1.cn.cmd.running {
			t.Fatalf("fast same-frame L2B with minDur=0 should mark done: %+v", p1.cn.cmd)
		}

		// Running command + interactive Enter + same-frame OSC 7 preserves original startedAt.
		a.settings.CommandDoneMinSeconds = 3
		a.ws.Active = 0
		a.watchCommandsAt(t0.Add(3*time.Second), nil)
		p1.sendEnter(t)
		a.watchCommandsAt(t0.Add(10*time.Second), nil)
		a.ws.Active = 1
		p1.sendEnter(t)
		p1.cn.s.Term.WriteString("ok\r\n\x1b]7;file://box/var\x07$ ")
		a.watchCommandsAt(t0.Add(14*time.Second), nil)
		if !p1.cn.cmd.done || p1.cn.cmd.running {
			t.Fatalf("running L2B interactive Enter + same-frame OSC 7 should mark done: %+v", p1.cn.cmd)
		}
	})

	t.Run("L3_same_frame_output_and_no_output_stop", func(t *testing.T) {
		a := newCmdTestApp(t)
		p1 := openCmdTestPane(t, a, "one", openAt{})
		_ = openCmdTestPane(t, a, "two", openAt{})
		a.ws.Active = 1

		var clockMu sync.Mutex
		now := t0
		getNow := func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}
		setNow := func(tm time.Time) {
			clockMu.Lock()
			now = tm
			clockMu.Unlock()
		}
		a.cmdNow = getNow

		probeCalls := 0
		probeDone := make(chan struct{}, 8)
		a.cmdProbe = func(ctx context.Context, cn *conn) (bool, error) {
			probeCalls++
			defer func() { probeDone <- struct{}{} }()
			return true, nil
		}
		waitProbe := func() {
			t.Helper()
			select {
			case <-probeDone:
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for probe")
			}
			deadline := time.After(2 * time.Second)
			for p1.cn.cmd.probeGen != 0 {
				a.drain()
				if p1.cn.cmd.probeGen == 0 {
					break
				}
				select {
				case <-deadline:
					t.Fatal("timed out draining probe")
				default:
					runtime.Gosched()
				}
			}
		}

		a.watchCommandsAt(getNow(), nil)

		// Same-frame Enter + output (gen advances before Enter is observed):
		// enterGen uses prevGen, so first idle probe stops running cleanly (no infinite probing).
		p1.sendEnter(t)
		p1.cn.s.Term.WriteString("fast\r\n$ ")
		a.watchCommandsAt(getNow(), nil)
		setNow(getNow().Add(cmdProbeInitial))
		a.watchCommandsAt(getNow(), nil)
		waitProbe()
		if p1.cn.cmd.running || p1.cn.cmd.done {
			t.Fatalf("same-frame Enter+output L3 short cmd should stop cleanly: %+v", p1.cn.cmd)
		}

		// No-output Enter (gen == enterGen): 2 consecutive idle probes stop running cleanly.
		noOutStart := getNow().Add(5 * time.Second)
		setNow(noOutStart)
		p1.sendEnter(t)
		a.watchCommandsAt(noOutStart, nil)
		setNow(noOutStart.Add(cmdProbeInitial))
		a.watchCommandsAt(getNow(), nil)
		waitProbe()
		if !p1.cn.cmd.running || p1.cn.cmd.done {
			t.Fatalf("after 1st idle probe with no output should still wait once: %+v", p1.cn.cmd)
		}
		setNow(getNow().Add(cmdProbeEvery))
		a.watchCommandsAt(getNow(), nil)
		waitProbe()
		if p1.cn.cmd.running || p1.cn.cmd.done {
			t.Fatalf("after 2nd consecutive idle probe with no output should stop running: %+v", p1.cn.cmd)
		}
		callsAtStop := probeCalls
		setNow(getNow().Add(10 * time.Second))
		a.watchCommandsAt(getNow(), nil)
		if probeCalls != callsAtStop {
			t.Fatalf("L3 continued probing after stopping: %d -> %d", callsAtStop, probeCalls)
		}
	})

	t.Run("L4_same_frame_output", func(t *testing.T) {
		a := newCmdTestApp(t)
		p1 := openCmdTestPane(t, a, "one", openAt{})
		_ = openCmdTestPane(t, a, "two", openAt{})
		a.ws.Active = 1
		a.settings.CommandDoneMinSeconds = 0

		a.watchCommandsAt(t0, nil)
		// Same-frame Enter + output + prompt with minDur=0 triggers done after quiet wait.
		p1.sendEnter(t)
		p1.cn.s.Term.WriteString("hi\r\nuser@box:~$ ")
		var waited time.Duration
		a.watchCommandsAt(t0.Add(1*time.Second), func(d time.Duration) { waited = d })
		if waited != cmdQuietWait {
			t.Fatalf("expected quiet wait %v, got %v", cmdQuietWait, waited)
		}
		a.watchCommandsAt(t0.Add(1*time.Second+cmdQuietWait), nil)
		if !p1.cn.cmd.done || p1.cn.cmd.running {
			t.Fatalf("same-frame L4 with minDur=0 should mark done: %+v", p1.cn.cmd)
		}

		// Same-frame Enter + output + prompt with minDur=3s clears running without done.
		a.settings.CommandDoneMinSeconds = 3
		a.ws.Active = 0
		a.watchCommandsAt(t0.Add(5*time.Second), nil)
		a.ws.Active = 1
		p1.sendEnter(t)
		p1.cn.s.Term.WriteString("ls\r\nuser@box:~$ ")
		a.watchCommandsAt(t0.Add(10*time.Second), nil)
		a.watchCommandsAt(t0.Add(10*time.Second+cmdQuietWait), nil)
		if p1.cn.cmd.done || p1.cn.cmd.running {
			t.Fatalf("same-frame L4 with minDur=3s should stop running without done: %+v", p1.cn.cmd)
		}
	})
}

func TestCmdWatchForegroundQuietWake(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

	for _, withL3 := range []bool{false, true} {
		name := "L4"
		if withL3 {
			name = "L3"
		}
		t.Run(name, func(t *testing.T) {
			a := newCmdTestApp(t)
			probeCalls := 0
			if withL3 {
				a.cmdProbe = func(ctx context.Context, cn *conn) (bool, error) {
					probeCalls++
					return true, nil
				}
			}
			p1 := openCmdTestPane(t, a, "one", openAt{})
			_ = openCmdTestPane(t, a, "two", openAt{})
			a.ws.Active = 0 // visible

			a.watchCommandsAt(t0, nil)
			p1.sendEnter(t)
			p1.cn.s.Term.WriteString("done\r\nuser@box:~$ ")

			var waited time.Duration
			a.watchCommandsAt(t0.Add(1*time.Second), func(d time.Duration) { waited = d })
			if waited != cmdQuietWait {
				t.Fatalf("foreground %s should schedule after(%v), got %v", name, cmdQuietWait, waited)
			}
			if !p1.cn.cmd.running {
				t.Fatalf("expected running before quiet wait elapses")
			}

			// Wake once after cmdQuietWait: clears running while still visible.
			waited = 0
			a.watchCommandsAt(t0.Add(1*time.Second+cmdQuietWait), func(d time.Duration) { waited = d })
			if p1.cn.cmd.running || p1.cn.cmd.done || waited != 0 {
				t.Fatalf("foreground %s should clear running without rescheduling: cmd=%+v waited=%v", name, p1.cn.cmd, waited)
			}
			if probeCalls != 0 {
				t.Fatalf("foreground L3 must never invoke /proc probe, got %d", probeCalls)
			}

			// Switching away later (e.g. via tray/menu) must not false-trigger.
			a.ws.Active = 1
			a.watchCommandsAt(t0.Add(10*time.Second), nil)
			if p1.cn.cmd.done {
				t.Fatalf("switching away after foreground %s completion false-triggered done", name)
			}
		})
	}
}

func TestCmdWatchShortcutClearsSameFrame(t *testing.T) {
	a, tt := newTestApp(t)
	a.settings.CommandDoneNotify = true
	a.settings.CommandDoneMinSeconds = 3

	p1 := openCmdTestPane(t, a, "one", openAt{})
	_ = openCmdTestPane(t, a, "two", openAt{})
	a.ws.Active = 1
	tt.Frame()

	// Complete a background command in tab 0.
	p1.cn.s.Term.WriteString("\x1b]133;C\x07")
	tt.Frame()
	tt.Advance(4 * time.Second)
	p1.cn.s.Term.WriteString("\x1b]133;D;0\x07")
	tt.Frame()
	if !a.tabCommandDone(p1.tab) {
		t.Fatal("expected tab 0 to be command-done before shortcut")
	}

	// Switch to tab 0 via shortcut (appMods + Key1): watchCommands runs after
	// shortcuts on the very same frame, so done is already cleared before titleBar draws.
	tt.Key(appMods, ui.Key1)
	if a.ws.Active != 0 {
		t.Fatalf("shortcut did not switch to tab 0: active=%d", a.ws.Active)
	}
	if p1.cn.cmd.done || a.tabCommandDone(p1.tab) {
		t.Fatal("shortcut switching back to done tab did not clear done on the same frame")
	}
}
