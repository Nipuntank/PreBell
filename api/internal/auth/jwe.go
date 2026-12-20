package auth

// jwe.go — the outer envelope: the signed JWT is encrypted
// as a compact JWE, "dir" + A256GCM, with a 32-byte key from JWE_KEY (64 hex characters). The
// browser holds an opaque blob it can neither read nor alter.
//
// A missing or short key is refused when the service is built (ParseJWEKey at
// startup), never by a panic in the middle of a request.

import (
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/go-jose/go-jose/v4"
)

// ParseJWEKey decodes JWE_KEY: exactly 64 hex characters = 32 bytes for AES-256-GCM.
func ParseJWEKey(hexKey string) ([]byte, error) {
	if hexKey == "" {
		return nil, errors.New("JWE_KEY is not set (generate one: openssl rand -hex 32)")
	}
	key, err := hex.DecodeString(hexKey)
	if err != nil {
		return nil, errors.New("JWE_KEY is not valid hex")
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("JWE_KEY must decode to exactly 32 bytes (64 hex chars), got %d bytes", len(key))
	}
	return key, nil
}

func encryptJWE(key []byte, plain string) (string, error) {
	enc, err := jose.NewEncrypter(jose.A256GCM, jose.Recipient{Algorithm: jose.DIRECT, Key: key}, nil)
	if err != nil {
		return "", err
	}
	obj, err := enc.Encrypt([]byte(plain))
	if err != nil {
		return "", err
	}
	return obj.CompactSerialize()
}

// decryptJWE accepts only compact "dir" + A256GCM; any other header is refused before decryption.
func decryptJWE(key []byte, token string) (string, error) {
	obj, err := jose.ParseEncryptedCompact(token, []jose.KeyAlgorithm{jose.DIRECT}, []jose.ContentEncryption{jose.A256GCM})
	if err != nil {
		return "", err
	}
	plain, err := obj.Decrypt(key)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}
