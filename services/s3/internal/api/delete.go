package api

import (
	"encoding/xml"
	"net/http"

	"project/s3/internal/s3err"
)

// maxDeleteKeys is the largest number of keys of one DeleteObjects request.
const maxDeleteKeys = 1000

type deleteRequest struct {
	Quiet   bool `xml:"Quiet"`
	Objects []struct {
		Key string `xml:"Key"`
	} `xml:"Object"`
}

type deleteResult struct {
	XMLName xml.Name         `xml:"http://s3.amazonaws.com/doc/2006-03-01/ DeleteResult"`
	Deleted []deletedXML     `xml:"Deleted"`
	Errors  []deleteErrorXML `xml:"Error"`
}

type deletedXML struct {
	Key string `xml:"Key"`
}

type deleteErrorXML struct {
	Key     string `xml:"Key"`
	Code    string `xml:"Code"`
	Message string `xml:"Message"`
}

// deleteObjects serves DeleteObjects: POST /bucket?delete.
func (a *handler) deleteObjects(w http.ResponseWriter, r *http.Request, t target) error {
	var req deleteRequest
	if err := decodeXML(w, r, &req); err != nil {
		return err
	}
	if len(req.Objects) == 0 || len(req.Objects) > maxDeleteKeys {
		return s3err.New(s3err.MalformedXML, "The XML you provided was not well-formed or did not validate against our published schema.")
	}
	keys := make([][]byte, len(req.Objects))
	for i, o := range req.Objects {
		keys[i] = []byte(o.Key)
	}
	outcomes, err := a.svc.DeleteObjects(r.Context(), t.Bucket, keys)
	if err != nil {
		return err
	}
	var doc deleteResult
	for _, o := range outcomes {
		switch {
		case o.Err != nil:
			doc.Errors = append(doc.Errors, deleteErrorXML{Key: string(o.Key), Code: o.Err.Code, Message: o.Err.Message})
		case !req.Quiet:
			doc.Deleted = append(doc.Deleted, deletedXML{Key: string(o.Key)})
		}
	}
	return writeXML(w, http.StatusOK, doc)
}
