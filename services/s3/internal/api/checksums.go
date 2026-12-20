package api

import (
	"bytes"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"hash"
	"hash/crc32"
	"hash/crc64"
	"io"
	"net/http"
	"strings"

	"project/s3/internal/s3err"
	"project/s3/internal/service"
)

const (
	checksumPrefix = "x-amz-checksum-"
	unsignedMode   = "UNSIGNED-PAYLOAD"
	streamingMode  = "STREAMING-"
)

var (
	castagnoli = crc32.MakeTable(crc32.Castagnoli)
	nvmeTable  = crc64.MakeTable(0x9a6c9329ac4bc9b5)
)

// checksumAlg is a checksum algorithm of the x-amz-checksum-<name> headers.
type checksumAlg struct {
	name string
	// size is the length of the digest in bytes.
	size int
	// newHash is nil for SHA-256, which blobstore computes while it stores the blob.
	newHash func() hash.Hash
}

var checksumAlgs = []checksumAlg{
	{name: "crc32", size: crc32.Size, newHash: func() hash.Hash { return crc32.NewIEEE() }},
	{name: "crc32c", size: crc32.Size, newHash: func() hash.Hash { return crc32.New(castagnoli) }},
	{name: "crc64nvme", size: crc64.Size, newHash: func() hash.Hash { return crc64.New(nvmeTable) }},
	{name: "sha1", size: sha1.Size, newHash: sha1.New},
	{name: "sha256", size: sha256.Size},
}

// integrity holds what a client declared about the payload of a put and checks
// it against the digests of what was stored.
type integrity struct {
	// md5 is the decoded Content-MD5, nil when absent.
	md5 []byte
	// sha256 is the payload hash of x-amz-content-sha256 when it is a digest, nil otherwise.
	sha256 []byte
	// declared holds the checksums sent in headers, by algorithm name.
	declared map[string][]byte
	// announced holds the algorithms whose checksum comes in the trailer (x-amz-trailer).
	announced map[string]bool
	// hashers hash the stream here for the algorithms that blobstore does not compute.
	hashers map[string]hash.Hash
}

// newIntegrity reads the integrity headers of a put.
func newIntegrity(h http.Header) (*integrity, error) {
	in := &integrity{
		declared:  map[string][]byte{},
		announced: map[string]bool{},
		hashers:   map[string]hash.Hash{},
	}
	if v := strings.TrimSpace(h.Get("Content-MD5")); v != "" {
		sum, err := base64.StdEncoding.DecodeString(v)
		if err != nil || len(sum) != md5.Size {
			return nil, s3err.New(s3err.InvalidDigest, "The Content-MD5 you specified was invalid.")
		}
		in.md5 = sum
	}
	if v := strings.TrimSpace(h.Get("x-amz-content-sha256")); v != "" && v != unsignedMode && !strings.HasPrefix(v, streamingMode) {
		sum, err := hex.DecodeString(v)
		if err != nil || len(sum) != sha256.Size {
			return nil, invalidArgument("x-amz-content-sha256 must be UNSIGNED-PAYLOAD, a STREAMING- mode or a valid SHA-256 digest.")
		}
		in.sha256 = sum
	}
	for _, v := range h.Values("x-amz-trailer") {
		for _, name := range strings.Split(v, ",") {
			name = strings.ToLower(strings.TrimSpace(name))
			if alg, ok := strings.CutPrefix(name, checksumPrefix); ok && knownAlg(alg) {
				in.announced[alg] = true
			}
		}
	}
	for _, alg := range checksumAlgs {
		if v := strings.TrimSpace(h.Get(checksumPrefix + alg.name)); v != "" {
			sum, err := decodeChecksum(v, alg.size)
			if err != nil {
				return nil, err
			}
			in.declared[alg.name] = sum
		}
		_, declared := in.declared[alg.name]
		if alg.newHash != nil && (declared || in.announced[alg.name]) {
			in.hashers[alg.name] = alg.newHash()
		}
	}
	return in, nil
}

func knownAlg(name string) bool {
	for _, alg := range checksumAlgs {
		if alg.name == name {
			return true
		}
	}
	return false
}

// decodeChecksum decodes a base64 checksum value of the given digest size.
func decodeChecksum(v string, size int) ([]byte, error) {
	sum, err := base64.StdEncoding.DecodeString(v)
	if err != nil || len(sum) != size {
		return nil, s3err.New(s3err.InvalidDigest, "The checksum you specified was invalid.")
	}
	return sum, nil
}

// tee returns a reader that feeds the stream into the hashers that are needed.
func (in *integrity) tee(body io.Reader) io.Reader {
	if len(in.hashers) == 0 {
		return body
	}
	writers := make([]io.Writer, 0, len(in.hashers))
	for _, h := range in.hashers {
		writers = append(writers, h)
	}
	return io.TeeReader(body, io.MultiWriter(writers...))
}

// verify compares the declared digests with the digests of the stored
// plaintext. trailer holds the trailer lines of an aws-chunked body, by lower-case name.
func (in *integrity) verify(d service.Digests, trailer map[string]string) error {
	if in.md5 != nil && !bytes.Equal(in.md5, d.MD5) {
		return s3err.New(s3err.BadDigest, "The Content-MD5 you specified did not match what we received.")
	}
	if in.sha256 != nil && !bytes.Equal(in.sha256, d.SHA256) {
		return s3err.New(s3err.XAmzContentSHA256Mismatch, "The provided 'x-amz-content-sha256' header does not match what was computed.")
	}
	for _, alg := range checksumAlgs {
		want, declared := in.declared[alg.name]
		if !declared {
			if !in.announced[alg.name] {
				continue
			}
			raw, sent := trailer[checksumPrefix+alg.name]
			if !sent {
				return invalidArgument("The trailing checksum %s%s was announced but not sent.", checksumPrefix, alg.name)
			}
			var err error
			if want, err = decodeChecksum(raw, alg.size); err != nil {
				return err
			}
		}
		got := d.SHA256
		if alg.newHash != nil {
			got = in.hashers[alg.name].Sum(nil)
		}
		if !bytes.Equal(want, got) {
			return s3err.Newf(s3err.BadDigest, "The %s%s you specified did not match the calculated checksum.", checksumPrefix, alg.name)
		}
	}
	return nil
}
