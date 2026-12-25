package session

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestServicesMergeScopes(t *testing.T) {
	info, err := parseServices(`systemd 255 (Ubuntu)
degraded
@system
@units
api.service loaded active running My Web API
● broken.service loaded failed failed Broken
@files
api.service enabled enabled
offline.service disabled enabled
alias.service alias -
@custom
api.service
@user
@units
api.service loaded inactive dead Personal
@files
api.service static -
`)
	if err != nil || info.Version != "systemd 255" || info.State != "degraded" || len(info.Units) != 4 {
		t.Fatalf("%+v %v", info, err)
	}
	a, b, c, d := info.Units[0], info.Units[1], info.Units[2], info.Units[3]
	if !a.Custom || a.Description != "My Web API" || a.Boot != "enabled" || a.Sub != "running" || a.User || b.Active != "failed" || c.Active != "inactive" || !d.User || d.Boot != "static" {
		t.Fatal(info)
	}
	info, err = parseServices("@system\n@units\nsshd.service loaded active running SSH\n@user\n@units\npartial.service loaded active running X\n@unavailable")
	if err != nil || !info.UserUnavailable || len(info.Units) != 1 {
		t.Fatal(info, err)
	}
}

func TestServiceCommandScope(t *testing.T) {
	u := Service{Name: "demo@worker.service", User: true}
	for _, action := range []string{"start", "stop", "restart", "reload", "enable", "disable", "show", "logs", "follow"} {
		cmd, err := ServiceCommand(u, action)
		if err != nil || !strings.Contains(cmd, "--user ") || !strings.Contains(cmd, u.Name) || strings.Contains(cmd, "sudo") {
			t.Fatal(cmd, err)
		}
	}
	if !validService(`dev-disk\x2ddata.service`) {
		t.Fatal("escaped instance rejected")
	}
	for _, name := range []string{"", ".service", "api.socket", "*.service", "/etc/s.service", "foo\nbar.service", "a';reboot.service", "$(id).service", "x y.service", "foo@.service"} {
		if _, err := ServiceCommand(Service{Name: name}, "restart"); !errors.Is(err, ErrServiceUnit) {
			t.Fatalf("accepted %q", name)
		}
	}
	if _, err := ServiceCommand(u, "start; reboot"); !errors.Is(err, ErrServiceUnit) {
		t.Fatal("unexpected action accepted")
	}
}

// shScript is the script the login shell is only asked to hand to sh.
func shScript(t *testing.T, ch ssh.Channel, cmd string) string {
	t.Helper()
	if cmd != "sh -s" {
		t.Errorf("the login shell runs %q", cmd)
	}
	b, err := io.ReadAll(ch)
	if err != nil {
		t.Error(err)
	}
	return string(b)
}

