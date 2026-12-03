package app

import (
	"bytes"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/keychain"
	"github.com/Licoy/sshyard/internal/keys"
	"github.com/Licoy/sshyard/internal/migration"
	"github.com/Licoy/sshyard/locales"
	"golang.org/x/crypto/ssh"
)

// migrationSaveNeedsSecrets runs on the preview before asking for unlock.
// The worker rechecks the selection before it reads any credential material.
func (a *App) migrationSaveNeedsSecrets(m locales.Messages, f *migrationForm) (bool, error) {
	if f.source != migration.ServerBox {
		return f.needsSecrets(), nil
	}
	if !a.migrationUnchanged(f) {
		return false, errors.New(m.MigrationStale())
	}
	_, ids, err := a.migrationSnapshot(m, f)
	if err != nil {
		return false, err
	}
	rows, err := serverBoxSecretRows(m, f, ids)
	return len(rows) > 0, err
}

func serverBoxSecretRows(m locales.Messages, f *migrationForm, ids map[*migrationRow]string) ([]*migrationRow, error) {
	if !f.saveSecrets {
		return nil, nil
	}
	final := migrationFinalRows(f, ids)
	var rows []*migrationRow
	for _, r := range f.rows {
		if final[ids[r]] != r || !r.saveSecret {
			continue
		}
		e := r.entry
		if e.KeyPath == "" && (e.KeyPathHint != "" || slices.ContainsFunc(e.Issues, func(i migration.Issue) bool {
			return i.Code == "missing-credential"
		})) {
			return nil, &migrationRowError{r, m.MigrationKeyError()}
		}
		if e.KeyPath != "" || len(e.PrivateKey) > 0 || len(e.Password) > 0 {
			rows = append(rows, r)
		}
	}
	return rows, nil
}

type serverBoxSave struct {
	credentials     func() ([]assets.Credential, error)
	baseline        []assets.Credential
	usedCredentials bool
	byID            map[string]assets.Credential
	byFingerprint   map[string][]assets.Credential
	usable          map[string]bool
	opened          map[string][]*serverBoxKey
	owned           []*serverBoxKey
	added           []serverBoxCredential
}

type serverBoxKey struct {
	key      keys.Key
	pass     []byte
	verified bool
	source   []byte // borrowed from the parser, read only
}

type serverBoxCredential struct {
	meta assets.Credential
	key  *serverBoxKey
}

func (s *serverBoxSave) clearKeys() {
	for _, k := range s.owned {
		clear(k.key.PEM)
		clear(k.pass)
	}
}

func (s *serverBoxSave) loadCredentials() error {
	if s.usedCredentials {
		return nil
	}
	baseline, err := s.credentials()
	if err != nil {
		return err
	}
	s.usedCredentials = true
	s.baseline = baseline
	s.byID = make(map[string]assets.Credential, len(s.baseline))
	s.byFingerprint = map[string][]assets.Credential{}
	s.usable = map[string]bool{}
	for _, c := range s.baseline {
		s.byID[c.ID] = c
		if c.Kind == assets.CredKey && c.Fingerprint != "" {
			s.byFingerprint[c.Fingerprint] = append(s.byFingerprint[c.Fingerprint], c)
		}
	}
	for _, candidates := range s.byFingerprint {
		slices.SortFunc(candidates, func(a, b assets.Credential) int { return strings.Compare(a.ID, b.ID) })
	}
	return nil
}

func (a *App) planServerBoxSave(m locales.Messages, f *migrationForm, ids map[*migrationRow]string, snap *assets.Snapshot, plan *serverBoxSave) ([]keychain.Change, error) {
	rows, err := serverBoxSecretRows(m, f, ids)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	index := make(map[string]int, len(snap.Hosts))
	for i, h := range snap.Hosts {
		index[h.ID] = i
	}
	var changes []keychain.Change
	for _, r := range rows {
		i := index[ids[r]]
		h, batch, err := plan.auth(a.kc, m, snap.Hosts[i], r, f.costly)
		if err != nil {
			return nil, err
		}
		snap.Hosts[i] = h
		changes = append(changes, batch...)
	}
	for _, c := range plan.added {
		snap.Credentials = append(snap.Credentials, c.meta)
	}
	return changes, nil
}

