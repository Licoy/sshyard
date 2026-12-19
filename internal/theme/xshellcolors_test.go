package theme

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/text/encoding/unicode"
)

// Write indices as distinct six-digit tokens in a non-ANSI order so
// incorrect associations between Xshell keys and ANSI slots are visible.
func xshellSchemeText() string {
	var b strings.Builder
	b.WriteString("[Color Scheme]\r\ntext=abCDeF\r\ntext(bold)=123456\r\nbackground=feDcBA\r\n")
	keys := []string{"black", "red", "green", "yellow", "blue", "magenta", "cyan", "white"}
	for i := len(keys) - 1; i >= 0; i-- {
		fmt.Fprintf(&b, "%s(bold)=%06x\r\n%s=%06x\r\n", keys[i], i+8, keys[i], i)
	}
	return b.String()
}

func TestParseXshellColors(t *testing.T) {
	text := xshellSchemeText()
	inputs := map[string][]byte{
		"UTF-8":     []byte(strings.ReplaceAll(text, "\r\n", "\n")),
		"UTF-8 BOM": []byte("\ufeff; 注释\n\n" + strings.Replace(text, "red=", "RED = ", 1)),
	}
	for name, order := range map[string]unicode.Endianness{"UTF-16LE": unicode.LittleEndian, "UTF-16BE": unicode.BigEndian} {
		encoded, err := unicode.UTF16(order, unicode.UseBOM).NewEncoder().Bytes([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		inputs[name] = encoded
	}
	want := Scheme{ID: CustomPrefix + "星夜", Name: "星夜", Foreground: "#ABCDEF", Background: "#FEDCBA"}
	for i := range want.ANSI {
		want.ANSI[i] = fmt.Sprintf("#%06X", i)
	}
	for encoding, data := range inputs {
		t.Run(encoding, func(t *testing.T) {
			got, err := ParseXshellColors("  星夜  ", data)
			if err != nil {
				t.Fatal(err)
			}
			if !got.Valid() || got != want {
				t.Fatalf("imported fields = %+v, want %+v", got, want)
			}
		})
	}
}

func TestRejectInvalidXshellColors(t *testing.T) {
	text := xshellSchemeText()
	encoded, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(text + ";"))
	if err != nil {
		t.Fatal(err)
	}
	replace := func(old, new string) string { return strings.Replace(text, old, new, 1) }
	for label, invalid := range map[string]string{
		"empty":              "",
		"wrong header":       replace("[Color Scheme]", "[Session]"),
		"no header":          replace("[Color Scheme]", ""),
		"missing ANSI":       replace("cyan(bold)=00000e", ""),
		"missing text":       replace("text=abCDeF", ""),
		"missing bold":       replace("text(bold)=123456", ""),
		"invalid bold":       replace("text(bold)=123456", "text(bold)=GGGGGG"),
		"short token":        replace("abCDeF", "abc"),
		"long token":         replace("feDcBA", "AABBCCDD"),
		"wrong key":          replace("green=", "other="),
		"repeated key":       text + "Red=ffffff",
		"extra section":      text + "[Other]",
		"malformed line":     text + "invalid",
		"binary":             text + ";\x00",
		"invalid UTF-8":      text + ";\xff",
		"truncated UTF-16":   string(encoded) + "\x00",
		"unpaired surrogate": string(encoded) + "\x00\xd8",
		"oversized":          text + ";" + strings.Repeat("a", MaxSchemeBytes),
	} {
		if _, err := ParseXshellColors("scheme", []byte(invalid)); !errors.Is(err, ErrNotXshellColors) {
			t.Errorf("%s: got %v", label, err)
		}
	}
	if _, err := ParseXshellColors(" ", []byte(text)); !errors.Is(err, ErrNotXshellColors) {
		t.Errorf("empty name: got %v", err)
	}
}
