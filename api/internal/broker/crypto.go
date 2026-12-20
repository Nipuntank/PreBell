// Package broker holds read-only broker connectors (Angel One SmartAPI first) and the at-rest
// encryption of their access tokens. No order-placement code exists or may be added here.
package broker

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

var (
	ErrNoKey      = errors.New("TOKEN_ENC_KEY is not set")
	ErrBadKey     = errors.New("TOKEN_ENC_KEY must be 32 bytes, base64-encoded (openssl rand -base64 32)")
	ErrCiphertext = errors.New("token ciphertext is invalid or was encrypted with another key")
)

// Sealer encrypts broker tokens with AES-256-GCM. Ciphertext layout: version(1) | nonce(12) | sealed.
// The user id is bound as additional data, so a token row copied to another user fails to decrypt.
type Sealer struct{ aead cipher.AEAD }

const sealVersion byte = 1

// NewSealer parses a base64 32-byte key (TOKEN_ENC_KEY).
func NewSealer(b64Key string) (*Sealer, error) {
	b64Key = strings.TrimSpace(b64Key)
	if b64Key == "" {
		return nil, ErrNoKey
	}
	key, err := base64.StdEncoding.DecodeString(b64Key)
	if err != nil || len(key) != 32 {
		return nil, ErrBadKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("aes: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("gcm: %w", err)
	}
	return &Sealer{aead: aead}, nil
}

func (s *Sealer) Seal(plaintext []byte, userID string) ([]byte, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := make([]byte, 0, 1+len(nonce)+len(plaintext)+s.aead.Overhead())
	out = append(out, sealVersion)
	out = append(out, nonce...)
	return s.aead.Seal(out, nonce, plaintext, []byte(userID)), nil
}

func (s *Sealer) Open(ciphertext []byte, userID string) ([]byte, error) {
	ns := s.aead.NonceSize()
	if len(ciphertext) < 1+ns+s.aead.Overhead() || ciphertext[0] != sealVersion {
		return nil, ErrCiphertext
	}
	pt, err := s.aead.Open(nil, ciphertext[1:1+ns], ciphertext[1+ns:], []byte(userID))
	if err != nil {
		return nil, ErrCiphertext
	}
	return pt, nil
}
