package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Licoy/sshyard/internal/ai/audit"
	"github.com/Licoy/sshyard/internal/ai/policy"
	"github.com/Licoy/sshyard/internal/ai/remote"
	"github.com/Licoy/sshyard/internal/mcp"
	"github.com/Licoy/sshyard/internal/sftpsvc"
)

// MCP file transfer tools (upload, download, sync) always resolve local paths
// on the machine running SSHYard; cross-machine calls are not supported. They
// are there only while the user lets agents read and write files on this
// computer (settings.MCPFileTransfer).

// errMCPFileTransferOff refuses a transfer the settings do not allow.
var errMCPFileTransferOff = errors.New("file transfers are off; ask the user to allow them in SSHYard, Settings, MCP / Skill")

const mcpTransferTimeout = 5 * time.Minute

// mcpTransferGrace is how long a canceled transfer may take to tidy up
// before it is left behind: closing the session, and the app, wait for it.
var mcpTransferGrace = 5 * time.Second

// mcpTransferTools are the tools of file transfers, recorded in aud.
func (a *App) mcpTransferTools(aud *audit.Log) []mcp.Tool {
	return []mcp.Tool{
		{
			Name:        "upload",
			Description: "Upload a local file or directory to a connected host (scp semantics: if remote_path is an existing directory, the source keeps its name inside it; otherwise remote_path is the final path and its parent must exist). Runs as the login user, never through sudo. local_path must be absolute or start with ~/ and is on the machine running SSHYard; relative paths are refused, cross-machine calls are not supported and missing local paths return `local source path \"<path>\" does not exist`.",
			Schema: schema(`"session_id":{"type":"string"},`+
				`"local_path":{"type":"string","description":"Local file or directory on the machine running SSHYard: an absolute path, or one starting with ~/"},`+
				`"remote_path":{"type":"string","description":"Remote destination file or directory path"},`+
				`"timeout_seconds":{"type":"integer","minimum":5,"maximum":1800,"description":"Default 300"}`, "session_id", "local_path", "remote_path"),
			Call: func(ctx context.Context, raw json.RawMessage) (string, error) { return a.mcpUpload(ctx, raw, aud) },
		},
		{
			Name:        "download",
			Description: "Download a remote file or directory from a connected host to a local path (scp semantics: if local_path is an existing directory, the source keeps its name inside it; otherwise local_path is the final path and its parent must exist). Runs as the login user, never through sudo. local_path must be absolute or start with ~/ and is on the machine running SSHYard; relative paths are refused, cross-machine calls are not supported and missing local parent directories return `local destination parent directory \"<path>\" does not exist`.",
			Schema: schema(`"session_id":{"type":"string"},`+
				`"remote_path":{"type":"string","description":"Remote file or directory path"},`+
				`"local_path":{"type":"string","description":"Local destination file or directory on the machine running SSHYard: an absolute path, or one starting with ~/"},`+
				`"timeout_seconds":{"type":"integer","minimum":5,"maximum":1800,"description":"Default 300"}`, "session_id", "remote_path", "local_path"),
			Call: func(ctx context.Context, raw json.RawMessage) (string, error) { return a.mcpDownload(ctx, raw, aud) },
		},
		{
			Name:        "sync",
			Description: "Synchronize a local directory into a remote directory (one-way, local to remote). Creates remote_dir if missing and its parent exists. Files with the same size and 1-second modification time are skipped. With delete=true, remote entries absent locally are removed first; the root and home directories are refused. Runs as the login user, never through sudo. local_dir must be absolute or start with ~/ and is on the machine running SSHYard; relative paths are refused, cross-machine calls are not supported and missing local directories return `local source directory \"<path>\" does not exist`.",
			Schema: schema(`"session_id":{"type":"string"},`+
				`"local_dir":{"type":"string","description":"Local source directory on the machine running SSHYard: an absolute path, or one starting with ~/"},`+
				`"remote_dir":{"type":"string","description":"Remote destination directory path"},`+
				`"delete":{"type":"boolean","description":"Remove remote entries not present locally before uploading"},`+
				`"timeout_seconds":{"type":"integer","minimum":5,"maximum":1800,"description":"Default 300"}`, "session_id", "local_dir", "remote_dir"),
			Call: func(ctx context.Context, raw json.RawMessage) (string, error) { return a.mcpSync(ctx, raw, aud) },
		},
	}
}

