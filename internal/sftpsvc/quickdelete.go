package sftpsvc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/session"
	"golang.org/x/crypto/ssh"
)

var (
	ErrQuickDeleteUnavailable = errors.New("quick delete unavailable")
	ErrQuickDeleteChanged     = errors.New("quick delete target changed")
	ErrQuickDeleteUnknown     = errors.New("quick delete result unknown")
)

// quickDeletePaths reports whether a server's shell reads dir and home as
// the files pane does: clean absolute paths, not a Windows server's.
func quickDeletePaths(dir, home string) bool {
	for _, p := range []string{dir, home} {
		if !path.IsAbs(p) || path.Clean(p) != p || windowsPath(p) || strings.ContainsRune(p, 0) {
			return false
		}
	}
	return true
}

// CheckQuickDelete refuses entries of dir a quick delete must not touch:
// names that leave dir, the home folder or a folder holding it, and the
// folders at the root. The names are checked before they are joined to
// dir, which would hide an empty one or "..".
func CheckQuickDelete(dir, home string, entries []Entry) error {
	if !quickDeletePaths(dir, home) {
		return ErrQuickDeleteUnavailable
	}
	if len(entries) == 0 {
		return ErrQuickDeleteChanged
	}
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		if RemoteName(e.Name) != nil || seen[e.Name] {
			return ErrQuickDeleteChanged
		}
		seen[e.Name] = true
		p := path.Join(dir, e.Name)
		if RemoteWithin(p, home) || dir == "/" && (e.IsDir || e.Mode.IsDir()) && e.Mode&fs.ModeSymlink == 0 {
			return &fs.PathError{Op: "quick delete", Path: p, Err: ErrUnsafePath}
		}
	}
	return nil
}

// quickDeleteScript deletes entries of dir only once all of them passed
// its checks: the shell is in the home folder SFTP sees, and each entry is
// still of the kind listed. dir may be reached through links; the folder
// it leads to is checked as CheckQuickDelete does. Everything is named
// from inside that folder, as "./name", so that no name reads as an
// option. The script goes over standard input, and each command it runs
// takes a bounded length of arguments.
//
// It exits with 81 for entries that changed, 82 where the server lacks
// what it takes, 83 when counting failed, 84 when deleting did and 85 for
// a protected folder.
func quickDeleteScript(dir, home string, entries []Entry, progress bool) string {
	var b strings.Builder
	b.WriteString(`{
export LC_ALL=C
unset CDPATH
`)
	fmt.Fprintf(&b, "home=%s\ndir=%s\n", ShellQuote(home), ShellQuote(dir))
	b.WriteString(`cd -P . && [ "$PWD" = "$home" ] && [ -n "$HOME" ] &&
    cd -P "$HOME" && [ "$PWD" = "$home" ] || exit 82
cd -P "$dir" || exit 81
here=${PWD%/}
`)
	if progress {
		b.WriteString(`case "$(find --version 2>/dev/null)" in *"GNU findutils"*) ;; *) exit 82 ;; esac
`)
	} else {
		b.WriteString("command -v rm >/dev/null || exit 82\n")
	}
	// A link to a folder is listed as one (IsDir): only its mode tells.
	var files, dirs []string
	for _, e := range entries {
		q := ShellQuote("./" + e.Name)
		switch {
		case e.Mode&fs.ModeSymlink != 0:
			fmt.Fprintf(&b, "[ -L %s ] || exit 81\n", q)
			files = append(files, q)
		case e.IsDir || e.Mode.IsDir():
			fmt.Fprintf(&b, "[ ! -L %s ] && [ -d %s ] || exit 81\n", q, q)
			fmt.Fprintf(&b, "[ -n \"$here\" ] || exit 85\ncase $home/ in \"$here\"/%s/*) exit 85 ;; esac\n", ShellQuote(e.Name))
			dirs = append(dirs, q)
		default:
			fmt.Fprintf(&b, "[ ! -L %s ] && [ -e %s ] && [ ! -d %s ] || exit 81\n", q, q, q)
			files = append(files, q)
		}
	}
	var count, remove strings.Builder
	for i, args := range [][]string{files, dirs} {
		for len(args) > 0 {
			n, size := 1, len(args[0])
			for n < len(args) && size+len(args[n])+16 < 32<<10 {
				size += len(args[n]) + 16
				n++
			}
			batch := strings.Join(args[:n], " ")
			args = args[n:]
			if progress {
				find := "find -P " + batch + " -depth"
				if i == 0 {
					find += " -maxdepth 0"
				}
				fmt.Fprintf(&count, "%s -printf . || exit 83\n", find)
				fmt.Fprintf(&remove, "%s -delete -printf '.\\c' || exit 84\n", find)
			} else {
				rm := "rm"
				if i == 1 {
					rm += " -r"
				}
				fmt.Fprintf(&remove, "%s %s </dev/null || exit 84\n", rm, batch)
			}
		}
	}
	b.WriteString("printf B\n")
	b.WriteString(count.String())
	b.WriteString("printf D\n")
	b.WriteString(remove.String())
	b.WriteString("printf E\n}\n")
	return b.String()
}

