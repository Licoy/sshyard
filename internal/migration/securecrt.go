package migration

import (
	"strconv"
	"strings"
)

// parseSecureCRT reads one SecureCRT session file: a line per setting,
// such as S:"Hostname"=host or D:"[SSH2] Port"=00000016, where S: is text
// and D: a hexadecimal number. The lines below a B: or Z: setting start
// with a space and hold its value, so they are skipped. The session is
// named after its file and grouped by the folders above it. Files of
// SecureCRT's own that are no session (__FolderData__.ini, the Default
// template, the settings in its Config folder) import nothing.
func parseSecureCRT(data []byte, name string) (Result, error) {
	text, err := iniText(data)
	if err != nil {
		return Result{}, err
	}
	values := map[string]string{}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if len(line) < 5 || line[0] < 'A' || line[0] > 'Z' || line[1] != ':' || line[2] != '"' {
			continue
		}
		if key, value, ok := strings.Cut(line[3:], `"=`); ok && key != "" {
			values[strings.ToLower(key)] = strings.TrimSpace(value)
		}
	}
	if len(values) == 0 {
		return Result{}, ErrFormat
	}
	get := func(key string) string { return values[strings.ToLower(key)] }
	label := iniFilename(name)
	session, host, protocol := get("Is Session"), get("Hostname"), get("Protocol Name")
	switch {
	case strings.EqualFold(label, "__FolderData__"),
		session != "" && crtZero(session),
		session == "" && host == "" && protocol == "",
		strings.EqualFold(label, "Default") && host == "":
		return Result{}, nil
	}
	e := Entry{Name: label}
	if protocol != "" && !strings.EqualFold(protocol, "SSH2") {
		return Result{Issues: []Issue{{Code: "unsupported-protocol", Name: e.Name, Field: "Protocol Name"}}}, nil
	}
	e.Address = host
	e.Port = crtPort(get("[SSH2] Port"))
	e.User = get("Username")
	// The session's own key counts only when it does not use the global
	// one. The setting names the .pub beside the key and may carry
	// options after ::, such as ::rawkey.
	if crtZero(get("Use Global Public Key")) {
		field, key := "Identity Filename V2", get("Identity Filename V2")
		if key == "" {
			field, key = "Identity Filename", get("Identity Filename")
		}
		key, _, _ = strings.Cut(key, "::")
		if strings.HasSuffix(strings.ToLower(key), ".pub") {
			key = key[:len(key)-4]
		}
		if strings.Contains(key, "${") || strings.EqualFold(key, "capi") {
			iniIssue(&e, "unsupported-field", field)
		} else {
			e.KeyPath = key
		}
	}
	for _, key := range []string{"Password V2", "Password"} {
		if get(key) != "" {
			iniIssue(&e, "encrypted-secret", key)
			break
		}
	}
	if v := get("Firewall Name"); v != "" && !strings.EqualFold(v, "None") {
		iniIssue(&e, "unsupported-field", "Firewall Name")
	}
	for _, key := range []string{"Port Forward Table V2", "Reverse Forward Table V2"} {
		if !crtZero(get(key)) {
			iniIssue(&e, "unsupported-field", key)
		}
	}
	return Result{Entries: []Entry{e}}, nil
}

// crtZero reports a hexadecimal setting that is 0 or absent.
func crtZero(value string) bool { return strings.Trim(value, "0") == "" }

// crtPort is a D: port: 0 when absent, so the default; -1 when invalid.
func crtPort(value string) int {
	if value == "" {
		return 0
	}
	n, err := strconv.ParseUint(value, 16, 32)
	if err != nil || n < 1 || n > 65535 {
		return -1
	}
	return int(n)
}
