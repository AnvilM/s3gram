// Package keys derives the snapshot key from the master key.
package keys

import (
	"crypto/hkdf"
	"crypto/sha256"
	"fmt"
)

const (
	// MasterKeySize is the size of the master key in bytes.
	MasterKeySize = 32
	// SnapshotKeySize is the size of the key that seals snapshots in bytes.
	SnapshotKeySize = 32

	snapshotInfo = "tgs/snapshot"
)

// SnapshotKey derives the snapshot key from masterKey with HKDF-SHA256 and no salt.
// Its errors never contain key material.
func SnapshotKey(masterKey []byte) ([]byte, error) {
	if len(masterKey) != MasterKeySize {
		return nil, fmt.Errorf("master key must be %d bytes", MasterKeySize)
	}
	key, err := hkdf.Key(sha256.New, masterKey, nil, snapshotInfo, SnapshotKeySize)
	if err != nil {
		return nil, fmt.Errorf("derive snapshot key: %w", err)
	}
	return key, nil
}
