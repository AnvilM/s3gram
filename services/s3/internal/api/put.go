package api

import (
	"io"
	"net/http"
	"strconv"
	"strings"

	"project/s3/internal/repo"
	"project/s3/internal/service"
)

const (
	// defaultContentType is the type of an object that was put without one.
	defaultContentType = "binary/octet-stream"
	// metaPrefix starts the headers of the user metadata.
	metaPrefix = "x-amz-meta-"
	// maxMetadataBytes bounds the user metadata of an object: names and values together.
	maxMetadataBytes = 2048

	streamUnsignedTrailer = "STREAMING-UNSIGNED-PAYLOAD-TRAILER"
	streamSigned          = "STREAMING-AWS4-HMAC-SHA256-PAYLOAD"
	streamSignedTrailer   = "STREAMING-AWS4-HMAC-SHA256-PAYLOAD-TRAILER"
	awsChunkedEncoding    = "aws-chunked"
)

// storedHeaders are the standard headers that an object keeps.
var storedHeaders = []string{"Cache-Control", "Content-Disposition", "Content-Encoding", "Content-Language", "Expires"}

// putRequest is a PutObject request prepared for the service: the stored
// attributes, the plaintext stream and the integrity check.
type putRequest struct {
	attrs repo.Attrs
	body  io.Reader
	// size is the declared plaintext size, -1 when it is not known.
	size  int64
	check func(service.Digests) error
}

// newPutRequest reads the headers of a put. An aws-chunked body is decoded; the
// hashes of the checksums that blobstore does not compute are fed while the body is read.
func newPutRequest(r *http.Request) (putRequest, error) {
	attrs, err := attrsOf(r.Header)
	if err != nil {
		return putRequest{}, err
	}
	in, err := newIntegrity(r.Header)
	if err != nil {
		return putRequest{}, err
	}

	size := r.ContentLength
	body := io.Reader(r.Body)
	var dec *chunkedReader
	switch mode := strings.TrimSpace(r.Header.Get("x-amz-content-sha256")); mode {
	case streamUnsignedTrailer, streamSigned, streamSignedTrailer:
		want, err := decodedLength(r.Header)
		if err != nil {
			return putRequest{}, err
		}
		dec = newChunkedReader(r.Body, want)
		// The bytes received are counted after decoding.
		decoded := &countingReader{Reader: dec}
		recordOf(r).decoded = decoded
		body, size = decoded, want
	default:
		// The ECDSA (SigV4A) variants and any other streaming mode are not implemented.
		if strings.HasPrefix(mode, streamingMode) {
			return putRequest{}, notImplemented()
		}
	}

	return putRequest{
		attrs: attrs,
		body:  in.tee(body),
		size:  size,
		check: func(d service.Digests) error {
			var trailer map[string]string
			if dec != nil {
				trailer = dec.Trailer()
			}
			return in.verify(d, trailer)
		},
	}, nil
}

// decodedLength reads x-amz-decoded-content-length; -1 when it is absent.
func decodedLength(h http.Header) (int64, error) {
	v := strings.TrimSpace(h.Get("x-amz-decoded-content-length"))
	if v == "" {
		return -1, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, invalidArgument("x-amz-decoded-content-length must be a non-negative integer.")
	}
	return n, nil
}

// attrsOf reads the content type, the stored standard headers and the user
// metadata of a put. The aws-chunked token is not part of the stored
// Content-Encoding: it describes the transfer of this request only.
func attrsOf(h http.Header) (repo.Attrs, error) {
	a := repo.Attrs{
		ContentType: h.Get("Content-Type"),
		Headers:     map[string]string{},
		Metadata:    map[string]string{},
	}
	if a.ContentType == "" {
		a.ContentType = defaultContentType
	}
	for _, name := range storedHeaders {
		v := strings.Join(h.Values(name), ", ")
		if name == "Content-Encoding" {
			v = withoutAWSChunked(v)
		}
		if v != "" {
			a.Headers[strings.ToLower(name)] = v
		}
	}

	total := 0
	for name, values := range h {
		key, ok := strings.CutPrefix(strings.ToLower(name), metaPrefix)
		if !ok || key == "" {
			continue
		}
		v := strings.Join(values, ", ")
		total += len(key) + len(v)
		a.Metadata[key] = v
	}
	if total > maxMetadataBytes {
		return repo.Attrs{}, invalidArgument("Your metadata headers exceed the maximum allowed metadata size.")
	}
	return a, nil
}

// withoutAWSChunked removes the aws-chunked token from a Content-Encoding value.
func withoutAWSChunked(v string) string {
	var kept []string
	for _, token := range strings.Split(v, ",") {
		token = strings.TrimSpace(token)
		if token == "" || strings.EqualFold(token, awsChunkedEncoding) {
			continue
		}
		kept = append(kept, token)
	}
	return strings.Join(kept, ", ")
}
