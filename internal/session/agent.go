package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// ErrAgentUnavailable reports that no SSH agent answers: SSH_AUTH_SOCK is
// unset or dead (macOS, Linux), or the OpenSSH agent service is not
// running (Windows), or the agent did not answer in time.
var ErrAgentUnavailable = errors.New("session: no SSH agent is running")

// ErrAgentEmpty reports an agent that holds no keys.
var ErrAgentEmpty = errors.New("session: the SSH agent has no keys")

// Socket errors never include a local address, even in a login trace.
var (
	ErrAgentSocketInvalid     = fmt.Errorf("invalid SSH agent socket path: %w", ErrAgentUnavailable)
	ErrAgentSocketUnavailable = fmt.Errorf("configured SSH agent socket unavailable: %w", ErrAgentUnavailable)
	ErrAgentSocketEmpty       = fmt.Errorf("configured SSH agent socket: %w", ErrAgentEmpty)
)

const AgentSocketSupported = runtime.GOOS == "darwin" || runtime.GOOS == "linux"

// ValidAgentSocket accepts the default or a fully expanded Unix path.
func ValidAgentSocket(path string) bool {
	return path == "" || (filepath.IsAbs(path) && !strings.ContainsAny(path, "\x00\r\n"))
}

// DialAgent connects to the system's SSH agent; a var for tests.
var DialAgent = dialAgent

// agentTimeout bounds each request to the agent, the list of its keys
// and every signature during the handshake: an agent that does not
// answer in time is taken for none. A var for tests.
var agentTimeout = 10 * time.Second

func openAgent(ctx context.Context, path string) (io.ReadWriteCloser, error) {
	if path == "" || !AgentSocketSupported {
		conn, err := DialAgent()
		if err != nil {
			return nil, ErrAgentUnavailable
		}
		return conn, nil
	}
	if !ValidAgentSocket(path) {
		return nil, ErrAgentSocketInvalid
	}
	d := net.Dialer{Timeout: agentTimeout}
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrAgentSocketUnavailable
	}
	return conn, nil
}

// agentSigners are the agent's keys. The keys never leave the agent:
// SSHYard neither reads nor caches them. The connection to the agent is
// closed with closer once the handshake is done, or as soon as ctx is.
func agentSigners(ctx context.Context, path string) ([]ssh.Signer, io.Closer, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	rw, err := openAgent(ctx, path)
	if err != nil {
		return nil, nil, err
	}
	conn := &agentConn{ReadWriteCloser: rw}
	conn.stop = context.AfterFunc(ctx, func() { rw.Close() })
	signers, err := agent.NewClient(conn).Signers()
	if err != nil {
		conn.Close()
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if path != "" && AgentSocketSupported {
			return nil, nil, ErrAgentSocketUnavailable
		}
		return nil, nil, ErrAgentUnavailable
	}
	if len(signers) == 0 {
		conn.Close()
		if path != "" && AgentSocketSupported {
			return nil, nil, ErrAgentSocketEmpty
		}
		return nil, nil, ErrAgentEmpty
	}
	return signers, conn, nil
}

// agentConn is a connection to the agent that gives each request
// agentTimeout to be answered, where the connection takes deadlines
// (a socket, and Windows' pipe opened for overlapped I/O).
type agentConn struct {
	io.ReadWriteCloser
	stop func() bool
}

// Socket I/O errors during signing can reach the handshake error and trace.
// Keep the underlying error without net.OpError's socket addresses.
func agentIO(n int, err error) (int, error) {
	if op, ok := err.(*net.OpError); ok {
		return n, op.Err
	}
	return n, err
}

func (c *agentConn) Read(p []byte) (int, error) {
	return agentIO(c.ReadWriteCloser.Read(p))
}

func (c *agentConn) Write(p []byte) (int, error) {
	if d, ok := c.ReadWriteCloser.(interface{ SetDeadline(time.Time) error }); ok {
		d.SetDeadline(time.Now().Add(agentTimeout))
	}
	return agentIO(c.ReadWriteCloser.Write(p))
}

func (c *agentConn) Close() error {
	c.stop()
	return c.ReadWriteCloser.Close()
}