// acquireMCPSession looks up an active, still-allowed session and registers an
// in-flight operation; callers must invoke the returned release function.
func (a *App) acquireMCPSession(sessionID string) (*mcpSession, func(), error) {
	a.mcp.mu.Lock()
	var s *mcpSession
	for _, candidate := range a.mcp.sessions {
		if candidate.id == sessionID {
			s = candidate
			break
		}
	}
	if s == nil || !a.mcpHostAllowedLocked(s.host.ID) {
		a.mcp.mu.Unlock()
		return nil, nil, fmt.Errorf("no session %q; call connect first", sessionID)
	}
	s.life.runs.Add(1)
	a.mcp.mu.Unlock()
	return s, s.life.runs.Done, nil
}

// expandLocalPath is the absolute path an agent named, "~" being the
// user's home. A relative one is refused: it would be looked up from the
// app's working folder, which the agent does not know (often "/").
func (a *App) expandLocalPath(p string) (string, error) {
	switch {
	case filepath.IsAbs(p):
		return p, nil
	case p == "~" || len(p) > 1 && p[0] == '~' && os.IsPathSeparator(p[1]):
		if home := a.homeDir(); home != "" {
			return home + p[1:], nil // a separator at the end stays: it names a folder
		}
		return "", errors.New("the home folder is unknown; use an absolute local path")
	}
	return "", fmt.Errorf("local path %q must be absolute or start with ~/; relative paths are not supported", p)
}

func mcpTimeoutDuration(timeoutSec int, fallback time.Duration) time.Duration {
	if timeoutSec <= 0 {
		return fallback
	}
	return time.Duration(min(max(timeoutSec, int(remote.MinCommandTimeout/time.Second)), int(remote.MaxCommandTimeout/time.Second))) * time.Second
}

type mcpTransferArgs struct {
	SessionID  string `json:"session_id"`
	LocalPath  string `json:"local_path"`
	RemotePath string `json:"remote_path"`
	LocalDir   string `json:"local_dir"`
	RemoteDir  string `json:"remote_dir"`
	Delete     bool   `json:"delete"`
	Timeout    int    `json:"timeout_seconds"`
}

type mcpTransferSpec struct {
	op, cmdDesc string
	timeoutSec  int
	action      policy.Action
	destructive bool
	run         func(ctx context.Context, sc *sftpsvc.Client) (result any, remotePath string, bytes int64, err error)
}

func requireNonEmpty(name, val string) error {
	if strings.TrimSpace(val) == "" {
		return errors.New("empty " + name)
	}
	return nil
}

