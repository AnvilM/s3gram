package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"project/recovery/internal/clients/tgpool"
	"project/recovery/internal/manifest"
	"project/recovery/internal/sealed"
)

const (
	// bookkeepingTimeout bounds the database write that records a success; a cancelled snapshot context must not cut it.
	bookkeepingTimeout = time.Minute
	// cleanupTimeout bounds the best-effort removal of the files of a failed snapshot and the retention round.
	cleanupTimeout = 2 * time.Minute
	// maxErrorText bounds the error text stored with a failed snapshot.
	maxErrorText = 500
)

// run is the state of one snapshot attempt.
type run struct {
	id      string
	started time.Time
	dir     string
	// uploaded holds every file sent to Telegram so far, to remove them when the attempt fails.
	uploaded []tgpool.Location
	manifest tgpool.Location
	pinned   bool
}

// dumped is one dump spooled to the work directory.
type dumped struct {
	name    string
	path    string
	version int64
}

// Snapshot takes one snapshot and waits for its end. It returns the snapshot id.
func (s *Service) Snapshot(ctx context.Context, trigger string) (string, error) {
	id := uuid.NewString()
	// INV RCV-6: started_at is read from the database clock before the first dump begins.
	started, err := s.repo.StartSnapshot(ctx, id, trigger)
	if err != nil {
		return "", err
	}
	return id, s.execute(ctx, id, started)
}

// execute runs the snapshot whose running row exists. Its failure is recorded in the row and returned.
func (s *Service) execute(ctx context.Context, id string, started time.Time) error {
	r := &run{id: id, started: started, dir: filepath.Join(s.set.WorkDir, workPrefix+id)}
	defer os.RemoveAll(r.dir)

	m, err := s.take(ctx, r)
	if err == nil {
		err = s.finish(ctx, r, m)
	}
	if err != nil {
		s.abort(ctx, r, err)
		return err
	}
	s.log.InfoContext(ctx, "snapshot succeeded", "snapshot", id, "databases", len(m.Databases))
	s.retain(ctx)
	return nil
}

// take dumps the databases, uploads the parts, then uploads and pins the manifest.
func (s *Service) take(ctx context.Context, r *run) (manifest.Manifest, error) {
	if err := os.MkdirAll(r.dir, 0o700); err != nil {
		return manifest.Manifest{}, fmt.Errorf("create work directory: %w", err)
	}
	dumps, err := s.dumpAll(ctx, r)
	if err != nil {
		return manifest.Manifest{}, err
	}

	m := manifest.Manifest{FormatVersion: manifest.FormatVersion, SnapshotID: r.id, StartedAt: r.started.UTC()}
	for _, d := range dumps {
		db, err := s.uploadDump(ctx, r, d)
		if err != nil {
			return manifest.Manifest{}, err
		}
		m.Databases = append(m.Databases, db)
	}
	m.CreatedAt = time.Now().UTC()

	stored, err := manifest.Seal(s.key, m)
	if err != nil {
		return manifest.Manifest{}, err
	}
	if int64(len(stored)) > sealed.StoredSize(int64(s.set.PartBytes)) {
		return manifest.Manifest{}, errors.New("the manifest does not fit in one part")
	}
	// INV RCV-4: the manifest is the last file of a snapshot sent to Telegram.
	// INV RCV-5: only sealed bytes are sent to Telegram, and the manifest holds no secret.
	st, err := s.tg.PutControl(ctx, bytes.NewReader(stored))
	if err != nil {
		return manifest.Manifest{}, fmt.Errorf("upload manifest: %w", err)
	}
	r.manifest = st.Location
	r.uploaded = append(r.uploaded, st.Location)
	if err := s.tg.Pin(ctx, st.Location); err != nil {
		return manifest.Manifest{}, fmt.Errorf("pin manifest: %w", err)
	}
	r.pinned = true
	return m, nil
}

// dumpAll spools the dump of every database, one after another.
func (s *Service) dumpAll(ctx context.Context, r *run) ([]dumped, error) {
	out := make([]dumped, 0, len(s.set.Databases))
	// INV RCV-2: databases are dumped one after another in the configured order, s3 before blobstore.
	for _, name := range s.set.Databases {
		path := filepath.Join(r.dir, name+".dump")
		version, err := s.dumper.Dump(ctx, name, path)
		if err != nil {
			return nil, err
		}
		out = append(out, dumped{name: name, path: path, version: version})
	}
	return out, nil
}

