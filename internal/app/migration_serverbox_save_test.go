package app

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/dsa"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/keys"
	"github.com/Licoy/sshyard/internal/migration"
	"github.com/Licoy/sshyard/internal/session"
	"golang.org/x/crypto/ssh"
)

func serverBoxDraft(a *App, entries ...migration.Entry) *migrationForm {
	return a.newMigration(migration.ServerBox, migration.Result{Entries: entries})
}

func newServerBoxTestKey(t *testing.T, pass string) keys.Key {
	t.Helper()
	k, err := keys.Generate("", []byte(pass))
	if err != nil {
		t.Fatal("could not generate test key")
	}
	return k
}

func serverBoxEntry(name string, k keys.Key) migration.Entry {
	e := migrationEntry(name, name+".example")
	e.ManagedKeyID, e.KeyName, e.PrivateKey = name, "Deploy", k.PEM
	return e
}

func saveServerBoxDraft(t *testing.T, a *App, f *migrationForm, want int) {
	t.Helper()
	if got, err := a.saveMigration(en, f); err != nil || got != want {
		t.Fatalf("saveMigration saved %d hosts, expected %d (error: %t)", got, want, err != nil)
	}
}

func serverBoxHost(t *testing.T, a *App, name string) assets.Host {
	t.Helper()
	for _, h := range a.store.List() {
		if h.Name == name {
			return h
		}
	}
	t.Fatalf("missing host %q", name)
	return assets.Host{}
}

func serverBoxTestCredentialOf(t *testing.T, a *App, h assets.Host) assets.Credential {
	t.Helper()
	c, ok := a.store.Credential(h.CredentialID)
	if h.Auth != assets.AuthCredential || !ok || c.Kind != assets.CredKey {
		t.Fatalf("host %q has no shared key credential", h.Name)
	}
	return c
}

func seedServerBoxCredential(t *testing.T, a *App, c assets.Credential, private []byte) assets.Credential {
	t.Helper()
	c.Kind = assets.CredKey
	saved, err := a.store.AddCredential(c)
	if err != nil {
		t.Fatal("could not save existing credential")
	}
	if len(private) > 0 {
		setServerBoxSecret(t, a, keychain.Cred(saved.ID, keychain.PrivateKey), private)
	}
	return saved
}

func setServerBoxSecret(t *testing.T, a *App, key string, data []byte) {
	t.Helper()
	if err := a.kc.Set(key, data); err != nil {
		t.Fatal("could not seed test secret")
	}
}

func requireServerBoxSecret(t *testing.T, a *App, key string, want []byte) {
	t.Helper()
	got, err := a.kc.Get(key)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatal("stored secret differs from the expected value")
	}
}

func serverBoxLogin(t *testing.T, a *App, h assets.Host, wantUser string) session.Credentials {
	t.Helper()
	got, err := a.credentials(&conn{}, h)
	if err != nil {
		t.Fatalf("could not resolve credentials for host %q", h.Name)
	}
	user := h.User
	if got.User != "" {
		user = got.User
	}
	if user != wantUser {
		t.Fatalf("unexpected effective username for host %q", h.Name)
	}
	return got
}

func requireServerBoxKey(t *testing.T, got session.Credentials, fingerprint, pass string) {
	t.Helper()
	if got.Password != "" || !bytes.Equal(got.Passphrase, []byte(pass)) {
		t.Fatal("connection resolved an unexpected password or passphrase")
	}
	k, err := keys.Import(got.PrivateKey, got.Passphrase)
	if err != nil || k.Fingerprint() != fingerprint || k.Encrypted != (pass != "") {
		t.Fatal("connection resolved the wrong private key")
	}
}

func TestMigrationServerBoxCredentialReuse(t *testing.T) {
	t.Run("compatible candidates", testServerBoxCompatibleCredentials)
	t.Run("inconsistent source key", testServerBoxInconsistentSourceKey)
	t.Run("inconsistent OpenSSH header", testServerBoxInconsistentOpenSSHHeader)
	t.Run("inconsistent DSA PEM", testServerBoxInconsistentDSAPEM)
	t.Run("inconsistent existing candidate", testServerBoxInconsistentCandidate)
}

