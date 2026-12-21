package rdp

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type clipFilePeer struct {
	t    *testing.T
	s    *Session
	peer *rdpTransport
	path string
}

// Exercise the normal reader and writer over a local TLS desktop. Leave
// the initial empty list unacknowledged so each test controls reply order.
func newClipFilePeer(t *testing.T, flags byte) *clipFilePeer {
	t.Helper()
	cert := handshakeTestCert(t)
	client, server := net.Pipe()
	cfg := Config{
		Addr: "test.example:3389", User: "operator", Security: SecurityTLS,
		Width: 640, Height: 480, Clipboard: true,
		Dial: func(context.Context, string, string) (net.Conn, error) { return client, nil },
		VerifyCert: func(_ string, chain []*x509.Certificate) error {
			if len(chain) != 1 || !bytes.Equal(chain[0].Raw, cert.Leaf.Raw) {
				return errors.New("unexpected test TLS peer")
			}
			return nil
		},
	}
	s := New(cfg, Options{})
	t.Cleanup(func() { _ = server.Close(); s.Close() })
	s.Start()
	peer, err := openTestDesktop(server, cert, cfg, protocolTLS, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	p := &clipFilePeer{t, s, peer, clipTestFile(t, "sample", []byte("paste"))}
	if _, err := s.PrepareFilePaste([]string{p.path}, 1); !errors.Is(err, ErrFileClipboardUnavailable) {
		t.Fatalf("prepared before capability negotiation: %v", err)
	}
	p.send(clipTestCaps(flags))
	p.send(rdpTestClipPDU(1, 0, nil))
	p.expect(clipTestCaps(flags))
	p.expect(rdpTestClipPDU(2, 0, nil))
	return p
}

func (p *clipFilePeer) send(data []byte) {
	p.t.Helper()
	if err := testSendChannelPayload(p.peer, 1005, data); err != nil {
		p.t.Fatal(err)
	}
}

func (p *clipFilePeer) expect(data []byte) {
	p.t.Helper()
	if err := testExpectChannelPayload(p.peer, 1005, data); err != nil {
		p.t.Fatal(err)
	}
}

func (p *clipFilePeer) prepare() *FilePaste {
	p.t.Helper()
	paste, err := p.s.PrepareFilePaste([]string{p.path}, p.s.Status().Connects)
	if err != nil {
		p.t.Fatal(err)
	}
	return paste
}

func (p *clipFilePeer) offer(paste *FilePaste) <-chan error {
	p.t.Helper()
	done := make(chan error, 1)
	go func() { done <- paste.Paste() }()
	p.expect(rdpTestClipPDU(2, 0, append([]byte{1, 0xc0, 0, 0}, ntlmUTF16("FileGroupDescriptorW\x00")...)))
	return done
}

func (p *clipFilePeer) result(done <-chan error, want error) {
	p.t.Helper()
	select {
	case err := <-done:
		if !errors.Is(err, want) {
			p.t.Fatalf("paste result %v, want %v", err, want)
		}
	case <-time.After(5 * time.Second):
		p.t.Fatal("no paste result")
	}
}

func TestRDPSessionFilePaste(t *testing.T) {
	p := newClipFilePeer(t, 14)
	paste := p.prepare()
	if p.s.FileClipboardActive() {
		t.Fatal("preparation claimed the clipboard before confirmation")
	}
	done := p.offer(paste)
	if !p.s.FileClipboardActive() {
		t.Fatal("automatic text sync could replace the offer before acknowledgement")
	}
	ack := rdpTestClipPDU(3, 1, nil)
	list := rdpTestClipPDU(4, 0, []byte{1, 0xc0, 0, 0})
	p.send(ack) // the initial empty list, not this file offer
	p.send(list)
	p.expect(rdpTestClipPDU(5, 2, nil))
	p.send(ack)
	if err := testExpectInput(p.peer, true, []wireInput{
		scanInput(0x1d, false, false, true), scanInput(0x2f, false, false, true),
		scanInput(0x2f, false, false, false), scanInput(0x1d, false, false, false),
	}); err != nil {
		t.Fatal(err)
	}
	p.result(done, nil)
	paste.Cancel() // after Ctrl+V, don't interrupt transfers already running
	if !p.s.FileClipboardActive() {
		t.Fatal("automatic text sync could interrupt the transfer")
	}
	p.send(ack) // duplicate reply must not trigger a second chord
	p.send(list)
	desc := make([]byte, 596)
	desc[0], desc[4], desc[5], desc[40], desc[72] = 1, 0x44, 0x40, 0x80, 5
	copy(desc[76:], ntlmUTF16("sample"))
	p.expect(rdpTestClipPDU(5, 1, desc))
	size := clipTestRequest(0, 1, 8)
	p.send(rdpTestClipPDU(8, 0, size))
	p.expect(rdpTestClipPDU(9, 1, binary.LittleEndian.AppendUint64(size[:4:4], 5)))
	data := clipTestRequest(0, 2, 16)
	data[12] = 2
	p.send(rdpTestClipPDU(8, 0, data))
	p.expect(rdpTestClipPDU(9, 1, append(data[:4:4], "ste"...)))
	p.s.SetConfig(Config{Clipboard: false})
	p.send(rdpTestClipPDU(8, 0, data))
	p.expect(rdpTestClipPDU(9, 2, data[:4]))
}

func TestRDPSessionFilePasteReplaced(t *testing.T) {
	p := newClipFilePeer(t, 14)
	ack := rdpTestClipPDU(3, 1, nil)
	p.send(ack)
	first := p.offer(p.prepare())
	second := p.offer(p.prepare())
	p.result(first, ErrFileClipboardRejected)
	p.send(ack) // first file offer
	p.send(rdpTestClipPDU(3, 2, nil))
	p.result(second, ErrFileClipboardRejected)
	third := p.offer(p.prepare())
	p.s.SetClipboard("new text")
	p.expect(rdpTestClipPDU(2, 0, []byte{13, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0}))
	p.result(third, ErrFileClipboardRejected)
	p.send(ack)
	p.send(ack)
	p.send(rdpTestClipPDU(4, 0, []byte{13, 0, 0, 0}))
	p.expect(rdpTestClipPDU(5, 1, ntlmUTF16("new text\x00")))
	fourth := p.offer(p.prepare())
	p.send(rdpTestClipPDU(2, 0, nil)) // remote clipboard takes ownership
	p.expect(rdpTestClipPDU(3, 1, nil))
	p.result(fourth, ErrFileClipboardRejected)
	p.send(ack)
	p.send(rdpTestClipPDU(4, 0, []byte{1, 0xc0, 0, 0}))
	p.expect(rdpTestClipPDU(5, 2, nil))
}

func TestRDPSessionFilePasteRevocation(t *testing.T) {
	for _, reason := range []string{"cancel", "timeout", "changed", "deactivate", "disable", "close"} {
		t.Run(reason, func(t *testing.T) {
			p := newClipFilePeer(t, 14)
			p.send(rdpTestClipPDU(3, 1, nil))
			paste := p.prepare()
			done := p.offer(paste)
			c := paste.conn
			c.wireMu.Lock()
			file := c.channels.clipboard.files.items[0].file
			c.wireMu.Unlock()
			want := ErrFileClipboardRejected
			switch reason {
			case "cancel":
				paste.Cancel()
			case "timeout":
				c.wireMu.Lock()
				c.channels.clipboard.files.expires = time.Now().Add(-time.Second)
				c.wireMu.Unlock()
				c.signal()
			case "changed":
				want = ErrFileClipboardSource
				if err := os.Truncate(p.path, 1); err != nil {
					t.Fatal(err)
				}
				p.send(rdpTestClipPDU(3, 1, nil))
			case "deactivate":
				want = ErrFileClipboardUnavailable
				if err := testServerData(p.peer, p.peer.globalID, controlPDU(serverChannelID, shareDeactivate, nil)); err != nil {
					t.Fatal(err)
				}
			case "disable":
				want = ErrFileClipboardUnavailable
				p.s.SetConfig(Config{})
			case "close":
				want = ErrFileClipboardUnavailable
				p.s.Close()
			}
			p.result(done, want)
			if p.s.FileClipboardActive() {
				t.Fatal("automatic text sync still blocked after revocation")
			}
			if _, err := file.ReadAt(make([]byte, 1), 0); !errors.Is(err, os.ErrClosed) {
				t.Fatalf("file still open: %v", err)
			}
			if reason != "close" {
				p.send(rdpTestClipPDU(3, 1, nil))
				p.send(rdpTestClipPDU(4, 0, []byte{1, 0xc0, 0, 0}))
				p.expect(rdpTestClipPDU(5, 2, nil))
			}
		})
	}
}

func TestRDPSessionFilePasteGuards(t *testing.T) {
	legacy := newClipFilePeer(t, 2)
	if _, err := legacy.s.PrepareFilePaste([]string{legacy.path}, 1); !errors.Is(err, ErrFileClipboardUnavailable) {
		t.Fatalf("text-only server: %v", err)
	}
	p := newClipFilePeer(t, 14)
	if _, err := p.s.PrepareFilePaste([]string{p.path}, 0); !errors.Is(err, ErrFileClipboardUnavailable) {
		t.Fatalf("wrong connection: %v", err)
	}
	paste := p.prepare()
	old := paste.sources[0].info
	if err := os.Rename(p.path, filepath.Join(filepath.Dir(p.path), "original")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.path, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p.path, old.ModTime(), old.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := paste.Paste(); !errors.Is(err, ErrFileClipboardSource) {
		t.Fatalf("replacement with same size and time: %v", err)
	}
	canceled := p.prepare()
	canceled.Cancel()
	if err := canceled.Paste(); !errors.Is(err, ErrFileClipboardRejected) {
		t.Fatalf("canceled paste: %v", err)
	}
	stale := p.prepare()
	p.s.Close()
	if err := stale.Paste(); !errors.Is(err, ErrFileClipboardUnavailable) {
		t.Fatalf("disconnected paste: %v", err)
	}
}

func TestRDPSessionFilePasteHeldKeys(t *testing.T) {
	p := newClipFilePeer(t, 14)
	ack := rdpTestClipPDU(3, 1, nil)
	p.send(ack)
	p.s.Key(0x1d, true, true)
	if err := testExpectInput(p.peer, true, []wireInput{scanInput(0x1d, true, false, true)}); err != nil {
		t.Fatal(err)
	}
	done := p.offer(p.prepare())
	p.send(ack)
	if err := testExpectInput(p.peer, true, []wireInput{
		scanInput(0x2f, false, false, true), scanInput(0x2f, false, false, false),
	}); err != nil {
		t.Fatal(err)
	}
	p.result(done, nil)
	p.s.ReleaseAll()
	if err := testExpectInput(p.peer, true, []wireInput{scanInput(0x1d, true, false, false)}); err != nil {
		t.Fatal(err)
	}
	p.s.Key(0x38, false, true)
	if err := testExpectInput(p.peer, true, []wireInput{scanInput(0x38, false, false, true)}); err != nil {
		t.Fatal(err)
	}
	done = p.offer(p.prepare())
	p.send(ack)
	p.result(done, ErrFileClipboardRejected)
}
