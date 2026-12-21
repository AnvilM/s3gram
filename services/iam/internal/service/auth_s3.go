package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"project/iam/internal/perm"
	"project/iam/internal/repo"
	"project/iam/internal/sigv4"
)

var (
	// ErrUnauthenticated means the caller could not be authenticated: missing or
	// malformed credentials, an unknown or disabled key, a bad signature, a bad
	// clock, an expired request.
	ErrUnauthenticated = errors.New("unauthenticated")
	// ErrForbidden means the caller is authenticated but not permitted.
	ErrForbidden = errors.New("forbidden")
	// errInternal marks a failure to judge a caller.
	errInternal = errors.New("authentication failed")
)

// S3Request is the original S3 request as the auth subrequest carries it.
type S3Request struct {
	Method string
	// URI is the raw request URI with its query.
	URI string
	// ContentLength is the original Content-Length, empty when absent.
	ContentLength string
	// Host is the original Host header including a port.
	Host   string
	Header http.Header
}

func (r S3Request) signed() sigv4.Request {
	return sigv4.Request{Method: r.Method, URI: r.URI, Host: r.Host, ContentLength: r.ContentLength, Header: r.Header}
}

// Presigned reports whether the request is signed through its query.
func (r S3Request) Presigned() bool {
	_, rawQuery, _ := strings.Cut(r.URI, "?")
	return r.Header.Get("Authorization") == "" && sigv4.IsPresigned(rawQuery)
}

// AuthenticateS3 verifies the signature of an S3 request and returns the id of
// the access key that signed it.
func (s *Service) AuthenticateS3(ctx context.Context, req S3Request) (string, error) {
	var (
		key    repo.Key
		signed []string
		err    error
	)
	if req.Presigned() {
		_, rawQuery, _ := strings.Cut(req.URI, "?")
		key, signed, err = s.verifyPresigned(ctx, req, rawQuery)
	} else {
		var auth sigv4.Auth
		key, auth, err = s.verifyHeaderSigned(ctx, req)
		signed = auth.SignedHeaders
	}
	if err != nil {
		return "", err
	}
	return s.decide(key, signed, req)
}

// decide applies the coarse permission of the key to the signed request.
func (s *Service) decide(key repo.Key, signedHeaders []string, req S3Request) (string, error) {
	// A copy source that is not signed could be added to a signed request by anyone on the path.
	if req.Header.Get("X-Amz-Copy-Source") != "" && !slices.Contains(signedHeaders, "x-amz-copy-source") {
		return "", unauthenticated(ReasonMalformed, key.ID, errors.New("x-amz-copy-source is not signed"))
	}
	op, err := perm.Classify(req.Method, req.URI, req.Host, s.opts.BaseDomain, req.Header)
	if err != nil {
		return "", forbidden(key.ID, err)
	}
	if !perm.Allowed(key, op) {
		return "", forbidden(key.ID, errors.New("the key may not do the operation"))
	}
	return key.ID, nil
}

// verifyHeaderSigned checks a request signed through the Authorization header.
func (s *Service) verifyHeaderSigned(ctx context.Context, req S3Request) (repo.Key, sigv4.Auth, error) {
	auth, err := sigv4.ParseAuthorization(req.Header.Get("Authorization"))
	if err != nil {
		return repo.Key{}, sigv4.Auth{}, unauthenticated(ReasonMalformed, "", err)
	}
	if auth.Credential.Region != s.opts.Region {
		return repo.Key{}, sigv4.Auth{}, unauthenticated(ReasonRegion, "", errors.New("credential names another region"))
	}
	at, dateHeader, err := sigv4.SigningTime(req.Header)
	if err != nil {
		return repo.Key{}, sigv4.Auth{}, unauthenticated(ReasonMalformed, "", err)
	}
	if sigv4.ScopeDate(at) != auth.Credential.Date {
		return repo.Key{}, sigv4.Auth{}, unauthenticated(ReasonMalformed, "", errors.New("credential date differs from request date"))
	}
	// INV IAM-5: a request dated outside the allowed clock skew is refused.
	if d := time.Since(at); d > s.opts.MaxClockSkew || -d > s.opts.MaxClockSkew {
		return repo.Key{}, sigv4.Auth{}, unauthenticated(ReasonClockSkew, "", errors.New("request date is outside the clock skew"))
	}
	for _, need := range []string{"host", dateHeader} {
		if !slices.Contains(auth.SignedHeaders, need) {
			return repo.Key{}, sigv4.Auth{}, unauthenticated(ReasonMalformed, "", fmt.Errorf("header %q is not signed", need))
		}
	}

	key, secret, err := s.activeKey(ctx, auth.Credential.AccessKeyID)
	if err != nil {
		return repo.Key{}, sigv4.Auth{}, err
	}

	canonical, err := sigv4.CanonicalRequest(req.signed(), auth.SignedHeaders)
	if err != nil {
		return repo.Key{}, sigv4.Auth{}, unauthenticated(ReasonMalformed, key.ID, err)
	}
	if !sigv4.Equal(sigv4.Sign(secret, auth.Credential, at, canonical), auth.Signature) {
		return repo.Key{}, sigv4.Auth{}, unauthenticated(ReasonBadSignature, key.ID, errors.New("signature does not match"))
	}
	return key, auth, nil
}

