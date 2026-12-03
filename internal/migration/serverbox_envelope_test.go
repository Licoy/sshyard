package migration

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"filippo.io/age/armor"
)

const serverBoxTestPassword = "  試験🔒\t "
const serverBoxTestJSON = `{"spis":{},"keys":[]}`

// Node crypto pbkdf2Sync and createCipheriv generated this LKFL V01 vector
// using the test password and JSON, salt bytes 0..31, and nonce bytes 32..43.
const serverBoxTestLKFLVector = "TEtGTF9FTkNfVjAxAAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8gISIjJCUmJygpKiuQTcKDsHs9NHNLzA+JWr1wxwlUY5i5tN2u0hhv4db/MqCF1A+c"

func TestServerBoxEnvelope(t *testing.T) {
	plain := []byte(serverBoxTestJSON)
	zipped := serverBoxTestGzip(t, plain)
	scrypt := serverBoxTestScrypt(t)
	lkflV02 := serverBoxTestLKFL(t, zipped, 19)
	armored := serverBoxTestArmor(t, serverBoxTestAge(t, zipped, scrypt))
	cases := []struct {
		name      string
		input     []byte
		encrypted bool
	}{
		{"JSON", plain, false},
		{"BOM-with-JSON-whitespace", []byte("\xef\xbb\xbf \r\n\t" + serverBoxTestJSON + "\t \r\n"), false},
		{"gzip", zipped, false},
		{"V01-JSON", []byte(serverBoxTestLKFLVector), true},
		{"V01-gzip", serverBoxTestBase64(serverBoxTestLKFL(t, zipped, 0)), true},
		{"V02-JSON", serverBoxTestBase64(serverBoxTestLKFL(t, plain, 1)), true},
		{"V02-gzip", []byte(" \t" + string(serverBoxTestBase64(lkflV02)) + "\r\n "), true},
		{"age-binary-JSON", serverBoxTestAge(t, plain, scrypt), true},
		{"age-binary-gzip", serverBoxTestAge(t, zipped, scrypt), true},
		{"age-armored-JSON", serverBoxTestArmor(t, serverBoxTestAge(t, plain, scrypt)), true},
		{"age-armored-gzip-CRLF", bytes.ReplaceAll(armored, []byte("\n"), []byte("\r\n")), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			password := ""
			if tc.encrypted {
				got, err := unpackServerBox(tc.input, "")
				requireServerBoxFailure(t, got, err, ErrNeedPassword)
				got, err = unpackServerBox(tc.input, strings.TrimSpace(serverBoxTestPassword))
				requireServerBoxFailure(t, got, err, ErrWrongPassword)
				password = serverBoxTestPassword
			}
			got, err := unpackServerBox(tc.input, password)
			if err != nil || !bytes.Equal(bytes.TrimSpace(got), plain) {
				t.Fatal("backup did not produce the expected JSON")
			}
		})
	}
}

func TestServerBoxEnvelopeLimits(t *testing.T) {
	if MaxBytes != 32<<20 || serverBoxAgeHeaderLimit != 64<<10 ||
		serverBoxAgeWorkLimit != 18 || serverBoxPBKDF2Limit != 2_000_000 {
		t.Fatal("ServerBox production limits differ from the import budget")
	}
	plain := serverBoxTestSizedJSON(512)
	limit := int64(len(plain))
	zipped := serverBoxTestGzip(t, plain)
	encrypted := serverBoxTestAge(t, zipped, serverBoxTestScrypt(t))
	for _, input := range [][]byte{plain, zipped, encrypted} {
		got, err := unpackServerBoxWithLimit(input, serverBoxTestPassword, limit)
		if err != nil || !bytes.Equal(got, plain) {
			t.Fatal("backup at the byte limit was rejected")
		}
		got, err = unpackServerBoxWithLimit(input, serverBoxTestPassword, limit-1)
		requireServerBoxFailure(t, got, err, ErrTooLarge)
	}
	got, err := readServerBoxLayer(bytes.NewReader(plain), limit)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatal("layer at the byte limit was rejected")
	}
	got, err = readServerBoxLayer(bytes.NewReader(plain), limit-1)
	requireServerBoxFailure(t, got, err, ErrTooLarge)

	headerEnd := bytes.Index(encrypted, []byte("\n--- ")) + len("\n--- ")
	headerLen := headerEnd + bytes.IndexByte(encrypted[headerEnd:], '\n') + 1
	header, err := serverBoxAgeHeader(encrypted, headerLen)
	if err != nil || !bytes.Equal(header, encrypted[:headerLen]) {
		t.Fatal("age header at the byte limit was rejected")
	}
	header, err = serverBoxAgeHeader(encrypted, headerLen-1)
	requireServerBoxFailure(t, header, err, ErrTooLarge)

	lkfl := serverBoxTestLKFL(t, []byte(serverBoxTestJSON), 1)
	binary.BigEndian.PutUint32(lkfl[len("LKFL_ENC_V02"):], 2_000_000)
	got, err = unpackServerBox(serverBoxTestBase64(lkfl), "")
	requireServerBoxFailure(t, got, err, ErrNeedPassword)
	for _, factor := range []string{"17", "18"} {
		// The preflight only depends on the parameter and stanza structure.
		bounded := serverBoxTestAgeFactor(t, encrypted, factor)
		got, err = unpackServerBox(bounded, "")
		requireServerBoxFailure(t, got, err, ErrNeedPassword)
	}
}