// execMCPTransfer enforces audit-before-execution, ties cancellation to both
// request context and session lifetime, and records the classified audit result.
func (a *App) execMCPTransfer(ctx context.Context, s *mcpSession, aud *audit.Log, spec mcpTransferSpec) (string, error) {
	if aud == nil {
		return "", errors.New("audit unavailable; transfer was not executed")
	}
	start := time.Now()
	if err := aud.Prepare(start); err != nil {
		return "", mcpAuditError{"audit unavailable; transfer was not executed", err}
	}
	rec := policy.AuditRecord{
		Time: start, SessionID: "mcp-" + s.id, PaneID: "mcp", Agent: "mcp",
		Host: s.host.ID, Mode: "mcp", Where: string(policy.Remote),
		Command: policy.Redact(spec.cmdDesc), Verdict: "started", Decider: "mcp",
	}
	if err := aud.Record(rec); err != nil {
		return "", mcpAuditError{"audit unavailable; transfer was not executed", err}
	}

	timeout := mcpTimeoutDuration(spec.timeoutSec, mcpTransferTimeout)
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	stopLife := context.AfterFunc(s.life.ctx, cancel)
	if s.life.ctx.Err() != nil {
		cancel()
	}
	defer func() { stopLife(); cancel() }()

	host := s.host
	if cur, ok := a.store.Get(s.host.ID); ok {
		host = cur
	}
	action := spec.action
	scope := policy.Scope{WritableRoots: host.AIPolicy.WritableRoots, Sensitive: host.AIPolicy.Sensitive}
	type outcome struct {
		result     any
		path, home string
		bytes      int64
		err        error
	}
	ended := make(chan outcome, 1)
	go func() {
		var o outcome
		defer func() { ended <- o }()
		var sc *sftpsvc.Client
		// As the user who logged in, even where the files panes use sudo
		// (Host.SFTPSudo): agents were not given root.
		if sc, o.err = sftpsvc.NewProtocol(runCtx, s.client, filesProtocol(host.FileProtocol)); o.err != nil {
			return
		}
		// Closing interrupts a request the server does not answer, and may
		// itself wait for one that is gone.
		closeSC := sync.OnceFunc(func() { _ = sc.Close() })
		stopClose := context.AfterFunc(runCtx, closeSC)
		o.result, o.path, o.bytes, o.err = spec.run(runCtx, sc)
		if runCtx.Err() == nil {
			o.home, _ = sc.Home()
		}
		stopClose()
		go closeSC()
	}()
	var out outcome
	select {
	case out = <-ended:
	case <-runCtx.Done():
		select {
		case out = <-ended:
		case <-time.After(mcpTransferGrace):
			out.err = runCtx.Err()
		}
	}
	err := out.err
	if out.path != "" {
		action.Path = out.path
	}
	scope.Home = out.home
	if err != nil && runCtx.Err() != nil && !errors.Is(err, runCtx.Err()) {
		err = runCtx.Err()
	}

	grade := policy.NewEngine().Classify(action, scope)
	if spec.destructive && policy.Rank(grade.Risk) < policy.Rank(policy.RiskHigh) {
		grade.Category, grade.Risk = "delete", policy.RiskHigh
	}
	exit := 0
	if errors.Is(err, context.Canceled) {
		exit = -1
	} else if err != nil {
		exit = 1
	}
	rec.Category, rec.Risk, rec.Verdict = string(grade.Category), grade.Risk.String(), mcpRunVerdict(err)
	rec.ExitCode, rec.DurationMS, rec.OutputBytes = &exit, time.Since(start).Milliseconds(), out.bytes
	if recordErr := aud.Record(rec); recordErr != nil {
		return "", errors.Join(err, mcpAuditError{"transfer finished but audit recording failed; do not retry the transfer automatically", recordErr})
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "", fmt.Errorf("%s timed out after %s", spec.op, timeout)
	}
	if err != nil {
		return "", fmt.Errorf("%s failed: %w", spec.op, err)
	}
	return toJSON(out.result), nil
}

