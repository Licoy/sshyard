package session

import (
	"context"
	"errors"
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
broken.service loaded failed failed Broken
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

func TestServiceExec(t *testing.T) {
	srv := server(t)
	srv.Exec = func(ch ssh.Channel, cmd string) int {
		switch {
		case strings.HasPrefix(cmd, "sh -c "):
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
	if _, err := RunService(ctx, client, u, "restart", 0); err != nil {
		t.Fatal(err)
	}
	u.User = true
	if _, err := RunService(ctx, client, u, "restart", 0); !errors.Is(err, ErrServicePermission) {
		t.Fatal(err)
	}
	if log, err := RunService(ctx, client, u, "logs", 50); err != nil || log != "journal" {
		t.Fatal(log, err)
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := RunService(cancelCtx, client, u, "stop", 0); !errors.Is(err, context.Canceled) {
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
	if _, err := RunService(t.Context(), client, u, "stop", 0); !errors.Is(err, ErrServicePermission) {
		t.Fatal(err)
	}
	u.User = true
	if _, err := RunService(t.Context(), client, u, "show", 0); !errors.Is(err, ErrServiceBus) {
		t.Fatal(err)
	}
}