func TestServerBoxEnvelopeErrors(t *testing.T) {
	t.Run("LKFL", testServerBoxLKFLErrors)
	t.Run("age-structure-and-payload", testServerBoxAgeErrors)
	t.Run("age-recipient-types", testServerBoxAgeRecipients)
	t.Run("gzip", testServerBoxGzipErrors)
}

func testServerBoxLKFLErrors(t *testing.T) {
	original := serverBoxTestLKFL(t, []byte(serverBoxTestJSON), 1)
	cases := []serverBoxErrorCase{
		{"truncated", serverBoxTestBase64(original[:len("LKFL_ENC_V02")+3]), ErrFormat},
		{"invalid-base64", append(serverBoxTestBase64(original), '%'), ErrFormat},
		{"base64-after-padding", append(serverBoxTestBase64(original), "e30="...), ErrFormat},
		{"malformed-version", serverBoxTestBase64(serverBoxTestSetByte(original, len("LKFL_ENC_V0"), 'x')), ErrFormat},
		{"unknown-version", serverBoxTestBase64(serverBoxTestSetByte(original, len("LKFL_ENC_V0"), '3')), ErrEncrypted},
	}
	for _, tc := range []struct {
		name   string
		rounds uint32
		want   error
	}{
		{"zero", 0, ErrFormat},
		{"over-budget", 2_000_001, ErrKDFLimit},
		{"high-bit-set", 1 << 31, ErrKDFLimit},
		{"maximum-uint32", ^uint32(0), ErrKDFLimit},
	} {
		raw := bytes.Clone(original)
		binary.BigEndian.PutUint32(raw[len("LKFL_ENC_V02"):], tc.rounds)
		cases = append(cases, serverBoxErrorCase{tc.name, serverBoxTestBase64(raw), tc.want})
	}
	testServerBoxErrorCases(t, cases)
	badTag := serverBoxTestSetByte(original, len(original)-1, original[len(original)-1]^1)
	got, err := unpackServerBox(serverBoxTestBase64(badTag), serverBoxTestPassword)
	requireServerBoxFailure(t, got, err, ErrWrongPassword)
}

