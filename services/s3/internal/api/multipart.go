package api

import (
	"encoding/hex"
	"encoding/xml"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"project/s3/internal/repo"
	"project/s3/internal/s3err"
	"project/s3/internal/service"
)

const (
	// maxXMLBody bounds the XML request bodies: a list of up to 10000 parts or 1000 keys.
	maxXMLBody = 2 << 20
	// maxPartsLimit and maxUploadsLimit are the largest pages of the part and upload listings.
	maxPartsLimit   = 1000
	maxUploadsLimit = 1000
)

type initiateResult struct {
	XMLName  xml.Name `xml:"http://s3.amazonaws.com/doc/2006-03-01/ InitiateMultipartUploadResult"`
	Bucket   string   `xml:"Bucket"`
	Key      string   `xml:"Key"`
	UploadID string   `xml:"UploadId"`
}

type completeRequest struct {
	Parts []struct {
		PartNumber int    `xml:"PartNumber"`
		ETag       string `xml:"ETag"`
	} `xml:"Part"`
}

type completeResult struct {
	XMLName  xml.Name `xml:"http://s3.amazonaws.com/doc/2006-03-01/ CompleteMultipartUploadResult"`
	Location string   `xml:"Location"`
	Bucket   string   `xml:"Bucket"`
	Key      string   `xml:"Key"`
	ETag     string   `xml:"ETag"`
}

type listPartsResult struct {
	XMLName              xml.Name  `xml:"http://s3.amazonaws.com/doc/2006-03-01/ ListPartsResult"`
	Bucket               string    `xml:"Bucket"`
	Key                  string    `xml:"Key"`
	UploadID             string    `xml:"UploadId"`
	Initiator            owner     `xml:"Initiator"`
	Owner                owner     `xml:"Owner"`
	StorageClass         string    `xml:"StorageClass"`
	PartNumberMarker     int       `xml:"PartNumberMarker"`
	NextPartNumberMarker int       `xml:"NextPartNumberMarker,omitempty"`
	MaxParts             int       `xml:"MaxParts"`
	IsTruncated          bool      `xml:"IsTruncated"`
	Parts                []partXML `xml:"Part"`
}

type partXML struct {
	PartNumber   int    `xml:"PartNumber"`
	LastModified string `xml:"LastModified"`
	ETag         string `xml:"ETag"`
	Size         int64  `xml:"Size"`
}

type listUploadsResult struct {
	XMLName            xml.Name          `xml:"http://s3.amazonaws.com/doc/2006-03-01/ ListMultipartUploadsResult"`
	Bucket             string            `xml:"Bucket"`
	KeyMarker          string            `xml:"KeyMarker"`
	UploadIDMarker     string            `xml:"UploadIdMarker"`
	NextKeyMarker      string            `xml:"NextKeyMarker,omitempty"`
	NextUploadIDMarker string            `xml:"NextUploadIdMarker,omitempty"`
	Prefix             string            `xml:"Prefix"`
	Delimiter          string            `xml:"Delimiter,omitempty"`
	EncodingType       string            `xml:"EncodingType,omitempty"`
	MaxUploads         int               `xml:"MaxUploads"`
	IsTruncated        bool              `xml:"IsTruncated"`
	Uploads            []uploadXML       `xml:"Upload"`
	CommonPrefixes     []commonPrefixXML `xml:"CommonPrefixes"`
}

type uploadXML struct {
	Key          string `xml:"Key"`
	UploadID     string `xml:"UploadId"`
	Initiator    owner  `xml:"Initiator"`
	Owner        owner  `xml:"Owner"`
	StorageClass string `xml:"StorageClass"`
	Initiated    string `xml:"Initiated"`
}

// multipartOp handles the object requests that carry uploads, uploadId or partNumber.
func (a *handler) multipartOp(w http.ResponseWriter, r *http.Request, t target) error {
	q := t.Query
	switch {
	case r.Method == http.MethodPost && q.Has("uploads") && !q.Has("uploadId"):
		recordOf(r).op = "CreateMultipartUpload"
		return a.createMultipart(w, r, t)
	case r.Method == http.MethodPost && q.Has("uploadId") && !q.Has("uploads"):
		recordOf(r).op = "CompleteMultipartUpload"
		return a.completeMultipart(w, r, t)
	case r.Method == http.MethodPut && q.Has("uploadId") && q.Has("partNumber"):
		if r.Header.Get("x-amz-copy-source") != "" {
			return notImplemented()
		}
		recordOf(r).op = "UploadPart"
		return a.uploadPart(w, r, t)
	case r.Method == http.MethodDelete && q.Has("uploadId"):
		recordOf(r).op = "AbortMultipartUpload"
		return a.abortMultipart(w, r, t)
	case r.Method == http.MethodGet && q.Has("uploadId"):
		recordOf(r).op = "ListParts"
		return a.listParts(w, r, t)
	}
	return notImplemented()
}