func (s *serverBoxSave) openKey(r *migrationRow, costly bool) (*serverBoxKey, error) {
	e := r.entry
	for _, opened := range s.opened[e.ManagedKeyID] {
		if e.KeyPath == "" && bytes.Equal(opened.source, e.PrivateKey) &&
			(!opened.key.Encrypted || bytes.Equal(opened.pass, []byte(r.pass))) {
			return opened, nil
		}
	}
	var data []byte
	if e.KeyPath != "" {
		var err error
		data, err = readServerBoxKeyFile(e.KeyPath)
		if err != nil {
			return nil, err
		}
	} else {
		data = bytes.Clone(e.PrivateKey)
	}
	defer clear(data)
	pass := []byte(r.pass)
	k, err := keys.ImportVerified(data, pass, costly)
	verified := err == nil
	if !verified && !(errors.Is(err, keys.ErrPassphraseNeeded) && len(k.PEM) > 0) {
		clear(k.PEM)
		clear(pass)
		return nil, err
	}
	if !k.Encrypted {
		clear(pass)
		pass = nil
	}
	opened := &serverBoxKey{key: k, pass: pass, verified: verified, source: e.PrivateKey}
	s.owned = append(s.owned, opened)
	if e.KeyPath == "" && e.ManagedKeyID != "" {
		if s.opened == nil {
			s.opened = map[string][]*serverBoxKey{}
		}
		s.opened[e.ManagedKeyID] = append(s.opened[e.ManagedKeyID], opened)
	}
	return opened, nil
}

func readServerBoxKeyFile(path string) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Size() > maxKeyFile {
		return nil, keys.ErrNotAKey
	}
	f, err := openServerBoxKeyFile(path)
	if err != nil {
		return nil, keys.ErrNotAKey
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(before, info) {
		return nil, keys.ErrNotAKey
	}
	data, err := io.ReadAll(io.LimitReader(f, maxKeyFile+1))
	if err != nil || len(data) > maxKeyFile {
		clear(data)
		return nil, keys.ErrNotAKey
	}
	return data, nil
}

func (s *serverBoxSave) auth(kc *keychain.Keychain, m locales.Messages, h assets.Host, r *migrationRow, costly bool) (assets.Host, []keychain.Change, error) {
	e := r.entry
	changes := hostAuthDeletes(h.ID)
	if e.KeyPath == "" && len(e.PrivateKey) == 0 {
		h.Auth, h.CredentialID, h.AskPassphrase, h.Certificate = assets.AuthPassword, "", false, ""
		return h, append(changes, keychain.Change{Key: keychain.Host(h.ID, keychain.Password), Value: e.Password}), nil
	}
	k, err := s.openKey(r, costly)
	if err != nil {
		if errors.Is(err, keys.ErrCostly) {
			return h, nil, err
		}
		return h, nil, &migrationRowError{r, serverBoxKeyError(m, err)}
	}
	cert, err := s.certificate(h, k)
	if err != nil {
		if !errors.Is(err, keys.ErrPassphraseNeeded) {
			return h, nil, migrationWriteError(m, err)
		}
		return h, nil, &migrationRowError{r, m.MigrationKeyError()}
	}
	if e.KeyPath == "" && e.ManagedKeyID != "" {
		id, batch, err := s.credential(kc, m, r, h.User, cert, k)
		if err != nil {
			return h, nil, err
		}
		h.Auth, h.CredentialID, h.AskPassphrase, h.Certificate = assets.AuthCredential, id, false, ""
		return h, append(changes, batch...), nil
	}
	h.Auth, h.CredentialID, h.AskPassphrase, h.Certificate = assets.AuthKey, "", !k.verified, cert.Line
	changes = append(changes, keychain.Change{Key: keychain.Host(h.ID, keychain.PrivateKey), Value: k.key.PEM})
	if k.key.Encrypted && k.verified {
		changes = append(changes, keychain.Change{Key: keychain.Host(h.ID, keychain.Passphrase), Value: k.pass})
	}
	return h, changes, nil
}

func (s *serverBoxSave) certificate(h assets.Host, k *serverBoxKey) (keys.Cert, error) {
	line := h.Certificate
	if h.Auth == assets.AuthCredential {
		if err := s.loadCredentials(); err != nil {
			return keys.Cert{}, err
		}
		if c := s.byID[h.CredentialID]; c.Kind == assets.CredKey {
			line = c.Certificate
		}
	}
	if line == "" {
		return keys.Cert{}, nil
	}
	if !k.verified || k.key.Fingerprint() == "" {
		return keys.Cert{}, keys.ErrPassphraseNeeded
	}
	cert, err := keys.ParseCert([]byte(line))
	if err != nil || !cert.Matches(k.key.Fingerprint()) {
		return keys.Cert{}, nil
	}
	return cert, nil
}

