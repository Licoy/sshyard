package migration

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestServerBoxBackupModels(t *testing.T) {
	t.Run("object-tables", testServerBoxObjectTables)
	t.Run("legacy-arrays", testServerBoxLegacyArrays)
	t.Run("malformed", testServerBoxMalformed)
	t.Run("limits", testServerBoxLimits)
	t.Run("object-table-limits", testServerBoxObjectTableLimits)
}

func testServerBoxObjectTables(t *testing.T) {
	const data = `{
		"version":1,
		"spis":{
			"z":{"id":"z","name":"Flat","ip":"legacy.example","user":"admin","port":2200},
			"no-ssh":{"name":"No SSH","ip":"stale.example","ssh":null},
			"monitor":{"name":"Monitor","monitorHttp":{"url":"https://monitor.example"}},
			"local":{"name":"Local","local":true,"ssh":{"ip":"local.example"}},
			"disabled":{"name":"Disabled","sshEnabled":false,"ssh":{"ip":"disabled.example"}},
			"tombstone":null,
			"_lastModTime":42,
			"__lkpt_internal":false,
			"_sbi_internal":17,
			"lastUpdateTs":42,
			"sb_lastUpdateTs":42,
			"_host":{"ssh":{"ip":"underscore.example"}},
			"a":{"name":"  App  ","ip":"unused.example","tags":[" ","  prod  ","extra"],
				"ssh":{"ip":"  2001:db8::001  ","port":2222,"user":"  ops  ","allowLegacyAlgorithms":true,"unrelated":"UNUSED-SERVERBOX-VALUE"},
				"monitorHttp":{"url":"https://monitor.example"}}
		},
		"keys":{"_lastModTime":42,"__lkpt_internal":false,"_sbi_internal":17,"deleted":null},
		"stores":"UNUSED-SERVERBOX-VALUE",
		"unrelated":{"key":"UNUSED-SERVERBOX-VALUE"}
	}`
	path := writeServerBoxMetadata(t, filepath.Join(t.TempDir(), "backup.json"), data)
	got, err := Read(ServerBox, []string{path}, Options{})
	if err != nil || len(got.Entries) != 3 {
		t.Fatalf("object table did not yield three SSH entries (count: %d)", len(got.Entries))
	}
	if got.Entries[0].ID != "_host" || got.Entries[1].ID != "a" || got.Entries[2].ID != "z" {
		t.Fatal("object records lost their sorted source IDs")
	}
	app, flat := got.Entries[1], got.Entries[2]
	if app.Name != "App" || app.Address != "2001:db8::1" || app.User != "ops" || app.Port != 2222 || app.Group != "prod" {
		t.Fatal("nested SSH metadata, normalization, or first usable tag was lost")
	}
	if flat.Name != "Flat" || flat.Address != "legacy.example" || flat.User != "admin" || flat.Port != 2200 || got.Entries[0].User != "root" {
		t.Fatal("legacy flat SSH fields or upstream default user were lost")
	}
	if !app.LegacyAlgorithms || flat.LegacyAlgorithms {
		t.Fatal("allowLegacyAlgorithms was not mapped")
	}
	if !hasIssue(app.Issues, "unsupported-field", "tags") || !hasIssue(app.Issues, "unsupported-field", "monitorHttp") {
		t.Fatal("additional tag or monitor configuration lacked a diagnostic")
	}
	if !slices.Contains(got.Issues, Issue{Code: "unsupported-protocol", Name: "Monitor", Field: "type"}) {
		t.Fatal("monitor-only record lacked a protocol diagnostic")
	}
	serialized, err := json.Marshal(got)
	if err != nil || bytes.Contains(serialized, []byte("UNUSED-SERVERBOX-VALUE")) || bytes.Contains(serialized, []byte(`"unrelated"`)) {
		t.Fatal("unrelated field or store content reached the preview")
	}
}

