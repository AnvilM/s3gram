// Package api exposes the S3 protocol and the management routes of s3. For the protocol it parses addressing,
// headers and XML, calls the service and renders answers and S3 errors.
package api

import (
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"s3gram/internal/platform/httpx"
	"s3gram/internal/s3/s3err"
	"s3gram/internal/s3/service"
)

type handler struct {
	svc        *service.Service
	baseDomain string
}

// New builds the handler of the S3 protocol. baseDomain enables virtual-host addressing; it may be empty.
//
// The S3 paths are not routed through http.ServeMux: it redirects paths that
// are not canonical, and a key may contain "//" or "..".
func New(svc *service.Service, baseDomain string) http.Handler {
	a := &handler{svc: svc, baseDomain: baseDomain}
	return http.HandlerFunc(a.serve)
}

func (a *handler) serve(w http.ResponseWriter, r *http.Request) {
	requestID := httpx.RequestIDFromContext(r.Context())
	if requestID == "" {
		requestID = uuid.NewString()
	}
	w.Header().Set("x-amz-request-id", requestID)

	// INV OBJ-9: a request without the identity header that the gateway sets after authentication is refused.
	if r.Header.Get("X-Owner-Id") == "" {
		writeError(w, r, s3err.Denied())
		return
	}
	if err := a.dispatch(w, r, a.address(r)); err != nil {
		writeError(w, r, err)
	}
}

// subresources are the query parameters that select an S3 operation other than
// the plain bucket or object one. Only "location", "uploads", "delete", "uploadId" and "partNumber" are implemented.
var subresources = []string{
	"accelerate", "acl", "analytics", "attributes", "cors", "delete", "encryption",
	"intelligent-tiering", "inventory", "legal-hold", "lifecycle", "location", "logging",
	"metrics", "notification", "object-lock", "ownershipControls", "partNumber", "policy",
	"policyStatus", "publicAccessBlock", "replication", "requestPayment", "restore",
	"retention", "select", "tagging", "torrent", "uploadId", "uploads", "versionId",
	"versioning", "versions", "website",
}

// subresource returns the first sub-resource named in q, or "".
func subresource(q url.Values) string {
	for _, name := range subresources {
		if q.Has(name) {
			return name
		}
	}
	return ""
}

func notImplemented() *s3err.Error {
	return s3err.New(s3err.NotImplemented, "A header or parameter you provided implies functionality that is not implemented.")
}

func methodNotAllowed() *s3err.Error {
	return s3err.New(s3err.MethodNotAllowed, "The specified method is not allowed against this resource.")
}

func invalidArgument(format string, args ...any) *s3err.Error {
	return s3err.Newf(s3err.InvalidArgument, format, args...)
}

// dispatch routes a request to the operation it names.
func (a *handler) dispatch(w http.ResponseWriter, r *http.Request, t target) error {
	// INV OBJ-7: s3 never evaluates permissions; the identity header is checked for presence only and decides nothing.
	switch {
	case t.Bucket == "":
		return a.serviceOp(w, r)
	case !t.HasKey:
		return a.bucketOp(w, r, t)
	default:
		return a.objectOp(w, r, t)
	}
}

// serviceOp handles the requests addressed to the service root.
func (a *handler) serviceOp(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return methodNotAllowed()
	}
	return a.listBuckets(w, r)
}

// bucketOp handles the requests addressed to a bucket.
func (a *handler) bucketOp(w http.ResponseWriter, r *http.Request, t target) error {
	sub := subresource(t.Query)
	switch r.Method {
	case http.MethodGet:
		switch sub {
		case "":
			return a.listObjects(w, r, t)
		case "location":
			return a.getBucketLocation(w, r, t)
		case "uploads":
			return a.listMultipartUploads(w, r, t)
		}
		return notImplemented()
	case http.MethodPost:
		if sub == "delete" {
			return a.deleteObjects(w, r, t)
		}
		return notImplemented()
	case http.MethodPut, http.MethodDelete, http.MethodHead:
		if sub != "" {
			return notImplemented()
		}
	default:
		return methodNotAllowed()
	}
	switch r.Method {
	case http.MethodPut:
		return a.createBucket(w, r, t)
	case http.MethodDelete:
		return a.deleteBucket(w, r, t)
	}
	return a.headBucket(w, r, t)
}

// listObjects serves GET /bucket: ListObjectsV2 with list-type=2, ListObjects (V1) without it.
func (a *handler) listObjects(w http.ResponseWriter, r *http.Request, t target) error {
	switch t.Query.Get("list-type") {
	case "":
		return a.listObjectsV1(w, r, t)
	case "2":
		return a.listObjectsV2(w, r, t)
	}
	return invalidArgument("Invalid list-type: only 1 and 2 are supported.")
}