func testServerBoxCompatibleCredentials(t *testing.T) {
	a, _ := newTestApp(t)
	key, other := newServerBoxTestKey(t, ""), newServerBoxTestKey(t, "")
	cert, _ := signUserCert(t, key.Public)
	for _, candidate := range []struct {
		id, name, user, certificate string
		private                     []byte
	}{
		{id: "wrong-account", name: "DEPLOY", user: "somebody-else", private: key.PEM},
		{id: "with-cert", name: "Certified", certificate: cert, private: key.PEM},
		{id: "no-private", name: "Missing key"},
		{id: "wrong-private", name: "Wrong key", private: other.PEM},
	} {
		seedServerBoxCredential(t, a, assets.Credential{
			ID: candidate.id, Name: candidate.name, User: candidate.user,
			Certificate: candidate.certificate, Fingerprint: key.Fingerprint(),
		}, candidate.private)
	}
	first := serverBoxEntry("first", key)
	second := serverBoxEntry("second", other)
	peer := serverBoxEntry("peer", key)
	peer.ManagedKeyID, peer.KeyName, peer.User = first.ManagedKeyID, "Another label", "operator"
	first.Password = []byte("unused-host-password")

	f := serverBoxDraft(a, first, second, peer)
	f.saveSecrets = true
	saveServerBoxDraft(t, a, f, 3)
	c1 := serverBoxTestCredentialOf(t, a, serverBoxHost(t, a, "first"))
	c2 := serverBoxTestCredentialOf(t, a, serverBoxHost(t, a, "second"))
	if c1.Name != "Deploy (2)" || c2.Name != "Deploy (3)" || c1.User != "" || c1.Created.IsZero() || c1.Updated.IsZero() {
		t.Fatal("new credentials did not preserve preview order, name uniqueness or metadata")
	}
	for _, e := range []migration.Entry{first, peer} {
		h := serverBoxHost(t, a, e.Name)
		login := serverBoxLogin(t, a, h, e.User)
		if h.CredentialID != c1.ID || len(login.Certificate) != 0 {
			t.Fatalf("host %q did not share the compatible bare key", e.Name)
		}
		requireServerBoxKey(t, login, key.Fingerprint(), "")
	}
	requireServerBoxKey(t, serverBoxLogin(t, a, serverBoxHost(t, a, "second"), second.User), other.Fingerprint(), "")

	// The earlier ID wins even when it sorts later by name or addition order.
	stable := seedServerBoxCredential(t, a, assets.Credential{
		ID: "000-stable", Name: "Z Last", Fingerprint: key.Fingerprint(),
	}, key.PEM)
	f = serverBoxDraft(a, first, second, peer)
	f.saveSecrets = true
	for _, r := range f.rows {
		r.action = migrationOverwrite
	}
	saveServerBoxDraft(t, a, f, 3)
	if len(a.store.Credentials()) != 7 || serverBoxHost(t, a, "first").CredentialID != stable.ID ||
		serverBoxHost(t, a, "peer").CredentialID != stable.ID || serverBoxHost(t, a, "second").CredentialID != c2.ID {
		t.Fatal("reimport did not select the stable compatible credential")
	}
	got, ok := a.store.Credential(stable.ID)
	if !ok || got != stable {
		t.Fatal("reimport rewrote a reused credential")
	}
}

func serverBoxInconsistentKeys(t *testing.T) (keys.Key, keys.Key) {
	t.Helper()
	private, public := newKey(t)
	other, _ := newKey(t)
	defer clear(private)
	defer clear(other)
	// Keep the other key's seed but encode the valid key's public half.
	copy(other[ed25519.SeedSize:], private[ed25519.SeedSize:])
	valid := keys.Key{PEM: openSSHKey(t, private, ""), Public: public}
	broken := keys.Key{PEM: openSSHKey(t, other, ""), Public: public}
	parsed, err := ssh.ParsePrivateKey(broken.PEM)
	if err != nil || ssh.FingerprintSHA256(parsed.PublicKey()) != valid.Fingerprint() {
		t.Fatal("the fixture did not present the valid key's fingerprint to the SSH parser")
	}
	return valid, broken
}

func testServerBoxInconsistentSourceKey(t *testing.T) {
	a, _, backend := newFlakyApp(t)
	valid, broken := serverBoxInconsistentKeys(t)
	current := seedServerBoxCredential(t, a, assets.Credential{
		ID: "valid", Name: "Valid", Fingerprint: valid.Fingerprint(),
	}, valid.PEM)
	first := migrationEntry("first", "first.example")
	first.Password = []byte("test-host-password")
	f := serverBoxDraft(a, first, serverBoxEntry("broken-source", broken))
	f.saveSecrets = true
	writes := 0
	recordWrite := func(string) bool { writes++; return false }
	backend.failOn(recordWrite, recordWrite)

	requireServerBoxRowError(t, a, f, 1)
	if writes != 0 || a.store.Len() != 0 || len(a.store.Credentials()) != 1 || backend.Len() != 1 {
		t.Fatal("a mismatched source key caused a partial batch write")
	}
	requireServerBoxSecret(t, a, keychain.Cred(current.ID, keychain.PrivateKey), valid.PEM)
}

func testServerBoxInconsistentOpenSSHHeader(t *testing.T) {
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal("could not generate the ECDSA private key")
	}
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal("could not generate the alternate ECDSA key")
	}
	k, err := keys.Encode(private, "", nil)
	if err != nil {
		t.Fatal("could not encode the ECDSA key")
	}
	alternate, err := ssh.NewPublicKey(&other.PublicKey)
	if err != nil {
		t.Fatal("could not encode the alternate public key")
	}
	block, _ := pem.Decode(k.PEM)
	if block == nil {
		t.Fatal("could not decode the OpenSSH key")
	}
	defer clear(block.Bytes)
	originalWire, alternateWire := k.Public.Marshal(), alternate.Marshal()
	pos := bytes.Index(block.Bytes, originalWire)
	if pos < 0 || len(originalWire) != len(alternateWire) || bytes.Equal(originalWire, alternateWire) {
		t.Fatal("could not locate a replaceable OpenSSH public key")
	}
	copy(block.Bytes[pos:], alternateWire)
	k.PEM = pem.EncodeToMemory(block)
	parsed, err := ssh.ParsePrivateKey(k.PEM)
	if err != nil || !bytes.Equal(parsed.PublicKey().Marshal(), originalWire) {
		t.Fatal("the ordinary SSH parser did not recover the unchanged private key")
	}

	a, _ := newTestApp(t)
	f := serverBoxDraft(a, serverBoxEntry("mismatched-header", k))
	f.saveSecrets = true
	requireServerBoxRowError(t, a, f, 0)
}