func testServerBoxAgeErrors(t *testing.T) {
	// A complete JSON value in the first chunk makes accepting an incomplete
	// plaintext prefix observable even if JSON validation succeeds.
	plain := []byte(serverBoxTestJSON + strings.Repeat(" ", (64<<10)+32))
	binaryAge := serverBoxTestAge(t, plain, serverBoxTestScrypt(t))
	lines := bytes.SplitN(binaryAge, []byte("\n"), 5)
	if len(lines) != 5 {
		t.Fatal("synthetic age fixture has an unexpected header")
	}
	stanza := bytes.Fields(lines[1])
	if len(stanza) != 4 {
		t.Fatal("synthetic age fixture has an unexpected recipient entry")
	}
	armored := serverBoxTestArmor(t, binaryAge)
	badSalt := bytes.Replace(binaryAge, stanza[2], []byte("!"), 1)
	shortSalt := bytes.Replace(binaryAge, stanza[2], []byte("AA"), 1)
	shortBody := bytes.Replace(binaryAge, lines[2], []byte("AA"), 1)
	badMACEncoding := bytes.Replace(binaryAge, lines[3], []byte("--- !"), 1)
	macStart := bytes.Index(binaryAge, lines[3]) + len("--- ")
	testServerBoxErrorCases(t, []serverBoxErrorCase{
		{"missing-MAC", binaryAge[:macStart-len("--- ")], ErrFormat},
		{"missing-payload", binaryAge[:len(binaryAge)-len(lines[4])], ErrFormat},
		{"invalid-salt", badSalt, ErrFormat},
		{"short-salt", shortSalt, ErrFormat},
		{"short-file-key", shortBody, ErrFormat},
		{"invalid-MAC-encoding", badMACEncoding, ErrFormat},
		{"zero-factor", serverBoxTestAgeFactor(t, binaryAge, "0"), ErrFormat},
		{"padded-factor", serverBoxTestAgeFactor(t, binaryAge, "01"), ErrFormat},
		{"negative-factor", serverBoxTestAgeFactor(t, binaryAge, "-1"), ErrFormat},
		{"signed-factor", serverBoxTestAgeFactor(t, binaryAge, "+1"), ErrFormat},
		{"over-budget-factor", serverBoxTestAgeFactor(t, binaryAge, "19"), ErrKDFLimit},
		{"overflow-factor", serverBoxTestAgeFactor(t, binaryAge, "18446744073709551616"), ErrKDFLimit},
		{"armor-no-footer", armored[:len(armored)-len(armor.Footer)-1], ErrFormat},
		{"armor-long-line", []byte(armor.Header + "\n" + strings.Repeat("A", 68) + "\n" + armor.Footer + "\n"), ErrFormat},
		{"armor-trailing", append(bytes.Clone(armored), '!'), ErrFormat},
	})
	got, err := unpackServerBox(binaryAge, serverBoxTestPassword)
	if err != nil || string(got) != serverBoxTestJSON {
		t.Fatal("intact multi-chunk age envelope failed")
	}
	badMAC := serverBoxTestSetByte(binaryAge, macStart, serverBoxTestChangeBase64(binaryAge[macStart]))
	tagStart := bytes.Index(binaryAge, lines[2])
	badWrappedKey := serverBoxTestSetByte(binaryAge, tagStart, serverBoxTestChangeBase64(binaryAge[tagStart]))
	got, err = unpackServerBox(badWrappedKey, serverBoxTestPassword)
	requireServerBoxFailure(t, got, err, ErrWrongPassword)
	last := len(binaryAge) - 1
	for _, input := range [][]byte{badMAC, binaryAge[:last],
		serverBoxTestSetByte(binaryAge, last, binaryAge[last]^1), append(bytes.Clone(binaryAge), ' '),
	} {
		got, err = unpackServerBox(input, serverBoxTestPassword)
		requireServerBoxFailure(t, got, err, ErrFormat)
	}
}

func testServerBoxAgeRecipients(t *testing.T) {
	plain := []byte(serverBoxTestJSON)
	scrypt := serverBoxTestScrypt(t)
	x, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal("could not build synthetic X25519 identity")
	}
	hybrid, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal("could not build synthetic hybrid identity")
	}
	grease := serverBoxTestStanza{Type: "example-grease", Args: []string{"a", "b"}, Body: []byte("example")}
	x25519 := x.Recipient()
	xWithGrease := serverBoxTestAge(t, plain, serverBoxTestRecipients{x25519, grease})
	// Encrypt assembled both recipients before computing the header MAC.
	reader, err := age.Decrypt(bytes.NewReader(xWithGrease), x)
	if err != nil {
		t.Fatal("synthetic X25519/GREASE header is not authenticated")
	}
	got, err := io.ReadAll(reader)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatal("synthetic X25519/GREASE payload is not authenticated")
	}
	testServerBoxErrorCases(t, []serverBoxErrorCase{
		{"X25519", serverBoxTestAge(t, plain, x25519), ErrSyncBackup},
		{"X25519-with-GREASE", xWithGrease, ErrSyncBackup},
		{"armored-X25519-with-GREASE", serverBoxTestArmor(t, xWithGrease), ErrSyncBackup},
		{"GREASE-only", serverBoxTestAge(t, plain, grease), ErrEncrypted},
		{"X25519-with-hybrid", serverBoxTestAge(t, plain, serverBoxTestRecipients{x25519, hybrid.Recipient()}), ErrEncrypted},
		{"X25519-with-bare-GREASE-suffix", serverBoxTestAge(t, plain, serverBoxTestRecipients{x25519, serverBoxTestStanza{Type: "-grease"}}), ErrEncrypted},
		{"bad-X25519-argument", serverBoxTestAge(t, plain, serverBoxTestStanza{Type: "X25519", Args: []string{"!"}, Body: make([]byte, 32)}), ErrFormat},
		{"short-X25519-body", serverBoxTestAge(t, plain, serverBoxTestStanza{Type: "X25519", Args: []string{base64.RawStdEncoding.EncodeToString(make([]byte, 32))}}), ErrFormat},
		{"scrypt-with-GREASE", serverBoxTestAge(t, plain, serverBoxTestRecipients{scrypt, grease}), ErrFormat},
		{"scrypt-with-X25519", serverBoxTestAge(t, plain, serverBoxTestRecipients{scrypt, x25519}), ErrFormat},
		{"duplicate-scrypt", serverBoxTestAge(t, plain, serverBoxTestRecipients{scrypt, scrypt}), ErrFormat},
	})
}

