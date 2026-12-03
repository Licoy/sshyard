package migration

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"filippo.io/age"
	"filippo.io/age/armor"
)

var (
	// ErrNeedPassword indicates a supported envelope with no supplied password.
	ErrNeedPassword = errors.New("ServerBox backup requires a password")
	// ErrWrongPassword indicates a failure to authenticate with the password.
	ErrWrongPassword = errors.New("ServerBox backup password authentication failed")
	// ErrSyncBackup indicates an age envelope using ServerBox's sync key format.
	ErrSyncBackup = errors.New("ServerBox sync backup requires a sync identity")
	// ErrKDFLimit indicates that password derivation would exceed its budget.
	ErrKDFLimit = errors.New("ServerBox backup exceeds the password derivation limit")
)

const (
	serverBoxWhitespace     = " \t\r\n"
	serverBoxLKFLPrefix     = "LKFL_ENC_V"
	serverBoxLKFLMagicLen   = len(serverBoxLKFLPrefix) + 2
	serverBoxLKFLSaltSize   = 32
	serverBoxLKFLNonceSize  = 12
	serverBoxPBKDF2Limit    = 2_000_000
	serverBoxAgeHeaderLimit = 64 << 10
	serverBoxAgeWorkLimit   = 18
)

// Both password formats share one in-flight KDF across imports.
var serverBoxKDF sync.Mutex

func unpackServerBox(data []byte, password string) ([]byte, error) {
	return unpackServerBoxWithLimit(data, password, MaxBytes)
}

func unpackServerBoxWithLimit(data []byte, password string, limit int64) ([]byte, error) {
	if int64(len(data)) > limit {
		return nil, ErrTooLarge
	}
	plain, err := unwrapServerBox(data, password, limit)
	if err != nil {
		return nil, err
	}
	return decodeServerBoxPayload(plain, limit)
}

func unwrapServerBox(data []byte, password string, limit int64) ([]byte, error) {
	if bytes.HasPrefix(data, []byte("age-encryption.org/")) {
		return decryptServerBoxAge(data, password, limit)
	}
	text := bytes.Trim(data, serverBoxWhitespace)
	if bytes.HasPrefix(text, []byte(armor.Header)) {
		decoded, err := decodeServerBoxArmor(data, limit)
		if err != nil {
			return nil, err
		}
		return decryptServerBoxAge(decoded, password, limit)
	}
	// The standard Base64 representation of an LKFL envelope starts with T.
	if len(text) == 0 || text[0] != 'T' {
		return data, nil
	}
	var magic [serverBoxLKFLMagicLen]byte
	prefix := base64.NewDecoder(base64.StdEncoding.Strict(), bytes.NewReader(text))
	if _, err := io.ReadFull(prefix, magic[:]); err == nil && bytes.HasPrefix(magic[:], []byte(serverBoxLKFLPrefix)) {
		return decryptServerBoxLKFL(text, password, limit)
	}
	return data, nil
}

func decodeServerBoxPayload(data []byte, limit int64) ([]byte, error) {
	if bytes.HasPrefix(data, []byte{0x1f, 0x8b}) {
		raw := bytes.NewReader(data)
		gz, err := gzip.NewReader(raw)
		if err != nil {
			return nil, ErrFormat
		}
		defer gz.Close()
		gz.Multistream(false)
		data, err = readServerBoxLayer(gz, limit)
		if err != nil {
			return nil, err
		}
		if raw.Len() != 0 {
			return nil, ErrFormat
		}
	}
	data = bytes.Trim(data, serverBoxWhitespace)
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	data = bytes.TrimLeft(data, serverBoxWhitespace)
	if !utf8.Valid(data) || !json.Valid(data) {
		return nil, ErrFormat
	}
	return data, nil
}

func readServerBoxLayer(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if int64(len(data)) > limit {
		clear(data)
		return nil, ErrTooLarge
	}
	if err != nil {
		clear(data)
		return nil, ErrFormat
	}
	return data, nil
}

func decryptServerBoxLKFL(text []byte, password string, limit int64) ([]byte, error) {
	const minParams = serverBoxLKFLSaltSize + serverBoxLKFLNonceSize + 16 // GCM tag
	// Validate the complete Base64 stream in one call, including final padding.
	b64 := base64.StdEncoding.Strict()
	raw := make([]byte, b64.DecodedLen(len(text)))
	n, err := b64.Decode(raw, text)
	if err != nil || n < serverBoxLKFLMagicLen+minParams {
		return nil, ErrFormat
	}
	if int64(n) > limit {
		return nil, ErrTooLarge
	}
	raw = raw[:n]
	version := raw[len(serverBoxLKFLPrefix):serverBoxLKFLMagicLen]
	params := raw[serverBoxLKFLMagicLen:]
	var iterations uint32 = 100_000
	switch string(version) {
	case "01":
	case "02":
		if len(params) < 4+minParams {
			return nil, ErrFormat
		}
		iterations = binary.BigEndian.Uint32(params[:4])
		params = params[4:]
	default:
		if version[0] < '0' || version[0] > '9' || version[1] < '0' || version[1] > '9' {
			return nil, ErrFormat
		}
		return nil, ErrEncrypted
	}
	if iterations == 0 {
		return nil, ErrFormat
	}
	if iterations > serverBoxPBKDF2Limit {
		return nil, ErrKDFLimit
	}
	if password == "" {
		return nil, ErrNeedPassword
	}
	return openServerBoxLKFL(params, password, int(iterations))
}

