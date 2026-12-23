package policy

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRedactJSONStaysValid(t *testing.T) {
	for command, want := range map[string]string{
		"mysql -uroot -pAbc123":                  "mysql -uroot -p[REDACTED]",
		"export DB_PASSWORD=Abc123":              "export DB_PASSWORD=[REDACTED]",
		"redis-cli --password Abc123":            "redis-cli --password [REDACTED]",
		`DB_PASSWORD="Abc123"`:                   `DB_PASSWORD="[REDACTED]"`,
		"password: Abc123\nport: 1":              "password: [REDACTED]\nport: 1",
		"grep TOKEN=":                            "grep TOKEN=",
		"curl -H 'Authorization: Bearer Abc123'": "curl -H 'Authorization: Bearer [REDACTED]'",
	} {
		b, err := json.Marshal(map[string]any{"command": command, "reason": "a, b", "timeout": 30})
		if err != nil {
			t.Fatal(err)
		}
		got := RedactJSON(string(b))
		var m map[string]any
		if err := json.Unmarshal([]byte(got), &m); err != nil {
			t.Errorf("%q became %q: %v", b, got, err)
			continue
		}
		if m["command"] != want || m["reason"] != "a, b" || m["timeout"] != 30.0 || strings.Contains(got, "Abc123") {
			t.Errorf("%q became %q, want command %q", b, got, want)
		}
	}
}

func TestRedactJSON(t *testing.T) {
	for in, want := range map[string]string{
		// Nothing to mask: byte for byte the same.
		`{ "path" : "/a<b>", "lines": 10000000000000000001 }`: `{ "path" : "/a<b>", "lines": 10000000000000000001 }`,
		`{"n":10000000000000000001,"password":"a b"}`:         `{"n":10000000000000000001,"password":"[REDACTED]"}`,
		`{"api_key":12345,"token":null}`:                      `{"api_key":"[REDACTED]","token":null}`,
		`{"a":[{"c":"x && PASSWORD=abc"}]}`:                   `{"a":[{"c":"x && PASSWORD=[REDACTED]"}]}`,
		`not json PASSWORD=abc`:                               `not json PASSWORD=[REDACTED]`,
		`{} PASSWORD=abc`:                                     `{} PASSWORD=[REDACTED]`,
	} {
		if got := RedactJSON(in); got != want {
			t.Errorf("RedactJSON(%q) = %q, want %q", in, got, want)
		}
	}
}