// uploadIDOf reads the uploadId parameter; a value that is no upload id names no upload.
func uploadIDOf(q url.Values) (uuid.UUID, error) {
	id, err := uuid.Parse(q.Get("uploadId"))
	if err != nil {
		return uuid.Nil, s3err.New(s3err.NoSuchUpload, "The specified upload does not exist. The upload ID may be invalid, or the upload may have been aborted or completed.")
	}
	return id, nil
}

func (a *handler) createMultipart(w http.ResponseWriter, r *http.Request, t target) error {
	attrs, err := attrsOf(r.Header)
	if err != nil {
		return err
	}
	id, err := a.svc.CreateMultipart(r.Context(), t.Bucket, t.Key, attrs)
	if err != nil {
		return err
	}
	return writeXML(w, http.StatusOK, initiateResult{Bucket: t.Bucket, Key: string(t.Key), UploadID: id.String()})
}

func (a *handler) uploadPart(w http.ResponseWriter, r *http.Request, t target) error {
	id, err := uploadIDOf(t.Query)
	if err != nil {
		return err
	}
	number, err := strconv.Atoi(t.Query.Get("partNumber"))
	if err != nil {
		return invalidArgument("Part number must be an integer between 1 and 10000, inclusive.")
	}
	req, err := newPutRequest(r)
	if err != nil {
		return err
	}
	etag, err := a.svc.UploadPart(r.Context(), service.UploadPartParams{
		Bucket:   t.Bucket,
		Key:      t.Key,
		UploadID: id,
		Number:   number,
		Body:     req.body,
		Size:     req.size,
		Check:    req.check,
	})
	if err != nil {
		return err
	}
	w.Header().Set("ETag", quoteETag(etag))
	w.WriteHeader(http.StatusOK)
	return nil
}

func (a *handler) completeMultipart(w http.ResponseWriter, r *http.Request, t target) error {
	id, err := uploadIDOf(t.Query)
	if err != nil {
		return err
	}
	var req completeRequest
	if err := decodeXML(w, r, &req); err != nil {
		return err
	}
	parts := make([]service.CompletePart, len(req.Parts))
	for i, p := range req.Parts {
		parts[i] = service.CompletePart{Number: p.PartNumber, ETag: p.ETag}
	}
	res, err := a.svc.CompleteMultipart(r.Context(), t.Bucket, t.Key, id, parts)
	if err != nil {
		return err
	}
	return writeXML(w, http.StatusOK, completeResult{
		Location: r.URL.Path,
		Bucket:   t.Bucket,
		Key:      string(t.Key),
		ETag:     quoteETag(res.ETag),
	})
}

