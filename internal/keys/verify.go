package keys

import (
	"bytes"
	"crypto/dsa"
	"crypto/ed25519"
	"encoding/pem"
	"math/big"

	"golang.org/x/crypto/ssh"
)

// VerifiedPublicKey checks a private key returned by the SSH parser against
// its encoded key. It uses the parsed private material without reopening it.
func VerifiedPublicKey(raw any, encoded []byte) (ssh.PublicKey, error) {
	blk, _ := pem.Decode(encoded)
	if blk == nil {
		return nil, ErrNotAKey
	}
	return verifiedPublicOf(raw, blk)
}

func verifiedPublicOf(raw any, blk *pem.Block) (ssh.PublicKey, error) {
	private, isEd25519 := raw.(ed25519.PrivateKey)
	if p, ok := raw.(*ed25519.PrivateKey); ok {
		if p == nil {
			return nil, ErrCorrupt
		}
		private, isEd25519 = *p, true
	}
	if isEd25519 && len(private) != ed25519.PrivateKeySize {
		return nil, ErrCorrupt
	}
	pub, err := publicOf(raw)
	if err != nil {
		return nil, err
	}
	if isEd25519 {
		// The parsed key's Public method reads the cached public half.
		derived := ed25519.NewKeyFromSeed(private[:ed25519.SeedSize])
		defer clear(derived)
		actual, err := ssh.NewPublicKey(derived.Public())
		if err != nil || !bytes.Equal(actual.Marshal(), pub.Marshal()) {
			return nil, ErrCorrupt
		}
	}
	if key, ok := raw.(*dsa.PrivateKey); ok {
		// publicOf already checked the sizes of P and Q and that 0 < G < P.
		if key.X.Sign() <= 0 || key.X.Cmp(key.Q) >= 0 || key.G.BitLen() < 2 ||
			key.Y.Sign() <= 0 || key.Y.Cmp(key.P) >= 0 ||
			new(big.Int).Exp(key.G, key.X, key.P).Cmp(key.Y) != 0 {
			return nil, ErrCorrupt
		}
	}
	if blk.Type == "OPENSSH PRIVATE KEY" && !matchesOpenSSHHeader(blk.Bytes, pub) {
		return nil, ErrCorrupt
	}
	return pub, nil
}

func matchesOpenSSHHeader(data []byte, public ssh.PublicKey) bool {
	body, ok := bytes.CutPrefix(data, []byte("openssh-key-v1\x00"))
	if !ok {
		return false
	}
	var envelope struct {
		Cipher, KDF, Options string
		NumKeys              uint32
		Public               []byte
		Rest                 []byte `ssh:"rest"`
	}
	if err := ssh.Unmarshal(body, &envelope); err != nil || envelope.NumKeys != 1 {
		return false
	}
	declared, err := ssh.ParsePublicKey(envelope.Public)
	return err == nil && bytes.Equal(declared.Marshal(), public.Marshal())
}