// verifyPresigned checks a request signed through the X-Amz-* query parameters.
// The time rules differ from a header-signed request only in the window: it
// opens at the signing time minus the clock skew and closes after X-Amz-Expires.
func (s *Service) verifyPresigned(ctx context.Context, req S3Request, rawQuery string) (repo.Key, []string, error) {
	// INV IAM-8: a presigned request is verified with the same key, clock and permission rules as a header-signed one.
	p, err := sigv4.ParsePresigned(rawQuery)
	if err != nil {
		return repo.Key{}, nil, unauthenticated(ReasonMalformed, "", err)
	}
	if p.Credential.Region != s.opts.Region {
		return repo.Key{}, nil, unauthenticated(ReasonRegion, "", errors.New("credential names another region"))
	}
	if sigv4.ScopeDate(p.At) != p.Credential.Date {
		return repo.Key{}, nil, unauthenticated(ReasonMalformed, "", errors.New("credential date differs from request date"))
	}
	// INV IAM-5: a request dated outside the allowed window is refused.
	now := time.Now()
	if p.At.After(now.Add(s.opts.MaxClockSkew)) {
		return repo.Key{}, nil, unauthenticated(ReasonClockSkew, "", errors.New("request date is in the future"))
	}
	if now.After(p.At.Add(p.Expires)) {
		return repo.Key{}, nil, unauthenticated(ReasonExpired, "", errors.New("presigned request has expired"))
	}
	if !slices.Contains(p.SignedHeaders, "host") {
		return repo.Key{}, nil, unauthenticated(ReasonMalformed, "", errors.New("header \"host\" is not signed"))
	}

	key, secret, err := s.activeKey(ctx, p.Credential.AccessKeyID)
	if err != nil {
		return repo.Key{}, nil, err
	}
	canonical, err := sigv4.PresignedCanonicalRequest(req.signed(), p.SignedHeaders)
	if err != nil {
		return repo.Key{}, nil, unauthenticated(ReasonMalformed, key.ID, err)
	}
	if !sigv4.Equal(sigv4.Sign(secret, p.Credential, p.At, canonical), p.Signature) {
		return repo.Key{}, nil, unauthenticated(ReasonBadSignature, key.ID, errors.New("signature does not match"))
	}
	return key, p.SignedHeaders, nil
}

// activeKey reads an access key and opens its secret. An unknown or disabled key is unauthenticated.
func (s *Service) activeKey(ctx context.Context, id string) (repo.Key, string, error) {
	// INV IAM-4: the key is read on every request and a verdict is never cached.
	key, err := s.repo.GetKey(ctx, id)
	switch {
	case errors.Is(err, repo.ErrNotFound):
		return repo.Key{}, "", unauthenticated(ReasonUnknownKey, "", errors.New("unknown access key"))
	case err != nil:
		return repo.Key{}, "", err
	}
	if key.Status != repo.StatusActive {
		return repo.Key{}, "", unauthenticated(ReasonDisabledKey, key.ID, errors.New("access key is disabled"))
	}
	secret, err := s.box.Open(key.ID, key.SecretEnc)
	if err != nil {
		return repo.Key{}, "", &Refusal{Reason: ReasonInternal, KeyID: key.ID, kind: errInternal,
			cause: fmt.Errorf("open secret of key %s: %w", key.ID, err)}
	}
	return key, secret, nil
}
