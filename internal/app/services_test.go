package app

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/session"
	"golang.org/x/crypto/ssh"
)

func TestFilterServices(t *testing.T) {
	units := []session.Service{
		{Name: "api.service", Description: "Web worker", Active: "active"},
		{Name: "api.service", User: true, Active: "failed"},
		{Name: "db.service", Active: "inactive"},
	}
	for _, tc := range []struct {
		q             string
		filter, count int
	}{
		{"", 0, 3}, {" API ", 0, 2}, {"WEB", 1, 1}, {"api", 2, 0}, {"db", 2, 1}, {"api", 3, 1},
	} {
		if got := filterServices(units, tc.q, tc.filter); len(got) != tc.count {
			t.Fatalf("%+v: %v", tc, got)
		}
	}
	if serviceKey(units[0]) == serviceKey(units[1]) {
		t.Fatal("same name in two scopes")
	}
}

// Use the pane's normal read path to bind the action to an SSH connection.
// Neither a new connection nor a pane replacement can inherit a confirmation.
func TestServicePaneBinding(t *testing.T) {
	var restarts atomic.Int32
	srv := startMetricSrv(t, func(ch ssh.Channel, cmd string) int {
		switch {
		case strings.Contains(cmd, "list-unit-files"):
			ch.Write([]byte("@system\n@units\napi.service loaded active running Web API\n"))
		case strings.Contains(cmd, "restart -- "):
			restarts.Add(1)
		case strings.Contains(cmd, "--property="):
			ch.Write([]byte("MainPID=123\n"))
		default:
			return 1
		}
		return 0
	})
	a, tt := newTestApp(t)
	tc := connected(t, a, tt, srv)
	a.ShowTool(layout.Services)
	waitFor(t, tt, "service list", func() bool { return a.services != nil && a.services.read })
	s := a.services
	if len(s.info.Units) != 1 {
		t.Fatal(s.info)
	}
	u := s.info.Units[0]
	s.detail = &serviceDetail{unit: u, open: true}
	waitFor(t, tt, "status", func() bool { return s.detail != nil && s.detail.text != "" })
	s.detail.open = false
	a.services = &servicesState{conn: tc.id, connects: s.connects}
	a.serviceAction(tc, s, u, "restart")
	if s.busy {
		t.Fatal("used a stale pane")
	}
	a.services = s
	s.connects--
	a.serviceAction(tc, s, u, "restart")
	if s.busy {
		t.Fatal("used a stale connection")
	}
	s.connects++
	a.serviceAction(tc, s, u, "restart")
	waitFor(t, tt, "restart", func() bool { return !s.busy })
	if restarts.Load() != 1 || s.result != nil {
		t.Fatal(restarts.Load(), s.result)
	}
	a.ToggleTool(layout.Services)
	a.serviceAction(tc, s, u, "restart")
	if s.busy || a.services != nil {
		t.Fatal("used a closed pane")
	}
}

func TestServiceActionAvailable(t *testing.T) {
	for _, tc := range []struct {
		active, boot, action string
		want                 bool
	}{
		{"active", "enabled", "start", false},
		{"active", "enabled", "stop", true},
		{"active", "enabled", "disable", true},
		{"active", "static", "enable", false},
		{"inactive", "masked", "restart", false},
		{"inactive", "disabled", "enable", true},
		{"inactive", "disabled", "reload", false},
		{"failed", "disabled", "start", true},
		{"failed", "disabled", "disable", false},
	} {
		u := session.Service{Active: tc.active, Boot: tc.boot}
		if serviceActionAvailable(u, tc.action) != tc.want {
			t.Error(tc)
		}
	}
}