func testServerBoxInconsistentDSAPEM(t *testing.T) {
	var params dsa.Parameters
	if err := dsa.GenerateParameters(&params, rand.Reader, dsa.L1024N160); err != nil {
		t.Fatal("could not generate DSA parameters")
	}
	private := dsa.PrivateKey{PublicKey: dsa.PublicKey{Parameters: params}}
	if err := dsa.GenerateKey(&private, rand.Reader); err != nil {
		t.Fatal("could not generate the DSA private key")
	}
	encode := func(public *big.Int) []byte {
		der, err := asn1.Marshal(struct {
			Version            int
			P, Q, G, Pub, Priv *big.Int
		}{0, private.P, private.Q, private.G, public, private.X})
		if err != nil {
			t.Fatal("could not encode the DSA fixture")
		}
		defer clear(der)
		return pem.EncodeToMemory(&pem.Block{Type: "DSA PRIVATE KEY", Bytes: der})
	}
	valid, err := keys.Import(encode(private.Y), nil)
	if err != nil {
		t.Fatal("could not parse the valid DSA PEM")
	}
	// Advancing the public exponent by one changes Y while keeping it in
	// the same subgroup. The encoded private exponent stays unchanged.
	wrongPublic := new(big.Int).Mul(private.Y, private.G)
	wrongPublic.Mod(wrongPublic, private.P)
	broken, err := keys.Import(encode(wrongPublic), nil)
	if err != nil || broken.Fingerprint() == valid.Fingerprint() {
		t.Fatal("the ordinary SSH parser did not accept the alternate DSA public key")
	}

	a, _ := newTestApp(t)
	f := serverBoxDraft(a, serverBoxEntry("mismatched-dsa", broken))
	f.saveSecrets = true
	requireServerBoxRowError(t, a, f, 0)
	f = serverBoxDraft(a, serverBoxEntry("valid-dsa", valid))
	f.saveSecrets = true
	saveServerBoxDraft(t, a, f, 1)
}

func testServerBoxInconsistentCandidate(t *testing.T) {
	a, _ := newTestApp(t)
	valid, broken := serverBoxInconsistentKeys(t)
	seedServerBoxCredential(t, a, assets.Credential{
		ID: "a-inconsistent", Name: "Inconsistent", Fingerprint: valid.Fingerprint(),
	}, broken.PEM)
	usable := seedServerBoxCredential(t, a, assets.Credential{
		ID: "z-usable", Name: "Usable", Fingerprint: valid.Fingerprint(),
	}, valid.PEM)
	e := serverBoxEntry("imported", valid)
	f := serverBoxDraft(a, e)
	f.saveSecrets = true
	saveServerBoxDraft(t, a, f, 1)

	h := serverBoxHost(t, a, e.Name)
	if h.CredentialID != usable.ID || len(a.store.Credentials()) != 2 {
		t.Fatal("the valid key was not reused after skipping the mismatched candidate")
	}
	requireServerBoxKey(t, serverBoxLogin(t, a, h, h.User), valid.Fingerprint(), "")
}

func TestMigrationServerBoxKeyPassphrase(t *testing.T) {
	t.Run("openssh", testServerBoxOpenSSHPassword)
	t.Run("legacy PEM", testServerBoxLegacyPEM)
	t.Run("PuTTY", testServerBoxPPKPassword)
}

func testServerBoxOpenSSHPassword(t *testing.T) {
	a, _ := newTestApp(t)
	const pass = "private-key-passphrase"
	k := newServerBoxTestKey(t, pass)
	ask := seedServerBoxCredential(t, a, assets.Credential{
		ID: "ask", Name: "Ask", Fingerprint: k.Fingerprint(), Encrypted: true, AskPassphrase: true,
	}, k.PEM)
	seedServerBoxCredential(t, a, assets.Credential{
		ID: "missing-pass", Name: "Missing passphrase", Fingerprint: k.Fingerprint(), Encrypted: true,
	}, k.PEM)
	e := serverBoxEntry("with-pass", k)
	e.Passphrase, e.Password = []byte("ignored-export-passphrase"), []byte("ssh-password")
	b := serverBoxEntry("ask-pass", k)
	peer := b
	peer.ID, peer.Name, peer.Address = "peer", "peer", "peer.example"
	f := serverBoxDraft(a, e, b, peer)
	f.saveSecrets = true
	f.rows[0].pass = "wrong"
	var rowErr *migrationRowError
	if n, err := a.saveMigration(en, f); n != 0 || !errors.As(err, &rowErr) || rowErr.row != f.rows[0] || a.store.Len() != 0 || len(a.store.Credentials()) != 2 {
		t.Fatal("wrong passphrase did not reject the entire batch")
	}
	f.rows[0].pass = pass
	saveServerBoxDraft(t, a, f, 3)
	h := serverBoxHost(t, a, e.Name)
	c := serverBoxTestCredentialOf(t, a, h)
	if !c.Encrypted || c.AskPassphrase || c.ID == ask.ID || c.ID == "missing-pass" {
		t.Fatal("a credential without the required stored passphrase was reused")
	}
	if c.Fingerprint != k.Fingerprint() {
		t.Fatal("the verified key's fingerprint was not saved")
	}
	requireServerBoxKey(t, serverBoxLogin(t, a, h, e.User), k.Fingerprint(), pass)
	checkServerBoxPrompt(t, a, serverBoxHost(t, a, b.Name), ask.ID, peer.Name, k.Fingerprint(), pass)
}