func testServerBoxGzipErrors(t *testing.T) {
	gz := serverBoxTestGzip(t, []byte(serverBoxTestJSON))
	crc := len(gz) - 8
	testServerBoxErrorCases(t, []serverBoxErrorCase{
		{"bad-CRC", serverBoxTestSetByte(gz, crc, gz[crc]^1), ErrFormat},
		{"truncated", gz[:len(gz)-1], ErrFormat},
		{"second-member", append(bytes.Clone(gz), gz...), ErrFormat},
		{"trailing-whitespace", append(bytes.Clone(gz), ' '), ErrFormat},
		{"nested-gzip", serverBoxTestGzip(t, gz), ErrFormat},
		{"invalid-UTF8-JSON", []byte("{\"keys\":\"\xff\"}"), ErrFormat},
	})
}

func TestServerBoxKDFConcurrency(t *testing.T) {
	plain := []byte(serverBoxTestJSON)
	lkfl := serverBoxTestLKFL(t, plain, 1)
	passAge := serverBoxTestAge(t, plain, serverBoxTestScrypt(t))
	x, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal("could not build synthetic X25519 identity")
	}
	syncAge := serverBoxTestAge(t, plain, x.Recipient())
	overBudget := bytes.Clone(lkfl)
	binary.BigEndian.PutUint32(overBudget[len("LKFL_ENC_V02"):], 2_000_001)
	preflight := []serverBoxErrorCase{
		{"age-over-budget", serverBoxTestAgeFactor(t, passAge, "19"), ErrKDFLimit},
		{"LKFL-over-budget", serverBoxTestBase64(overBudget), ErrKDFLimit},
		{"sync", syncAge, ErrSyncBackup},
		{"damaged-age-header", []byte("age-encryption.org/v1\n-> scrypt "), ErrFormat},
		{"damaged-LKFL", serverBoxTestBase64(lkfl[:30]), ErrFormat},
		{"age-without-password", passAge, ErrNeedPassword},
		{"LKFL-without-password", serverBoxTestBase64(lkfl), ErrNeedPassword},
	}

	done := make(chan bool, 2)
	func() {
		serverBoxKDF.Lock()
		defer serverBoxKDF.Unlock()
		testServerBoxPreflightWhileLocked(t, preflight)
		entered := make(chan struct{})
		for _, input := range [][]byte{serverBoxTestBase64(lkfl), passAge} {
			go func() {
				entered <- struct{}{}
				got, err := unpackServerBox(input, serverBoxTestPassword)
				done <- err == nil && bytes.Equal(got, plain)
			}()
			<-entered
		}
		select {
		case <-done:
			t.Fatal("password derivation bypassed the shared KDF gate")
		case <-time.After(100 * time.Millisecond):
		}
	}()
	for range 2 {
		select {
		case ok := <-done:
			if !ok {
				t.Fatal("valid backup failed after the shared KDF gate opened")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("password derivation did not finish after the KDF gate opened")
		}
	}
}

func testServerBoxPreflightWhileLocked(t *testing.T, cases []serverBoxErrorCase) {
	t.Helper()
	done := make(chan string, 1)
	go func() {
		for _, tc := range cases {
			for _, password := range []string{"", serverBoxTestPassword} {
				if tc.want == ErrNeedPassword && password != "" {
					continue
				}
				got, err := unpackServerBox(tc.input, password)
				if got != nil || !errors.Is(err, tc.want) {
					done <- tc.name
					return
				}
			}
		}
		done <- ""
	}()
	select {
	case failed := <-done:
		if failed != "" {
			t.Fatalf("%s was not rejected by preflight", failed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("preflight waited on the KDF gate")
	}
}

type serverBoxErrorCase struct {
	name  string
	input []byte
	want  error
}

func testServerBoxErrorCases(t *testing.T, cases []serverBoxErrorCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, password := range []string{"", serverBoxTestPassword} {
				got, err := unpackServerBox(tc.input, password)
				requireServerBoxFailure(t, got, err, tc.want)
			}
		})
	}
}