func serverBoxKeyError(m locales.Messages, err error) string {
	switch {
	case errors.Is(err, keys.ErrPassphraseNeeded), errors.Is(err, keys.ErrPassphraseWrong),
		errors.Is(err, keys.ErrTooCostly), errors.Is(err, keys.ErrPublicKey),
		errors.Is(err, keys.ErrNotAKey), errors.Is(err, keys.ErrCorrupt):
		return keyError(m, err)
	default:
		return m.MigrationKeyError()
	}
}

func (s *serverBoxSave) credential(kc *keychain.Keychain, m locales.Messages, r *migrationRow, user string, cert keys.Cert, k *serverBoxKey) (string, []keychain.Change, error) {
	if err := s.loadCredentials(); err != nil {
		return "", nil, migrationWriteError(m, err)
	}
	template := assets.Credential{
		Kind: assets.CredKey, KeyType: k.key.Type(),
		Encrypted: k.key.Encrypted, AskPassphrase: !k.verified, Certificate: cert.Line,
	}
	if k.verified {
		template.Fingerprint = k.key.Fingerprint()
		for _, c := range s.byFingerprint[template.Fingerprint] {
			if !serverBoxCompatibleCredential(c, user, template, cert) {
				continue
			}
			usable, checked := s.usable[c.ID]
			if !checked {
				var err error
				usable, err = serverBoxUsableCredential(kc, c)
				if err != nil {
					return "", nil, migrationWriteError(m, err)
				}
				s.usable[c.ID] = usable
			}
			if usable {
				return c.ID, nil, nil
			}
		}
	}
	for _, c := range s.added {
		// An unopened key can share only the same source material and policy.
		sameKey := c.key == k || k.verified && c.key.verified && c.meta.Fingerprint == template.Fingerprint
		if sameKey && serverBoxCompatibleCredential(c.meta, user, template, cert) {
			return c.meta.ID, nil, nil
		}
	}
	return s.addCredential(m, r, template, k)
}

func serverBoxCompatibleCredential(c assets.Credential, user string, template assets.Credential, cert keys.Cert) bool {
	if (c.User != "" && c.User != user) || c.Encrypted != template.Encrypted || c.AskPassphrase != template.AskPassphrase {
		return false
	}
	if c.Certificate == template.Certificate {
		return true
	}
	if c.Certificate == "" || cert.Certificate == nil {
		return false
	}
	stored, err := keys.ParseCert([]byte(c.Certificate))
	return err == nil && bytes.Equal(stored.Marshal(), cert.Marshal())
}

func serverBoxUsableCredential(kc *keychain.Keychain, c assets.Credential) (bool, error) {
	data, err := kc.Get(keychain.Cred(c.ID, keychain.PrivateKey))
	defer clear(data)
	if errors.Is(err, keychain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	raw, err := ssh.ParseRawPrivateKey(data)
	var missing *ssh.PassphraseMissingError
	encrypted := errors.As(err, &missing)
	if encrypted != c.Encrypted {
		return false, nil
	}
	if encrypted {
		pass, readErr := kc.Get(keychain.Cred(c.ID, keychain.Passphrase))
		defer clear(pass)
		if errors.Is(readErr, keychain.ErrNotFound) {
			return false, nil
		}
		if readErr != nil {
			return false, readErr
		}
		if len(pass) == 0 {
			return false, nil
		}
		raw, err = ssh.ParseRawPrivateKeyWithPassphrase(data, pass)
	}
	if err != nil {
		return false, nil
	}
	public, err := keys.VerifiedPublicKey(raw, data)
	return err == nil && ssh.FingerprintSHA256(public) == c.Fingerprint, nil
}

func (s *serverBoxSave) addCredential(m locales.Messages, r *migrationRow, c assets.Credential, k *serverBoxKey) (string, []keychain.Change, error) {
	base := strings.TrimSpace(r.entry.KeyName)
	if base == "" {
		base = strings.TrimSpace(r.entry.ManagedKeyID)
	}
	c.ID, c.Name, c.Note = assets.NewID(), base, m.ImportedFrom(string(migration.ServerBox))
	c.Created = time.Now()
	c.Updated = c.Created
	if err := c.Validate(); err != nil {
		return "", nil, &migrationRowError{r, m.MigrationKeyError()}
	}
	s.added = append(s.added, serverBoxCredential{meta: c, key: k})
	changes := []keychain.Change{{Key: keychain.Cred(c.ID, keychain.PrivateKey), Value: k.key.PEM}}
	if c.Encrypted && !c.AskPassphrase {
		changes = append(changes, keychain.Change{Key: keychain.Cred(c.ID, keychain.Passphrase), Value: k.pass})
	}
	return c.ID, changes, nil
}