func checkServerBoxPrompt(t *testing.T, a *App, h assets.Host, existingID, peer, fingerprint, pass string) {
	t.Helper()
	c := serverBoxTestCredentialOf(t, a, h)
	if !c.Encrypted || !c.AskPassphrase || c.ID == existingID || serverBoxHost(t, a, peer).CredentialID != c.ID {
		t.Fatal("unverified encrypted key did not stay scoped to its source and ask policy")
	}
	if c.Fingerprint != "" {
		t.Fatal("an unverified key's fingerprint was saved")
	}
	login := serverBoxLogin(t, a, h, h.User)
	if len(login.Passphrase) != 0 {
		t.Fatal("missing passphrase unexpectedly resolved a stored value")
	}
	if _, err := keys.Import(login.PrivateKey, nil); !errors.Is(err, keys.ErrPassphraseNeeded) {
		t.Fatal("the saved key does not ask for its passphrase")
	}
	prompt, isPass := a.promptKey(h, session.KindPassphrase)
	if !isPass || prompt != keychain.Cred(c.ID, keychain.Passphrase) {
		t.Fatal("the connection asked for an unrelated credential's passphrase")
	}
	a.mu.Lock()
	a.typed[prompt] = pass
	a.mu.Unlock()
	requireServerBoxKey(t, serverBoxLogin(t, a, h, h.User), fingerprint, pass)
}

func testServerBoxLegacyPEM(t *testing.T) {
	a, _ := newTestApp(t)
	const pass = "legacy-key-passphrase"
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal("could not generate legacy test key")
	}
	der, err := x509.MarshalECPrivateKey(private)
	if err != nil {
		t.Fatal("could not encode legacy test key")
	}
	block, err := x509.EncryptPEMBlock(rand.Reader, "EC PRIVATE KEY", der, []byte(pass), x509.PEMCipherAES256)
	clear(der)
	if err != nil {
		t.Fatal("could not encrypt legacy test key")
	}
	pub, err := ssh.NewPublicKey(private.Public())
	if err != nil {
		t.Fatal("could not encode legacy public key")
	}
	e := serverBoxEntry("old-pem", keys.Key{PEM: pem.EncodeToMemory(block)})
	b := e
	b.ID, b.Name, b.Address = "legacy-peer", "legacy-peer", "legacy-peer.example"
	f := serverBoxDraft(a, e, b)
	f.saveSecrets = true
	saveServerBoxDraft(t, a, f, 2)
	h := serverBoxHost(t, a, e.Name)
	checkServerBoxPrompt(t, a, h, "", b.Name, ssh.FingerprintSHA256(pub), pass)
}

func testServerBoxPPKPassword(t *testing.T) {
	a, _ := newTestApp(t)
	const pass = "putty-key-passphrase"
	k := serverBoxPPK(t, pass)
	e := serverBoxEntry("putty", k)
	f := serverBoxDraft(a, e)
	f.saveSecrets = true
	var rowErr *migrationRowError
	if n, err := a.saveMigration(en, f); n != 0 || !errors.As(err, &rowErr) || rowErr.row != f.rows[0] || a.store.Len() != 0 {
		t.Fatal("PuTTY conversion without a passphrase did not reject the import")
	}
	f.rows[0].pass = pass
	saveServerBoxDraft(t, a, f, 1)
	login := serverBoxLogin(t, a, serverBoxHost(t, a, e.Name), e.User)
	requireServerBoxKey(t, login, k.Fingerprint(), pass)
	if block, _ := pem.Decode(login.PrivateKey); block == nil || block.Type != "OPENSSH PRIVATE KEY" {
		t.Fatal("PuTTY key was not converted to encrypted OpenSSH")
	}
}

func serverBoxPPK(t *testing.T, pass string) keys.Key {
	t.Helper()
	private, public := newKey(t)
	const encryption, comment = "aes256-cbc", "test key"
	// PuTTY v2 encodes each MAC field as an SSH string, including the
	// private part's padding. The encrypted fixture only lives in memory.
	blob := binary.BigEndian.AppendUint32(nil, uint32(len(private.Seed())))
	blob = append(blob, private.Seed()...)
	blob = append(blob, make([]byte, aes.BlockSize-len(blob)%aes.BlockSize)...)
	defer clear(blob)

	macKey := sha1.Sum(append([]byte("putty-private-key-file-mac-key"), pass...))
	mac := hmac.New(sha1.New, macKey[:])
	for _, field := range [][]byte{[]byte(public.Type()), []byte(encryption), []byte(comment), public.Marshal(), blob} {
		mac.Write(binary.BigEndian.AppendUint32(nil, uint32(len(field))))
		mac.Write(field)
	}
	first := sha1.Sum(append([]byte{0, 0, 0, 0}, pass...))
	second := sha1.Sum(append([]byte{0, 0, 0, 1}, pass...))
	block, err := aes.NewCipher(append(first[:], second[:12]...))
	if err != nil {
		t.Fatal("could not encrypt PuTTY fixture")
	}
	cipher.NewCBCEncrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(blob, blob)
	pub := base64.StdEncoding.EncodeToString(public.Marshal())
	data := fmt.Appendf(nil, "PuTTY-User-Key-File-2: %s\nEncryption: %s\nComment: %s\nPublic-Lines: 2\n%s\n%s\nPrivate-Lines: 1\n%s\nPrivate-MAC: %x\n",
		public.Type(), encryption, comment, pub[:64], pub[64:], base64.StdEncoding.EncodeToString(blob), mac.Sum(nil))
	return keys.Key{PEM: data, Public: public, Encrypted: true}
}