func TestServiceExec(t *testing.T) {
	srv := server(t)
	srv.Exec = func(ch ssh.Channel, cmd string) int {
		cmd = shScript(t, ch, cmd)
		switch {
		case strings.Contains(cmd, "list-unit-files"):
			ch.Write([]byte("@system\n@units\napi.service loaded active running API\n"))
		case strings.Contains(cmd, "--user --no-pager -n 50 --user-unit="):
			ch.Write([]byte("journal"))
		case strings.Contains(cmd, "sudo -n systemctl --no-ask-password restart --"):
			return 0
		case strings.Contains(cmd, "systemctl --no-ask-password ") && strings.Contains(cmd, "restart --"):
			ch.Stderr().Write([]byte("Interactive authentication required."))
			return 1
		default:
			return 1
		}
		return 0
	}
	client := dialClient(t, srv)
	ctx := t.Context()
	info, err := ListServices(ctx, client)
	if err != nil || len(info.Units) != 1 {
		t.Fatal(info, err)
	}
	u := info.Units[0]
	if _, err := RunService(ctx, client, u, "restart"); err != nil {
		t.Fatal(err)
	}
	u.User = true
	if _, err := RunService(ctx, client, u, "restart"); !errors.Is(err, ErrServicePermission) {
		t.Fatal(err)
	}
	if log, err := ReadServiceLog(ctx, client, u, 50, true); err != nil || log != (ServiceLog{Text: "journal"}) {
		t.Fatal(log, err)
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := RunService(cancelCtx, client, u, "stop"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestServiceOutputLimit(t *testing.T) {
	var o = serviceOutput{limit: 5}
	for _, part := range []string{"ab", "cdef", "ghi"} {
		if n, err := o.Write([]byte(part)); n != len(part) || err != nil {
			t.Fatal(n, err)
		}
	}
	if !o.truncated || o.data.String() != "abcde" {
		t.Fatal(o.data.String())
	}
}

func TestServicePermissionFallback(t *testing.T) {
	srv := server(t)
	srv.Exec = func(ch ssh.Channel, cmd string) int {
		cmd = shScript(t, ch, cmd)
		switch {
		case strings.Contains(cmd, "sudo -n"):
			ch.Stderr().Write([]byte("sudo: a password is required"))
		case strings.Contains(cmd, "--user"):
			ch.Stderr().Write([]byte("Failed to connect to bus: No medium found"))
		case strings.Contains(cmd, "systemctl "):
			ch.Stderr().Write([]byte("Access denied"))
		}
		return 1
	}
	client := dialClient(t, srv)
	u := Service{Name: "worker.service"}
	if _, err := RunService(t.Context(), client, u, "stop"); !errors.Is(err, ErrServicePermission) {
		t.Fatal(err)
	}
	u.User = true
	if _, err := RunService(t.Context(), client, u, "show"); !errors.Is(err, ErrServiceBus) {
		t.Fatal(err)
	}
}

// TestReadServiceLog: a system journal the user may read only in part is
// read through sudo where that asks nothing, else shown as partial.
func TestReadServiceLog(t *testing.T) {
	const hint = "Hint: You are currently not seeing messages from other users and the system.\n      Pass -q to turn off this notice."
	var said, sudoSaid string
	var plain, sudo, sudos int // the exit codes, and how often sudo ran
	srv := server(t)
	srv.Exec = func(ch ssh.Channel, cmd string) int {
		cmd = shScript(t, ch, cmd)
		if strings.Contains(cmd, "sudo -n journalctl") {
			sudos++
			ch.Stderr().Write([]byte(sudoSaid))
			if sudo == 0 {
				ch.Write([]byte("everything"))
			}
			return sudo
		}
		ch.Stderr().Write([]byte(said))
		if plain == 0 {
			ch.Write([]byte("-- No entries --\n"))
		}
		return plain
	}
	client := dialClient(t, srv)
	const denied = "sudo: a password is required"
	for _, tc := range []struct {
		name                 string
		user, try            bool
		said, sudoSaid       string
		plain, sudo, sudoRan int
		want                 ServiceLog
		err                  error
	}{
		{name: "all readable", try: true},
		{name: "through sudo", try: true, said: hint, sudoRan: 1, want: ServiceLog{Text: "everything", Sudo: true}},
		{name: "sudo refused", try: true, said: hint, sudoSaid: denied, sudo: 1, sudoRan: 1, want: ServiceLog{Sudo: true, Partial: true}},
		{name: "sudo not tried", said: hint, want: ServiceLog{Sudo: true, Partial: true}},
		{name: "no journal", try: true, said: "No journal files were opened due to insufficient permissions.", plain: 1, sudoSaid: denied, sudo: 1, sudoRan: 1,
			want: ServiceLog{Sudo: true, Partial: true}, err: ErrServicePermission},
		{name: "user unit", user: true, try: true, said: hint},
	} {
		said, sudoSaid, plain, sudo, sudos = tc.said, tc.sudoSaid, tc.plain, tc.sudo, 0
		got, err := ReadServiceLog(t.Context(), client, Service{Name: "api.service", User: tc.user}, 50, tc.try)
		if got != tc.want || !errors.Is(err, tc.err) || sudos != tc.sudoRan {
			t.Errorf("%s: %+v, %v, sudo ran %d times", tc.name, got, err, sudos)
		}
	}
}

// TestServiceSudoRefused: sudo missing, or refusing in its own words, is a
// missing right, not a host without systemd or a failed service.
func TestServiceSudoRefused(t *testing.T) {
	for _, tc := range []struct {
		said string
		code int
	}{
		{"sh: 2: sudo: not found", 127},
		{"demo is not in the sudoers file.\nThis incident has been reported to the administrator.", 1},
		{"Sorry, user demo is not allowed to execute '/usr/bin/systemctl' as root on web.", 1},
	} {
		srv := server(t)
		srv.Exec = func(ch ssh.Channel, cmd string) int {
			cmd = shScript(t, ch, cmd)
			if strings.Contains(cmd, "sudo -n") {
				ch.Stderr().Write([]byte(tc.said))
				return tc.code
			}
			ch.Stderr().Write([]byte("Interactive authentication required."))
			return 1
		}
		if _, err := RunService(t.Context(), dialClient(t, srv), Service{Name: "api.service"}, "restart"); !errors.Is(err, ErrServicePermission) {
			t.Errorf("%q: %v", tc.said, err)
		}
	}
}
