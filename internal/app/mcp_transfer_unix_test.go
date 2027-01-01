//go:build !windows

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Licoy/sshyard/internal/ai/audit"
	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/sshtest"
	"github.com/egoist/mygo/ui"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func (c *mcpClient) apiPost(base, ep string, payload any) (int, map[string]any) {
	c.t.Helper()
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest(http.MethodPost, base+"/api/v1/"+ep, strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.client.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// transferHost is bashHost with file transfers allowed.
func transferHost(t *testing.T) (*App, *ui.Tester, *sshtest.Server, assets.Host) {
	t.Helper()
	a, tt, srv, h := bashHost(t)
	setFileTransfer(t, a, true)
	return a, tt, srv, h
}

func setFileTransfer(t *testing.T, a *App, on bool) {
	t.Helper()
	s := a.Settings()
	s.MCPFileTransfer = on
	if err := a.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
}

// memWrite puts a file, and the folders it is in, on a server in memory.
func memWrite(t *testing.T, h sftp.Handlers, p, s string) {
	t.Helper()
	for i := 1; i < len(p); i++ {
		if p[i] == '/' {
			if err := h.FileCmd.Filecmd(sftp.NewRequest("Mkdir", p[:i])); err != nil && !errors.Is(err, os.ErrExist) {
				t.Fatal(err)
			}
		}
	}
	r := sftp.NewRequest("Put", p)
	r.Flags = 0x02 | 0x08 // write, create
	w, err := h.FilePut.Filewrite(r)
	if err == nil {
		_, err = w.WriteAt([]byte(s), 0)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestMCPFileTransferEndToEnd(t *testing.T) {
	a, _, srv, h := transferHost(t)
	// The grades below go by the remote path: a server in memory has the
	// same ones wherever this computer keeps its temporary files.
	mem := sftp.InMemHandler()
	srv.SFTPHandlers = func() sftp.Handlers { return mem }
	const remoteRoot = "/tmp/work"
	memWrite(t, mem, remoteRoot+"/synced/stale.txt", "old")
	memWrite(t, mem, "/srv/site/index.html", "old")
	localRoot := t.TempDir()

	c := startMCPClient(t, a)
	t.Cleanup(func() { a.stopMCP(); a.waitMCP() })
	sessID := connectMCPTest(t, a, h)

	// Upload file via /mcp.
	srcFile := filepath.Join(localRoot, "note.txt")
	if err := os.WriteFile(srcFile, []byte("hello mcp"), 0o644); err != nil {
		t.Fatal(err)
	}
	text, failed := c.call("upload", map[string]any{"session_id": sessID, "local_path": srcFile, "remote_path": remoteRoot})
	var upSum sftpsvc.TransferSummary
	if failed || json.Unmarshal([]byte(text), &upSum) != nil || upSum.Files != 1 || upSum.Bytes != 9 {
		t.Fatalf("upload: %v %s", failed, text)
	}

	// Upload directory & download via /api/v1.
	srcDir := filepath.Join(localRoot, "dist")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "index.html"), []byte("<h1>hi</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := c.apiPost(a.mcp.srv.Base(), "upload", map[string]any{"session_id": sessID, "local_path": srcDir, "remote_path": filepath.Join(remoteRoot, "web")}); code != http.StatusOK || out["result"].(map[string]any)["files"] != float64(1) {
		t.Fatalf("api upload: %d %v", code, out)
	}
	if code, out := c.apiPost(a.mcp.srv.Base(), "download", map[string]any{"session_id": sessID, "remote_path": filepath.Join(remoteRoot, "note.txt"), "local_path": filepath.Join(localRoot, "api-dl.txt")}); code != http.StatusOK {
		t.Fatalf("api download: %d %v", code, out)
	}

	// Download via /mcp.
	dlDst := filepath.Join(localRoot, "downloaded.txt")
	if text, failed := c.call("download", map[string]any{"session_id": sessID, "remote_path": filepath.Join(remoteRoot, "note.txt"), "local_path": dlDst}); failed {
		t.Fatalf("download: %s", text)
	}
	if got, err := os.ReadFile(dlDst); err != nil || string(got) != "hello mcp" {
		t.Fatalf("downloaded = %q %v", got, err)
	}

	if text, failed := c.call("upload", map[string]any{"session_id": sessID, "local_path": srcFile, "remote_path": "/srv/site"}); failed {
		t.Fatalf("upload outside /tmp: %s", text)
	}

	// Sync with delete=true and verify audit records (6 calls -> 12 records).
	syncRemote := remoteRoot + "/synced"
	text, failed = c.call("sync", map[string]any{"session_id": sessID, "local_dir": srcDir, "remote_dir": syncRemote, "delete": true})
	var syncSum sftpsvc.SyncSummary
	if failed || json.Unmarshal([]byte(text), &syncSum) != nil || syncSum.Uploaded != 1 || syncSum.Deleted != 1 {
		t.Fatalf("sync: %v %s", failed, text)
	}

	recs, err := audit.New(a.p.DataDir).Read(audit.Filter{Host: h.ID})
	if err != nil || len(recs) != 12 {
		t.Fatalf("audit count = %d (%v), want 12", len(recs), err)
	}
	foundDelete, foundLowUpload, foundUpload := false, false, false
	for _, rec := range recs {
		if rec.Verdict == "started" {
			continue
		}
		foundDelete = foundDelete || strings.Contains(rec.Command, "delete=true") && rec.Category == "delete" && rec.Risk == "high"
		foundLowUpload = foundLowUpload || strings.HasPrefix(rec.Command, "upload ") && rec.Category == "low-write" && rec.Risk == "low"
		foundUpload = foundUpload || strings.HasSuffix(rec.Command, " -> /srv/site") && rec.Category == "write" && rec.Risk == "medium"
	}
	if !foundDelete || !foundLowUpload || !foundUpload {
		t.Fatalf("audit grades: delete=%v lowUpload=%v upload=%v", foundDelete, foundLowUpload, foundUpload)
	}
}

// silentLink forwards a server's port until hush, and from then on passes
// nothing on, as a connection whose peer went away does.
type silentLink struct {
	port  int
	quiet atomic.Bool
}

func (l *silentLink) hush() { l.quiet.Store(true) }

func (l *silentLink) pipe(dst, src net.Conn) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if err != nil {
			dst.Close()
			return
		}
		if !l.quiet.Load() {
			_, _ = dst.Write(buf[:n])
		}
	}
}

func newSilentLink(t *testing.T, to string) *silentLink {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	l := &silentLink{port: ln.Addr().(*net.TCPAddr).Port}
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", to)
			if err != nil {
				in.Close()
				return
			}
			go l.pipe(out, in)
			go l.pipe(in, out)
		}
	}()
	return l
}