// deleteCounter reads what the script writes: a dot for each entry counted
// between B and D, and for each one deleted between D and E. Names are
// never written, as they may hold anything, and a write from the server
// may hold any part of it.
type deleteCounter struct {
	phase       byte
	total, done int64
	report      func(int64, int64)
	next        time.Time
	invalid     bool
}

func (p *deleteCounter) Write(data []byte) (int, error) {
	for _, v := range data {
		switch {
		case v == 'B' && p.phase == 0:
			p.phase = v
		case v == 'D' && p.phase == 'B':
			p.phase = v
		case v == 'E' && p.phase == 'D':
			p.phase = v
		case v == '.' && p.phase == 'B' && p.report != nil:
			p.total++
		case v == '.' && p.phase == 'D' && p.report != nil:
			p.done++
		default:
			p.invalid = true
		}
	}
	if p.report != nil && p.phase == 'D' && !p.invalid && p.total > 0 && p.done <= p.total && !time.Now().Before(p.next) {
		p.next = time.Now().Add(100 * time.Millisecond)
		p.report(p.done, p.total)
	}
	return len(data), nil
}

// deleteErrors keeps the start of what the script writes to its errors,
// which may be a line for each entry, and reads the rest.
type deleteErrors struct{ b bytes.Buffer }

func (e *deleteErrors) Write(data []byte) (int, error) {
	if left := 4096 - e.b.Len(); left > 0 {
		e.b.Write(data[:min(left, len(data))])
	}
	return len(data), nil
}

// QuickDelete has the server delete entries of its folder dir by itself,
// with one command on the connection that listed them. home is the
// server's home folder. A nil report skips counting the entries first.
func (c *Client) QuickDelete(ctx context.Context, dir, home string, entries []Entry, report func(done, total int64)) error {
	if c.conn == nil || c.sudo != nil || c.container != nil {
		return ErrQuickDeleteUnavailable
	}
	if err := CheckQuickDelete(dir, home, entries); err != nil {
		return err
	}
	script := quickDeleteScript(dir, home, entries, report != nil)
	counter := deleteCounter{report: report}
	var stderr deleteErrors
	started := false
	err := session.ExecScriptStarted(ctx, c.conn, script, &counter, &stderr, func(*ssh.Session) { started = true })
	if err != nil {
		if !started {
			return ErrQuickDeleteUnavailable
		}
		var exit *ssh.ExitError
		if !errors.As(err, &exit) || exit.ExitStatus() < 0 {
			return ErrQuickDeleteUnknown
		}
		switch exit.ExitStatus() {
		case 81:
			return ErrQuickDeleteChanged
		case 82, 126, 127:
			return ErrQuickDeleteUnavailable
		case 85:
			return &fs.PathError{Op: "quick delete", Path: dir, Err: ErrUnsafePath}
		}
		if reason, _, _ := strings.Cut(strings.TrimSpace(stderr.b.String()), "\n"); reason != "" {
			return errors.New(reason)
		}
		return err
	}
	if counter.invalid || counter.phase != 'E' {
		return ErrQuickDeleteUnknown
	}
	if report != nil {
		if counter.total == 0 || counter.total != counter.done {
			return ErrQuickDeleteChanged
		}
		report(counter.done, counter.total)
	}
	return nil
}
