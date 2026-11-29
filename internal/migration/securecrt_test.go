package migration

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const crtSession = "\ufeffD:\"Is Session\"=00000001\r\n" +
	"S:\"Protocol Name\"=SSH2\r\n" +
	"S:\"Hostname\"=example.org\r\n" +
	"S:\"Username\"=alice\r\n" +
	"D:\"[SSH2] Port\"=00000899\r\n" +
	"B:\"Window Placement\"=0000002c\r\n" +
	" 2c 00 00 00 02 00 00 00 03 00 00 00 00 83 ff ff 00 83 ff ff ff ff ff ff ff ff ff ff f8 ff ff ff\r\n" +
	" f8 ff ff ff b4 03 00 00 04 03 00 00\r\n" +
	"Z:\"Keyword List\"=00000002\r\n" +
	" [section]\r\n" +
	" S:\"Hostname\"=evil.example\r\n" +
	"D:\"Use Global Public Key\"=00000000\r\n" +
	"S:\"Identity Filename V2\"=C:\\Keys\\id_ed25519.pub::rawkey\r\n" +
	"S:\"Firewall Name\"=None\r\n" +
	"Z:\"Port Forward Table V2\"=00000000\r\n"

func TestSecureCRTSession(t *testing.T) {
	r, err := parseSecureCRT([]byte(crtSession), "prod web.ini")
	if err != nil || len(r.Entries) != 1 || len(r.Issues) != 0 {
		t.Fatalf("entries=%d issues=%v error=%v", len(r.Entries), r.Issues, err)
	}
	e := r.Entries[0]
	if e.Name != "prod web" || e.Address != "example.org" || e.User != "alice" || e.Port != 2201 || e.KeyPath != `C:\Keys\id_ed25519` || len(e.Issues) != 0 {
		t.Fatalf("wrong session %#v", e)
	}
	secret := string([]byte{'0', '2', ':', 'a', 'b'})
	text := strings.NewReplacer(
		"S:\"Firewall Name\"=None", "S:\"Firewall Name\"=Session:bastion",
		"Z:\"Port Forward Table V2\"=00000000", "Z:\"Port Forward Table V2\"=00000001\r\n L,0,127.0.0.1,8080,localhost,80",
	).Replace(crtSession) + "S:\"Password\"=\r\nS:\"Password V2\"=" + secret + "\r\n"
	r, err = parseSecureCRT([]byte(text), "node.ini")
	if err != nil || len(r.Entries) != 1 {
		t.Fatalf("entries=%d error=%v", len(r.Entries), err)
	}
	e = r.Entries[0]
	if len(e.Password) != 0 || len(e.Issues) != 3 || !hasIssue(e.Issues, "encrypted-secret", "Password V2") || !hasIssue(e.Issues, "unsupported-field", "Firewall Name") || !hasIssue(e.Issues, "unsupported-field", "Port Forward Table V2") {
		t.Fatalf("wrong issues %#v", e.Issues)
	}
	for _, issue := range e.Issues {
		if strings.Contains(issue.Name+issue.Field, secret) {
			t.Fatal("secret leaked into a diagnostic")
		}
	}
}

