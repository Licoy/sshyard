package rdp

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	// MaxClipboardFiles bounds the number of open handles in one offer.
	MaxClipboardFiles = 64
	// Without CB_HUGE_FILE_SUPPORT_ENABLED the low offset should fit int32.
	maxClipboardFileSize = 1<<31 - 1
)

var (
	ErrFileClipboardUnavailable = errors.New("RDP file clipboard is unavailable")
	ErrFileClipboardSource      = errors.New("invalid or unreadable RDP clipboard file")
	ErrFileClipboardRejected    = errors.New("RDP file paste was rejected or superseded")
)

type clipboardSource struct {
	path string
	info os.FileInfo
}

func clipboardSources(paths []string) ([]clipboardSource, error) {
	if len(paths) == 0 || len(paths) > MaxClipboardFiles {
		return nil, ErrFileClipboardSource
	}
	files := make([]clipboardSource, 0, len(paths))
	seen := make(map[string]bool)
	for _, path := range paths {
		if len(path) > 32<<10 || !utf8.ValidString(path) {
			return nil, ErrFileClipboardSource
		}
		path = filepath.FromSlash(path)
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || len(filepath.VolumeName(path)) > 2 {
			return nil, ErrFileClipboardSource
		}
		name := filepath.Base(path)
		if !validClipboardName(name) {
			return nil, ErrFileClipboardSource
		}
		key := strings.ToUpper(norm.NFC.String(name))
		if seen[key] {
			return nil, ErrFileClipboardSource
		}
		seen[key] = true
		info, err := os.Lstat(path)
		// Resolve the file ID now. On Windows Lstat loads it lazily on the
		// first SameFile call, which must happen before user confirmation.
		if err != nil || !info.Mode().IsRegular() || info.Size() < 0 ||
			info.Size() > maxClipboardFileSize || !os.SameFile(info, info) {
			return nil, ErrFileClipboardSource
		}
		files = append(files, clipboardSource{path, info})
	}
	return files, nil
}

func validClipboardName(name string) bool {
	if name == "" || strings.ContainsAny(name, `/\:*?"<>|`) ||
		strings.HasSuffix(name, " ") || strings.HasSuffix(name, ".") ||
		!utf8.ValidString(name) || len(utf16.Encode([]rune(name))) > 255 {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return false
		}
	}
	stem, _, _ := strings.Cut(name, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return false
	}
	if strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT") {
		switch stem[3:] {
		case "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
			return false
		}
	}
	return true
}

type clipboardFile struct {
	file *os.File
	info os.FileInfo
}

func matchesSource(want, got os.FileInfo) bool {
	return got.Mode().IsRegular() && got.Size() == want.Size() &&
		got.ModTime().Equal(want.ModTime()) && os.SameFile(want, got)
}

func (f clipboardFile) unchanged() bool {
	info, err := f.file.Stat()
	return err == nil && matchesSource(f.info, info)
}

// Pin the confirmed files once. No server message can cause a path lookup.
func openClipboardFiles(sources []clipboardSource) ([]clipboardFile, error) {
	files := make([]clipboardFile, 0, len(sources))
	for _, source := range sources {
		info, err := os.Lstat(source.path)
		if err != nil || !matchesSource(source.info, info) {
			break
		}
		file, err := openClipboardSource(source.path)
		if err != nil {
			break
		}
		f := clipboardFile{file, source.info}
		if !f.unchanged() {
			_ = file.Close()
			break
		}
		files = append(files, f)
	}
	if len(files) != len(sources) {
		closeClipboardFiles(files)
		return nil, ErrFileClipboardSource
	}
	return files, nil
}

func closeClipboardFiles(files []clipboardFile) {
	for _, f := range files {
		_ = f.file.Close()
	}
}
