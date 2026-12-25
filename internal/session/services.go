package session

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
)

// Service identifies a unit by both its name and its manager. The same
// name can be present in the system and the login user's managers.
type Service struct {
	Name, Description, Active, Sub, Boot string
	User, Custom                         bool
}

type Services struct {
	Units           []Service
	Version, State  string
	UserUnavailable bool
}

var (
	ErrServiceBus        = errors.New("session: systemd bus unavailable")
	ErrNoSystemd         = errors.New("session: no systemd")
	ErrServicePermission = errors.New("session: service authorization required")
	ErrServiceOutput     = errors.New("session: service output too large")
	ErrServiceUnit       = errors.New("session: invalid service operation")
	serviceName          = regexp.MustCompile(`^([a-zA-Z0-9_.:@-]|\\x[0-9a-fA-F]{2})+\.service$`)
)

// serviceMarks lead the units in trouble in list-units of some versions,
// even with --plain.
var serviceMarks = []string{"●", "○", "×", "↻", "*", "x"}

func validService(name string) bool {
	return len(name) <= 255 && name != ".service" && serviceName.MatchString(name)
}

// list-units includes transient services. list-unit-files includes installed
// services the manager hasn't loaded, including disabled ones.
const serviceListScript = `command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ] || exit 127
systemctl --version | head -1
systemctl is-system-running 2>/dev/null || :
list() {
  echo "@units"
  systemctl "$@" --no-pager --plain --full --no-legend --all --type=service list-units || return 1
  echo "@files"
  systemctl "$@" --no-pager --full --no-legend --type=service list-unit-files || return 1
}
echo "@system"
list || exit 1
echo "@custom"
for f in /etc/systemd/system/*.service; do
  [ -f "$f" ] && [ ! -L "$f" ] && printf '%s\n' "${f##*/}"
done
echo "@user"
list --user 2>/dev/null || echo "@unavailable"
`

