package sshconfig

import "testing"

// OpenSSH config Host patterns are case-sensitive: man ssh_config says
// keywords are case-insensitive but arguments are case-sensitive, and
// match_pattern() compares bytes. A Host "prod" block must not apply to
// "PROD" -- otherwise importing a config can attach one host's user,
// port and identity files to a different host.
func TestHostPatternCaseSensitive(t *testing.T) {
	for _, tc := range []struct {
		patterns []string
		name     string
		want     bool
	}{
		{[]string{"prod"}, "prod", true},
		{[]string{"prod"}, "PROD", false},
		{[]string{"prod"}, "Prod", false},
		{[]string{"PROD"}, "prod", false},
		{[]string{"*.corp"}, "db.corp", true},
		{[]string{"*.corp"}, "DB.CORP", false},
		{[]string{"Web?"}, "Web1", true},
		{[]string{"Web?"}, "web1", false},
		{[]string{"*"}, "anything", true},
		{[]string{"!prod", "*"}, "prod", false},
		{[]string{"!prod", "*"}, "PROD", true},
	} {
		if got := Match(tc.patterns, tc.name); got != tc.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tc.patterns, tc.name, got, tc.want)
		}
	}
}

func TestResolveHostPatternCaseSensitive(t *testing.T) {
	c := &Config{blocks: []block{
		{},
		{patterns: []string{"prod"}, dirs: []directive{
			{"HostName", "10.0.0.1"}, {"User", "deploy"}, {"Port", "2222"},
		}},
		{patterns: []string{"PROD"}, dirs: []directive{
			{"HostName", "10.0.0.2"}, {"User", "admin"}, {"Port", "2200"},
		}},
	}}
	prod := c.Resolve("prod")
	if prod.User != "deploy" || prod.Port != 2222 || prod.HostName != "10.0.0.1" {
		t.Errorf("prod resolved wrong: %+v", prod)
	}
	upper := c.Resolve("PROD")
	if upper.User != "admin" || upper.Port != 2200 || upper.HostName != "10.0.0.2" {
		t.Errorf("PROD resolved wrong (prod block leaked?): %+v", upper)
	}
}