func TestMigrationServerBoxRelocatedKey(t *testing.T) {
	a, _ := newTestApp(t)
	const pass = "relocated-key-passphrase"
	key := newServerBoxTestKey(t, pass)
	path := filepath.Join(t.TempDir(), "selected-key")
	// The explicitly selected file contains only the password-protected
	// encoding. The private key and its passphrase are never written in clear.
	if err := os.WriteFile(path, key.PEM, 0600); err != nil {
		t.Fatal("could not write the encrypted fixture")
	}
	prior := newServerBoxTestKey(t, "")
	e := serverBoxEntry("relocated", prior)
	e.PrivateKey, e.KeyPathHint = nil, path
	f := serverBoxDraft(a, e)
	f.saveSecrets = true
	requireServerBoxRowError(t, a, f, 0)
	if a.store.Len() != 0 {
		t.Fatal("backup path was accepted as a local key selection")
	}

	row := f.rows[0]
	row.pass = "old-key-passphrase"
	f.relocateRowKey(row, filepath.Dir(path))
	requireServerBoxRowError(t, a, f, 0)
	oversized := filepath.Join(filepath.Dir(path), "oversized-key")
	if err := os.WriteFile(oversized, append(bytes.Clone(key.PEM), bytes.Repeat([]byte(" "), maxKeyFile)...), 0600); err != nil {
		t.Fatal("could not write the oversized encrypted fixture")
	}
	f.relocateRowKey(row, oversized)
	requireServerBoxRowError(t, a, f, 0)
	f.relocateRowKey(row, path)
	saveServerBoxDraft(t, a, f, 1)

	h := serverBoxHost(t, a, e.Name)
	if h.Auth != assets.AuthKey || !h.AskPassphrase || len(a.store.Credentials()) != 0 {
		t.Fatal("explicit local key did not become a host-owned prompting key")
	}
	login := serverBoxLogin(t, a, h, e.User)
	if !bytes.Equal(login.PrivateKey, key.PEM) || len(login.Passphrase) != 0 {
		t.Fatal("selected key or ask policy was not preserved")
	}
	prompt, isPass := a.promptKey(h, session.KindPassphrase)
	if !isPass || prompt != keychain.Host(h.ID, keychain.Passphrase) {
		t.Fatal("selected key's prompt was not scoped to the host")
	}
}

func requireServerBoxRowError(t *testing.T, a *App, f *migrationForm, index int) {
	t.Helper()
	var rowErr *migrationRowError
	if n, err := a.saveMigration(en, f); n != 0 || !errors.As(err, &rowErr) || rowErr.row != f.rows[index] {
		t.Fatalf("expected batch failure for row %d (saved %d hosts)", index+1, n)
	}
}

func TestMigrationServerBoxSaveFlow(t *testing.T) {
	t.Run("metadata by default", func(t *testing.T) { testServerBoxSaveFlow(t, false) })
	t.Run("shared credential after unlock", func(t *testing.T) { testServerBoxSaveFlow(t, true) })
}

func testServerBoxSaveFlow(t *testing.T, saveSecrets bool) {
	backend := &authorizationBackend{Memory: keychain.NewMemory()}
	backend.fail.Store(true)
	a, tt := lockedTestApp(t, backend)
	k := newServerBoxTestKey(t, "")
	first, peer := serverBoxEntry("first", k), serverBoxEntry("peer", k)
	peer.ManagedKeyID, peer.User = first.ManagedKeyID, "operator"
	f := serverBoxDraft(a, first, peer)
	if f.saveSecrets {
		t.Fatal("the ServerBox preview opted into credential saving")
	}
	f.saveSecrets = saveSecrets
	a.migration, a.migrationOpen = f, true
	a.startMigrationSave(en)
	if saveSecrets {
		waitFor(t, tt, "credential unlock request", func() bool {
			return a.unlock.modal || a.migration != f || f.err != ""
		})
		if !a.unlock.modal || backend.calls.Load() == 0 || a.unlocked() || a.migration != f ||
			f.saving || a.store.Len() != 0 || len(a.store.Credentials()) != 0 {
			t.Fatal("the import did not wait for credential authorization")
		}
		backend.fail.Store(false)
		a.retryUnlock()
	}
	waitFor(t, tt, "ServerBox save completion", func() bool {
		return a.migration != f || a.unlock.modal || f.err != ""
	})
	if a.migration != nil || a.migrationOpen || a.store.Len() != 2 {
		t.Fatal("the ServerBox save did not complete")
	}
	h, p := serverBoxHost(t, a, first.Name), serverBoxHost(t, a, peer.Name)
	if !saveSecrets {
		if backend.calls.Load() != 0 || a.unlocked() || len(a.store.Credentials()) != 0 ||
			h.Auth != assets.AuthAsk || p.Auth != assets.AuthAsk {
			t.Fatal("metadata-only import requested authorization or saved authentication")
		}
		return
	}
	c, d := serverBoxTestCredentialOf(t, a, h), serverBoxTestCredentialOf(t, a, p)
	if !a.unlocked() || c.ID != d.ID || len(a.store.Credentials()) != 1 {
		t.Fatal("an authorized import did not save one shared credential")
	}
	requireServerBoxKey(t, serverBoxLogin(t, a, h, first.User), k.Fingerprint(), "")
	requireServerBoxKey(t, serverBoxLogin(t, a, p, peer.User), k.Fingerprint(), "")
}