// writeHook is a server in memory that calls hook as each write arrives.
type writeHook struct {
	sftp.FileWriter
	hook func()
}

type hookedWriter struct {
	io.WriterAt
	hook func()
}

func (w hookedWriter) WriteAt(b []byte, off int64) (int, error) {
	w.hook()
	return w.WriterAt.WriteAt(b, off)
}

func (h writeHook) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	w, err := h.FileWriter.Filewrite(r)
	return hookedWriter{w, h.hook}, err
}

func TestMCPFileTransferCancelOnSilentConnection(t *testing.T) {
	old := mcpTransferGrace
	mcpTransferGrace = 300 * time.Millisecond
	t.Cleanup(func() { mcpTransferGrace = old })
	a, _, srv, h := transferHost(t)
	link := newSilentLink(t, srv.Addr)
	h.Port = link.port
	h, err := a.Store().Update(h)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.known.Add(h.Addr(), srv.HostKey.PublicKey()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mem := sftp.InMemHandler()
	mem.FilePut = writeHook{mem.FilePut, func() { link.hush(); cancel() }}
	srv.SFTPHandlers = func() sftp.Handlers { return mem }
	sessID := connectMCPTest(t, a, h)
	src := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(src, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"session_id": sessID, "local_path": src, "remote_path": "/f.txt"})
	aud := audit.New(a.p.DataDir)
	done := make(chan error, 1)
	go func() { _, err := a.mcpUpload(ctx, raw, aud); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("upload = %v, want canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a silent connection held the transfer")
	}
	closed := make(chan struct{})
	go func() { a.stopMCP(); a.waitMCP(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("a silent connection held the close")
	}
	recs, err := aud.Read(audit.Filter{Host: h.ID})
	if err != nil || len(recs) != 2 || recs[1].Verdict != "cancelled" {
		t.Fatalf("audit: %+v %v", recs, err)
	}
}

// A relative path would be looked up from wherever the app was started.
func TestMCPFileTransferRefusesRelativeLocalPath(t *testing.T) {
	a, _, srv, h := transferHost(t)
	mem := sftp.InMemHandler()
	srv.SFTPHandlers = func() sftp.Handlers { return mem }
	memWrite(t, mem, "/r.txt", "remote")
	c := startMCPClient(t, a)
	t.Cleanup(func() { a.stopMCP(); a.waitMCP() })
	sessID := connectMCPTest(t, a, h)
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile("f.txt", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"f.txt", "./f.txt", ".", "..", "~other/f.txt", "~f.txt"} {
		for tool, args := range map[string]map[string]any{
			"upload":   {"local_path": p, "remote_path": "/up"},
			"download": {"local_path": p, "remote_path": "/r.txt"},
			"sync":     {"local_dir": p, "remote_dir": "/up"},
		} {
			args["session_id"] = sessID
			if text, failed := c.call(tool, args); !failed || !strings.Contains(text, "must be absolute or start with ~/") {
				t.Errorf("%s %q: %v %q", tool, p, failed, text)
			}
		}
	}
	if es, err := os.ReadDir(dir); err != nil || len(es) != 1 {
		t.Fatalf("working folder: %v %v", es, err)
	}
	if recs, err := audit.New(a.p.DataDir).Read(audit.Filter{Host: h.ID}); err != nil || len(recs) != 0 {
		t.Fatalf("a refused path reached the server: %+v %v", recs, err)
	}
	// A folder that must exist stays one behind "~".
	a.p.HomeDir = dir
	if text, failed := c.call("download", map[string]any{"session_id": sessID, "remote_path": "/r.txt", "local_path": "~/missing/"}); !failed || !strings.Contains(text, "missing") {
		t.Fatalf("download to a missing folder: %v %q", failed, text)
	}
	if text, failed := c.call("download", map[string]any{"session_id": sessID, "remote_path": "/r.txt", "local_path": "~"}); failed {
		t.Fatalf("download to ~: %s", text)
	}
}

// The files panes may run SFTP as root on a host set so; agents never do.
func TestMCPFileTransferNeverUsesSudo(t *testing.T) {
	a, _, srv, h := transferHost(t)
	mem := sftp.InMemHandler()
	srv.SFTPHandlers = func() sftp.Handlers { return mem }
	var ran atomic.Int32
	srv.Exec = func(ssh.Channel, string) int { ran.Add(1); return 1 }
	h.SFTPSudo = true
	h, err := a.Store().Update(h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.stopMCP(); a.waitMCP() })
	sessID := connectMCPTest(t, a, h)
	src := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"session_id": sessID, "local_path": src, "remote_path": "/"})
	if _, err := a.mcpUpload(context.Background(), raw, audit.New(a.p.DataDir)); err != nil || ran.Load() != 0 {
		t.Fatalf("upload on a sudo host: %v, %d commands run", err, ran.Load())
	}
}

