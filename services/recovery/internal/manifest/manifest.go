// Package manifest defines the snapshot manifest: the sealed document that lists
// every part of a snapshot. It is the last file of a snapshot sent to Telegram.
package manifest

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"time"

	"github.com/google/uuid"

	"project/recovery/internal/clients/tgpool"
	"project/recovery/internal/sealed"
	"project/recovery/internal/unseal"
)

// FormatVersion is the version of the manifest document.
const FormatVersion = 1

// MaxPartPlaintext is the largest plaintext of one part: a stored part stays below the 20,000,000 bytes a bot can download.
const MaxPartPlaintext = 19 << 20

var databaseName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// RegistryName is the name of the registry stream of a snapshot; no dumped database may have it.
const RegistryName = "registry"

// Manifest describes one snapshot as stored in one control target: every location in it is in that target's chat.
// It holds no bot token and no secret.
type Manifest struct {
	FormatVersion int    `json:"format_version"`
	SnapshotID    string `json:"snapshot_id"`
	// StartedAt is read from the recovery database clock before the first dump begins.
	StartedAt time.Time  `json:"started_at"`
	CreatedAt time.Time  `json:"created_at"`
	Databases []Database `json:"databases"`
	// Registry is the registry document of tgpool, sealed like a dump. It is not a database: it is not restored
	// with pg_restore. Its name is RegistryName and its schema version is the format version of the document.
	Registry Database `json:"registry"`
}

// Database is one dumped database, in dump order.
type Database struct {
	Name          string `json:"name"`
	SchemaVersion int64  `json:"schema_version"`
	// StreamID is the UUID that every part of this dump carries in its header.
	StreamID string `json:"stream_id"`
	Parts    []Part `json:"parts"`
}

// Part is one sealed part of a dump.
type Part struct {
	// Index is the part number and the chunk index of its header.
	Index         int             `json:"index"`
	Location      tgpool.Location `json:"location"`
	StoredSize    int64           `json:"stored_size"`
	PlaintextSize int64           `json:"plaintext_size"`
	// SHA256 is the lowercase hex hash of the stored bytes.
	SHA256 string `json:"sha256"`
}

// DatabaseRecord is one entry of the databases column of a snapshot row.
type DatabaseRecord struct {
	Name          string `json:"name"`
	SchemaVersion int64  `json:"schema_version"`
}

// PartRecord is one entry of the parts column of a snapshot row: where a part is, for retention.
type PartRecord struct {
	Database   string          `json:"database"`
	Index      int             `json:"index"`
	Location   tgpool.Location `json:"location"`
	StoredSize int64           `json:"stored_size"`
}

// DatabaseRecords returns the databases column of the snapshot row.
func (m Manifest) DatabaseRecords() []DatabaseRecord {
	out := make([]DatabaseRecord, 0, len(m.Databases))
	for _, d := range m.Databases {
		out = append(out, DatabaseRecord{Name: d.Name, SchemaVersion: d.SchemaVersion})
	}
	return out
}

// PartRecords returns the parts column of the snapshot row: the parts of every dump and of the registry stream.
func (m Manifest) PartRecords() []PartRecord {
	out := []PartRecord{}
	for _, d := range append(slices.Clone(m.Databases), m.Registry) {
		for _, p := range d.Parts {
			out = append(out, PartRecord{Database: d.Name, Index: p.Index, Location: p.Location, StoredSize: p.StoredSize})
		}
	}
	return out
}

// Seal encodes m and seals it as a single part: the stream id is the snapshot id and the chunk index is 0.
func Seal(key []byte, m Manifest) ([]byte, error) {
	id, err := uuid.Parse(m.SnapshotID)
	if err != nil {
		return nil, fmt.Errorf("snapshot id: %w", err)
	}
	doc, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("encode manifest: %w", err)
	}
	stored, err := sealed.SealChunk(key, id, 0, doc)
	if err != nil {
		return nil, fmt.Errorf("seal manifest: %w", err)
	}
	return stored, nil
}

// Open verifies and decodes a sealed manifest. The stream id in its header is the snapshot id.
func Open(key, stored []byte) (Manifest, error) {
	plaintextSize, err := unseal.PlaintextSize(int64(len(stored)))
	if err != nil {
		return Manifest{}, err
	}
	stream, err := unseal.StreamID(stored)
	if err != nil {
		return Manifest{}, err
	}
	var doc bytes.Buffer
	if err := unseal.Open(key, stream, 0, plaintextSize, stored, &doc); err != nil {
		return Manifest{}, fmt.Errorf("open manifest: %w", err)
	}
	dec := json.NewDecoder(&doc)
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("decode manifest: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Manifest{}, errors.New("decode manifest: trailing data")
	}
	if err := m.validate(stream); err != nil {
		return Manifest{}, fmt.Errorf("invalid manifest: %w", err)
	}
	return m, nil
}

// validate checks the manifest against the snapshot id of its header and the limits of the format.
func (m Manifest) validate(snapshot uuid.UUID) error {
	if m.FormatVersion != FormatVersion {
		return fmt.Errorf("format version %d is not supported", m.FormatVersion)
	}
	if m.SnapshotID != snapshot.String() {
		return errors.New("snapshot id differs from the header")
	}
	if len(m.Databases) == 0 {
		return errors.New("no databases")
	}
	seen := map[string]bool{}
	for _, d := range m.Databases {
		if !databaseName.MatchString(d.Name) || seen[d.Name] {
			return fmt.Errorf("database name %q is not valid or is listed twice", d.Name)
		}
		seen[d.Name] = true
		if d.Name == RegistryName {
			return fmt.Errorf("database name %q is reserved for the registry", d.Name)
		}
		if err := d.validate(); err != nil {
			return fmt.Errorf("database %s: %w", d.Name, err)
		}
	}
	if m.Registry.Name != RegistryName {
		return fmt.Errorf("registry stream is named %q", m.Registry.Name)
	}
	if m.Registry.SchemaVersion < 1 {
		return errors.New("registry format version is not valid")
	}
	if err := m.Registry.validate(); err != nil {
		return fmt.Errorf("registry: %w", err)
	}
	return nil
}

func (d Database) validate() error {
	if id, err := uuid.Parse(d.StreamID); err != nil || id.String() != d.StreamID {
		return errors.New("stream id is not a canonical UUID")
	}
	if d.SchemaVersion < 0 || len(d.Parts) == 0 {
		return errors.New("schema version or parts are not valid")
	}
	for i, p := range d.Parts {
		if p.Index != i {
			return fmt.Errorf("part %d has index %d", i, p.Index)
		}
		if p.PlaintextSize < 1 || p.PlaintextSize > MaxPartPlaintext || p.StoredSize != sealed.StoredSize(p.PlaintextSize) {
			return fmt.Errorf("part %d has an invalid size", i)
		}
		if sum, err := hex.DecodeString(p.SHA256); err != nil || len(sum) != 32 || hex.EncodeToString(sum) != p.SHA256 {
			return fmt.Errorf("part %d has an invalid hash", i)
		}
	}
	return nil
}
