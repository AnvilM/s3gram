package api

import (
	"encoding/xml"
	"net/http"

	"project/s3/internal/service"
)

type listBucketResultV1 struct {
	XMLName        xml.Name          `xml:"http://s3.amazonaws.com/doc/2006-03-01/ ListBucketResult"`
	Name           string            `xml:"Name"`
	Prefix         string            `xml:"Prefix"`
	Marker         string            `xml:"Marker"`
	NextMarker     string            `xml:"NextMarker,omitempty"`
	Delimiter      string            `xml:"Delimiter,omitempty"`
	MaxKeys        int               `xml:"MaxKeys"`
	EncodingType   string            `xml:"EncodingType,omitempty"`
	IsTruncated    bool              `xml:"IsTruncated"`
	Contents       []contentsXML     `xml:"Contents"`
	CommonPrefixes []commonPrefixXML `xml:"CommonPrefixes"`
}

// listObjectsV1 serves GET /bucket without list-type=2. It orders and rolls up
// keys like ListObjectsV2; NextMarker is given only when a delimiter is set.
func (a *handler) listObjectsV1(w http.ResponseWriter, r *http.Request, t target) error {
	q := t.Query
	encoding := q.Get("encoding-type")
	if encoding != "" && encoding != "url" {
		return invalidArgument("Invalid Encoding Method specified in Request")
	}
	maxKeys, err := parseMaxKeys(q)
	if err != nil {
		return err
	}
	marker := q.Get("marker")

	res, err := a.svc.ListObjects(r.Context(), service.ListParams{
		Bucket:    t.Bucket,
		Prefix:    []byte(q.Get("prefix")),
		Delimiter: []byte(q.Get("delimiter")),
		MaxKeys:   maxKeys,
		After:     []byte(marker),
	})
	if err != nil {
		return err
	}

	enc := encoder(encoding)
	doc := listBucketResultV1{
		Name:         t.Bucket,
		Prefix:       enc([]byte(q.Get("prefix"))),
		Marker:       enc([]byte(marker)),
		Delimiter:    enc([]byte(q.Get("delimiter"))),
		MaxKeys:      maxKeys,
		EncodingType: encoding,
		IsTruncated:  res.Truncated,
	}
	if res.Truncated && q.Get("delimiter") != "" {
		doc.NextMarker = enc(res.NextMarker)
	}
	for _, o := range res.Objects {
		doc.Contents = append(doc.Contents, contentsOf(o, enc))
	}
	for _, p := range res.CommonPrefixes {
		doc.CommonPrefixes = append(doc.CommonPrefixes, commonPrefixXML{Prefix: enc(p)})
	}
	return writeXML(w, http.StatusOK, doc)
}
