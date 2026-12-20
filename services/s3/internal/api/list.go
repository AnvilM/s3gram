package api

import (
	"encoding/base64"
	"encoding/xml"
	"net/http"
	"net/url"
	"strconv"

	"project/s3/internal/repo"
	"project/s3/internal/service"
)

// maxKeysLimit is the largest page of a listing.
const maxKeysLimit = 1000

type listBucketResult struct {
	XMLName               xml.Name          `xml:"http://s3.amazonaws.com/doc/2006-03-01/ ListBucketResult"`
	Name                  string            `xml:"Name"`
	Prefix                string            `xml:"Prefix"`
	Delimiter             string            `xml:"Delimiter,omitempty"`
	MaxKeys               int               `xml:"MaxKeys"`
	EncodingType          string            `xml:"EncodingType,omitempty"`
	KeyCount              int               `xml:"KeyCount"`
	IsTruncated           bool              `xml:"IsTruncated"`
	ContinuationToken     string            `xml:"ContinuationToken,omitempty"`
	NextContinuationToken string            `xml:"NextContinuationToken,omitempty"`
	StartAfter            string            `xml:"StartAfter,omitempty"`
	Contents              []contentsXML     `xml:"Contents"`
	CommonPrefixes        []commonPrefixXML `xml:"CommonPrefixes"`
}

type contentsXML struct {
	Key          string `xml:"Key"`
	LastModified string `xml:"LastModified"`
	ETag         string `xml:"ETag"`
	Size         int64  `xml:"Size"`
	StorageClass string `xml:"StorageClass"`
}

type commonPrefixXML struct {
	Prefix string `xml:"Prefix"`
}

// listObjectsV2 serves GET /bucket?list-type=2.
func (a *handler) listObjectsV2(w http.ResponseWriter, r *http.Request, t target) error {
	q := t.Query
	encoding := q.Get("encoding-type")
	if encoding != "" && encoding != "url" {
		return invalidArgument("Invalid Encoding Method specified in Request")
	}
	maxKeys, err := parseMaxKeys(q)
	if err != nil {
		return err
	}
	token := q.Get("continuation-token")
	startAfter := q.Get("start-after")
	var after []byte
	switch {
	case token != "":
		after, err = base64.StdEncoding.DecodeString(token)
		if err != nil || len(after) == 0 {
			return invalidArgument("The continuation token provided is incorrect")
		}
	case startAfter != "":
		after = []byte(startAfter)
	}

	res, err := a.svc.ListObjects(r.Context(), service.ListParams{
		Bucket:    t.Bucket,
		Prefix:    []byte(q.Get("prefix")),
		Delimiter: []byte(q.Get("delimiter")),
		MaxKeys:   maxKeys,
		After:     after,
	})
	if err != nil {
		return err
	}

	enc := func(b []byte) string { return string(b) }
	if encoding == "url" {
		enc = func(b []byte) string { return url.QueryEscape(string(b)) }
	}
	doc := listBucketResult{
		Name:              t.Bucket,
		Prefix:            enc([]byte(q.Get("prefix"))),
		Delimiter:         enc([]byte(q.Get("delimiter"))),
		MaxKeys:           maxKeys,
		EncodingType:      encoding,
		KeyCount:          len(res.Objects) + len(res.CommonPrefixes),
		IsTruncated:       res.Truncated,
		ContinuationToken: token,
		StartAfter:        enc([]byte(startAfter)),
	}
	if res.Truncated {
		doc.NextContinuationToken = base64.StdEncoding.EncodeToString(res.NextMarker)
	}
	for _, o := range res.Objects {
		doc.Contents = append(doc.Contents, contentsOf(o, enc))
	}
	for _, p := range res.CommonPrefixes {
		doc.CommonPrefixes = append(doc.CommonPrefixes, commonPrefixXML{Prefix: enc(p)})
	}
	return writeXML(w, http.StatusOK, doc)
}

func contentsOf(o repo.KeyRow, enc func([]byte) string) contentsXML {
	return contentsXML{
		Key:          enc(o.Key),
		LastModified: formatTime(o.LastModified),
		ETag:         quoteETag(o.ETag),
		Size:         o.Size,
		StorageClass: "STANDARD",
	}
}

// quoteETag puts the stored ETag in the double quotes of the wire form.
func quoteETag(etag string) string { return `"` + etag + `"` }

// parseMaxKeys reads max-keys: absent means the largest page, a larger value is clamped.
func parseMaxKeys(q url.Values) (int, error) {
	v := q.Get("max-keys")
	if v == "" {
		return maxKeysLimit, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, invalidArgument("Provided max-keys not an integer or within integer range")
	}
	return min(n, maxKeysLimit), nil
}
