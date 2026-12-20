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
	"slices"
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
	// targets are the control targets of this attempt, resolved at its start.
	targets []*target
}

// target is the state of one control target during a snapshot: its own copy of every part and its own manifest.
type target struct {
	tgpool.Target
	// alive is false once an upload to the target failed; a dropped target takes no further file.
	alive bool
	// uploaded holds every file sent to the target so far, to remove them when the target is dropped or the attempt fails.
	uploaded []tgpool.Location
	manifest tgpool.Location
	pinned   bool
}

// live returns the targets that still take files.
func (r *run) live() []*target {
	var out []*target
	for _, t := range r.targets {
		if t.alive {
			out = append(out, t)
		}
	}
	return out
}

// dumped is one stream spooled to the work directory: a database dump or the registry document.
type dumped struct {
	name    string
	path    string
	version int64
}

// stream is a sealed stream whose parts were uploaded to the live targets.
type stream struct {
	name    string
	version int64
	id      string
	parts   []sentPart
}

// sentPart is one sealed part and where each target holds it.
type sentPart struct {
	index         int
	storedSize    int64
	plaintextSize int64
	sha256        string
	// locations maps a control chat id to the location of the part in that chat.
	locations map[int64]tgpool.Location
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

	ms, err := s.take(ctx, r)
	if err == nil {
		err = s.finish(ctx, r, ms)
	}
	if err != nil {
		s.abort(ctx, r, err)
		return err
	}
	s.log.InfoContext(ctx, "snapshot succeeded", "snapshot", id, "databases", len(ms[0].Databases), "targets", len(ms))
	s.retain(ctx)
	return nil
}

// take dumps the databases, exports the registry, uploads every part to every control target, then
// uploads and pins one manifest per target. It returns the manifests of the targets that hold one.
func (s *Service) take(ctx context.Context, r *run) ([]manifest.Manifest, error) {
	if slices.Contains(s.set.Databases, manifest.RegistryName) {
		return nil, fmt.Errorf("a database cannot be named %q: the name is reserved for the registry", manifest.RegistryName)
	}
	targets, err := s.tg.ControlTargets(ctx)
	if err != nil {
		return nil, fmt.Errorf("list control targets: %w", err)
	}
	if len(targets) == 0 {
		return nil, errors.New("no control target can take a snapshot")
	}
	for _, t := range targets {
		r.targets = append(r.targets, &target{Target: t, alive: true})
	}
	if err := os.MkdirAll(r.dir, 0o700); err != nil {
		return nil, fmt.Errorf("create work directory: %w", err)
	}
	dumps, err := s.dumpAll(ctx, r)
	if err != nil {
		return nil, err
	}
	// INV RCV-14: the registry document is exported after every database was dumped.
	reg, err := s.spoolRegistry(ctx, r)
	if err != nil {
		return nil, err
	}

	var streams []stream
	for _, d := range dumps {
		st, err := s.uploadStream(ctx, r, d)
		if err != nil {
			return nil, err
		}
		streams = append(streams, st)
	}
	registry, err := s.uploadStream(ctx, r, reg)
	if err != nil {
		return nil, err
	}

	var manifests []manifest.Manifest
	for _, t := range r.live() {
		m, err := s.publish(ctx, r, t, streams, registry)
		if err != nil {
			s.drop(ctx, r, t, err)
			continue
		}
		manifests = append(manifests, m)
	}
	if len(manifests) == 0 {
		return nil, errors.New("no control target holds a pinned manifest")
	}
	return manifests, nil
}

