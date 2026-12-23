// Package channel runs standard TLS 1.3 inside a WebSocket, so that whoever
// carries the connection sees only ciphertext, even over plain HTTP.
//
// The code reaches the client over a second channel: a person copies it. With it,
// each end can tell whether the public key that arrives over the first channel
// really belongs to the other. No certificate authority is involved, and the
// code itself is never sent.
package channel

import (
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"math/big"
	"strings"
	"time"
)

// Code is the one secret the two ends share. Whoever has it can connect, and
// can pose as either end.
type Code string

const codeAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"

// NewCode returns a random code with at least 128 bits of randomness.
func NewCode() Code { return Code(rand.Text()) }

// ParseCode checks that s looks like something NewCode made. Someone who
// connects to the server can test guesses offline against the key it shows, so
// a code a person made up would not be safe.
func ParseCode(s string) (Code, error) {
	s = strings.TrimSpace(s)
	if len(s) != len(NewCode()) || strings.Trim(s, codeAlphabet) != "" {
		return "", errors.New("not a code printed by the server")
	}
	return Code(s), nil
}

// The two ends get different keys, so that neither can be answered with its own
// messages.
const (
	serverRole = "mcp-over-tunnel-e2ee server"
	clientRole = "mcp-over-tunnel-e2ee client"
)

func (c Code) key(role string) (ed25519.PrivateKey, error) {
	seed, err := hkdf.Key(sha256.New, []byte(c), nil, role, ed25519.SeedSize)
	if err != nil {
		return nil, err
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// certificate wraps the key, because TLS carries public keys in certificates.
// Nothing in it but the key is ever checked.
func certificate(key ed25519.PrivateKey) (tls.Certificate, error) {
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Unix(0, 0),
		NotAfter:     time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, err
}
