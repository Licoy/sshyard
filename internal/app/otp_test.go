package app

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/keychain"
)

func TestOTPCredentialAndHostWiring(t *testing.T) {
	a, _ := newTestApp(t)

	// Create an OTP credential: empty or invalid secret is rejected.
	a.openOTPForm(nil)
	a.credForm.name = "prod-otp"
	if a.SaveCredForm(en) || a.credForm.err != en.CredOTPSecretRequired() {
		t.Fatalf("empty secret: err = %q", a.credForm.err)
	}
	a.credForm.otpSecret = "not-valid-base32!"
	if a.SaveCredForm(en) || a.credForm.err != en.ErrOTPSecretInvalid() {
		t.Fatalf("invalid secret: err = %q", a.credForm.err)
	}

	// Valid otpauth URI saves decoded bytes into keychain.Cred(id, keychain.OTP).
	a.credForm.otpSecret = "otpauth://totp/SSHYard:demo?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	if !a.SaveCredForm(en) || a.credEditing {
		t.Fatalf("save otp failed: %v", a.credForm)
	}
	creds := a.Store().Credentials()
	if len(creds) != 1 || creds[0].Kind != assets.CredOTP || creds[0].Name != "prod-otp" {
		t.Fatalf("saved creds = %+v", creds)
	}
	otpCred := creds[0]
	wantSecret := []byte("12345678901234567890")
	if got, err := a.kc.Get(keychain.Cred(otpCred.ID, keychain.OTP)); err != nil || !bytes.Equal(got, wantSecret) {
		t.Fatalf("keychain OTP = (%x, %v), want %x", got, err, wantSecret)
	}

	// OTP credentials must not appear in login authChoices.
	for _, ch := range a.authChoices(en) {
		if ch.cred == otpCred.ID {
			t.Fatalf("OTP credential appeared in authChoices: %+v", ch)
		}
	}

	// Create a host with OTP auto-verification enabled.
	a.openEditor(nil)
	a.form.name, a.form.address, a.form.port, a.form.user = "web", "10.0.0.1", "22", "ops"
	a.form.auth = a.askLabel(en)
	a.form.otpEnabled = true
	if a.SaveForm(en) || a.form.err != en.OtpRequired() {
		t.Fatalf("save without otp selected: err = %q", a.form.err)
	}
	a.form.otp = otpCred.Name
	if !a.SaveForm(en) || a.editing {
		t.Fatalf("save host with otp failed: %v", a.form)
	}
	h := a.Store().List()[0]
	if h.OTPID != otpCred.ID {
		t.Fatalf("host.OTPID = %q, want %q", h.OTPID, otpCred.ID)
	}

	// Manual and MCP credential resolution both attach OTPSecret.
	a.typed["ask/"+h.ID] = "pw"
	c := &conn{id: 1, host: h}
	scr, err := a.credentials(c, h)
	if err != nil || !bytes.Equal(scr.OTPSecret, wantSecret) {
		t.Fatalf("credentials() OTP = (%x, %v), want %x", scr.OTPSecret, err, wantSecret)
	}

	a.lkMCP.Store(true)
	if err := a.mcpLogin(h); err != nil {
		t.Fatalf("mcpLogin: %v", err)
	}
	mcr, err := a.mcpCredentials(h)
	if err != nil || !bytes.Equal(mcr.OTPSecret, wantSecret) {
		t.Fatalf("mcpCredentials() OTP = (%x, %v), want %x", mcr.OTPSecret, err, wantSecret)
	}

	// Deleting an in-use OTP credential without rebind returns InUseError.
	var inUse *assets.InUseError
	if err := a.DeleteCredential(otpCred.ID, nil); !errors.As(err, &inUse) {
		t.Fatalf("DeleteCredential in-use = %v, want *InUseError", err)
	}
	// Rebinding to disable clears host.OTPID and deletes the OTP secret.
	disable := authChoice{label: en.OtpDisableChoice()}
	if err := a.DeleteCredential(otpCred.ID, &disable); err != nil {
		t.Fatalf("DeleteCredential disable: %v", err)
	}
	h2, _ := a.Store().Get(h.ID)
	if h2.OTPID != "" {
		t.Fatalf("host.OTPID after delete = %q, want empty", h2.OTPID)
	}
	if ok, _ := a.kc.Exists(keychain.Cred(otpCred.ID, keychain.OTP)); ok {
		t.Fatal("OTP secret still exists in keychain after delete")
	}
}

// TestBackupKeepsOTP: a host's OTP credential and its secret come back on
// another device.
func TestBackupKeepsOTP(t *testing.T) {
	src, stt, dir := backupApp(t)
	secret := []byte("12345678901234567890")
	cr, err := src.store.AddCredential(assets.Credential{ID: assets.NewID(), Name: "bastion otp", Kind: assets.CredOTP})
	if err != nil {
		t.Fatal(err)
	}
	src.kc.Set(keychain.Cred(cr.ID, keychain.OTP), secret)
	h, err := src.store.Add(assets.Host{Name: "bastion", Address: "10.0.0.9", User: "ops", Auth: assets.AuthAsk, OTPID: cr.ID})
	if err != nil {
		t.Fatal(err)
	}
	path := export(t, src, stt, dir, "correct horse", true)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	dst, tt, _ := backupApp(t)
	dst.openRestore(en, path, b, nil)
	dst.backup.password = "correct horse"
	if !dst.RestoreBackup(en) {
		t.Fatalf("restore refused: %q", dst.backup.err)
	}
	waitForIn(t, tt, slowWait, "restore", func() bool { return dst.backup == nil })
	if got, ok := dst.store.Get(h.ID); !ok || got.OTPID != cr.ID {
		t.Fatalf("restored host %+v", got)
	}
	if got, err := dst.kc.Get(keychain.Cred(cr.ID, keychain.OTP)); err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("restored secret %x, %v", got, err)
	}
}