// publish builds, seals, uploads and pins the manifest of one target. The manifest lists only the parts
// that are stored in the chat of that target.
func (s *Service) publish(ctx context.Context, r *run, t *target, streams []stream, registry stream) (manifest.Manifest, error) {
	// INV RCV-13: the manifest of a control target refers only to parts stored in that target's chat.
	m := manifest.Manifest{FormatVersion: manifest.FormatVersion, SnapshotID: r.id, StartedAt: r.started.UTC()}
	for _, st := range streams {
		m.Databases = append(m.Databases, st.database(t.ChatID))
	}
	m.Registry = registry.database(t.ChatID)
	m.CreatedAt = time.Now().UTC()

	stored, err := manifest.Seal(s.key, m)
	if err != nil {
		return manifest.Manifest{}, err
	}
	if int64(len(stored)) > sealed.StoredSize(int64(s.set.PartBytes)) {
		return manifest.Manifest{}, errors.New("the manifest does not fit in one part")
	}
	// INV RCV-4: the manifest is the last file of a snapshot sent to a target.
	// INV RCV-5: only sealed bytes are sent to Telegram, and the manifest holds no secret.
	st, err := s.tg.PutControl(ctx, t.ChatID, bytes.NewReader(stored))
	if err != nil {
		return manifest.Manifest{}, fmt.Errorf("upload manifest: %w", err)
	}
	t.manifest = st.Location
	t.uploaded = append(t.uploaded, st.Location)
	if err := s.tg.Pin(ctx, st.Location); err != nil {
		return manifest.Manifest{}, fmt.Errorf("pin manifest: %w", err)
	}
	t.pinned = true
	return m, nil
}

// database returns the stream as a manifest entry with the locations of the target in chat chatID.
func (st stream) database(chatID int64) manifest.Database {
	db := manifest.Database{Name: st.name, SchemaVersion: st.version, StreamID: st.id}
	for _, p := range st.parts {
		db.Parts = append(db.Parts, manifest.Part{
			Index:         p.index,
			Location:      p.locations[chatID],
			StoredSize:    p.storedSize,
			PlaintextSize: p.plaintextSize,
			SHA256:        p.sha256,
		})
	}
	return db
}

// drop ends the use of a target for this snapshot: it takes no further file, and what it holds is removed, best effort.
func (s *Service) drop(ctx context.Context, r *run, t *target, cause error) {
	t.alive = false
	s.log.WarnContext(ctx, "control target dropped from a snapshot", "snapshot", r.id, "chat_id", t.ChatID, "bot_id", t.BotID, "err", cause)
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	s.clean(bg, r, t)
}

// clean unpins the manifest of a target and deletes every file sent to it, best effort.
func (s *Service) clean(ctx context.Context, r *run, t *target) {
	if t.pinned {
		if err := s.tg.Unpin(ctx, t.manifest); err != nil {
			s.log.WarnContext(ctx, "unpin manifest of a failed snapshot", "snapshot", r.id, "chat_id", t.ChatID, "err", err)
		}
		t.pinned = false
	}
	for _, loc := range t.uploaded {
		if err := s.tg.Delete(ctx, loc); err != nil {
			s.log.WarnContext(ctx, "delete file of a failed snapshot", "snapshot", r.id, "chat_id", t.ChatID, "err", err)
		}
	}
	t.uploaded = nil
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

// spoolRegistry exports the registry document of tgpool to the work directory. Its schema version is the
// format version that the document declares.
func (s *Service) spoolRegistry(ctx context.Context, r *run) (dumped, error) {
	body, err := s.tg.ExportRegistry(ctx)
	if err != nil {
		return dumped{}, fmt.Errorf("export registry: %w", err)
	}
	defer body.Close()
	path := filepath.Join(r.dir, manifest.RegistryName+".json")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return dumped{}, fmt.Errorf("create registry spool file: %w", err)
	}
	_, err = io.Copy(f, body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return dumped{}, fmt.Errorf("spool registry: %w", err)
	}
	f, err = os.Open(path)
	if err != nil {
		return dumped{}, fmt.Errorf("open registry spool file: %w", err)
	}
	defer f.Close()
	var head struct {
		FormatVersion int64 `json:"format_version"`
	}
	if err := json.NewDecoder(f).Decode(&head); err != nil || head.FormatVersion < 1 {
		return dumped{}, errors.New("the registry document of tgpool has no valid format version")
	}
	return dumped{name: manifest.RegistryName, path: path, version: head.FormatVersion}, nil
}

