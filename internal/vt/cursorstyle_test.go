package vt

import "testing"

func TestTerminalCursorStyleSequences(t *testing.T) {
	for _, tc := range []struct {
		param    string
		want     CursorStyle
		explicit bool
		blink    bool
	}{
		{"", CursorBlock, false, true}, {"0", CursorBlock, false, true},
		{"1", CursorBlock, true, true}, {"2", CursorBlock, true, false},
		{"3", CursorUnderline, true, true}, {"4", CursorUnderline, true, false},
		{"5", CursorBar, true, true}, {"6", CursorBar, true, false},
	} {
		t.Run("param="+tc.param, func(t *testing.T) {
			term := New(10, 2)
			if s := term.Snapshot(0); s.CursorStyleSet || !s.CursorBlink {
				t.Fatal("new terminal has an explicit cursor style")
			}
			term.WriteString("\x1b[6 q\x1b[" + tc.param + " q")
			snap := term.Snapshot(0)
			if snap.CursorStyle != tc.want || snap.CursorStyleSet != tc.explicit || snap.CursorBlink != tc.blink {
				t.Fatalf("cursor style = %v, explicit = %v, blink = %v; want %v, explicit = %v, blink = %v", snap.CursorStyle, snap.CursorStyleSet, snap.CursorBlink, tc.want, tc.explicit, tc.blink)
			}
		})
	}
}

func TestTerminalCursorStyleInvalidAndReset(t *testing.T) {
	term := New(10, 2)
	term.WriteString("\x1b[99 q")
	snap := term.Snapshot(0)
	if snap.CursorStyle != CursorBlock || snap.CursorStyleSet || !snap.CursorBlink {
		t.Fatalf("invalid sequence selected a cursor style: %+v", snap)
	}
	term.WriteString("\x1b[5 q\x1b[99 q")
	term.SnapshotInto(&snap, 0)
	if snap.CursorStyle != CursorBar || !snap.CursorStyleSet || !snap.CursorBlink {
		t.Fatalf("invalid sequence changed the selected cursor: %+v", snap)
	}
	term.WriteString("\x1b[6 q\x1b[99 q")
	term.SnapshotInto(&snap, 0)
	if snap.CursorBlink {
		t.Fatal("invalid sequence changed a steady cursor to blinking")
	}
	term.WriteString("\x1bc")
	term.SnapshotInto(&snap, 0)
	if snap.CursorStyle != CursorBlock || snap.CursorStyleSet || !snap.CursorBlink {
		t.Fatalf("RIS did not clear the explicit cursor style: %+v", snap)
	}
}

func TestTerminalCursorStyleAltScreen(t *testing.T) {
	type state struct {
		style    CursorStyle
		explicit bool
		blink    bool
	}
	for _, mode := range []string{"47", "1047", "1049"} {
		t.Run(mode, func(t *testing.T) {
			term := New(10, 2)
			var s Snapshot
			check := func(input string, alt bool, want state) {
				t.Helper()
				term.WriteString(input)
				term.SnapshotInto(&s, 0)
				got := state{s.CursorStyle, s.CursorStyleSet, s.CursorBlink}
				if got != want || s.Modes.AltScreen != alt {
					t.Fatalf("after %q: alt=%v %+v, want alt=%v %+v", input, s.Modes.AltScreen, got, alt, want)
				}
			}

			enter, leave := "\x1b[?"+mode+"h", "\x1b[?"+mode+"l"
			check(enter+"\x1b[2 q", true, state{CursorBlock, true, false})
			check(leave, false, state{CursorBlock, false, true})

			// A reset in the alternate screen must not clear the shell's own choice.
			check("\x1b[4 q"+enter, true, state{CursorUnderline, true, false})
			check("\x1b[1 q", true, state{CursorBlock, true, true})
			check("\x1b[0 q", true, state{CursorBlock, false, true})
			check(leave, false, state{CursorUnderline, true, false})
		})
	}
}
