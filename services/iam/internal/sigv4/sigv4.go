// Package sigv4 verifies AWS Signature Version 4 for S3 requests. It parses the
// Authorization header, builds the canonical request exactly as clients do and
// computes the signature; it knows nothing about keys, permissions or storage.
package sigv4

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// Algorithm is the only signing algorithm that is verified.
	Algorithm = "AWS4-HMAC-SHA256"
	// service is the service name inside every credential scope.
	service    = "s3"
	terminator = "aws4_request"
	// AmzDateLayout is the layout of the X-Amz-Date header and of the string to sign.
	AmzDateLayout = "20060102T150405Z"
	scopeDate     = "20060102"
)

// ErrInvalid wraps every reason a request cannot be verified: the caller is not authenticated.
var ErrInvalid = errors.New("invalid signed request")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Credential is the scope of a signature: access key id, date, region and service.
type Credential struct {
	AccessKeyID string
	Date        string
	Region      string
}

// Auth is a parsed Authorization header.
type Auth struct {
	Credential    Credential
	SignedHeaders []string
	// Signature is the lower-case hex signature the client sent.
	Signature string
}

// Request is the original request as the gateway forwards it to the auth subrequest.
type Request struct {
	Method string
	// URI is the raw request URI with its query, as the client sent it.
	URI string
	// Host is the original Host header including a port.
	Host string
	// ContentLength is the original Content-Length header, empty when absent.
	ContentLength string
	Header        http.Header
}

// ParseAuthorization parses "AWS4-HMAC-SHA256 Credential=..., SignedHeaders=..., Signature=...".
// The region is not checked here.
func ParseAuthorization(header string) (Auth, error) {
	algorithm, rest, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || algorithm != Algorithm {
		return Auth{}, invalid("unsupported authorization scheme")
	}
	fields := map[string]string{}
	for _, part := range strings.Split(rest, ",") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			return Auth{}, invalid("malformed authorization field")
		}
		fields[name] = value
	}
	return parseFields(fields["Credential"], fields["SignedHeaders"], fields["Signature"])
}

// parseFields reads the three values that both forms of a signature carry.
func parseFields(credential, signedHeaders, signature string) (Auth, error) {
	scope := strings.Split(credential, "/")
	if len(scope) != 5 || scope[0] == "" || scope[3] != service || scope[4] != terminator {
		return Auth{}, invalid("malformed credential")
	}
	if _, err := time.Parse(scopeDate, scope[1]); err != nil {
		return Auth{}, invalid("malformed credential date")
	}
	signed := strings.Split(signedHeaders, ";")
	if signedHeaders == "" || len(signed) == 0 {
		return Auth{}, invalid("no signed headers")
	}
	for _, h := range signed {
		if h == "" || h != strings.ToLower(h) {
			return Auth{}, invalid("malformed signed headers")
		}
	}
	if raw, err := hex.DecodeString(signature); err != nil || len(raw) != sha256.Size || signature != strings.ToLower(signature) {
		return Auth{}, invalid("malformed signature")
	}
	return Auth{
		Credential:    Credential{AccessKeyID: scope[0], Date: scope[1], Region: scope[2]},
		SignedHeaders: signed,
		Signature:     signature,
	}, nil
}

const (
	// MaxPresignedExpires is the longest validity of a presigned URL in seconds.
	MaxPresignedExpires = 604800
	// presignedPayload is the payload hash of every presigned request.
	presignedPayload = "UNSIGNED-PAYLOAD"
	// signatureParam is the query parameter that carries the signature of a presigned request.
	signatureParam = "X-Amz-Signature"
)

// Presigned is a parsed presigned query: the signature fields, the time it was
// created and how long it stays valid.
type Presigned struct {
	Auth
	At      time.Time
	Expires time.Duration
}

// IsPresigned reports whether a raw query carries the signature of a presigned request.
func IsPresigned(rawQuery string) bool {
	q, err := url.ParseQuery(rawQuery)
	return err == nil && q.Has(signatureParam)
}

// ParsePresigned parses the X-Amz-* parameters of a presigned request.
// The region is not checked here.
func ParsePresigned(rawQuery string) (Presigned, error) {
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return Presigned{}, invalid("malformed query")
	}
	if q.Get("X-Amz-Algorithm") != Algorithm {
		return Presigned{}, invalid("unsupported algorithm")
	}
	auth, err := parseFields(q.Get("X-Amz-Credential"), q.Get("X-Amz-SignedHeaders"), q.Get(signatureParam))
	if err != nil {
		return Presigned{}, err
	}
	at, err := time.Parse(AmzDateLayout, q.Get("X-Amz-Date"))
	if err != nil {
		return Presigned{}, invalid("malformed x-amz-date")
	}
	seconds, err := strconv.Atoi(q.Get("X-Amz-Expires"))
	if err != nil || seconds < 1 || seconds > MaxPresignedExpires {
		return Presigned{}, invalid("x-amz-expires must be between 1 and %d", MaxPresignedExpires)
	}
	return Presigned{Auth: auth, At: at, Expires: time.Duration(seconds) * time.Second}, nil
}