func testServerBoxLegacyArrays(t *testing.T) {
	const data = `{"version":2,"spis":[
		{"id":"z","name":"Z","ip":"z.example","port":2200,"user":"ops","tags":["lab"]},
		{"name":"Same","ip":"first.example"},
		{"id":"a","name":"A","ssh":{"ip":"a.example"}},
		{"name":"Same","ip":"second.example"}]}`
	got, err := parseServerBox([]byte(data), "")
	if err != nil || len(got.Entries) != 4 {
		t.Fatal("legacy array with omitted key table did not yield four SSH entries")
	}
	if got.Entries[0].ID != "z" || got.Entries[2].ID != "a" ||
		got.Entries[1].ID != "" || got.Entries[1].Address != "first.example" ||
		got.Entries[3].ID != "" || got.Entries[3].Address != "second.example" {
		t.Fatal("legacy array order or identity was changed")
	}
	if e := got.Entries[0]; e.Name != "Z" || e.Address != "z.example" || e.Port != 2200 || e.User != "ops" || e.Group != "lab" {
		t.Fatal("legacy array SSH metadata was lost")
	}
}

func testServerBoxMalformed(t *testing.T) {
	for _, tc := range []struct{ name, data string }{
		{"missing-spis", `{"keys":[]}`},
		{"null-spis", `{"spis":null}`},
		{"non-object-root", `[{"spis":{}}]`},
		{"invalid-host-in-table", `{"spis":{"a":{"ip":"example.test"},"bad":true}}`},
		{"invalid-host-in-array", `{"spis":[{"ip":"example.test"},null]}`},
		{"invalid-ssh", `{"spis":[{"ip":"example.test","ssh":true}]}`},
		{"invalid-address-field", `{"spis":[{"ssh":{"ip":{}}}]}`},
		{"null-keys", `{"spis":[{"ip":"example.test"}],"keys":null}`},
		{"non-table-keys", `{"spis":[{"ip":"example.test"}],"keys":"unused"}`},
		{"invalid-key-in-table", `{"spis":[{"ip":"example.test"}],"keys":{"bad":true}}`},
		{"invalid-key-in-array", `{"spis":[{"ip":"example.test"}],"keys":[null]}`},
		{"duplicate-root-member", `{"spis":{"one":{"ip":"example.test"}},"spis":[]}`},
		{"duplicate-host-member", `{"spis":{"a":{"ip":"one.example"},"a":{"ip":"two.example"}}}`},
		{"outer-host-id-conflict", `{"spis":{"outer":{"id":"inner","ip":"example.test"}}}`},
		{"duplicate-legacy-host-id", `{"spis":[{"id":"one","ip":"one.example"},{"id":"one","ip":"two.example"}]}`},
		{"trailing-value", `{"spis":[{"ip":"example.test"}]} {}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseServerBox([]byte(tc.data), "")
			requireEmptyServerBoxResult(t, got, err, ErrFormat)
		})
	}
}

func testServerBoxLimits(t *testing.T) {
	const host = `{"ip":"valid.example"}`
	var keys strings.Builder
	for i := 0; i <= MaxEntries; i++ {
		if i != 0 {
			keys.WriteByte(',')
		}
		keys.WriteString(`{"id":"` + strconv.Itoa(i) + `"}`)
	}
	const twoIssues = `{"tags":["one","two"],"ssh":{"ip":"valid.example","proxyCommand":"unused"}}`
	for _, tc := range []struct{ name, data string }{
		{"host-records", `{"spis":[` + strings.Repeat(host+",", MaxEntries) + host + `]}`},
		{"key-records", `{"spis":[` + host + `],"keys":[` + keys.String() + `]}`},
		{"key-candidates", `{"spis":[` + host + `,{"ip":"example.test","keyIds":[` + strings.Repeat(`"key",`, MaxEntries) + `"key"]}]}`},
		{"jump-candidates", `{"spis":[` + host + `,{"ip":"example.test","jumpIds":[` + strings.Repeat(`"jump",`, MaxEntries) + `"jump"]}]}`},
		{"identity-candidates", `{"spis":[` + host + `,{"ip":"example.test","identityFiles":[` + strings.Repeat(`"id",`, MaxEntries) + `"id"]}]}`},
		{"diagnostics", `{"spis":[` + strings.Repeat(twoIssues+",", MaxIssues/2) + twoIssues + `]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseServerBox([]byte(tc.data), "")
			requireEmptyServerBoxResult(t, got, err, ErrTooLarge)
		})
	}
	t.Run("validation-diagnostics", func(t *testing.T) {
		const row = `{"name":"bad\tname","ip":"bad host","user":"bad\tuser","port":70000}`
		data := `{"spis":[` + strings.Repeat(row+",", MaxIssues/4) + row + `]}`
		path := writeServerBoxMetadata(t, filepath.Join(t.TempDir(), "backup.json"), data)
		got, err := Read(ServerBox, []string{path}, Options{})
		requireEmptyServerBoxResult(t, got, err, ErrTooLarge)
	})
}

