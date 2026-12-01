package app

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/locales"
)

// runPreConnect runs a host's pre-connect command; tests stand in.
var runPreConnect = session.PreConnect.Run

// preConnect is the hook that runs h's pre-connect command each time h
// is dialed, read from the encrypted store then, in the local shell
// chosen in the settings; nil when h has none. A terminal opened without
// it (c.noPreConnect) skips it.
func (a *App) preConnect(h assets.Host, c *conn) func(context.Context) error {
	if !h.SSH() || !h.PreConnect || h.ID == "" {
		return nil
	}
	id, timeout := h.ID, time.Duration(h.PreConnectTimeout)*time.Second
	env := []string{
		"SSHYARD_HOST=" + h.Address,
		"SSHYARD_PORT=" + strconv.Itoa(h.Port),
		"SSHYARD_USER=" + h.User,
		"SSHYARD_HOST_NAME=" + h.Label(),
	}
	return func(ctx context.Context) error {
		if c != nil && c.noPreConnect {
			return nil
		}
		data, err := a.kc.Get(keychain.HostPreConnect(id))
		if err != nil {
			return errors.Join(session.ErrPreConnectRead, err)
		}
		command := string(data)
		clear(data)
		if assets.ValidatePreConnect(command) != nil || strings.TrimSpace(command) == "" {
			return session.ErrPreConnectRead
		}
		var sh session.Shell
		if p := a.preShell.Load(); p != nil {
			sh = *p
		}
		return runPreConnect(session.PreConnect{Shell: sh, Command: command, Timeout: timeout, Env: env}, ctx)
	}
}

// ConnectWithoutPreConnect opens a terminal to a saved host without
// running its pre-connect command: a way in when what it sets up is
// already there, or the command itself fails.
func (a *App) ConnectWithoutPreConnect(hostID string) (int, error) {
	return a.openTerminal(hostID, func(c *conn) { c.noPreConnect = true })
}

// preConnectErrText explains a failed pre-connect command of the host
// named name, with the last line it printed.
func preConnectErrText(m locales.Messages, name string, err error) string {
	var pe *session.PreConnectError
	switch {
	case errors.Is(err, session.ErrPreConnectRead):
		return m.ErrPreConnectRead(name)
	case !errors.As(err, &pe):
		return m.ErrPreConnectStart(name)
	case pe.TimedOut:
		return m.ErrPreConnectTimeout(name)
	case pe.Code < 0:
		return m.ErrPreConnectStart(name)
	}
	code := strconv.Itoa(pe.Code)
	last := []rune(strings.TrimSpace(pe.Output[strings.LastIndexByte(pe.Output, '\n')+1:]))
	if len(last) > 200 {
		last = append(last[:200], '…')
	}
	if len(last) == 0 {
		return m.ErrPreConnectExit(name, code)
	}
	return m.ErrPreConnectExitOutput(name, code, string(last))
}