func openServerBoxLKFL(params []byte, password string, iterations int) ([]byte, error) {
	salt, rest := params[:serverBoxLKFLSaltSize], params[serverBoxLKFLSaltSize:]
	nonce, ciphertext := rest[:serverBoxLKFLNonceSize], rest[serverBoxLKFLNonceSize:]
	serverBoxKDF.Lock()
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, 32)
	serverBoxKDF.Unlock()
	if err != nil {
		return nil, ErrFormat
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrFormat
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrFormat
	}
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, ErrWrongPassword
	}
	return plain, nil
}

func decodeServerBoxArmor(data []byte, limit int64) ([]byte, error) {
	lines := bytes.TrimLeft(data, serverBoxWhitespace)
	// Bound lines before armor.NewReader reads them. It checks Base64 and all
	// whitespace, including the original preamble and everything after the footer.
	if len(data)-len(lines) > 1024 {
		return nil, ErrFormat
	}
	for len(lines) != 0 {
		line, rest, _ := bytes.Cut(lines, []byte{'\n'})
		line = bytes.TrimSuffix(line, []byte{'\r'})
		if len(line) > 64 {
			return nil, ErrFormat
		}
		if bytes.Equal(line, []byte(armor.Footer)) {
			return readServerBoxLayer(armor.NewReader(bytes.NewReader(data)), limit)
		}
		lines = rest
	}
	return nil, ErrFormat
}

type serverBoxHeaderEnd struct{}

func (serverBoxHeaderEnd) Read([]byte) (int, error) { return 0, ErrTooLarge }

func serverBoxAgeHeader(data []byte, limit int) ([]byte, error) {
	var src io.Reader = bytes.NewReader(data[:min(len(data), limit)])
	if len(data) > limit {
		src = io.MultiReader(src, serverBoxHeaderEnd{})
	}
	header, err := age.ExtractHeader(src)
	if errors.Is(err, ErrTooLarge) {
		return nil, ErrTooLarge
	}
	if err != nil || !bytes.HasPrefix(data, header) {
		return nil, ErrFormat
	}
	return header, nil
}

func decryptServerBoxAge(data []byte, password string, limit int64) ([]byte, error) {
	header, err := serverBoxAgeHeader(data, serverBoxAgeHeaderLimit)
	if err != nil {
		return nil, err
	}
	// The payload starts with a 16-byte nonce. Only a single empty chunk
	// is permitted, and every chunk needs room for its 16-byte tag.
	const nonceSize, tagSize, chunkSize = 16, 16, 64<<10 + 16
	cipherSize := len(data) - len(header) - nonceSize
	lastSize := cipherSize % chunkSize
	if cipherSize < tagSize || (cipherSize != tagSize && lastSize > 0 && lastSize <= tagSize) {
		return nil, ErrFormat
	}
	if err := serverBoxAgeRecipients(header); err != nil {
		return nil, err
	}
	if password == "" {
		return nil, ErrNeedPassword
	}
	identity, err := age.NewScryptIdentity(password)
	if err != nil {
		return nil, ErrFormat
	}
	identity.SetMaxWorkFactor(serverBoxAgeWorkLimit)
	serverBoxKDF.Lock()
	r, err := age.Decrypt(bytes.NewReader(data), identity)
	serverBoxKDF.Unlock()
	var noMatch *age.NoIdentityMatchError
	if errors.As(err, &noMatch) {
		return nil, ErrWrongPassword
	}
	if err != nil {
		return nil, ErrFormat
	}
	return readServerBoxLayer(r, limit)
}

func serverBoxAgeRecipients(header []byte) error {
	var count int
	var factor string
	var x25519, other bool
	for len(header) != 0 {
		line, rest, _ := bytes.Cut(header, []byte{'\n'})
		header = rest
		opening, ok := bytes.CutPrefix(line, []byte("-> "))
		if !ok {
			continue
		}
		count++
		tag, args, _ := strings.Cut(string(opening), " ")
		// ExtractHeader already validated the wrapped Base64 body. A 32-byte
		// wrapped file key has exactly one line of 43 unpadded characters.
		body, _, _ := bytes.Cut(header, []byte{'\n'})
		switch tag {
		case "scrypt":
			salt, work, ok := strings.Cut(args, " ")
			if !ok || !serverBoxAgeArg(salt, 16) || len(body) != 43 {
				return ErrFormat
			}
			factor = work
		case "X25519":
			if !serverBoxAgeArg(args, 32) || len(body) != 43 {
				return ErrFormat
			}
			x25519 = true
		default:
			if len(tag) <= len("-grease") || !strings.HasSuffix(tag, "-grease") {
				other = true
			}
		}
	}
	if factor != "" {
		if count != 1 {
			return ErrFormat
		}
		return checkServerBoxAgeWork(factor)
	}
	if x25519 && !other {
		return ErrSyncBackup
	}
	return ErrEncrypted
}

func serverBoxAgeArg(s string, size int) bool {
	b64 := base64.RawStdEncoding.Strict()
	if len(s) != b64.EncodedLen(size) {
		return false
	}
	raw, err := b64.DecodeString(s)
	return err == nil && len(raw) == size
}

func checkServerBoxAgeWork(factor string) error {
	if factor == "" || factor[0] == '0' || strings.IndexFunc(factor, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return ErrFormat
	}
	work, err := strconv.ParseUint(factor, 10, 64)
	if err != nil || work > serverBoxAgeWorkLimit {
		return ErrKDFLimit
	}
	return nil
}