// SigningTime returns the time of the request and the name of the header that carries it:
// X-Amz-Date, else Date.
func SigningTime(h http.Header) (time.Time, string, error) {
	if v := h.Get("X-Amz-Date"); v != "" {
		t, err := time.Parse(AmzDateLayout, v)
		if err != nil {
			return time.Time{}, "", invalid("malformed x-amz-date")
		}
		return t, "x-amz-date", nil
	}
	if v := h.Get("Date"); v != "" {
		t, err := http.ParseTime(v)
		if err != nil {
			return time.Time{}, "", invalid("malformed date")
		}
		return t.UTC(), "date", nil
	}
	return time.Time{}, "", invalid("missing request date")
}

// ScopeDate is the day of t in the form a credential scope uses.
func ScopeDate(t time.Time) string { return t.UTC().Format(scopeDate) }

// CanonicalRequest builds the canonical request of a header-signed request.
// The payload hash is the literal value of x-amz-content-sha256.
func CanonicalRequest(r Request, signedHeaders []string) (string, error) {
	payload := strings.TrimSpace(r.Header.Get("X-Amz-Content-Sha256"))
	if payload == "" {
		return "", invalid("missing x-amz-content-sha256")
	}
	return canonicalRequest(r, signedHeaders, payload, "")
}

// PresignedCanonicalRequest builds the canonical request of a presigned
// request: the payload hash is UNSIGNED-PAYLOAD and the signature parameter is
// not part of the canonical query.
func PresignedCanonicalRequest(r Request, signedHeaders []string) (string, error) {
	return canonicalRequest(r, signedHeaders, presignedPayload, signatureParam)
}

func canonicalRequest(r Request, signedHeaders []string, payload, skipParam string) (string, error) {
	rawPath, rawQuery, _ := strings.Cut(r.URI, "?")
	path, err := canonicalPath(rawPath)
	if err != nil {
		return "", err
	}
	query, err := CanonicalQuery(rawQuery, skipParam)
	if err != nil {
		return "", err
	}
	var headers strings.Builder
	for _, name := range signedHeaders {
		value, err := headerValue(r, name)
		if err != nil {
			return "", err
		}
		headers.WriteString(name + ":" + value + "\n")
	}
	return strings.Join([]string{
		r.Method, path, query, headers.String(), strings.Join(signedHeaders, ";"), payload,
	}, "\n"), nil
}

// headerValue is the canonical value of a signed header: trimmed, inner
// whitespace collapsed, repeated headers joined with a comma.
func headerValue(r Request, name string) (string, error) {
	switch name {
	case "host":
		if r.Host == "" {
			return "", invalid("missing host")
		}
		return collapse(r.Host), nil
	case "content-length":
		return collapse(r.ContentLength), nil
	}
	values := r.Header.Values(name)
	if len(values) == 0 {
		return "", invalid("signed header %q is missing", name)
	}
	parts := make([]string, len(values))
	for i, v := range values {
		parts[i] = collapse(v)
	}
	return strings.Join(parts, ","), nil
}

func collapse(v string) string { return strings.Join(strings.Fields(v), " ") }

// canonicalPath decodes the path and encodes it once with the AWS rules.
func canonicalPath(raw string) (string, error) {
	if raw == "" {
		return "/", nil
	}
	decoded, err := url.PathUnescape(raw)
	if err != nil {
		return "", invalid("malformed path")
	}
	return encode(decoded, true), nil
}

// CanonicalQuery decodes the pairs of a raw query, encodes them with the AWS
// rules and sorts them by key then value. A pair whose key is skip is left out.
func CanonicalQuery(raw, skip string) (string, error) {
	if raw == "" {
		return "", nil
	}
	type pair struct{ k, v string }
	var pairs []pair
	for _, part := range strings.Split(raw, "&") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		dk, err1 := url.QueryUnescape(k)
		dv, err2 := url.QueryUnescape(v)
		if err1 != nil || err2 != nil {
			return "", invalid("malformed query")
		}
		if skip != "" && dk == skip {
			continue
		}
		pairs = append(pairs, pair{encode(dk, false), encode(dv, false)})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].k != pairs[j].k {
			return pairs[i].k < pairs[j].k
		}
		return pairs[i].v < pairs[j].v
	})
	out := make([]string, len(pairs))
	for i, p := range pairs {
		out[i] = p.k + "=" + p.v
	}
	return strings.Join(out, "&"), nil
}

// encode percent-encodes s: unreserved characters stay, "/" stays when keepSlash, the rest is %XX in upper case.
func encode(s string, keepSlash bool) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_', c == '.', c == '~':
			b.WriteByte(c)
		case c == '/' && keepSlash:
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&15])
		}
	}
	return b.String()
}

// Sign computes the lower-case hex signature of a canonical request.
func Sign(secret string, cred Credential, t time.Time, canonical string) string {
	scope := cred.Date + "/" + cred.Region + "/" + service + "/" + terminator
	digest := sha256.Sum256([]byte(canonical))
	toSign := Algorithm + "\n" + t.UTC().Format(AmzDateLayout) + "\n" + scope + "\n" + hex.EncodeToString(digest[:])

	key := mac([]byte("AWS4"+secret), cred.Date)
	key = mac(key, cred.Region)
	key = mac(key, service)
	key = mac(key, terminator)
	return hex.EncodeToString(mac(key, toSign))
}

func mac(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}

// Equal compares two hex signatures in constant time.
func Equal(a, b string) bool {
	// INV IAM-2: signatures are compared in constant time.
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