func testServerBoxObjectTableLimits(t *testing.T) {
	const memberLimit = MaxEntries + 32
	const host = `"host":{"ssh":{"ip":"valid.example"}}`
	for _, table := range []struct{ name, prefix, suffix string }{
		{"spis", `{"spis":{` + host, `}}`},
		{"keys", `{"spis":{` + host + `},"keys":{"key":{}`, `}}`},
	} {
		for _, skipped := range []struct{ name, prefix, value string }{
			{"metadata", "__lkpt_item_", "true"},
			{"tombstones", "deleted-", "null"},
		} {
			t.Run(table.name+"/"+skipped.name, func(t *testing.T) {
				var data strings.Builder
				data.WriteString(table.prefix)
				for i := 1; i < memberLimit; i++ {
					data.WriteString(`,"` + skipped.prefix + strconv.Itoa(i) + `":` + skipped.value)
				}
				got, err := parseServerBox([]byte(data.String()+table.suffix), "")
				if err != nil || len(got.Entries) != 1 || got.Entries[0].ID != "host" || got.Entries[0].Address != "valid.example" || migrationIssueCount(got) != 0 {
					t.Fatal("object table at the member limit did not yield the valid host")
				}
				data.WriteString(`,"` + skipped.prefix + `overflow":` + skipped.value)
				got, err = parseServerBox([]byte(data.String()+table.suffix), "")
				requireEmptyServerBoxResult(t, got, err, ErrTooLarge)
			})
		}
	}
}

func TestServerBoxCredentialReferences(t *testing.T) {
	t.Run("reference-selection", testServerBoxReferenceSelection)
	t.Run("paths-and-password", testServerBoxPathsAndPassword)
	t.Run("malformed-secret-fields", testServerBoxMalformedSecrets)
}

