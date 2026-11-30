//go:build !windows

package app

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Licoy/sshyard/internal/ai/agent"
	"github.com/Licoy/sshyard/internal/sshtest"
	"github.com/Licoy/sshyard/locales"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type refusedLister struct{ sftp.FileLister }

func (refusedLister) Filelist(*sftp.Request) (sftp.ListerAt, error) {
	return nil, errors.New("please select one of the assets")
}

// TestHostToolsBastionRefusal: a command channel and SFTP refused by an
// interactive bastion (JumpServer) tell the model to have the user run in
// the terminal and have the pane offer it; ordinary output does neither.
func TestHostToolsBastionRefusal(t *testing.T) {
	a, _, srv, host := bashHost(t)
	var gated atomic.Bool
	srv.Exec = func(ch ssh.Channel, line string) int {
		if gated.Load() {
			io.WriteString(ch, "No PTY requested.\n")
			return 0
		}
		return bashExec(ch, line)
	}
	fake := &sshtest.FakeFS{Dirs: map[string][]sshtest.FakeEntry{"/": {{Name: "file"}}}}
	srv.SFTPHandlers = func() sftp.Handlers {
		hs := fake.Handlers()
		hs.FileList = refusedLister{hs.FileList}
		return hs
	}
	a.newModel = func(*conn) agent.Streamer { return echoModel{} }
	id, err := a.OpenAI(host.ID, openAt{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	c := a.conns[id]
	if err := a.ensureAI(c); err != nil {
		t.Fatal(err)
	}
	h, ok := c.ai.tools.(*hostTools)
	if !ok {
		t.Fatalf("tools %T", c.ai.tools)
	}
	defer h.end()
	call := func(name, args string) string {
		t.Helper()
		out, _, err := h.Call(t.Context(), name, json.RawMessage(args))
		if err != nil {
			t.Fatal(err)
		}
		a.drain()
		return out
	}

	if out := call("run_command", `{"command":"echo hi"}`); strings.Contains(out, bastionNote) || c.ai.bastion {
		t.Fatalf("ordinary output flagged: %q", out)
	}
	gated.Store(true)
	out := call("run_command", `{"command":"hostname"}`)
	if !strings.Contains(out, bastionNote) || !c.ai.bastion {
		t.Fatalf("no-PTY refusal not noted: %q bastion=%v", out, c.ai.bastion)
	}
	if shown := toolOutput(locales.In("en"), out); shown != "No PTY requested." {
		t.Fatalf("card shows %q", shown)
	}
	c.ai.bastion = false
	if out := call("list_dir", `{"path":"/"}`); !strings.Contains(out, bastionNote) || !c.ai.bastion {
		t.Fatalf("SFTP refusal not noted: %q bastion=%v", out, c.ai.bastion)
	}
}
