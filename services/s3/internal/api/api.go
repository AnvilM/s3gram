// Package api exposes the S3 protocol of the s3 service: it parses addressing,
// headers and XML, calls the service and renders answers and S3 errors.
package api

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"project/s3/internal/platform/httpx"
	"project/s3/internal/s3err"
	"project/s3/internal/service"
)

type handler struct {
	svc        *service.Service
	baseDomain string
	pingWait   time.Duration
}

// New builds the s3 HTTP handler. baseDomain enables virtual-host addressing; it may be empty.
//
// The S3 paths are not routed through http.ServeMux: it redirects paths that
// are not canonical, and a key may contain "//" or "..".
func New(svc *service.Service, baseDomain string) http.Handler {
	a := &handler{svc: svc, baseDomain: baseDomain, pingWait: 3 * time.Second}
	return http.HandlerFunc(a.serve)
}

func (a *handler) serve(w http.ResponseWriter, r *http.Request) {
	requestID := httpx.RequestIDFromContext(r.Context())
	if requestID == "" {
		requestID = uuid.NewString()
	}
	w.Header().Set("x-amz-request-id", requestID)

	// INV OBJ-8: /healthz is the health endpoint of the service address; the bucket name healthz is reserved.
	if _, virtual := a.virtualHost(r.Host); r.URL.Path == "/healthz" && !virtual {
		recordOf(r).skip = true
		if r.Method != http.MethodGet {
			writeError(w, r, methodNotAllowed())
			return
		}
		httpx.Handle(a.healthz)(w, r)
		return
	}
	// INV OBJ-9: a request without the identity header that the gateway sets after authentication is refused.
	if r.Header.Get("X-Owner-Id") == "" {
		writeError(w, r, s3err.Denied())
		return
	}
	if err := a.dispatch(w, r, a.address(r)); err != nil {
		writeError(w, r, err)
	}
}

func (a *handler) healthz(w http.ResponseWriter, r *http.Request) error {
	ctx, cancel := context.WithTimeout(r.Context(), a.pingWait)
	defer cancel()
	if err := a.svc.Health(ctx); err != nil {
		return httpx.UpstreamUnavailable(http.StatusServiceUnavailable, "database unavailable")
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	return nil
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
	recordOf(r).bucket = t.Bucket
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
	recordOf(r).op = "ListBuckets"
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
			recordOf(r).op = "GetBucketLocation"
			return a.getBucketLocation(w, r, t)
		case "uploads":
			recordOf(r).op = "ListMultipartUploads"
			return a.listMultipartUploads(w, r, t)
		}
		return notImplemented()
	case http.MethodPost:
		if sub == "delete" {
			recordOf(r).op = "DeleteObjects"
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
		recordOf(r).op = "CreateBucket"
		return a.createBucket(w, r, t)
	case http.MethodDelete:
		recordOf(r).op = "DeleteBucket"
		return a.deleteBucket(w, r, t)
	}
	recordOf(r).op = "HeadBucket"
	return a.headBucket(w, r, t)
}

// listObjects serves GET /bucket: ListObjectsV2 with list-type=2, ListObjects (V1) without it.
func (a *handler) listObjects(w http.ResponseWriter, r *http.Request, t target) error {
	switch t.Query.Get("list-type") {
	case "":
		recordOf(r).op = "ListObjects"
		return a.listObjectsV1(w, r, t)
	case "2":
		recordOf(r).op = "ListObjectsV2"
		return a.listObjectsV2(w, r, t)
	}
	return invalidArgument("Invalid list-type: only 1 and 2 are supported.")
}