func testServerBoxReferenceSelection(t *testing.T) {
	const data = `{
		"keys":{
			"primary":{"name":"shared","private_key":" \r\nSBOX-PRIMARY-PEM\r\n ","passphrase":"SBOX-PER-KEY-PASSPHRASE"},
			"secondary":{"name":"shared","private_key":"SBOX-SECONDARY-PEM"},
			"shadow":{"name":"primary","private_key":"SBOX-SHADOW-PEM"},
			"stable":{"name":"legacy-name","private_key":"SBOX-STABLE-PEM"},
			"alias-only":{"name":"Alias only","key":"SBOX-IGNORED-KEY"}
		},
		"stores":{"keyPassphrase":{"hash":"SBOX-STORE-PASSPHRASE"}},
		"spis":{
			"selected":{"ssh":{"ip":"example.test","keyIds":["primary","primary","secondary"],"pwd":"SBOX-LOWER-PRIORITY-PASSWORD",
				"identityFiles":["./exported"],"proxyCommand":"SBOX-PROXY-COMMAND"}},
			"same":{"ssh":{"ip":"example.test","keyIds":["stable","stable"],"pubKeyId":"legacy-name","keyId":"stable"}},
			"unique-name":{"ssh":{"ip":"example.test","pubKeyId":"legacy-name"}},
			"legacy-official":{"ssh":{"ip":"example.test","pubKeyId":"secondary"}},
			"legacy-alias":{"ssh":{"ip":"example.test","keyId":"primary"}},
			"ambiguous":{"ssh":{"ip":"example.test","keyIds":["shared"]}},
			"missing":{"ssh":{"ip":"example.test","keyIds":["gone","secondary"],"pubKeyId":"secondary","pwd":"SBOX-LOWER-PRIORITY-PASSWORD"}},
			"missing-only":{"ssh":{"ip":"example.test","keyIds":["gone"]}},
			"conflict-list":{"ssh":{"ip":"example.test","keyIds":["primary"],"pubKeyId":"secondary","keyId":"primary","pwd":"SBOX-LOWER-PRIORITY-PASSWORD"}},
			"conflict-singles":{"ssh":{"ip":"example.test","pubKeyId":"primary","keyId":"secondary"}},
			"unverified-key-field":{"ssh":{"ip":"example.test","keyIds":["alias-only"]}}
		}
	}`
	got, err := parseServerBox([]byte(data), "")
	if err != nil || len(got.Entries) != 11 {
		t.Fatalf("credential fixture yielded %d hosts, want 11", len(got.Entries))
	}
	entries := serverBoxEntriesByID(got.Entries)
	for _, tc := range []struct{ host, id, name, pem string }{
		{"selected", "primary", "shared", " \r\nSBOX-PRIMARY-PEM\r\n "},
		{"legacy-alias", "primary", "shared", " \r\nSBOX-PRIMARY-PEM\r\n "},
		{"legacy-official", "secondary", "shared", "SBOX-SECONDARY-PEM"},
		{"unique-name", "stable", "legacy-name", "SBOX-STABLE-PEM"},
		{"same", "stable", "legacy-name", "SBOX-STABLE-PEM"},
	} {
		e := entries[tc.host]
		if e.ManagedKeyID != tc.id || e.KeyName != tc.name || string(e.PrivateKey) != tc.pem ||
			len(e.Passphrase) != 0 || len(e.Password) != 0 || e.KeyPath != "" || hasIssue(e.Issues, "missing-credential", "keyIds") {
			t.Fatalf("host %s resolved the wrong credential or retained an extra authentication field", tc.host)
		}
	}
	for _, id := range []string{"ambiguous", "missing", "missing-only", "conflict-list", "conflict-singles", "unverified-key-field"} {
		e := entries[id]
		if e.Address != "example.test" || e.ManagedKeyID != "" || len(e.PrivateKey) != 0 || len(e.Password) != 0 ||
			!hasIssue(e.Issues, "missing-credential", "keyIds") || hasIssue(e.Issues, "missing-reference", "keyIds") {
			t.Fatalf("host %s did not retain only metadata with a missing credential diagnostic", id)
		}
	}
	selected, legacy := entries["selected"], entries["legacy-alias"]
	if &selected.PrivateKey[0] != &legacy.PrivateKey[0] {
		t.Fatal("rows referencing the same source key did not share its byte slice")
	}
	for _, field := range []string{"keyIds", "identityFiles", "pwd", "proxyCommand"} {
		if !hasIssue(selected.Issues, "unsupported-field", field) {
			t.Fatalf("ignored authentication setting %s lacked a diagnostic", field)
		}
	}
	if hasIssue(entries["same"].Issues, "unsupported-field", "keyIds") {
		t.Fatal("repeated key candidate introduced an extra-candidate diagnostic")
	}
	assertServerBoxSecretsExcluded(t, got)
}