func parseServices(out string) (Services, error) {
	var info Services
	type key struct {
		name string
		user bool
	}
	units := make(map[key]Service)
	var section string
	var user, system bool
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		switch line {
		case "@system":
			system = true
		case "@user":
			user = true
		case "@unavailable":
			info.UserUnavailable = true
		case "@units", "@files", "@custom":
			section = line
		default:
			if !system {
				if strings.HasPrefix(line, "systemd ") {
					info.Version = cleanText(strings.Join(strings.Fields(line)[:2], " "), 80)
				} else if info.Version != "" {
					info.State = cleanText(line, 64)
				}
				continue
			}
			f := strings.Fields(line)
			if len(f) > 1 && slices.Contains(serviceMarks, f[0]) {
				f = f[1:]
			}
			if len(f) == 0 || !validService(f[0]) {
				continue
			}
			k := key{f[0], user}
			u := units[k]
			switch section {
			case "@units":
				if len(f) < 4 || f[1] == "not-found" {
					continue
				}
				u.Active, u.Sub, u.Description = f[2], f[3], cleanText(strings.Join(f[4:], " "), 512)
			case "@files":
				if len(f) < 2 || f[1] == "alias" {
					continue
				}
				u.Boot = f[1]
			case "@custom":
				if u.Name == "" {
					continue
				}
				u.Custom = true
			default:
				continue
			}
			u.Name, u.User = k.name, user
			if u.Active == "" {
				u.Active = "inactive"
			}
			units[k] = u
		}
	}
	if !system {
		return Services{}, ErrNoSystemd
	}
	for _, u := range units {
		if !u.User || !info.UserUnavailable {
			info.Units = append(info.Units, u)
		}
	}
	slices.SortFunc(info.Units, func(a, b Service) int {
		if a.Custom != b.Custom {
			if a.Custom {
				return -1
			}
			return 1
		}
		if a.User != b.User {
			if a.User {
				return 1
			}
			return -1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return info, nil
}

// ServiceCommand builds only an exact unit operation. Unit names originate on
// the server, including when a command is inserted into an interactive shell.
func ServiceCommand(u Service, action string) (string, error) {
	return serviceCommand(u, action, 100, true)
}

func serviceCommand(u Service, action string, lines int, terminal bool) (string, error) {
	if !validService(u.Name) {
		return "", ErrServiceUnit
	}
	scope := ""
	if u.User {
		scope = "--user "
	}
	name := ShellQuote(u.Name)
	switch action {
	case "show":
		return "systemctl " + scope + "--no-pager show --property=Id,Description,LoadState,ActiveState,SubState,UnitFileState,MainPID,MemoryCurrent,TasksCurrent,NRestarts,ExecMainStatus,ActiveEnterTimestamp,InactiveEnterTimestamp,FragmentPath -- " + name, nil
	case "logs", "follow":
		follow := ""
		if action == "follow" {
			follow = "-f "
		}
		unit := "-u "
		if u.User {
			unit = "--user-unit="
		}
		return "journalctl " + scope + "--no-pager -n " + strconv.Itoa(min(1000, max(1, lines))) + " " + follow + unit + name, nil
	case "start", "stop", "restart", "reload", "enable", "disable":
		if strings.HasSuffix(u.Name, "@.service") && action != "enable" && action != "disable" {
			return "", ErrServiceUnit
		}
		ask := ""
		if !terminal {
			ask = "--no-ask-password "
		}
		return "systemctl " + ask + scope + action + " -- " + name, nil
	}
	return "", ErrServiceUnit
}

// Keep draining the SSH channel after the output limit.
type serviceOutput struct {
	data      bytes.Buffer
	limit     int
	truncated bool
}

func (b *serviceOutput) Write(p []byte) (int, error) {
	n := min(len(p), b.limit-b.data.Len())
	if n < len(p) {
		b.truncated = true
	}
	b.data.Write(p[:n])
	return len(p), nil
}

// serviceExec runs script under sh, whatever the login shell, and returns
// what it prints and what it says on stderr.
func serviceExec(ctx context.Context, client *ssh.Client, script string) (text, said string, err error) {
	if client == nil {
		return "", "", ErrServiceUnit
	}
	if WindowsServer(client) {
		return "", "", ErrNoSystemd
	}
	out, diag := serviceOutput{limit: 4 << 20}, serviceOutput{limit: 4096}
	err = ExecScriptStarted(ctx, client, "export LC_ALL=C SYSTEMD_COLORS=0\n"+script+"\n", &out, &diag, nil)
	msg := strings.TrimSpace(diag.data.String())
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		if exit.ExitStatus() == 127 {
			return "", msg, ErrNoSystemd
		}
		if msg != "" {
			if strings.Contains(msg, "Failed to connect to user bus") || strings.Contains(msg, "Failed to connect to bus") || strings.Contains(msg, "Failed to get D-Bus") {
				return "", msg, ErrServiceBus
			}
			if strings.Contains(msg, "Access denied") || strings.Contains(msg, "Permission denied") || strings.Contains(msg, "authentication required") || strings.Contains(msg, "insufficient permissions") {
				return "", msg, ErrServicePermission
			}
			return "", msg, errors.New(cleanText(lastLine(msg), 512))
		}
	}
	if out.truncated && err == nil {
		return "", msg, ErrServiceOutput
	}
	return out.data.String(), msg, err
}

// serviceSudo is serviceExec of cmd through sudo, where that asks no
// password; ErrServicePermission where sudo is missing or refuses.
func serviceSudo(ctx context.Context, client *ssh.Client, cmd string) (string, error) {
	out, said, err := serviceExec(ctx, client, "sudo -n "+cmd)
	if err != nil && (errors.Is(err, ErrNoSystemd) || strings.Contains(lastLine(said), "sudo:") ||
		strings.Contains(said, "sudoers") || strings.Contains(said, "not allowed to execute")) {
		return "", ErrServicePermission
	}
	return out, err
}

func ListServices(ctx context.Context, client *ssh.Client) (Services, error) {
	out, _, err := serviceExec(ctx, client, serviceListScript)
	if err != nil {
		return Services{}, err
	}
	return parseServices(out)
}

// RunService never asks for a password on an exec channel. Only retry a
// denied system operation via non-interactive sudo, never a user unit.
func RunService(ctx context.Context, client *ssh.Client, u Service, action string) (string, error) {
	if action == "logs" || action == "follow" {
		return "", ErrServiceUnit
	}
	cmd, err := serviceCommand(u, action, 0, false)
	if err != nil {
		return "", err
	}
	out, _, err := serviceExec(ctx, client, cmd)
	if action != "show" && !u.User && errors.Is(err, ErrServicePermission) {
		return serviceSudo(ctx, client, cmd)
	}
	return out, err
}

// ServiceLog is the end of a unit's journal. Sudo is whether the login
// user alone may not read all of it, Partial whether Text is only what
// that user may.
type ServiceLog struct {
	Text          string
	Sudo, Partial bool
}

// ReadServiceLog reads the last lines of u's journal: a system unit's
// through sudo when the login user may not read it, where sudo asks no
// password and trySudo is set (a refusal is logged on the server, so one
// refused is not worth repeating).
func ReadServiceLog(ctx context.Context, client *ssh.Client, u Service, lines int, trySudo bool) (ServiceLog, error) {
	cmd, err := serviceCommand(u, "logs", lines, false)
	if err != nil {
		return ServiceLog{}, err
	}
	out, said, err := serviceExec(ctx, client, cmd)
	// journalctl succeeds, and only says so on stderr, when it leaves out
	// the entries of the system.
	hidden := errors.Is(err, ErrServicePermission) || err == nil && strings.Contains(said, "not seeing messages from other users")
	if u.User || !hidden {
		return ServiceLog{Text: journalText(out)}, err
	}
	if trySudo {
		if full, serr := serviceSudo(ctx, client, cmd); serr == nil {
			return ServiceLog{Text: journalText(full), Sudo: true}, nil
		}
	}
	return ServiceLog{Text: journalText(out), Sudo: true, Partial: true}, err
}

// journalText is what journalctl printed, "" for its note of no entries.
func journalText(s string) string {
	if strings.TrimSpace(s) == "-- No entries --" {
		return ""
	}
	return s
}
