// Package keys seals the bot tokens of the registry with a key derived from the master key.
package keys

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
)

const (
	// MasterKeySize is the size of the master key in bytes.
	MasterKeySize = 32

	sealInfo = "tgs/pool-token"
)

// Sealer seals and opens bot tokens. Its errors never contain key material or tokens.
type Sealer struct {
	aead cipher.AEAD
}

// New derives the token key from masterKey with HKDF-SHA256 and no salt.
// INV TGP-10: a token is stored only sealed with AES-256-GCM under a key derived from the master key; the decimal bot id is the additional data.
func New(masterKey []byte) (*Sealer, error) {
	if len(masterKey) != MasterKeySize {
		return nil, fmt.Errorf("master key must be %d bytes", MasterKeySize)
	}
	key, err := hkdf.Key(sha256.New, masterKey, nil, sealInfo, MasterKeySize)
	if err != nil {
		return nil, fmt.Errorf("derive token key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm: %w", err)
	}
	return &Sealer{aead: aead}, nil
}

// Seal returns the nonce followed by the ciphertext of token. The bot id is the
// additional data, so a sealed token cannot be moved to another bot.
func (s *Sealer) Seal(botID int64, token string) ([]byte, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, errors.New("read random nonce")
	}
	return s.aead.Seal(nonce, nonce, []byte(token), additionalData(botID)), nil
}

// Open returns the token of a value produced by Seal for the same bot id.
func (s *Sealer) Open(botID int64, sealed []byte) (string, error) {
	ns := s.aead.NonceSize()
	if len(sealed) < ns+s.aead.Overhead() {
		return "", errors.New("sealed token is too short")
	}
	token, err := s.aead.Open(nil, sealed[:ns], sealed[ns:], additionalData(botID))
	if err != nil {
		return "", errors.New("sealed token failed authentication")
	}
	return string(token), nil
}

func additionalData(botID int64) []byte { return []byte(strconv.FormatInt(botID, 10)) }
