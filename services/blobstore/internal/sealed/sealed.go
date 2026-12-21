// Package sealed implements the chunk file format: a small authenticated header
// followed by frames of AES-256-GCM. It depends on nothing but the standard library.
package sealed

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	// HeaderSize is the size of the chunk file header in bytes.
	HeaderSize = 33
	// FrameSize is the plaintext size of every frame except the last one of a chunk.
	FrameSize = 65536
	// TagSize is the size of the GCM tag that ends every sealed frame.
	TagSize = 16
	// KeySize is the size of a data key.
	KeySize = 32

	magic           = "TGS1"
	formatVersion   = 1
	nonceSize       = 12
	noncePrefixSize = 8
	streamIDOffset  = 5
	indexOffset     = 21
	prefixOffset    = 25
)

// ErrCorrupt reports data that fails verification: a bad header, a failed tag,
// a short read or a length mismatch.
var ErrCorrupt = errors.New("sealed: corrupt chunk")

// ErrTag reports a frame whose tag does not verify. An error that wraps it wraps ErrCorrupt too.
var ErrTag = errors.New("failed authentication")

// FrameCount returns the number of frames of a chunk that holds plaintextSize bytes.
func FrameCount(plaintextSize int64) int64 {
	return (plaintextSize + FrameSize - 1) / FrameSize
}

// StoredSize returns the size of the chunk file that holds plaintextSize bytes.
func StoredSize(plaintextSize int64) int64 {
	return HeaderSize + plaintextSize + FrameCount(plaintextSize)*TagSize
}

