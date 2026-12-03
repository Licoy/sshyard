package migration

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestMigrationReadLimits(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "nested")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(nested, "hosts.json")
	data := []byte(`{"hosts":[{"hostname":"host.example","port":0}]}`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(nested, filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	r, err := Read(Netcatty, []string{dir, path}, Options{})
	if err != nil || len(r.Entries) != 1 || r.Entries[0].Group != "nested" || !hasIssue(r.Entries[0].Issues, "invalid-entry", "port") {
		t.Fatal("bounded directory import failed")
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if r, err = Read(Netcatty, []string{dir}, Options{}); err != ErrFormat || len(r.Entries) != 0 {
		t.Fatal("partial import returned after damaged file")
	}
	big := filepath.Join(t.TempDir(), "big.json")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxBytes + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := Read(Netcatty, []string{big}, Options{}); err != ErrTooLarge {
		t.Fatal("size bound missed")
	}
	many := t.TempDir()
	for i := 0; i <= MaxFiles; i++ {
		if err := os.WriteFile(filepath.Join(many, strconv.Itoa(i)+".json"), []byte(`{"hosts":[]}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Read(Netcatty, []string{many}, Options{}); err != ErrTooLarge {
		t.Fatal("file count bound missed")
	}
}
func TestMigrationValidation(t *testing.T) {
	for _, address := range []string{"bad\x00host", "bad\nhost", " user@host", "bad\thost", "bad host", "host:invalid"} {
		e := Entry{Address: address}
		validateEntry(&e)
		if !hasIssue(e.Issues, "invalid-entry", "address") {
			t.Fatal("invalid address accepted")
		}
	}
	e := Entry{Address: " host\t", User: "bad\x01user", Name: "name\uFFFD"}
	validateEntry(&e)
	if e.Address != "host" || hasIssue(e.Issues, "invalid-entry", "address") || !hasIssue(e.Issues, "invalid-entry", "user") || !hasIssue(e.Issues, "unreadable-text", "name") {
		t.Fatalf("fields not checked: %#v", e)
	}
	e = Entry{Address: "fe80::1%en0"}
	validateEntry(&e)
	if len(e.Issues) != 0 || e.Port != 22 {
		t.Fatal("IPv6 zone rejected")
	}
	r := Result{Entries: []Entry{{ID: "a", Address: "a", Jumps: []Hop{{Ref: "b"}}}, {ID: "b", Address: "b", Jumps: []Hop{{Ref: "a"}}}, {ID: "c", Address: "c", Jumps: []Hop{{Ref: "missing"}}}}}
	resolveReferences(&r)
	if !hasIssue(r.Entries[0].Issues, "invalid-entry", "jump") || !hasIssue(r.Entries[2].Issues, "missing-reference", "jump") {
		t.Fatal("reference validation failed")
	}
	if strings.Join(func() []string {
		var s []string
		for _, v := range Sources() {
			s = append(s, string(v))
		}
		return s
	}(), ",") != "Xshell,SecureCRT,MobaXterm,PuTTY,WindTerm,Electerm,Tabby,Netcatty,ServerBox,Remmina,mRemoteNG,WinSCP" {
		t.Fatal("source ordering changed")
	}
}

func TestServerBoxReadSingleFile(t *testing.T) {
	dir := t.TempDir()
	const data = `{"spis":{"host":{"ssh":{"ip":"example.test"}}}}`
	one := writeServerBoxMetadata(t, filepath.Join(dir, "backup.json"), data)
	two := writeServerBoxMetadata(t, filepath.Join(dir, "renamed.txt"), data)
	want, err := Read(ServerBox, []string{one}, Options{})
	if err != nil || len(want.Entries) != 1 || want.Entries[0].Address != "example.test" || want.Entries[0].Port != 22 {
		t.Fatal("regular backup file did not reach host validation")
	}
	if got, err := Read(ServerBox, []string{two}, Options{}); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("reading the same backup after a rename changed the result")
	}
	bom := writeServerBoxMetadata(t, filepath.Join(dir, "bom.json"), "\uFEFF"+data)
	if got, err := Read(ServerBox, []string{bom}, Options{}); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("UTF-8 BOM changed the result")
	}
	linked := filepath.Join(dir, "linked.json")
	if err := os.Symlink(one, linked); err != nil {
		t.Fatal(err)
	}
	oversize := writeServerBoxMetadata(t, filepath.Join(dir, "oversize.json"), data)
	if err := os.Truncate(oversize, MaxBytes+1); err != nil {
		t.Fatal(err)
	}
	malformed := writeServerBoxMetadata(t, filepath.Join(dir, "malformed.json"), `{"spis":`)
	for _, tc := range []struct {
		name  string
		paths []string
		want  error
	}{
		{"no-selection", nil, ErrRead},
		{"multiple-selections", []string{one, two}, ErrRead},
		{"repeated-selection", []string{one, one}, ErrRead},
		{"directory", []string{dir}, ErrRead},
		{"symlink", []string{linked}, ErrRead},
		{"missing-file", []string{filepath.Join(dir, "missing.json")}, ErrRead},
		{"file-limit", []string{oversize}, ErrTooLarge},
		{"malformed-backup", []string{malformed}, ErrFormat},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Read(ServerBox, tc.paths, Options{})
			requireEmptyServerBoxResult(t, got, err, tc.want)
		})
	}
	t.Run("device", func(t *testing.T) {
		if info, err := os.Lstat(os.DevNull); err != nil || info.Mode().IsRegular() {
			t.Skip("null device is not represented as a special file")
		}
		got, err := Read(ServerBox, []string{os.DevNull}, Options{})
		requireEmptyServerBoxResult(t, got, err, ErrRead)
	})
	t.Run("encrypted-handoff", testServerBoxEncryptedHandoff)
}

func testServerBoxEncryptedHandoff(t *testing.T) {
	const data = `{"spis":{"host":{"name":"Example","ssh":{"ip":"example.test","user":"ops","port":2222}}}}`
	path := filepath.Join(t.TempDir(), "backup.age")
	encrypted := serverBoxTestAge(t, []byte(data), serverBoxTestScrypt(t))
	if err := os.WriteFile(path, encrypted, 0600); err != nil {
		t.Fatal(err)
	}
	paths := []string{path}
	got, err := Read(ServerBox, paths, Options{})
	requireEmptyServerBoxResult(t, got, err, ErrNeedPassword)
	got, err = Read(ServerBox, paths, Options{Password: "wrong password"})
	requireEmptyServerBoxResult(t, got, err, ErrWrongPassword)
	got, err = Read(ServerBox, paths, Options{Password: serverBoxTestPassword})
	want := Result{Entries: []Entry{{ID: "host", Name: "Example", Address: "example.test", User: "ops", Port: 2222}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("decrypted backup did not yield the expected host metadata")
	}
}

func writeServerBoxMetadata(t *testing.T, path, data string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func requireEmptyServerBoxResult(t *testing.T, got Result, err, want error) {
	t.Helper()
	if !errors.Is(err, want) || !reflect.DeepEqual(got, Result{}) {
		t.Fatalf("expected an empty result and %v (error category matched: %t)", want, errors.Is(err, want))
	}
}

func TestServerBoxJumpCandidates(t *testing.T) {
	const data = `{"spis":{
		"preferred":{"ssh":{"ip":" bastion.example ","user":" ops ","port":2222}},
		"alternate":{"ssh":{"ip":"alternate.example"}},
		"ordered":{"ssh":{"ip":"example.test","jumpIds":["preferred","preferred","alternate"],"jumpId":"alternate"}},
		"only-duplicates":{"ssh":{"ip":"example.test","jumpIds":["preferred","preferred"]}},
		"legacy":{"ip":"example.test","jumpIds":[],"jumpId":"alternate"},
		"missing":{"ssh":{"ip":"example.test","jumpIds":["gone","alternate"],"jumpId":"preferred"}},
		"cycle-a":{"ssh":{"ip":"example.test","jumpIds":["cycle-b"]}},
		"cycle-b":{"ssh":{"ip":"example.test","jumpId":"cycle-a"}},
		"cycle-child":{"ssh":{"ip":"example.test","jumpId":"cycle-a"}}
	}}`
	path := writeServerBoxMetadata(t, filepath.Join(t.TempDir(), "backup.json"), data)
	got, err := Read(ServerBox, []string{path}, Options{})
	if err != nil || len(got.Entries) != 9 {
		t.Fatal("jump fixture did not reach the common resolver")
	}
	entries := serverBoxEntriesByID(got.Entries)
	ordered := entries["ordered"]
	if len(ordered.Jumps) != 1 || ordered.Jumps[0].Ref != "preferred" || ordered.Jumps[0].Address != "bastion.example" ||
		ordered.Jumps[0].User != "ops" || ordered.Jumps[0].Port != 2222 || !hasIssue(ordered.Issues, "unsupported-field", "jumpIds") {
		t.Fatal("the first jump candidate was not the only resolved hop")
	}
	onlyDuplicates := entries["only-duplicates"]
	if len(onlyDuplicates.Jumps) != 1 || onlyDuplicates.Jumps[0].Ref != "preferred" || hasIssue(onlyDuplicates.Issues, "unsupported-field", "jumpIds") {
		t.Fatal("repeated jump candidate changed the resulting hop or diagnostic")
	}
	legacy := entries["legacy"]
	if len(legacy.Jumps) != 1 || legacy.Jumps[0].Ref != "alternate" || legacy.Jumps[0].Address != "alternate.example" {
		t.Fatal("empty candidate list did not use the legacy jump reference")
	}
	missing := entries["missing"]
	if len(missing.Jumps) != 1 || missing.Jumps[0].Ref != "gone" || missing.Jumps[0].Address != "" || !hasIssue(missing.Issues, "missing-reference", "jump") {
		t.Fatal("the unresolved first jump candidate did not retain its missing-reference diagnostic")
	}
	for _, id := range []string{"cycle-a", "cycle-b", "cycle-child"} {
		if !hasIssue(entries[id].Issues, "invalid-entry", "jump") {
			t.Fatalf("host %s lacked a diagnostic for a jump cycle", id)
		}
	}
}

func TestMigrationReadSelections(t *testing.T) {
	dir := t.TempDir()
	one := filepath.Join(dir, "one.json")
	two := filepath.Join(dir, "two.json")
	for _, path := range []string{one, two} {
		if err := os.WriteFile(path, []byte(`{"hosts":[{"id":"same","hostname":"example.test"}]}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := Read(Netcatty, []string{one, two}, Options{})
	if err != nil || len(r.Entries) != 2 || !hasIssue(r.Entries[0].Issues, "duplicate-id", "id") || !hasIssue(r.Entries[1].Issues, "duplicate-id", "id") {
		t.Fatal("multi-file duplicates missed")
	}
	if _, err := Read(Netcatty, []string{filepath.Join(dir, "missing.json")}, Options{}); err != ErrRead {
		t.Fatal("read error hidden")
	}
	if _, err := Read(Netcatty, []string{t.TempDir()}, Options{}); err != ErrNoEntries {
		t.Fatal("empty source accepted")
	}
	linked := filepath.Join(dir, "linked.json")
	if err := os.Symlink(one, linked); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(Netcatty, []string{linked}, Options{}); err != ErrRead {
		t.Fatal("selected symlink followed")
	}
	var data bytes.Buffer
	data.WriteString(`{"hosts":[`)
	for i := 0; i <= MaxEntries; i++ {
		if i > 0 {
			data.WriteByte(',')
		}
		data.WriteString(`{"hostname":"example.test"}`)
	}
	data.WriteString(`]}`)
	if err := os.WriteFile(one, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(Netcatty, []string{one}, Options{}); err != ErrTooLarge {
		t.Fatal("entry bound missed")
	}
}

func TestMigrationPuTTYDirectoryNames(t *testing.T) {
	dir := t.TempDir()
	names := []string{"prod.example.com", "my node", "my%20encoded%20node"}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("HostName=example.test\nProtocol=ssh\nUserName=alice\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := Read(PuTTY, []string{dir}, Options{})
	if err != nil || len(r.Entries) != len(names) {
		t.Fatal("PuTTY session filename filtered out")
	}
	found := map[string]bool{}
	for _, e := range r.Entries {
		found[e.Name] = true
	}
	if !found["prod.example.com"] || !found["my node"] || !found["my encoded node"] {
		t.Fatal("PuTTY session name decoded incorrectly")
	}
}

func TestMigrationHopNormalization(t *testing.T) {
	r := Result{Entries: []Entry{{Address: "target", Jumps: []Hop{{Address: "[2001:db8::1]"}}}}}
	resolveReferences(&r)
	h := r.Entries[0].Jumps[0]
	if h.Port != 22 || h.Address != "2001:db8::1" {
		t.Fatal("direct hop not normalized")
	}
}

func TestMigrationReadIssueLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "user.sessions")
	var data bytes.Buffer
	data.WriteByte('[')
	for i := 0; i <= MaxIssues; i++ {
		if i > 0 {
			data.WriteByte(',')
		}
		data.WriteString(`{"session.target":"example.test","session.protocol":"TELNET"}`)
	}
	data.WriteByte(']')
	if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if r, err := Read(WindTerm, []string{path}, Options{}); err != ErrTooLarge || len(r.Entries) != 0 || len(r.Issues) != 0 {
		t.Fatal("non-SSH diagnostic count exceeded bounded preview")
	}
}