func (a *App) mcpTransfer(ctx context.Context, raw json.RawMessage, aud *audit.Log, op string) (string, error) {
	// Turning them off also closes every session, so one that passed here
	// just before ends too.
	if !a.mcpFileTransferOn() {
		return "", errMCPFileTransferOff
	}
	var args mcpTransferArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	localRaw, remoteRaw, localField, remoteField := args.LocalPath, args.RemotePath, "local_path", "remote_path"
	if op == "sync" {
		localRaw, remoteRaw, localField, remoteField = args.LocalDir, args.RemoteDir, "local_dir", "remote_dir"
	}
	if op == "download" {
		if err := cmp.Or(requireNonEmpty(remoteField, remoteRaw), requireNonEmpty(localField, localRaw)); err != nil {
			return "", err
		}
	} else if err := cmp.Or(requireNonEmpty(localField, localRaw), requireNonEmpty(remoteField, remoteRaw)); err != nil {
		return "", err
	}
	s, done, err := a.acquireMCPSession(args.SessionID)
	if err != nil {
		return "", err
	}
	defer done()

	localResolved, err := a.expandLocalPath(localRaw)
	if err != nil {
		return "", err
	}
	switch op {
	case "upload":
		if _, err := os.Stat(localResolved); errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("local source path %q does not exist", localRaw)
		} else if err != nil {
			return "", err
		}
		return a.execMCPTransfer(ctx, s, aud, mcpTransferSpec{
			op: op, timeoutSec: args.Timeout,
			cmdDesc: fmt.Sprintf("upload %s -> %s", localRaw, remoteRaw),
			action:  policy.Action{Where: policy.Remote, Tool: "write_file", Path: remoteRaw},
			run: func(runCtx context.Context, sc *sftpsvc.Client) (any, string, int64, error) {
				sum, err := sc.UploadPath(runCtx, localResolved, remoteRaw, a.mcpTransferOptions())
				return sum, sum.RemotePath, sum.Bytes, err
			},
		})
	case "download":
		localClean := filepath.Clean(localResolved)
		if _, err := os.Stat(localClean); errors.Is(err, fs.ErrNotExist) {
			parent := filepath.Dir(localClean)
			if _, perr := os.Stat(parent); errors.Is(perr, fs.ErrNotExist) {
				cleanArg := filepath.Clean(localRaw)
				display := filepath.Dir(cleanArg)
				if cleanArg == "~" {
					display = parent
				}
				return "", fmt.Errorf("local destination parent directory %q does not exist", display)
			} else if perr != nil {
				return "", perr
			}
		} else if err != nil {
			return "", err
		}
		return a.execMCPTransfer(ctx, s, aud, mcpTransferSpec{
			op: op, timeoutSec: args.Timeout,
			cmdDesc: fmt.Sprintf("download %s -> %s", remoteRaw, localRaw),
			action:  policy.Action{Where: policy.Remote, Tool: "read_file", Path: remoteRaw},
			run: func(runCtx context.Context, sc *sftpsvc.Client) (any, string, int64, error) {
				sum, err := sc.DownloadPath(runCtx, remoteRaw, localResolved, a.mcpTransferOptions())
				return sum, sum.RemotePath, sum.Bytes, err
			},
		})
	default:
		fi, err := os.Stat(localResolved)
		if errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("local source directory %q does not exist", localRaw)
		}
		if err != nil {
			return "", err
		}
		if !fi.IsDir() {
			return "", fmt.Errorf("%s is not a directory", localRaw)
		}
		return a.execMCPTransfer(ctx, s, aud, mcpTransferSpec{
			op: op, timeoutSec: args.Timeout, destructive: args.Delete,
			cmdDesc: fmt.Sprintf("sync %s -> %s (delete=%v)", localRaw, remoteRaw, args.Delete),
			action:  policy.Action{Where: policy.Remote, Tool: "write_file", Path: remoteRaw},
			run: func(runCtx context.Context, sc *sftpsvc.Client) (any, string, int64, error) {
				sum, err := sc.SyncDir(runCtx, localResolved, remoteRaw, args.Delete, a.mcpTransferOptions())
				return sum, sum.RemoteDir, sum.Bytes, err
			},
		})
	}
}

func (a *App) mcpUpload(ctx context.Context, raw json.RawMessage, aud *audit.Log) (string, error) {
	return a.mcpTransfer(ctx, raw, aud, "upload")
}

func (a *App) mcpDownload(ctx context.Context, raw json.RawMessage, aud *audit.Log) (string, error) {
	return a.mcpTransfer(ctx, raw, aud, "download")
}

func (a *App) mcpSync(ctx context.Context, raw json.RawMessage, aud *audit.Log) (string, error) {
	return a.mcpTransfer(ctx, raw, aud, "sync")
}
