package api

import (
	"encoding/xml"
	"net/http"
	"time"
)

const (
	// timeFormat is the ISO 8601 form S3 uses for times in documents.
	timeFormat = "2006-01-02T15:04:05.000Z"
	// ownerID and ownerName are the fixed owner of every bucket.
	ownerID   = "tgs"
	ownerName = "tgs"
)

type listBucketsResult struct {
	XMLName xml.Name    `xml:"http://s3.amazonaws.com/doc/2006-03-01/ ListAllMyBucketsResult"`
	Owner   owner       `xml:"Owner"`
	Buckets []bucketXML `xml:"Buckets>Bucket"`
}

type owner struct {
	ID          string `xml:"ID"`
	DisplayName string `xml:"DisplayName"`
}

type bucketXML struct {
	Name         string `xml:"Name"`
	CreationDate string `xml:"CreationDate"`
}

type locationConstraint struct {
	XMLName xml.Name `xml:"http://s3.amazonaws.com/doc/2006-03-01/ LocationConstraint"`
	Value   string   `xml:",chardata"`
}

func (a *handler) listBuckets(w http.ResponseWriter, r *http.Request) error {
	buckets, err := a.svc.Buckets(r.Context())
	if err != nil {
		return err
	}
	doc := listBucketsResult{Owner: owner{ID: ownerID, DisplayName: ownerName}}
	for _, b := range buckets {
		doc.Buckets = append(doc.Buckets, bucketXML{
			Name:         b.Name,
			CreationDate: b.CreatedAt.UTC().Format(timeFormat),
		})
	}
	return writeXML(w, http.StatusOK, doc)
}

func (a *handler) createBucket(w http.ResponseWriter, r *http.Request, t target) error {
	if err := a.svc.CreateBucket(r.Context(), t.Bucket); err != nil {
		return err
	}
	w.Header().Set("Location", "/"+t.Bucket)
	w.WriteHeader(http.StatusOK)
	return nil
}

func (a *handler) deleteBucket(w http.ResponseWriter, r *http.Request, t target) error {
	if err := a.svc.DeleteBucket(r.Context(), t.Bucket); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *handler) headBucket(w http.ResponseWriter, r *http.Request, t target) error {
	if err := a.svc.HeadBucket(r.Context(), t.Bucket); err != nil {
		return err
	}
	w.Header().Set("x-amz-bucket-region", a.svc.Region())
	w.WriteHeader(http.StatusOK)
	return nil
}

func (a *handler) getBucketLocation(w http.ResponseWriter, r *http.Request, t target) error {
	if err := a.svc.HeadBucket(r.Context(), t.Bucket); err != nil {
		return err
	}
	return writeXML(w, http.StatusOK, locationConstraint{Value: a.svc.Region()})
}

// formatTime renders a time in the form of S3 documents.
func formatTime(t time.Time) string { return t.UTC().Format(timeFormat) }