func TestSecureCRTKeysAndPorts(t *testing.T) {
	cases := []struct {
		replace, with, key, issue string
		port                      int
	}{
		{"00000899", "zz", `C:\Keys\id_ed25519`, "", -1},
		{"00000899", "00010000", `C:\Keys\id_ed25519`, "", -1},
		{"D:\"[SSH2] Port\"=00000899\r\n", "", `C:\Keys\id_ed25519`, "", 22},
		{"\"Use Global Public Key\"=00000000", "\"Use Global Public Key\"=00000001", "", "", 2201},
		{`C:\Keys\id_ed25519.pub::rawkey`, `${VDS_CONFIG_PATH}\Keys\id`, "", "Identity Filename V2", 2201},
		{`C:\Keys\id_ed25519.pub::rawkey`, `capi::rawkey::my`, "", "Identity Filename V2", 2201},
		{"Identity Filename V2\"=C:\\Keys\\id_ed25519.pub::rawkey", "Identity Filename\"=~/.ssh/id_rsa", "~/.ssh/id_rsa", "", 2201},
	}
	for i, tc := range cases {
		r, err := Read(SecureCRT, []string{writeCRT(t, t.TempDir(), "node.ini", strings.Replace(crtSession, tc.replace, tc.with, 1))}, Options{})
		if err != nil || len(r.Entries) != 1 {
			t.Fatalf("case %d: %v", i, err)
		}
		e := r.Entries[0]
		if e.Port != tc.port || e.KeyPath != tc.key || tc.issue != "" && !hasIssue(e.Issues, "unsupported-field", tc.issue) {
			t.Fatalf("case %d: %#v", i, e)
		}
	}
}

func TestSecureCRTOtherFiles(t *testing.T) {
	r, err := parseSecureCRT([]byte(strings.Replace(crtSession, "=SSH2", "=Telnet", 1)), "router.ini")
	if err != nil || len(r.Entries) != 0 || len(r.Issues) != 1 || r.Issues[0].Code != "unsupported-protocol" {
		t.Fatalf("protocol: %#v %v", r, err)
	}
	for _, tc := range []struct{ name, text string }{
		{"__FolderData__.ini", "Z:\"Folder List\"=00000001\r\n team\r\nD:\"Is Expanded\"=00000001\r\n"},
		{"Default.ini", strings.Replace(crtSession, "=example.org", "=", 1)},
		{"node.ini", strings.Replace(crtSession, "\"Is Session\"=00000001", "\"Is Session\"=00000000", 1)},
		{"Global.ini", "S:\"Config Path\"=C:\\Config\r\nD:\"Auto Save\"=00000001\r\n"},
	} {
		if r, err := parseSecureCRT([]byte(tc.text), tc.name); err != nil || len(r.Entries) != 0 || len(r.Issues) != 0 {
			t.Fatalf("%s was not skipped: %#v %v", tc.name, r, err)
		}
	}
	for _, bad := range []string{"garbage", "[Sessions\\node]\nHostName=example.org", ""} {
		if _, err := parseSecureCRT([]byte(bad), "node.ini"); !errors.Is(err, ErrFormat) {
			t.Fatalf("accepted malformed %q", bad)
		}
	}
}

func TestSecureCRTSessionsDirectory(t *testing.T) {
	dir := t.TempDir()
	writeCRT(t, dir, "Default.ini", strings.Replace(crtSession, "=example.org", "=", 1))
	writeCRT(t, dir, "__FolderData__.ini", "Z:\"Folder List\"=00000001\r\n team\r\n")
	writeCRT(t, dir, "team/__FolderData__.ini", "Z:\"Session List\"=00000001\r\n web\r\n")
	writeCRT(t, dir, "team/prod/web.ini", crtSession)
	writeCRT(t, dir, "team/notes.txt", "garbage")
	r, err := Read(SecureCRT, []string{dir}, Options{})
	if err != nil || len(r.Entries) != 1 || len(r.Issues) != 0 {
		t.Fatalf("entries=%d issues=%v error=%v", len(r.Entries), r.Issues, err)
	}
	if e := r.Entries[0]; e.Name != "web" || e.Group != "team/prod" || e.Address != "example.org" {
		t.Fatalf("wrong session %#v", e)
	}
	empty := t.TempDir()
	writeCRT(t, empty, "__FolderData__.ini", "Z:\"Folder List\"=00000000\r\n")
	if _, err := Read(SecureCRT, []string{empty}, Options{}); err != ErrNoEntries {
		t.Fatalf("folder without sessions: %v", err)
	}
}

func writeCRT(t *testing.T, dir, name, text string) string {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
