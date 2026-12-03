package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Licoy/sshyard/internal/migration"
	"github.com/Licoy/sshyard/locales"
)

func TestMigrationReadErrorMapping(t *testing.T) {
	for _, lang := range []string{"en", "zh-Hans", "zh-Hant", "ko", "ja"} {
		m := locales.In(lang)
		for _, row := range []struct {
			err  error
			want string
		}{
			{migration.ErrRead, m.MigrationReadError()},
			{migration.ErrFormat, m.MigrationFormatError()},
			{&migration.FormatError{File: "a.ini", Line: 3}, m.MigrationFormatErrorAt("3", "a.ini")},
			{&migration.FormatError{File: "a.ini"}, m.MigrationFormatError()},
			{migration.ErrNoEntries, m.MigrationEmpty()},
			{migration.ErrTooLarge, m.MigrationTooLarge()},
			{migration.ErrEncrypted, m.MigrationEncryptedSource()},
			{migration.ErrNeedPassword, m.MigrationPasswordRequired()},
			{migration.ErrWrongPassword, m.MigrationWrongPassword()},
			{migration.ErrSyncBackup, m.MigrationSyncBackup()},
			{migration.ErrKDFLimit, m.MigrationKDFLimit()},
		} {
			got := migrationReadError(m, fmt.Errorf("private diagnostic: %w", row.err))
			if got != row.want {
				t.Fatalf("%s: got %q want %q", lang, got, row.want)
			}
			if strings.Contains(got, "private diagnostic") {
				t.Fatalf("%s: leaked raw error text: %q", lang, got)
			}
		}
		missing := migrationRowIssue(m, migration.ServerBox, migration.Issue{Code: "missing-credential", Field: "keyIds"})
		if !strings.Contains(missing, m.MigrationKeyError()) || !strings.Contains(missing, "keyIds") {
			t.Fatalf("%s: missing-credential mapped to %q", lang, missing)
		}
		extra := migrationRowIssue(m, migration.ServerBox, migration.Issue{Code: "unsupported-field", Field: "jumpIds"})
		if !strings.Contains(extra, m.MigrationUnsupportedField()) || !strings.Contains(extra, "jumpIds") {
			t.Fatalf("%s: unsupported-field mapped to %q", lang, extra)
		}
	}
}