// uploadDump seals a spooled dump into parts, uploads them and removes the spool file.
func (s *Service) uploadDump(ctx context.Context, r *run, d dumped) (manifest.Database, error) {
	f, err := os.Open(d.path)
	if err != nil {
		return manifest.Database{}, fmt.Errorf("open dump of %s: %w", d.name, err)
	}
	defer f.Close()

	stream := uuid.New()
	db := manifest.Database{Name: d.name, SchemaVersion: d.version, StreamID: stream.String()}
	buf := make([]byte, s.set.PartBytes)
	for index := 0; ; index++ {
		n, err := io.ReadFull(f, buf)
		atEnd := errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
		if err != nil && !atEnd {
			return manifest.Database{}, fmt.Errorf("read dump of %s: %w", d.name, err)
		}
		if n > 0 {
			part, err := s.uploadPart(ctx, r, stream, index, buf[:n])
			if err != nil {
				return manifest.Database{}, fmt.Errorf("upload %s part %d: %w", d.name, index, err)
			}
			db.Parts = append(db.Parts, part)
		}
		if atEnd {
			break
		}
	}
	if len(db.Parts) == 0 {
		return manifest.Database{}, fmt.Errorf("dump of %s is empty", d.name)
	}
	_ = os.Remove(d.path)
	return db, nil
}

// uploadPart seals plain as part index of stream and sends it to the control chat.
func (s *Service) uploadPart(ctx context.Context, r *run, stream uuid.UUID, index int, plain []byte) (manifest.Part, error) {
	stored, err := sealed.SealChunk(s.key, stream, uint32(index), plain)
	if err != nil {
		return manifest.Part{}, err
	}
	sum := sha256.Sum256(stored)
	// INV RCV-5: only sealed bytes are sent to Telegram.
	st, err := s.tg.PutControl(ctx, bytes.NewReader(stored))
	if err != nil {
		return manifest.Part{}, err
	}
	r.uploaded = append(r.uploaded, st.Location)
	if st.Size != int64(len(stored)) {
		return manifest.Part{}, fmt.Errorf("tgpool stored %d of %d bytes", st.Size, len(stored))
	}
	return manifest.Part{
		Index:         index,
		Location:      st.Location,
		StoredSize:    int64(len(stored)),
		PlaintextSize: int64(len(plain)),
		SHA256:        hex.EncodeToString(sum[:]),
	}, nil
}

// finish records the success of a snapshot whose manifest was uploaded and pinned.
func (s *Service) finish(ctx context.Context, r *run, m manifest.Manifest) error {
	databases, err := json.Marshal(m.DatabaseRecords())
	if err != nil {
		return fmt.Errorf("encode databases: %w", err)
	}
	parts, err := json.Marshal(m.PartRecords())
	if err != nil {
		return fmt.Errorf("encode parts: %w", err)
	}
	location, err := json.Marshal(r.manifest)
	if err != nil {
		return fmt.Errorf("encode manifest location: %w", err)
	}
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), bookkeepingTimeout)
	defer cancel()
	// INV RCV-3: a snapshot is succeeded only after its manifest was uploaded and pinned.
	return s.repo.MarkSucceeded(bg, r.id, databases, parts, location)
}

// abort records the failure of a snapshot and removes what it sent to Telegram, best effort.
func (s *Service) abort(ctx context.Context, r *run, cause error) {
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()

	s.log.WarnContext(ctx, "snapshot failed", "snapshot", r.id, "err", cause)
	if err := s.repo.MarkFailed(bg, r.id, errorText(cause)); err != nil {
		s.log.ErrorContext(ctx, "record snapshot failure", "snapshot", r.id, "err", err)
	}
	if r.pinned {
		if err := s.tg.Unpin(bg, r.manifest); err != nil {
			s.log.WarnContext(ctx, "unpin manifest of a failed snapshot", "snapshot", r.id, "err", err)
		}
	}
	for _, loc := range r.uploaded {
		if err := s.tg.Delete(bg, loc); err != nil {
			s.log.WarnContext(ctx, "delete file of a failed snapshot", "snapshot", r.id, "err", err)
		}
	}
}

// errorText shortens an error to the text stored with a failed snapshot. Errors of the
// service never contain a secret (INV RCV-9).
func errorText(err error) string {
	text := strings.ReplaceAll(err.Error(), "\x00", "")
	if len(text) > maxErrorText {
		text = text[:maxErrorText]
	}
	return strings.ToValidUTF8(text, "")
}
