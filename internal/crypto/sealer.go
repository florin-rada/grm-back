// Package crypto seals secrets at rest with AES-256-GCM
// (see docs/adr/0006-gitlab-api-credentials.md).
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
)

// sealVersion is the leading format byte of every sealed value. It reserves
// room for key rotation; rotation itself is out of scope.
const sealVersion byte = 0x01

// Sealer encrypts and decrypts byte slices with AES-256-GCM.
// Sealed layout: version(1) || nonce(12) || ciphertext+tag.
type Sealer struct {
	aead cipher.AEAD
}

// NewSealer returns a Sealer for a 32-byte key.
func NewSealer(key []byte) (*Sealer, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("crypto: key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("crypto: new cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("crypto: new gcm: %w", err)
	}
	return &Sealer{aead: aead}, nil
}

// Seal encrypts plain with a fresh random nonce.
func (s *Sealer) Seal(plain []byte) ([]byte, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("crypto: read nonce: %w", err)
	}
	out := make([]byte, 0, 1+len(nonce)+len(plain)+s.aead.Overhead())
	out = append(out, sealVersion)
	out = append(out, nonce...)
	return s.aead.Seal(out, nonce, plain, nil), nil
}

// Open decrypts a value produced by Seal. It fails on an unknown version byte,
// a truncated input, or any authentication failure.
func (s *Sealer) Open(sealed []byte) ([]byte, error) {
	ns := s.aead.NonceSize()
	if len(sealed) < 1+ns+s.aead.Overhead() {
		return nil, errors.New("crypto: sealed value too short")
	}
	if sealed[0] != sealVersion {
		return nil, fmt.Errorf("crypto: unsupported sealed version %#x", sealed[0])
	}
	nonce := sealed[1 : 1+ns]
	plain, err := s.aead.Open(nil, nonce, sealed[1+ns:], nil)
	if err != nil {
		return nil, fmt.Errorf("crypto: open: %w", err)
	}
	return plain, nil
}
