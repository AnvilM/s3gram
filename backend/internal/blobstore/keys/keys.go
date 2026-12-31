// Package keys derives the key-wrapping key from the master key and wraps the
// data keys of blobs.
package keys

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

const (
	// MasterKeySize is the size of the master key in bytes.
	MasterKeySize = 32
	// DataKeySize is the size of the data key of a blob in bytes.
	DataKeySize = 32

	wrapInfo = "tgs/blob-key-wrap"
)

// Wrapper wraps and unwraps data keys with a key derived from the master key.
// Its errors never contain key material (INV BLB-7).
type Wrapper struct {
	aead cipher.AEAD
}

// New derives the wrapping key from masterKey with HKDF-SHA256 and no salt.
func New(masterKey []byte) (*Wrapper, error) {
	if len(masterKey) != MasterKeySize {
		return nil, fmt.Errorf("master key must be %d bytes", MasterKeySize)
	}
	kek, err := hkdf.Key(sha256.New, masterKey, nil, wrapInfo, DataKeySize)
	if err != nil {
		return nil, fmt.Errorf("derive wrapping key: %w", err)
	}
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm: %w", err)
	}
	return &Wrapper{aead: aead}, nil
}

// NewDataKey returns a fresh random data key.
// INV BLB-4: the data key is random and belongs to one blob only.
func NewDataKey() []byte {
	key := make([]byte, DataKeySize)
	_, _ = rand.Read(key)
	return key
}

// Wrap seals dataKey for the blob id: nonce followed by the ciphertext. The blob
// id is the additional data, so a wrapped key cannot be moved to another blob.
func (w *Wrapper) Wrap(id uuid.UUID, dataKey []byte) []byte {
	nonce := make([]byte, w.aead.NonceSize())
	_, _ = rand.Read(nonce)
	return w.aead.Seal(nonce, nonce, dataKey, id[:])
}

// Unwrap opens a key produced by Wrap for the same blob id.
func (w *Wrapper) Unwrap(id uuid.UUID, wrapped []byte) ([]byte, error) {
	ns := w.aead.NonceSize()
	if len(wrapped) < ns+w.aead.Overhead() {
		return nil, errors.New("wrapped key is too short")
	}
	key, err := w.aead.Open(nil, wrapped[:ns], wrapped[ns:], id[:])
	if err != nil {
		return nil, errors.New("wrapped key failed authentication")
	}
	return key, nil
}
