// Package secrets encrypts the secrets of access keys with a key derived from the master key.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
)

// keyInfo is the HKDF info string of the key that protects access key secrets.
const keyInfo = "tgs/iam-secret"

// Box seals and opens access key secrets.
type Box struct {
	aead cipher.AEAD
}

// NewBox derives the secret-encryption key from the 32-byte master key.
func NewBox(masterKey []byte) (*Box, error) {
	if len(masterKey) != 32 {
		return nil, errors.New("master key must be 32 bytes")
	}
	key, err := hkdf.Key(sha256.New, masterKey, nil, keyInfo, 32)
	if err != nil {
		return nil, fmt.Errorf("derive secret key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm: %w", err)
	}
	return &Box{aead: aead}, nil
}

// Seal encrypts the secret of the access key id; the id is the additional data,
// so a ciphertext cannot be moved to another key.
func (b *Box) Seal(keyID, secret string) ([]byte, error) {
	// INV IAM-1: a secret is stored encrypted, never hashed, because SigV4 needs the secret itself.
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("read random nonce: %w", err)
	}
	return b.aead.Seal(nonce, nonce, []byte(secret), []byte(keyID)), nil
}

// Open decrypts the secret of the access key id.
func (b *Box) Open(keyID string, sealed []byte) (string, error) {
	n := b.aead.NonceSize()
	if len(sealed) < n+b.aead.Overhead() {
		return "", errors.New("sealed secret is too short")
	}
	plain, err := b.aead.Open(nil, sealed[:n], sealed[n:], []byte(keyID))
	if err != nil {
		return "", errors.New("open sealed secret: authentication failed")
	}
	return string(plain), nil
}