func TestMigrationServerBoxSaveOptIn(t *testing.T) {
	t.Run("locked metadata", testServerBoxLockedMetadata)
	t.Run("final rows", testServerBoxFinalOptIn)
	t.Run("final jump chain", testServerBoxFinalJumpChain)
}

func testServerBoxLockedMetadata(t *testing.T) {
	backend := &authorizationBackend{Memory: keychain.NewMemory()}
	backend.fail.Store(true)
	a, tt := lockedTestApp(t, backend)
	e := migrationEntry("missing", "missing.example")
	e.Issues = []migration.Issue{{Code: "missing-credential"}}
	f := serverBoxDraft(a, e)
	if f.saveSecrets {
		t.Fatal("ServerBox preview opted into credential saving")
	}
	a.migration, a.migrationOpen = f, true
	a.startMigrationSave(en)
	waitFor(t, tt, "metadata save", func() bool { return a.migration != f || a.unlock.modal })
	if backend.calls.Load() != 0 || a.unlock.busy || a.unlock.modal || a.unlocked() ||
		serverBoxHost(t, a, e.Name).Auth != assets.AuthAsk {
		t.Fatal("metadata import requested authorization or saved authentication")
	}
}

func testServerBoxFinalOptIn(t *testing.T) {
	a, _, backend := newFlakyApp(t)
	h, err := a.store.Add(assets.Host{Name: "old", Address: "host.example", User: "root", Auth: assets.AuthPassword})
	if err != nil {
		t.Fatal("could not save existing host")
	}
	original := []byte("existing-ssh-password")
	setServerBoxSecret(t, a, keychain.Host(h.ID, keychain.Password), original)
	first := migrationEntry("bad-alias", h.Address)
	first.Issues = []migration.Issue{{Code: "missing-credential"}}
	e := migrationEntry("missing-path", h.Address)
	e.KeyPathHint = filepath.Join(t.TempDir(), "from-backup")
	f := serverBoxDraft(a, first, e)
	f.saveSecrets = true
	for _, row := range f.rows {
		row.action = migrationOverwrite
	}
	var rowErr *migrationRowError
	if need, err := a.migrationSaveNeedsSecrets(en, f); need || !errors.As(err, &rowErr) || rowErr.row != f.rows[1] {
		t.Fatal("preflight did not isolate the final row's missing key")
	}
	requireServerBoxRowError(t, a, f, 1)
	f.rows[1].selected = false
	requireServerBoxRowError(t, a, f, 0)
	f.rows[1].selected, f.rows[1].saveSecret = true, false
	if need, err := a.migrationSaveNeedsSecrets(en, f); need || err != nil {
		t.Fatal("superseded row or final row's opt-out requested authorization")
	}

	writes := 0
	backend.failOn(func(string) bool { writes++; return true }, func(string) bool { writes++; return true })
	saveServerBoxDraft(t, a, f, 1)
	saved := serverBoxHost(t, a, e.Name)
	if writes != 0 || saved.ID != h.ID || saved.Auth != h.Auth ||
		serverBoxLogin(t, a, saved, h.User).Password != string(original) {
		t.Fatal("metadata-only overwrite changed the existing authentication")
	}

	first.Jumps = []migration.Hop{{Ref: "absent"}}
	first.Issues = append(first.Issues, migration.Issue{Code: "missing-reference"})
	f = serverBoxDraft(a, first)
	f.rows[0].action = migrationOverwrite
	if need, err := a.migrationSaveNeedsSecrets(en, f); need || err == nil {
		t.Fatal("preflight accepted a missing jump target before unlock")
	}
	if n, err := a.saveMigration(en, f); n != 0 || err == nil || writes != 0 {
		t.Fatal("credential opt-out bypassed jump validation")
	}
}

func testServerBoxFinalJumpChain(t *testing.T) {
	a, _ := newTestApp(t)
	original, err := a.store.Add(assets.Host{Name: "original hop", Address: "original.example", User: "root"})
	if err != nil {
		t.Fatal("could not save the original jump host")
	}
	replacement, err := a.store.Add(assets.Host{Name: "replacement hop", Address: "replacement.example", User: "root"})
	if err != nil {
		t.Fatal("could not save the replacement jump host")
	}
	target, err := a.store.Add(assets.Host{
		Name: "existing", Address: "target.example", User: "root", JumpChain: []string{original.ID},
	})
	if err != nil {
		t.Fatal("could not save the host with a jump chain")
	}
	to := func(h assets.Host) []migration.Hop {
		return []migration.Hop{{Address: h.Address, Port: h.Port, User: h.User}}
	}
	earlier, final := migrationEntry("earlier", target.Address), migrationEntry("final", target.Address)
	for _, scenario := range []struct {
		earlier, final []migration.Hop
		wantID         string
	}{
		{earlier: to(replacement), wantID: original.ID},
		{earlier: to(original), final: to(replacement), wantID: replacement.ID},
	} {
		earlier.Jumps, final.Jumps = scenario.earlier, scenario.final
		f := serverBoxDraft(a, earlier, final)
		for _, row := range f.rows {
			row.action = migrationOverwrite
		}
		saveServerBoxDraft(t, a, f, 1)
		h := serverBoxHost(t, a, final.Name)
		if h.ID != target.ID || len(h.JumpChain) != 1 || h.JumpChain[0] != scenario.wantID {
			t.Fatal("the saved jump chain did not follow the final overwrite row")
		}
	}
}