// uploadStream seals a spooled stream into parts, uploads each part to every live target and removes the spool file.
func (s *Service) uploadStream(ctx context.Context, r *run, d dumped) (stream, error) {
	f, err := os.Open(d.path)
	if err != nil {
		return stream{}, fmt.Errorf("open dump of %s: %w", d.name, err)
	}
	defer f.Close()

	id := uuid.New()
	st := stream{name: d.name, version: d.version, id: id.String()}
	buf := make([]byte, s.set.PartBytes)
	for index := 0; ; index++ {
		n, err := io.ReadFull(f, buf)
		atEnd := errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
		if err != nil && !atEnd {
			return stream{}, fmt.Errorf("read dump of %s: %w", d.name, err)
		}
		if n > 0 {
			part, err := s.uploadPart(ctx, r, id, index, buf[:n])
			if err != nil {
				return stream{}, fmt.Errorf("upload %s part %d: %w", d.name, index, err)
			}
			st.parts = append(st.parts, part)
		}
		if atEnd {
			break
		}
	}
	if len(st.parts) == 0 {
		return stream{}, fmt.Errorf("dump of %s is empty", d.name)
	}
	_ = os.Remove(d.path)
	return st, nil
}

// uploadPart seals plain once as part index of stream and sends the same bytes to every live target in turn.
// A target that fails is dropped; the part fails only when no target is left.
func (s *Service) uploadPart(ctx context.Context, r *run, id uuid.UUID, index int, plain []byte) (sentPart, error) {
	stored, err := sealed.SealChunk(s.key, id, uint32(index), plain)
	if err != nil {
		return sentPart{}, err
	}
	sum := sha256.Sum256(stored)
	part := sentPart{
		index:         index,
		storedSize:    int64(len(stored)),
		plaintextSize: int64(len(plain)),
		sha256:        hex.EncodeToString(sum[:]),
		locations:     make(map[int64]tgpool.Location),
	}
	for _, t := range r.live() {
		// INV RCV-5: only sealed bytes are sent to Telegram.
		st, err := s.tg.PutControl(ctx, t.ChatID, bytes.NewReader(stored))
		if err == nil {
			t.uploaded = append(t.uploaded, st.Location)
			if st.Size != int64(len(stored)) {
				err = fmt.Errorf("tgpool stored %d of %d bytes", st.Size, len(stored))
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return sentPart{}, ctx.Err()
			}
			s.drop(ctx, r, t, err)
			continue
		}
		part.locations[t.ChatID] = st.Location
	}
	if len(part.locations) == 0 || len(r.live()) == 0 {
		return sentPart{}, errors.New("no control target is left to take the part")
	}
	return part, nil
}

// finish records the success of a snapshot that holds a pinned manifest in at least one control target.
func (s *Service) finish(ctx context.Context, r *run, ms []manifest.Manifest) error {
	databases, err := json.Marshal(ms[0].DatabaseRecords())
	if err != nil {
		return fmt.Errorf("encode databases: %w", err)
	}
	parts := []manifest.PartRecord{}
	for _, m := range ms {
		parts = append(parts, m.PartRecords()...)
	}
	partsJSON, err := json.Marshal(parts)
	if err != nil {
		return fmt.Errorf("encode parts: %w", err)
	}
	locations := []tgpool.Location{}
	for _, t := range r.live() {
		if t.pinned {
			locations = append(locations, t.manifest)
		}
	}
	locationsJSON, err := json.Marshal(locations)
	if err != nil {
		return fmt.Errorf("encode manifest locations: %w", err)
	}
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), bookkeepingTimeout)
	defer cancel()
	// INV RCV-3: a snapshot is succeeded only after at least one manifest was uploaded and pinned.
	return s.repo.MarkSucceeded(bg, r.id, databases, partsJSON, locationsJSON)
}

// abort records the failure of a snapshot and removes what it sent to every target, best effort.
func (s *Service) abort(ctx context.Context, r *run, cause error) {
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()

	s.log.WarnContext(ctx, "snapshot failed", "snapshot", r.id, "err", cause)
	if err := s.repo.MarkFailed(bg, r.id, errorText(cause)); err != nil {
		s.log.ErrorContext(ctx, "record snapshot failure", "snapshot", r.id, "err", err)
	}
	for _, t := range r.targets {
		s.clean(bg, r, t)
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