func TestMCPFileTransferLeavesAppData(t *testing.T) {
	a, _, srv, h := transferHost(t)
	mem := sftp.InMemHandler()
	srv.SFTPHandlers = func() sftp.Handlers { return mem }
	memWrite(t, mem, "/r.txt", "remote")
	t.Cleanup(func() { a.stopMCP(); a.waitMCP() })
	sessID := connectMCPTest(t, a, h)
	aud := audit.New(a.p.DataDir)
	call := func(run func(context.Context, json.RawMessage, *audit.Log) (string, error), args map[string]any) error {
		args["session_id"] = sessID
		raw, _ := json.Marshal(args)
		_, err := run(context.Background(), raw, aud)
		return err
	}
	settingsFile := filepath.Join(a.p.DataDir, "settings.json")
	before, err := os.ReadFile(settingsFile)
	if err != nil {
		if err := a.ApplySettings(a.Settings()); err != nil {
			t.Fatal(err)
		}
		if before, err = os.ReadFile(settingsFile); err != nil {
			t.Fatal(err)
		}
	}
	for name, err := range map[string]error{
		"upload":      call(a.mcpUpload, map[string]any{"local_path": settingsFile, "remote_path": "/s"}),
		"upload tree": call(a.mcpUpload, map[string]any{"local_path": a.p.DataDir, "remote_path": "/s"}),
		"sync":        call(a.mcpSync, map[string]any{"local_dir": a.p.DataDir, "remote_dir": "/s"}),
		"download":    call(a.mcpDownload, map[string]any{"local_path": settingsFile, "remote_path": "/r.txt"}),
		"download in": call(a.mcpDownload, map[string]any{"local_path": a.p.DataDir, "remote_path": "/r.txt"}),
	} {
		if !errors.Is(err, sftpsvc.ErrProtectedPath) {
			t.Errorf("%s = %v, want ErrProtectedPath", name, err)
		}
	}
	if after, err := os.ReadFile(settingsFile); err != nil || string(after) != string(before) {
		t.Fatalf("settings changed: %v", err)
	}
}

