package theme

import (
	"bytes"
	"errors"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// ErrNotXshellColors indicates an invalid Xshell .scs color scheme.
var ErrNotXshellColors = errors.New("theme: not an Xshell .scs color scheme")

// ParseXshellColors reads a UTF-8 or BOM-marked UTF-16 Xshell .scs file.
func ParseXshellColors(rawName string, data []byte) (Scheme, error) {
	name := strings.TrimSpace(rawName)
	if name == "" || !utf8.ValidString(name) || len(data) > MaxSchemeBytes {
		return Scheme{}, ErrNotXshellColors
	}
	text, _, err := transform.Bytes(unicode.BOMOverride(transform.Nop), data)
	// The UTF-16 decoder replaces malformed code units with U+FFFD.
	if err != nil || bytes.ContainsRune(text, utf8.RuneError) || bytes.IndexByte(text, 0) >= 0 {
		return Scheme{}, ErrNotXshellColors
	}

	return readXshellScheme(name, string(text))
}

// readXshellScheme consumes each key exactly once in any order.
func readXshellScheme(name, text string) (Scheme, error) {
	s := Scheme{ID: CustomPrefix + name, Name: name}
	// Xshell also specifies a bold default foreground. Scheme has no
	// separate field for it, but validate it like the other entries.
	var bold string
	fields := map[string]*string{"text": &s.Foreground, "text(bold)": &bold, "background": &s.Background}
	for i, key := range []string{"black", "red", "green", "yellow", "blue", "magenta", "cyan", "white"} {
		fields[key] = &s.ANSI[i]
		fields[key+"(bold)"] = &s.ANSI[i+8]
	}

	header := false
	for raw := range strings.SplitSeq(text, "\n") {
		line := strings.TrimSpace(raw)
		if skipXshellLine(line) {
			continue
		}
		if !header {
			if !strings.EqualFold(line, "[Color Scheme]") {
				return Scheme{}, ErrNotXshellColors
			}
			header = true
			continue
		}
		key, value, found := strings.Cut(line, "=")
		key = strings.ToLower(strings.TrimSpace(key))
		field := fields[key]
		hex := "#" + strings.TrimSpace(value)
		if _, ok := parseHex(hex); !found || !ok || field == nil {
			return Scheme{}, ErrNotXshellColors
		}
		*field = strings.ToUpper(hex)
		delete(fields, key)
	}
	if len(fields) != 0 {
		return Scheme{}, ErrNotXshellColors
	}
	return s, nil
}

func skipXshellLine(line string) bool {
	return line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "#")
}