func (a *handler) abortMultipart(w http.ResponseWriter, r *http.Request, t target) error {
	id, err := uploadIDOf(t.Query)
	if err != nil {
		return err
	}
	if err := a.svc.AbortMultipart(r.Context(), t.Bucket, t.Key, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *handler) listParts(w http.ResponseWriter, r *http.Request, t target) error {
	id, err := uploadIDOf(t.Query)
	if err != nil {
		return err
	}
	q := t.Query
	maxParts, err := parseLimit(q.Get("max-parts"), maxPartsLimit, "max-parts")
	if err != nil {
		return err
	}
	marker := 0
	if v := q.Get("part-number-marker"); v != "" {
		if marker, err = strconv.Atoi(v); err != nil || marker < 0 {
			return invalidArgument("Part number marker must be a non-negative integer.")
		}
	}
	res, err := a.svc.ListParts(r.Context(), t.Bucket, t.Key, id, marker, maxParts)
	if err != nil {
		return err
	}
	doc := listPartsResult{
		Bucket:           t.Bucket,
		Key:              string(t.Key),
		UploadID:         id.String(),
		Initiator:        owner{ID: ownerID, DisplayName: ownerName},
		Owner:            owner{ID: ownerID, DisplayName: ownerName},
		StorageClass:     "STANDARD",
		PartNumberMarker: marker,
		MaxParts:         maxParts,
		IsTruncated:      res.Truncated,
	}
	for _, p := range res.Parts {
		doc.Parts = append(doc.Parts, partXML{
			PartNumber:   p.Number,
			LastModified: formatTime(p.CreatedAt),
			ETag:         quoteETag(hex.EncodeToString(p.MD5)),
			Size:         p.Size,
		})
	}
	if res.Truncated && len(res.Parts) > 0 {
		doc.NextPartNumberMarker = res.Parts[len(res.Parts)-1].Number
	}
	return writeXML(w, http.StatusOK, doc)
}

func (a *handler) listMultipartUploads(w http.ResponseWriter, r *http.Request, t target) error {
	q := t.Query
	encoding := q.Get("encoding-type")
	if encoding != "" && encoding != "url" {
		return invalidArgument("Invalid Encoding Method specified in Request")
	}
	maxUploads, err := parseLimit(q.Get("max-uploads"), maxUploadsLimit, "max-uploads")
	if err != nil {
		return err
	}
	marker := uuid.Nil
	if v := q.Get("upload-id-marker"); v != "" {
		if marker, err = uuid.Parse(v); err != nil {
			return invalidArgument("Invalid upload-id-marker.")
		}
	}
	res, err := a.svc.ListUploads(r.Context(), service.ListUploadsParams{
		Bucket:         t.Bucket,
		Prefix:         []byte(q.Get("prefix")),
		Delimiter:      []byte(q.Get("delimiter")),
		KeyMarker:      []byte(q.Get("key-marker")),
		UploadIDMarker: marker,
		MaxUploads:     maxUploads,
	})
	if err != nil {
		return err
	}

	enc := encoder(encoding)
	doc := listUploadsResult{
		Bucket:         t.Bucket,
		KeyMarker:      enc([]byte(q.Get("key-marker"))),
		UploadIDMarker: q.Get("upload-id-marker"),
		Prefix:         enc([]byte(q.Get("prefix"))),
		Delimiter:      enc([]byte(q.Get("delimiter"))),
		EncodingType:   encoding,
		MaxUploads:     maxUploads,
		IsTruncated:    res.Truncated,
	}
	if res.Truncated {
		doc.NextKeyMarker = enc(res.NextKeyMarker)
		if res.NextUploadIDMarker != uuid.Nil {
			doc.NextUploadIDMarker = res.NextUploadIDMarker.String()
		}
	}
	for _, u := range res.Uploads {
		doc.Uploads = append(doc.Uploads, uploadOf(u, enc))
	}
	for _, p := range res.CommonPrefixes {
		doc.CommonPrefixes = append(doc.CommonPrefixes, commonPrefixXML{Prefix: enc(p)})
	}
	return writeXML(w, http.StatusOK, doc)
}

func uploadOf(u repo.Upload, enc func([]byte) string) uploadXML {
	return uploadXML{
		Key:          enc(u.Key),
		UploadID:     u.ID.String(),
		Initiator:    owner{ID: ownerID, DisplayName: ownerName},
		Owner:        owner{ID: ownerID, DisplayName: ownerName},
		StorageClass: "STANDARD",
		Initiated:    formatTime(u.CreatedAt),
	}
}

// encoder returns the function that renders keys in a listing: url-encoded for encoding-type=url.
func encoder(encoding string) func([]byte) string {
	if encoding == "url" {
		return func(b []byte) string { return url.QueryEscape(string(b)) }
	}
	return func(b []byte) string { return string(b) }
}

// parseLimit reads a page size parameter: absent means limit, a larger value is clamped.
func parseLimit(v string, limit int, name string) (int, error) {
	if v == "" {
		return limit, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, invalidArgument("Provided %s not an integer or within integer range", name)
	}
	return min(n, limit), nil
}

// decodeXML reads a bounded XML request body into v.
func decodeXML(w http.ResponseWriter, r *http.Request, v any) error {
	// INV OBJ-5: the XML body is bounded.
	body := http.MaxBytesReader(w, r.Body, maxXMLBody)
	if err := xml.NewDecoder(body).Decode(v); err != nil {
		return s3err.New(s3err.MalformedXML, "The XML you provided was not well-formed or did not validate against our published schema.")
	}
	return nil
}