func testServerBoxPathsAndPassword(t *testing.T) {
	const data = `{"spis":[
		{"id":"paths","ip":"example.test","identityFiles":["../export/id","../export/alternate"],"keyPath":"./legacy"},
		{"id":"legacy-path","ip":"example.test","keyPath":"~/.ssh/id_export"},
		{"id":"password","ip":"example.test","pwd":" SBOX-PASSWORD \t"},
		{"id":"legacy-key","ip":"example.test","pubKeyId":"old-name"}
	],"keys":[{"id":"old-id","name":"old-name","private_key":"SBOX-V1-PEM"}]}`
	const backupPassword = "SBOX-DECRYPT-PASSWORD"
	got, err := parseServerBox([]byte(data), backupPassword)
	if err != nil || len(got.Entries) != 4 {
		t.Fatal("legacy credentials and paths fixture did not yield four hosts")
	}
	for i, want := range []string{"../export/id", "~/.ssh/id_export"} {
		e := got.Entries[i]
		if e.KeyPathHint != want || e.KeyPath != "" || len(e.PrivateKey) != 0 || len(e.Password) != 0 || e.ManagedKeyID != "" {
			t.Fatalf("host %d did not keep the original path as display metadata", i)
		}
	}
	if !hasIssue(got.Entries[0].Issues, "unsupported-field", "identityFiles") {
		t.Fatal("multiple path candidates lacked a diagnostic")
	}
	if string(got.Entries[2].Password) != " SBOX-PASSWORD \t" || len(got.Entries[2].Passphrase) != 0 {
		t.Fatal("host password bytes changed or became a key passphrase")
	}
	if e := got.Entries[3]; e.ManagedKeyID != "old-id" || e.KeyName != "old-name" || string(e.PrivateKey) != "SBOX-V1-PEM" || len(e.Passphrase) != 0 {
		t.Fatal("legacy key array did not resolve by unique name")
	}

	// Exercise the shared serialization tags even though ServerBox leaves passphrases empty.
	got.Entries[3].Passphrase = []byte("SBOX-SERIALIZATION-PASSPHRASE")
	assertServerBoxSecretsExcluded(t, got)
	assertServerBoxSecretsExcluded(t, Options{Password: backupPassword})
}

func assertServerBoxSecretsExcluded(t *testing.T, value any) {
	t.Helper()
	for _, marshal := range []func(any) ([]byte, error){json.Marshal, yaml.Marshal} {
		data, err := marshal(value)
		if err != nil || bytes.Contains(data, []byte("SBOX-")) {
			t.Fatal("serialization failed or exposed transient material")
		}
		lower := bytes.ToLower(data)
		for _, field := range []string{"password", "privatekey", "passphrase"} {
			if bytes.Contains(lower, []byte(field+":")) || bytes.Contains(lower, []byte(`"`+field+`":`)) {
				t.Fatalf("serialization included credential field %s", field)
			}
		}
	}
}

func testServerBoxMalformedSecrets(t *testing.T) {
	for _, tc := range []struct{ name, data string }{
		{"duplicate-ssh-member", `{"spis":[{"ip":"example.test","pwd":"SBOX-PASSWORD","pwd":"SBOX-SECOND-PASSWORD"}]}`},
		{"duplicate-key-member", `{"spis":[{"ip":"example.test"}],"keys":{"k":{"private_key":"SBOX-PEM"},"k":{"private_key":"SBOX-SECOND-PEM"}}}`},
		{"duplicate-private-key-field", `{"spis":[{"ip":"example.test"}],"keys":{"k":{"private_key":"SBOX-PEM","private_key":"SBOX-SECOND-PEM"}}}`},
		{"outer-key-id-conflict", `{"spis":[{"ip":"example.test"}],"keys":{"outer":{"id":"inner","private_key":"SBOX-PEM"}}}`},
		{"duplicate-legacy-key-id", `{"spis":[{"ip":"example.test"}],"keys":[{"id":"k","private_key":"SBOX-PEM"},{"id":"k","private_key":"SBOX-SECOND-PEM"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseServerBox([]byte(tc.data), "SBOX-DECRYPT-PASSWORD")
			requireEmptyServerBoxResult(t, got, err, ErrFormat)
			if strings.Contains(err.Error(), "SBOX-") {
				t.Fatal("format error exposed credential material")
			}
		})
	}
}

func serverBoxEntriesByID(entries []Entry) map[string]Entry {
	byID := make(map[string]Entry, len(entries))
	for _, e := range entries {
		byID[e.ID] = e
	}
	return byID
}