func TestMigrationServerBoxPreservesHostCommands(t *testing.T) {
	a, h := hostWithCommandSecrets(t)
	key := newServerBoxTestKey(t, "")
	e := serverBoxEntry("replacement", key)
	e.Address, e.User = h.Address, h.User
	f := serverBoxDraft(a, e)
	f.saveSecrets, f.rows[0].action = true, migrationOverwrite
	saveServerBoxDraft(t, a, f, 1)
	saved := serverBoxHost(t, a, e.Name)
	if saved.ID != h.ID || saved.Startup != h.Startup || saved.PreConnect != h.PreConnect ||
		saved.PreConnectTimeout != h.PreConnectTimeout {
		t.Fatal("overwrite changed host identity or command settings")
	}
	serverBoxTestCredentialOf(t, a, saved)
	reopenHostCommandSecrets(t, a)
	requireServerBoxSecret(t, a, keychain.HostStartup(h.ID), []byte(authTestStartup))
	requireServerBoxSecret(t, a, keychain.HostPreConnect(h.ID), []byte(authTestPreConnect))
	for _, kind := range keychain.Kinds {
		if _, err := a.kc.Get(keychain.Host(h.ID, kind)); !errors.Is(err, keychain.ErrNotFound) {
			t.Errorf("obsolete %s entry was not deleted", kind)
		}
	}
	requireServerBoxKey(t, serverBoxLogin(t, a, saved, h.User), key.Fingerprint(), "")
}

func TestMigrationServerBoxCertificateReuse(t *testing.T) {
	a, _ := newTestApp(t)
	private, public := newKey(t)
	k := keys.Key{PEM: openSSHKey(t, private, ""), Public: public}
	line, _ := signUserCert(t, public)
	certificate := strings.TrimSpace(line)
	h, err := a.store.Add(assets.Host{
		Name: "existing", Address: "certified.example", User: "demo", Auth: assets.AuthKey, Certificate: certificate,
	})
	if err != nil {
		t.Fatal("could not save host with certificate")
	}
	setServerBoxSecret(t, a, keychain.Host(h.ID, keychain.PrivateKey), k.PEM)
	encrypted := serverBoxEntry("certified", keys.Key{PEM: openSSHKey(t, private, "certified-key-passphrase"), Public: public})
	encrypted.User = h.User
	f := serverBoxDraft(a, encrypted)
	f.saveSecrets, f.rows[0].action = true, migrationOverwrite
	requireServerBoxRowError(t, a, f, 0)
	f.rows[0].saveSecret = false
	saveServerBoxDraft(t, a, f, 1)
	saved := serverBoxHost(t, a, encrypted.Name)
	if saved.Auth != assets.AuthKey || string(serverBoxLogin(t, a, saved, h.User).Certificate) != certificate {
		t.Fatal("credential opt-out discarded existing certificate authentication")
	}

	e, bare := serverBoxEntry("certified", k), serverBoxEntry("bare", k)
	e.User, bare.ManagedKeyID = h.User, e.ManagedKeyID
	f = serverBoxDraft(a, e, bare)
	f.saveSecrets, f.rows[0].action = true, migrationOverwrite
	saveServerBoxDraft(t, a, f, 2)
	assertServerBoxCertificate(t, a, e, bare, certificate, k.Fingerprint())
	f = serverBoxDraft(a, e, bare)
	f.saveSecrets = true
	for _, row := range f.rows {
		row.action = migrationOverwrite
	}
	saveServerBoxDraft(t, a, f, 2)
	assertServerBoxCertificate(t, a, e, bare, certificate, k.Fingerprint())

	old := serverBoxTestCredentialOf(t, a, serverBoxHost(t, a, e.Name))
	replacement := newServerBoxTestKey(t, "")
	e.PrivateKey = replacement.PEM
	f = serverBoxDraft(a, e)
	f.saveSecrets, f.rows[0].action = true, migrationOverwrite
	saveServerBoxDraft(t, a, f, 1)
	saved = serverBoxHost(t, a, e.Name)
	updated := serverBoxTestCredentialOf(t, a, saved)
	login := serverBoxLogin(t, a, saved, e.User)
	if updated.ID == old.ID || saved.Certificate != "" || len(login.Certificate) != 0 {
		t.Fatal("the replacement key retained an incompatible certificate")
	}
	requireServerBoxKey(t, login, replacement.Fingerprint(), "")
	if got, ok := a.store.Credential(old.ID); !ok || got != old {
		t.Fatal("replacing host authentication changed the old shared credential")
	}
	requireServerBoxSecret(t, a, keychain.Cred(old.ID, keychain.PrivateKey), k.PEM)
}

func assertServerBoxCertificate(t *testing.T, a *App, e, bare migration.Entry, certificate, fingerprint string) {
	t.Helper()
	h, peer := serverBoxHost(t, a, e.Name), serverBoxHost(t, a, bare.Name)
	c, d := serverBoxTestCredentialOf(t, a, h), serverBoxTestCredentialOf(t, a, peer)
	if len(a.store.Credentials()) != 2 || c.ID == d.ID || h.Certificate != "" {
		t.Fatal("certified and bare key credentials were not saved separately")
	}
	login := serverBoxLogin(t, a, h, e.User)
	if string(login.Certificate) != certificate {
		t.Fatal("reusable key did not resolve the original host certificate")
	}
	requireServerBoxKey(t, login, fingerprint, "")
	login = serverBoxLogin(t, a, peer, bare.User)
	if len(login.Certificate) != 0 {
		t.Fatal("bare key inherited another host's certificate")
	}
	requireServerBoxKey(t, login, fingerprint, "")
}

