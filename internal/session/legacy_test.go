package session

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// rsaOnlySigner hides the AlgorithmSigner methods of its host key, so a
// server offers the key as ssh-rsa only, as an old device does.
type rsaOnlySigner struct{ ssh.Signer }

// legacyServer starts an SSH server that only speaks ssh-rsa host keys,
// the diffie-hellman-group1-sha1 key exchange, aes128-cbc ciphers and
// hmac-sha1 MACs.
func legacyServer(t *testing.T) (string, ssh.PublicKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(m ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if m.User() == "demo" && string(pw) == "secret" {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
		Config: ssh.Config{
			KeyExchanges: []string{ssh.InsecureKeyExchangeDH1SHA1},
			Ciphers:      []string{ssh.InsecureCipherAES128CBC},
			MACs:         []string{ssh.HMACSHA1},
		},
	}
	cfg.AddHostKey(rsaOnlySigner{signer})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			c.Close()
		}
	})
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, nc)
			mu.Unlock()
			go func() {
				sc, chans, reqs, err := ssh.NewServerConn(nc, cfg)
				if err != nil {
					nc.Close()
					return
				}
				go ssh.DiscardRequests(reqs)
				go func() {
					for ch := range chans {
						ch.Reject(ssh.UnknownChannelType, "")
					}
				}()
				sc.Wait()
				sc.Close()
			}()
		}
	}()
	return ln.Addr().String(), signer.PublicKey()
}

// TestLegacyAlgorithmsDial: a legacy-only server refuses the default
// algorithms and accepts a connection with LegacyAlgorithms on.
func TestLegacyAlgorithmsDial(t *testing.T) {
	addr, pub := legacyServer(t)
	base := Config{
		Addr: addr, User: "demo", HostKey: ssh.FixedHostKey(pub),
		Credentials: password("secret"), Timeout: 3 * time.Second,
	}
	if c, err := Dial(context.Background(), base); err == nil {
		c.Close()
		t.Fatal("connected to a legacy-only server without LegacyAlgorithms")
	}
	base.LegacyAlgorithms = true
	c, err := Dial(context.Background(), base)
	if err != nil {
		t.Fatalf("legacy dial: %v", err)
	}
	c.Close()
}

// TestLegacyAlgorithmsOffered: legacy mode appends the old host key,
// key exchange, cipher and MAC algorithms to the modern ones.
func TestLegacyAlgorithmsOffered(t *testing.T) {
	hostKeys, cfg := legacyAlgorithms()
	for _, want := range []string{ssh.KeyAlgoRSA, ssh.KeyAlgoED25519} {
		if !slices.Contains(hostKeys, want) {
			t.Errorf("host key %q not offered: %v", want, hostKeys)
		}
	}
	for _, want := range []string{ssh.InsecureKeyExchangeDH14SHA1, ssh.InsecureKeyExchangeDH1SHA1, ssh.KeyExchangeCurve25519} {
		if !slices.Contains(cfg.KeyExchanges, want) {
			t.Errorf("key exchange %q not offered: %v", want, cfg.KeyExchanges)
		}
	}
	for _, want := range []string{ssh.InsecureCipherAES128CBC, ssh.CipherAES128GCM} {
		if !slices.Contains(cfg.Ciphers, want) {
			t.Errorf("cipher %q not offered: %v", want, cfg.Ciphers)
		}
	}
	for _, want := range []string{ssh.HMACSHA1, ssh.HMACSHA256ETM} {
		if !slices.Contains(cfg.MACs, want) {
			t.Errorf("MAC %q not offered: %v", want, cfg.MACs)
		}
	}
}
