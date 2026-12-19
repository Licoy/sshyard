package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

type openingConsole struct {
	*fakeStream
	resize func(cols, rows int) error
	closed bool
}

func (p *openingConsole) Resize(cols, rows int) error { return p.resize(cols, rows) }
func (p *openingConsole) Close() error {
	p.closed = true
	return p.fakeStream.Close()
}

// A console scrolls bulk output with line feeds, then repaints its own
// rows with absolute moves. A missed resize leaves part of the bulk
// output below the prompt, even after the next resize.
func TestConsoleResizeWhileOpening(t *testing.T) {
	s := New(Config{}, Options{Local: true}, 80, 24)
	defer s.Close()
	var width, height int
	p := &openingConsole{fakeStream: newFakeStream()}
	p.resize = func(cols, rows int) error {
		width, height = cols, rows
		return nil
	}
	if err := s.connectStream(func(cols, rows int) (Stream, error) {
		width, height = cols, rows
		s.Resize(90, 30)
		s.Resize(96, 39)
		return p, nil
	}, nil); err != nil {
		t.Fatal(err)
	}

	// The last two rows are reserved for progress, now erased.
	lines := make([]string, 52)
	for i := range 49 {
		lines[i] = fmt.Sprintf("output %02d", i)
	}
	var out strings.Builder
	out.WriteString(strings.Repeat("earlier\r\n", 100))
	out.WriteString(strings.Join(lines[:39], "\r\n"))
	for i, line := range lines[len(lines)-height:] {
		fmt.Fprintf(&out, "\x1b[%d;1H\x1b[K%s", i+1, line)
	}
	fmt.Fprintf(&out, "\x1b[%d;1H$ ", height-2)
	p.say(out.String())
	waitText(t, s, "$")
	want := strings.Join(lines[len(lines)-39:49], "\n") + "\n$"
	if got := s.Term.ScreenText(); got != want || width != 96 || height != 39 {
		t.Errorf("console %dx%d, output %q, want 96x39 and %q", width, height, got, want)
	}
	s.Resize(100, 40)
	want = "earlier\n" + want
	if got := s.Term.ScreenText(); got != want {
		t.Errorf("output after resize %q, want %q", got, want)
	}
}

func TestConsoleResizeDuringSync(t *testing.T) {
	s := New(Config{}, Options{Local: true}, 80, 24)
	defer s.Close()
	var width, height int
	p := &openingConsole{fakeStream: newFakeStream()}
	p.resize = func(cols, rows int) error {
		if rows == 30 {
			s.Resize(96, 39)
		}
		width, height = cols, rows
		return nil
	}
	if err := s.connectStream(func(cols, rows int) (Stream, error) {
		s.Resize(90, 30)
		return p, nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	if width != 96 || height != 39 {
		t.Errorf("console %dx%d after another resize during sync, want 96x39", width, height)
	}
}

func TestConsoleResizeAbortsOpening(t *testing.T) {
	failure := errors.New("console resize failed")
	for _, cause := range []error{failure, context.Canceled} {
		t.Run(cause.Error(), func(t *testing.T) {
			s := New(Config{}, Options{Local: true}, 80, 24)
			defer s.Close()
			p := &openingConsole{fakeStream: newFakeStream()}
			p.resize = func(int, int) error {
				if cause == context.Canceled {
					s.Close()
					return nil
				}
				return cause
			}
			err := s.connectStream(func(int, int) (Stream, error) {
				s.Resize(96, 39)
				return p, nil
			}, nil)
			if !errors.Is(err, cause) || !p.closed || s.Status().Connects != 0 {
				t.Fatalf("error %v, closed %t, connects %d", err, p.closed, s.Status().Connects)
			}
		})
	}
}