func requireServerBoxFailure(t *testing.T, got []byte, err, want error) {
	t.Helper()
	if got != nil || !errors.Is(err, want) {
		t.Fatalf("wanted %v with nil output, got nil=%t and the expected error=%t", want, got == nil, errors.Is(err, want))
	}
}

func serverBoxTestSizedJSON(size int) []byte {
	const prefix, suffix = `{"spis":{},"label":"`, `"}`
	return []byte(prefix + strings.Repeat("x", size-len(prefix)-len(suffix)) + suffix)
}

func serverBoxTestSetByte(input []byte, offset int, value byte) []byte {
	mutated := bytes.Clone(input)
	mutated[offset] = value
	return mutated
}

func serverBoxTestChangeBase64(b byte) byte {
	if b == 'A' {
		return 'B'
	}
	return 'A'
}

func serverBoxTestAgeFactor(t *testing.T, data []byte, factor string) []byte {
	t.Helper()
	lines := bytes.SplitN(data, []byte("\n"), 3)
	idx := bytes.LastIndexByte(lines[1], ' ')
	if idx < 0 {
		t.Fatal("synthetic age fixture has an unexpected work factor")
	}
	opening := append(bytes.Clone(lines[1][:idx+1]), factor...)
	return bytes.Join([][]byte{lines[0], opening, lines[2]}, []byte("\n"))
}

func serverBoxTestGzip(t *testing.T, data []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	zip := gzip.NewWriter(&out)
	writeServerBoxFixture(t, zip, data)
	return out.Bytes()
}

func serverBoxTestLKFL(t *testing.T, data []byte, rounds uint32) []byte {
	t.Helper()
	var salt [32]byte
	var nonce [12]byte
	rand.Read(salt[:])
	rand.Read(nonce[:])
	header := []byte("LKFL_ENC_V01")
	if rounds == 0 {
		rounds = 100_000
	} else {
		header = binary.BigEndian.AppendUint32([]byte("LKFL_ENC_V02"), rounds)
	}
	key, err := pbkdf2.Key(sha256.New, serverBoxTestPassword, salt[:], int(rounds), 32)
	if err != nil {
		t.Fatal("could not derive synthetic LKFL fixture key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal("could not build synthetic LKFL cipher")
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal("could not build synthetic LKFL authentication")
	}
	return aead.Seal(bytes.Join([][]byte{header, salt[:], nonce[:]}, nil), nonce[:], data, nil)
}

func serverBoxTestBase64(data []byte) []byte {
	return base64.StdEncoding.AppendEncode(nil, data)
}

func serverBoxTestScrypt(t *testing.T) *age.ScryptRecipient {
	t.Helper()
	r, err := age.NewScryptRecipient(serverBoxTestPassword)
	if err != nil {
		t.Fatal("could not build synthetic scrypt recipient")
	}
	r.SetWorkFactor(1)
	return r
}

func serverBoxTestAge(t *testing.T, data []byte, recipient age.Recipient) []byte {
	t.Helper()
	var out bytes.Buffer
	writer, err := age.Encrypt(&out, recipient)
	if err != nil {
		t.Fatal("could not build synthetic age envelope")
	}
	writeServerBoxFixture(t, writer, data)
	return out.Bytes()
}

func serverBoxTestArmor(t *testing.T, data []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	writeServerBoxFixture(t, armor.NewWriter(&out), data)
	return out.Bytes()
}

func writeServerBoxFixture(t *testing.T, w io.WriteCloser, data []byte) {
	t.Helper()
	if _, err := w.Write(data); err != nil {
		t.Fatal("could not write synthetic envelope contents")
	}
	if err := w.Close(); err != nil {
		t.Fatal("could not finish synthetic envelope")
	}
}

// An aggregate recipient lets age write a correctly MACed multi-stanza header.
type serverBoxTestRecipients []age.Recipient

func (recipients serverBoxTestRecipients) Wrap(fileKey []byte) ([]*age.Stanza, error) {
	var stanzas []*age.Stanza
	for _, r := range recipients {
		wrapped, err := r.Wrap(fileKey)
		if err != nil {
			return nil, err
		}
		stanzas = append(stanzas, wrapped...)
	}
	return stanzas, nil
}

type serverBoxTestStanza age.Stanza

func (s serverBoxTestStanza) Wrap([]byte) ([]*age.Stanza, error) {
	return []*age.Stanza{(*age.Stanza)(&s)}, nil
}