func TestMCPFileTransferMissingLocalPath(t *testing.T) {
	a, _, srv, h := transferHost(t)
	srv.SFTPRoot = t.TempDir()
	c := startMCPClient(t, a)
	t.Cleanup(func() { a.stopMCP(); a.waitMCP() })
	sessID := connectMCPTest(t, a, h)

	missingFile := filepath.Join(t.TempDir(), "missing.txt")
	if text, failed := c.call("upload", map[string]any{"session_id": sessID, "local_path": missingFile, "remote_path": srv.SFTPRoot}); !failed || text != fmt.Sprintf("local source path %q does not exist", missingFile) {
		t.Fatalf("upload missing: %v %q", failed, text)
	}
	missingDir := filepath.Join(t.TempDir(), "missing-dir")
	if text, failed := c.call("sync", map[string]any{"session_id": sessID, "local_dir": missingDir, "remote_dir": srv.SFTPRoot}); !failed || text != fmt.Sprintf("local source directory %q does not exist", missingDir) {
		t.Fatalf("sync missing: %v %q", failed, text)
	}
	missingParent := filepath.Join(t.TempDir(), "no-parent")
	if text, failed := c.call("download", map[string]any{"session_id": sessID, "remote_path": srv.SFTPRoot, "local_path": filepath.Join(missingParent, "out.txt")}); !failed || text != fmt.Sprintf("local destination parent directory %q does not exist", missingParent) {
		t.Fatalf("download missing parent: %v %q", failed, text)
	}
	if text, failed := c.call("upload", map[string]any{"session_id": "bad", "local_path": missingFile, "remote_path": srv.SFTPRoot}); !failed || !strings.Contains(text, "connect first") {
		t.Fatalf("invalid session: %v %q", failed, text)
	}
	if text, failed := c.call("upload", map[string]any{"session_id": sessID, "local_path": " ", "remote_path": srv.SFTPRoot}); !failed || text != "empty local_path" {
		t.Fatalf("empty local_path: %v %q", failed, text)
	}
	regFile := filepath.Join(t.TempDir(), "notadir")
	if err := os.WriteFile(regFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if text, failed := c.call("sync", map[string]any{"session_id": sessID, "local_dir": regFile, "remote_dir": srv.SFTPRoot}); !failed || !strings.Contains(text, "is not a directory") {
		t.Fatalf("sync non-dir: %v %q", failed, text)
	}
	oldHome := a.p.HomeDir
	a.p.HomeDir = t.TempDir() // the test app keeps its data in its home
	t.Cleanup(func() { a.p.HomeDir = oldHome })
	if err := os.WriteFile(filepath.Join(a.homeDir(), "homefile.txt"), []byte("home"), 0o644); err != nil {
		t.Fatal(err)
	}
	if text, failed := c.call("upload", map[string]any{"session_id": sessID, "local_path": "~/homefile.txt", "remote_path": srv.SFTPRoot}); failed {
		t.Fatalf("tilde local upload: %s", text)
	}
	a.p.HomeDir = filepath.Join(t.TempDir(), "no-home", "user")
	if text, failed := c.call("download", map[string]any{"session_id": sessID, "remote_path": filepath.Join(srv.SFTPRoot, "homefile.txt"), "local_path": "~/"}); !failed || !strings.Contains(text, filepath.Dir(a.p.HomeDir)) {
		t.Fatalf("missing home trailing slash: %v %q", failed, text)
	}
}

func TestMCPFileTransferAuditAndAllowlist(t *testing.T) {
	a, _, srv, h := transferHost(t)
	remoteRoot := t.TempDir()
	srv.SFTPRoot = remoteRoot
	t.Cleanup(func() { a.stopMCP(); a.waitMCP() })

	s := a.Settings()
	s.MCPAllowlist, s.MCPAllowedHosts = true, []string{h.ID}
	if err := a.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
	sessID := connectMCPTest(t, a, h)

	src := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(src, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"session_id": sessID, "local_path": src, "remote_path": remoteRoot})

	// Audit failure refuses execution without touching the remote server.
	badDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(badDir, "ai-audit"), []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.mcpUpload(context.Background(), raw, audit.New(badDir)); err == nil || !strings.Contains(err.Error(), "not executed") {
		t.Fatalf("expected audit refusal, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(remoteRoot, "f.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file uploaded despite audit failure: %v", err)
	}

	// Revoking allowlist blocks transfers without closing the shared SSH transport.
	client, release, err := a.pool.Acquire(context.Background(), a.poolKey(h), a.hostConfig(h, nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	aud := audit.New(a.p.DataDir)
	if _, err := a.mcpUpload(context.Background(), raw, aud); err != nil {
		t.Fatalf("allowed upload: %v", err)
	}
	s.MCPAllowedHosts = nil
	if err := a.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
	if _, err := a.mcpUpload(context.Background(), raw, aud); err == nil || !strings.Contains(err.Error(), "connect first") {
		t.Fatalf("revoked upload should fail: %v", err)
	}
	sshSess, err := client.NewSession()
	if err != nil || sshSess.Run("true") != nil {
		t.Fatalf("shared transport broken after revoke: %v", err)
	}
	_ = sshSess.Close()
}

func TestMCPFileTransferHostProtocolSettingsAndPolicy(t *testing.T) {
	a, _, srv, h := transferHost(t)
	remoteRoot, localDir := t.TempDir(), t.TempDir()
	srv.NoSFTP = true
	var execCalled atomic.Bool
	baseExec := sshtest.ShellExec(remoteRoot)
	srv.Exec = func(ch ssh.Channel, cmd string) int { execCalled.Store(true); return baseExec(ch, cmd) }
	t.Cleanup(func() { a.stopMCP(); a.waitMCP() })

	if err := os.WriteFile(filepath.Join(localDir, ".DS_Store"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	localFile := filepath.Join(localDir, "keep.txt")
	if err := os.WriteFile(localFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	aud := audit.New(a.p.DataDir)
	sessID := connectMCPTest(t, a, h)
	rawFile, _ := json.Marshal(map[string]any{"session_id": sessID, "local_path": localFile, "remote_path": remoteRoot})

	// SFTPOnly refuses fallback; SCPOnly routes through shell/SCP.
	h.FileProtocol = assets.FileSFTP
	if _, err := a.Store().Update(h); err != nil {
		t.Fatal(err)
	}
	if _, err := a.mcpUpload(context.Background(), rawFile, aud); !errors.Is(err, sftpsvc.ErrNoSFTP) || execCalled.Load() {
		t.Fatalf("SFTPOnly err=%v exec=%v", err, execCalled.Load())
	}
	h.FileProtocol = assets.FileSCP
	if _, err := a.Store().Update(h); err != nil {
		t.Fatal(err)
	}
	_, scpErr := a.mcpUpload(context.Background(), rawFile, aud)
	if !execCalled.Load() {
		t.Fatalf("SCPOnly did not invoke shell/SCP: %v", scpErr)
	}
	if _, err := exec.LookPath("scp"); err == nil && scpErr != nil {
		t.Fatalf("SCPOnly upload failed: %v", scpErr)
	}

	// Settings (UploadSystemFiles, UploadFileMode) and dynamic AIPolicy (~ patterns) take effect.
	srv.NoSFTP, srv.SFTPRoot = false, remoteRoot
	h.FileProtocol, h.AIPolicy.Sensitive = assets.FileSFTP, []string{"~/filtered/**"}
	if _, err := a.Store().Update(h); err != nil {
		t.Fatal(err)
	}
	st := a.Settings()
	st.UploadSystemFiles, st.UploadFileMode = false, "0600"
	if err := a.ApplySettings(st); err != nil {
		t.Fatal(err)
	}
	rawSync, _ := json.Marshal(map[string]any{"session_id": sessID, "local_dir": localDir, "remote_dir": "~/filtered", "delete": true})
	if _, err := a.mcpSync(context.Background(), rawSync, aud); err != nil {
		t.Fatalf("mcpSync: %v", err)
	}
	if fi, err := os.Stat(filepath.Join(remoteRoot, "filtered", "keep.txt")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("synced file mode = %v %v", fi, err)
	}
	if _, err := os.Stat(filepath.Join(remoteRoot, "filtered", ".DS_Store")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf(".DS_Store should be filtered out: %v", err)
	}
	rawDl, _ := json.Marshal(map[string]any{"session_id": sessID, "remote_path": "~/filtered/keep.txt", "local_path": filepath.Join(t.TempDir(), "keep.txt")})
	if _, err := a.mcpDownload(context.Background(), rawDl, aud); err != nil {
		t.Fatalf("tilde download: %v", err)
	}

	recs, err := aud.Read(audit.Filter{Host: h.ID})
	if err != nil {
		t.Fatal(err)
	}
	foundSens, foundDel := false, false
	for _, rec := range recs {
		if rec.Verdict == "started" {
			continue
		}
		foundSens = foundSens || strings.Contains(rec.Command, "~/filtered/keep.txt") && rec.Category == "sensitive-read" && rec.Risk == "medium"
		foundDel = foundDel || strings.Contains(rec.Command, "sync ") && rec.Category == "delete" && rec.Risk == "high"
	}
	if !foundSens || !foundDel {
		t.Fatalf("audit grades: sensitive=%v delete=%v", foundSens, foundDel)
	}

	// Cancelled transfer records cancelled verdict without breaking the session.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.mcpUpload(cctx, rawFile, aud); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled mcpUpload err = %v", err)
	}
	recs, err = aud.Read(audit.Filter{Host: h.ID})
	if err != nil || recs[len(recs)-1].Verdict != "cancelled" || recs[len(recs)-1].ExitCode == nil || *recs[len(recs)-1].ExitCode != -1 {
		t.Fatalf("canceled audit record = %+v %v", recs[len(recs)-1], err)
	}
}

// The switch decides, at once, what agents are told and what they can run.
func TestMCPFileTransferSwitch(t *testing.T) {
	a, _, srv, h := bashHost(t)
	mem := sftp.InMemHandler()
	srv.SFTPHandlers = func() sftp.Handlers { return mem }
	memWrite(t, mem, "/r.txt", "remote")
	skillFile := filepath.Join(a.p.HomeDir, ".claude", "skills", "sshyard", "SKILL.md")
	if err := os.MkdirAll(filepath.Join(a.p.HomeDir, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := startMCPClient(t, a)
	t.Cleanup(func() { a.stopMCP(); a.waitMCP() })
	for _, target := range a.skillTargets() {
		if a.skillStateOf(target) == skillMissing {
			if err := a.installSkill(target); err != nil {
				t.Fatal(err)
			}
		}
	}

	toggle := func(on bool) {
		t.Helper()
		setFileTransfer(t, a, on)
		if a.mcp.err != nil {
			t.Fatal(a.mcp.err)
		}
		// The listener restarted. Its old connections may still look idle
		// to the client until it reads the server's close.
		c.client.CloseIdleConnections()
	}
	get := func(p string) string {
		req, _ := http.NewRequest(http.MethodGet, a.mcp.srv.Base()+p, nil)
		req.Header.Set("Authorization", "Bearer "+c.token)
		resp, err := c.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %v", p, resp.StatusCode, err)
		}
		return string(b)
	}
	// told is all an agent can read about what it may do.
	told := func() map[string]string {
		_, hello := c.post("initialize", map[string]any{"protocolVersion": "2025-06-18"})
		_, list := c.post("tools/list", nil)
		injected, err := os.ReadFile(skillFile)
		if err != nil {
			t.Fatal(err)
		}
		return map[string]string{
			"initialize": toJSON(hello), "tools/list": toJSON(list), "/api/v1": get("/api/v1"),
			"/skill": get("/skill"), "injected skill": string(injected),
		}
	}
	src := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "out.txt")
	calls := func() map[string]map[string]any {
		id := connectMCPTest(t, a, h)
		return map[string]map[string]any{
			"upload":   {"session_id": id, "local_path": src, "remote_path": "/up.txt"},
			"download": {"session_id": id, "local_path": dst, "remote_path": "/r.txt"},
			"sync":     {"session_id": id, "local_dir": filepath.Dir(src), "remote_dir": "/dir"},
		}
	}
	direct := map[string]func(context.Context, json.RawMessage, *audit.Log) (string, error){
		"upload": a.mcpUpload, "download": a.mcpDownload, "sync": a.mcpSync,
	}
	checkOff := func(when string) {
		t.Helper()
		for where, text := range told() {
			for _, tool := range []string{"upload", "download", "sync"} {
				if strings.Contains(strings.ToLower(text), tool) {
					t.Errorf("%s: %s names %s", when, where, tool)
				}
			}
		}
		for tool, args := range calls() {
			if code, _ := c.apiPost(a.mcp.srv.Base(), tool, args); code != http.StatusNotFound {
				t.Errorf("%s: /api/v1/%s = %d", when, tool, code)
			}
			if _, out := c.post("tools/call", map[string]any{"name": tool, "arguments": args}); out["error"] == nil {
				t.Errorf("%s: tools/call %s = %v", when, tool, out)
			}
			raw, _ := json.Marshal(args)
			if _, err := direct[tool](context.Background(), raw, audit.New(a.p.DataDir)); !errors.Is(err, errMCPFileTransferOff) {
				t.Errorf("%s: %s = %v", when, tool, err)
			}
		}
		if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: a download ran: %v", when, err)
		}
		if got := memNames(t, mem); strings.Join(got, ",") != "r.txt" {
			t.Errorf("%s: server holds %v", when, got)
		}
	}

	checkOff("default")

	toggle(true)
	for where, text := range told() {
		for _, tool := range []string{"upload", "download", "sync"} {
			if !strings.Contains(text, tool) {
				t.Errorf("on: %s does not name %s", where, tool)
			}
		}
	}
	for tool, args := range calls() {
		if text, failed := c.call(tool, args); failed {
			t.Errorf("on: %s: %s", tool, text)
		}
	}
	if got := memNames(t, mem); strings.Join(got, ",") != "dir,r.txt,up.txt" {
		t.Fatalf("on: server holds %v", got)
	}

	mem = sftp.InMemHandler()
	memWrite(t, mem, "/r.txt", "remote")
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	toggle(false)
	checkOff("off again")
}

// memNames are the names in the root of a server in memory, in order.
func memNames(t *testing.T, h sftp.Handlers) []string {
	t.Helper()
	l, err := h.FileList.Filelist(sftp.NewRequest("List", "/"))
	if err != nil {
		t.Fatal(err)
	}
	fis := make([]os.FileInfo, 32)
	n, err := l.ListAt(fis, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	var names []string
	for _, fi := range fis[:n] {
		names = append(names, fi.Name())
	}
	slices.Sort(names)
	return names
}

func TestMCPFileTransferOffStopsRunning(t *testing.T) {
	a, _, srv, h := transferHost(t)
	mem := sftp.InMemHandler()
	store := mem
	started := make(chan struct{})
	var once sync.Once
	var life context.Context
	mem.FilePut = writeHook{mem.FilePut, func() {
		once.Do(func() { close(started) })
		<-life.Done() // the write is under way until the switch ends it
	}}
	srv.SFTPHandlers = func() sftp.Handlers { return mem }
	t.Cleanup(func() { a.stopMCP(); a.waitMCP() })
	sessID := connectMCPTest(t, a, h)
	a.mcp.mu.Lock()
	life = a.mcp.life
	a.mcp.mu.Unlock()
	src := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(src, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"session_id": sessID, "local_path": src, "remote_path": "/f.txt"})
	done := make(chan error, 1)
	go func() {
		_, err := a.mcpUpload(context.Background(), raw, audit.New(a.p.DataDir))
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("upload ended early: %v", err)
	}
	setFileTransfer(t, a, false)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("upload = %v, want canceled", err)
		}
	case <-time.After(10 * time.Second):
		a.stopMCP()
		t.Fatal("turning transfers off left one running")
	}
	if got := memNames(t, store); len(got) != 0 {
		t.Fatalf("left on the server: %v", got)
	}
}