func TestOTPCredentialRefAndRebindGuards(t *testing.T) {
	a, _ := newTestApp(t)

	// Create an OTP credential and a password login credential.
	a.openOTPForm(nil)
	a.credForm.name = "guard-otp"
	a.credForm.otpSecret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	if !a.SaveCredForm(en) {
		t.Fatalf("save otp failed: %v", a.credForm)
	}
	a.openCredForm(nil, nil)
	a.credForm.name = "guard-pw"
	a.credForm.password = "hunter2"
	if !a.SaveCredForm(en) {
		t.Fatalf("save password cred failed: %v", a.credForm)
	}
	var otpCred, loginCred assets.Credential
	for _, cr := range a.Store().Credentials() {
		if cr.Kind == assets.CredOTP {
			otpCred = cr
		} else {
			loginCred = cr
		}
	}

	// Store rejects using an OTP credential as a host's login credential.
	var fe *assets.FieldError
	_, err := a.Store().Add(assets.Host{
		Name: "bad", Address: "10.0.0.2", Port: 22, User: "ops",
		Auth: assets.AuthCredential, CredentialID: otpCred.ID,
	})
	if !errors.As(err, &fe) || fe.Field != "credential" || fe.Reason != "otp not login" {
		t.Fatalf("Add with OTP as login = %v, want credential/otp not login", err)
	}

	// Create a valid host using both credentials.
	if _, err := a.Store().Add(assets.Host{
		Name: "good", Address: "10.0.0.3", Port: 22, User: "ops",
		Auth: assets.AuthCredential, CredentialID: loginCred.ID, OTPID: otpCred.ID,
	}); err != nil {
		t.Fatalf("Add valid host: %v", err)
	}

	// Changing an in-use OTP credential to password fails and preserves its secret.
	wantOTP := []byte("12345678901234567890")
	a.openCredForm(&otpCred, nil)
	a.credForm.kind = 0
	a.credForm.password = "newpw"
	if a.SaveCredForm(en) || a.credForm.err != en.CredentialKeepOTP() {
		t.Fatalf("OTP -> password: err = %q, want %q", a.credForm.err, en.CredentialKeepOTP())
	}
	if got, err := a.kc.Get(keychain.Cred(otpCred.ID, keychain.OTP)); err != nil || !bytes.Equal(got, wantOTP) {
		t.Fatalf("OTP secret after rollback = (%x, %v), want %x", got, err, wantOTP)
	}
	if ok, _ := a.kc.Exists(keychain.Cred(otpCred.ID, keychain.Password)); ok {
		t.Fatal("password secret leaked into OTP credential after rollback")
	}

	// Changing an in-use login credential to OTP fails and preserves its password.
	a.openCredForm(&loginCred, nil)
	a.credForm.kind = 2
	a.credForm.otpSecret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	if a.SaveCredForm(en) || a.credForm.err != en.CredentialKeepLogin() {
		t.Fatalf("password -> OTP: err = %q, want %q", a.credForm.err, en.CredentialKeepLogin())
	}
	if got, err := a.kc.Get(keychain.Cred(loginCred.ID, keychain.Password)); err != nil || string(got) != "hunter2" {
		t.Fatalf("login password after rollback = (%q, %v), want hunter2", got, err)
	}
	if ok, _ := a.kc.Exists(keychain.Cred(loginCred.ID, keychain.OTP)); ok {
		t.Fatal("OTP secret leaked into login credential after rollback")
	}

	// Incompatible rebind targets are rejected before deleting secrets from keychain.
	loginChoice := authChoice{method: assets.AuthCredential, cred: loginCred.ID}
	if err := a.DeleteCredential(otpCred.ID, &loginChoice); !errors.As(err, &fe) || fe.Field != "otp" || fe.Reason != "not otp" {
		t.Fatalf("DeleteCredential OTP -> login = %v, want otp/not otp", err)
	}
	if got, err := a.kc.Get(keychain.Cred(otpCred.ID, keychain.OTP)); err != nil || !bytes.Equal(got, wantOTP) {
		t.Fatalf("OTP secret after rejected rebind = (%x, %v), want %x", got, err, wantOTP)
	}
	otpChoice := authChoice{method: assets.AuthCredential, cred: otpCred.ID}
	if err := a.DeleteCredential(loginCred.ID, &otpChoice); !errors.As(err, &fe) || fe.Field != "credential" || fe.Reason != "otp not login" {
		t.Fatalf("DeleteCredential login -> OTP = %v, want credential/otp not login", err)
	}
	if got, err := a.kc.Get(keychain.Cred(loginCred.ID, keychain.Password)); err != nil || string(got) != "hunter2" {
		t.Fatalf("login password after rejected rebind = (%q, %v), want hunter2", got, err)
	}
}
