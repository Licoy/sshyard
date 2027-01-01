package app

import (
	"testing"

	"github.com/Licoy/sshyard/internal/settings"
	"github.com/egoist/mygo/ui"
)

// Click the input itself. A Field label can focus its control directly,
// bypassing the pointer handling that a press in the input uses.
func clickBackupInput(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	in, ok := tt.AccessByRole(ui.RoleTextField, label)
	if !ok {
		t.Fatalf("cannot find input for %s", label)
	}
	tt.ClickAt(in.Bounds.Center())
}

func TestBackupTargetTyping(t *testing.T) {
	a, tt, _ := backupApp(t)
	tt.Resize(1200, 1280)
	a.openSettings(prefBackup)
	frame(tt)
	mustClick(t, tt, en.AddBackupTarget())
	f := a.target
	tt.Type("NAS")
	tt.Advance(focusHoldFor)
	choose := func(kind string) {
		t.Helper()
		mustClick(t, tt, optionOf(targetOptions(en, a.knownPlaces(false)), f).label)
		mustClick(t, tt, kind)
	}
	enter := func(label, text string, field *string) {
		t.Helper()
		clickBackupInput(t, tt, label)
		tt.Command("selectAll")
		tt.Type(text)
		if *field != text || f.name != "NAS" {
			t.Fatalf("typing into %s did not update that field and leave the name intact", label)
		}
	}
	enter(en.SyncFolderPath(), t.TempDir(), &f.path)
	choose("WebDAV")
	enter(en.FieldServerURL(), "https://dav.example.com", &f.url)
	enter(en.WebdavFolder(), "backups", &f.dir)
	enter(en.FieldUser(), "me", &f.user)
	enter(en.FieldPassword(), "a", &f.secret)
	choose("S3")
	enter(en.S3Endpoint(), "https://s3.example.com", &f.url)
	enter(en.S3Region(), "us-east-1", &f.region)
	enter(en.S3Bucket(), "bucket", &f.bucket)
	enter(en.S3Prefix(), "daily/", &f.dir)
	enter(en.S3AccessKey(), "id", &f.user)
	enter(en.S3SecretKey(), "b", &f.secret)
	choose("GitHub Gist")
	enter(en.GistToken(), "c", &f.secret)
	enter(en.GistID(), "123", &f.gistID)
	clickBackupInput(t, tt, en.BackupKeep())
	tt.Command("selectAll")
	tt.Type("42")
	enter(en.BackupPassword(), "d", &f.password)
	enter(en.ConfirmPassword(), "e", &f.confirm)
	if f.keep != 42 {
		t.Fatal("leaving the count field did not commit the new retention count")
	}
}

func TestBackupTargetEarlyClick(t *testing.T) {
	a, tt, _ := backupApp(t)
	a.openTargetForm(&settings.BackupTarget{ID: "nas", Name: "NAS", Kind: settings.BackupWebDAV})
	frame(tt)
	f := a.target
	clickBackupInput(t, tt, en.FieldPassword())
	tt.Type("a")
	tt.Advance(focusHoldFor / 2)
	tt.Type("b")
	if f.secret != "ab" || f.name != "NAS" {
		t.Fatal("password input must stay in the password field while the sheet opens")
	}
}

func TestBackupConfirmationTyping(t *testing.T) {
	a, tt, _ := backupApp(t)
	a.openExport()
	frame(tt)
	tt.Type("a")
	tt.Key(0, ui.KeyTab)
	tt.Advance(focusHoldFor / 2)
	tt.Type("b")
	if a.backup.password != "a" || a.backup.confirm != "b" {
		t.Fatal("Tab did not transfer typing to the export confirmation")
	}
	tt.Key(0, ui.KeyEscape)
	frame(tt)
	a.openDefaultPassword()
	frame(tt)
	tt.Type("c")
	clickBackupInput(t, tt, en.ConfirmPassword())
	tt.Type("d")
	if a.defaultPw.password != "c" || a.defaultPw.confirm != "d" {
		t.Fatal("click did not transfer typing to the default password confirmation")
	}
}