func TestMigrationServerBoxTransaction(t *testing.T) {
	for _, change := range []string{"host changed", "credential changed", "credential changed before save"} {
		t.Run(change, func(t *testing.T) { testServerBoxStaleTransaction(t, change) })
	}
	t.Run("metadata write failed", testServerBoxMetadataFailure)
}

func testServerBoxStaleTransaction(t *testing.T, change string) {
	a, _, backend := newFlakyApp(t)
	k := newServerBoxTestKey(t, "")
	c := seedServerBoxCredential(t, a, assets.Credential{
		ID: "original-cred", Name: "Deploy", Fingerprint: k.Fingerprint(),
	}, k.PEM)
	h, err := a.store.Add(assets.Host{Name: "existing", Address: "target.example", User: "root", Auth: assets.AuthPassword})
	if err != nil {
		t.Fatal("could not save existing host")
	}
	hostKey := keychain.Host(h.ID, keychain.Password)
	credKey := keychain.Cred(c.ID, keychain.PrivateKey)
	setServerBoxSecret(t, a, hostKey, []byte("original-host-password"))
	e, extra := serverBoxEntry("target", k), serverBoxEntry("extra", newServerBoxTestKey(t, ""))
	f := serverBoxDraft(a, e, extra)
	f.saveSecrets, f.rows[0].action = true, migrationOverwrite
	baseline := a.store.Credentials()
	var editedKey string
	var editedSecret []byte
	edit := func() {
		if change == "host changed" {
			h.Name = "concurrent-host"
			if _, err := a.store.Update(h); err != nil {
				t.Fatal("could not edit the host during preparation")
			}
			editedKey, editedSecret = hostKey, []byte("concurrent-host-password")
		} else {
			c.User = "concurrent-user"
			if _, err := a.store.SaveCredential(c); err != nil {
				t.Fatal("could not edit the credential during preparation")
			}
			editedKey, editedSecret = credKey, extra.PrivateKey
		}
		setServerBoxSecret(t, a, editedKey, editedSecret)
	}
	if change == "credential changed before save" {
		edit()
	}
	options := migrationSaveOptions{
		credentials: func() []assets.Credential { return baseline },
		beforeCommit: func() bool {
			if editedKey == "" {
				edit()
			}
			return true
		},
	}
	n, err := a.saveMigrationWithCheck(en, f, options)
	if n != 0 || err == nil || err.Error() != en.MigrationStale() || a.store.Len() != 1 ||
		len(a.store.Credentials()) != 1 || backend.Len() != 2 {
		t.Fatal("stale transaction changed metadata or left an orphaned secret")
	}
	saved, _ := a.store.Get(h.ID)
	stored, _ := a.store.Credential(c.ID)
	if saved.Name != h.Name || saved.Auth != h.Auth || stored.User != c.User {
		t.Fatal("stale transaction lost the concurrent metadata edit")
	}
	requireServerBoxSecret(t, a, editedKey, editedSecret)
}

func testServerBoxMetadataFailure(t *testing.T) {
	a, _, backend := newFlakyApp(t)
	path := filepath.Join(t.TempDir(), "hosts.json")
	var err error
	a.store, err = assets.Open(path)
	if err != nil {
		t.Fatal("could not open test metadata store")
	}
	h, err := a.store.Add(assets.Host{Name: "before", Address: "host.example", User: "root", Auth: assets.AuthPassword})
	if err != nil {
		t.Fatal("could not save original host")
	}
	passwordKey := keychain.Host(h.ID, keychain.Password)
	original := []byte("original-password")
	setServerBoxSecret(t, a, passwordKey, original)
	if err := os.Remove(path); err != nil {
		t.Fatal("could not replace metadata file with a directory")
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal("could not block metadata writes")
	}
	writes := 0
	backend.failOn(func(key string) bool {
		if strings.HasPrefix(key, "cred/") {
			writes++
		}
		return false
	}, nil)
	key := newServerBoxTestKey(t, "")
	e := serverBoxEntry("after", key)
	e.Address = h.Address
	f := serverBoxDraft(a, e)
	f.saveSecrets, f.rows[0].action = true, migrationOverwrite
	if n, err := a.saveMigration(en, f); n != 0 || err == nil || !strings.Contains(err.Error(), en.MigrationSaveError()) ||
		writes != 1 || backend.Len() != 1 || len(a.store.Credentials()) != 0 {
		t.Fatal("metadata failure did not restore the previous secret batch")
	}
	requireServerBoxSecret(t, a, passwordKey, original)
	if saved := serverBoxHost(t, a, h.Name); saved.ID != h.ID || saved.Auth != h.Auth {
		t.Fatal("metadata failure changed the existing host")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal("could not restore the metadata path")
	}
	saveServerBoxDraft(t, a, f, 1)
	requireServerBoxKey(t, serverBoxLogin(t, a, serverBoxHost(t, a, e.Name), h.User), key.Fingerprint(), "")
}