// frameOffset returns the offset of frame i from the start of the chunk file.
func frameOffset(i int64) int64 {
	return HeaderSize + i*(FrameSize+TagSize)
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("sealed: key must be %d bytes", KeySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("sealed: create cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("sealed: create gcm: %w", err)
	}
	return aead, nil
}

// SealChunk returns the chunk file of plaintext: the header of streamID and index
// followed by the sealed frames. The nonce prefix of the header is random.
func SealChunk(key []byte, streamID [16]byte, index uint32, plaintext []byte) ([]byte, error) {
	if len(plaintext) == 0 {
		return nil, errors.New("sealed: empty chunk")
	}
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	size := int64(len(plaintext))
	out := make([]byte, HeaderSize, StoredSize(size))
	copy(out[:4], magic)
	out[4] = formatVersion
	copy(out[streamIDOffset:], streamID[:])
	binary.BigEndian.PutUint32(out[indexOffset:], index)
	_, _ = rand.Read(out[prefixOffset : prefixOffset+noncePrefixSize])

	// INV BLB-3: the additional data of a frame is the header and the last-frame flag.
	ad := make([]byte, HeaderSize+1)
	copy(ad, out[:HeaderSize])
	var nonce [nonceSize]byte
	copy(nonce[:noncePrefixSize], out[prefixOffset:])
	for i, start := int64(0), int64(0); start < size; i, start = i+1, start+FrameSize {
		end := min(start+FrameSize, size)
		ad[HeaderSize] = 0
		if end == size {
			ad[HeaderSize] = 1
		}
		binary.BigEndian.PutUint32(nonce[noncePrefixSize:], uint32(i))
		out = aead.Seal(out, nonce[:], plaintext[start:end], ad)
	}
	return out, nil
}

// Plan describes how to read a plaintext range of one chunk.
type Plan struct {
	// FirstFrame and LastFrame are the frames that hold the range, inclusive.
	FirstFrame, LastFrame int64
	// StoredStart and StoredEnd delimit the bytes of those frames inside the
	// chunk file: [StoredStart, StoredEnd). The header is not part of them.
	StoredStart, StoredEnd int64
	// Skip is the number of plaintext bytes to drop from the start of the first frame.
	Skip int64
	// Length is the number of plaintext bytes of the range.
	Length int64
}

// PlanRange maps the plaintext range [offset, offset+length) of a chunk with
// plaintextSize bytes to its frames. A length beyond the end is clamped.
func PlanRange(plaintextSize, offset, length int64) (Plan, error) {
	if plaintextSize <= 0 || offset < 0 || offset >= plaintextSize || length <= 0 {
		return Plan{}, errors.New("sealed: range is outside the chunk")
	}
	length = min(length, plaintextSize-offset)
	first := offset / FrameSize
	last := (offset + length - 1) / FrameSize
	return Plan{
		FirstFrame:  first,
		LastFrame:   last,
		StoredStart: frameOffset(first),
		StoredEnd:   min(frameOffset(last+1), StoredSize(plaintextSize)),
		Skip:        offset - first*FrameSize,
		Length:      length,
	}, nil
}

// FrameReader decrypts consecutive frames and yields the plaintext of a range.
// It never hands out the plaintext of a frame that failed verification.
type FrameReader struct {
	aead          cipher.AEAD
	ad            []byte
	nonce         [nonceSize]byte
	src           io.Reader
	plaintextSize int64
	frame         int64
	last          int64
	skip          int64
	remaining     int64
	cipherBuf     []byte
	plainBuf      []byte
	plain         []byte
}

// NewFrameReader returns a reader of the range described by plan. header is the
// chunk file header; it must belong to streamID and index. src yields the stored
// bytes [plan.StoredStart, plan.StoredEnd) of the chunk file.
func NewFrameReader(key, header []byte, streamID [16]byte, index uint32, plaintextSize int64, plan Plan, src io.Reader) (*FrameReader, error) {
	if len(header) != HeaderSize || string(header[:4]) != magic || header[4] != formatVersion {
		return nil, fmt.Errorf("%w: bad header", ErrCorrupt)
	}
	if string(header[streamIDOffset:streamIDOffset+16]) != string(streamID[:]) ||
		binary.BigEndian.Uint32(header[indexOffset:]) != index {
		return nil, fmt.Errorf("%w: header belongs to another chunk", ErrCorrupt)
	}
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	f := &FrameReader{
		aead:          aead,
		ad:            make([]byte, HeaderSize+1),
		src:           src,
		plaintextSize: plaintextSize,
		frame:         plan.FirstFrame,
		last:          plan.LastFrame,
		skip:          plan.Skip,
		remaining:     plan.Length,
		cipherBuf:     make([]byte, FrameSize+TagSize),
		plainBuf:      make([]byte, 0, FrameSize),
	}
	copy(f.ad, header)
	copy(f.nonce[:noncePrefixSize], header[prefixOffset:])
	return f, nil
}

// Prime decrypts the first frame, so that a failure is seen before any plaintext is delivered.
func (f *FrameReader) Prime() error {
	if len(f.plain) == 0 && f.remaining > 0 {
		return f.fill()
	}
	return nil
}

// Read implements io.Reader.
func (f *FrameReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(f.plain) == 0 {
		if f.remaining == 0 {
			return 0, io.EOF
		}
		if err := f.fill(); err != nil {
			return 0, err
		}
	}
	n := copy(p, f.plain)
	f.plain = f.plain[n:]
	f.remaining -= int64(n)
	return n, nil
}

// fill reads, verifies and decrypts the next frame.
func (f *FrameReader) fill() error {
	if f.frame > f.last {
		return fmt.Errorf("%w: missing frame", ErrCorrupt)
	}
	start := f.frame * FrameSize
	plainLen := min(int64(FrameSize), f.plaintextSize-start)
	n := int(plainLen) + TagSize
	if _, err := io.ReadFull(f.src, f.cipherBuf[:n]); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return fmt.Errorf("%w: short frame %d", ErrCorrupt, f.frame)
		}
		return fmt.Errorf("read frame %d: %w", f.frame, err)
	}
	f.ad[HeaderSize] = 0
	if start+plainLen == f.plaintextSize {
		f.ad[HeaderSize] = 1
	}
	binary.BigEndian.PutUint32(f.nonce[noncePrefixSize:], uint32(f.frame))
	// INV BLB-5: a frame is verified before any of its plaintext is handed out.
	pt, err := f.aead.Open(f.plainBuf[:0], f.nonce[:], f.cipherBuf[:n], f.ad)
	if err != nil {
		return fmt.Errorf("%w: frame %d %w", ErrCorrupt, f.frame, ErrTag)
	}
	f.frame++
	if f.skip > 0 {
		pt = pt[f.skip:]
		f.skip = 0
	}
	if int64(len(pt)) > f.remaining {
		pt = pt[:f.remaining]
	}
	f.plain = pt
	return nil
}
