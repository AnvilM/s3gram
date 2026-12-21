package blobstore

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/google/uuid"
)

// maxStatesBody bounds one page of blob states.
const maxStatesBody = 256 << 10

// State is the availability of a blob that is not ok.
type State struct {
	ID       uuid.UUID `json:"id"`
	State    string    `json:"state"`
	Revision int64     `json:"revision"`
}

// StatesPage is one page of the blobs that are not ok.
type StatesPage struct {
	Items []State
	// Next is the id to continue after; uuid.Nil on the last page.
	Next uuid.UUID
	// Watermark is set on the first page: every change up to this revision is visible in the pages.
	Watermark int64
}

// States returns the page of blobs that are not ok after the given id, uuid.Nil for the first page. It is
// idempotent and retried.
func (c *Client) States(ctx context.Context, after uuid.UUID) (StatesPage, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	target := c.base + "/internal/v1/blob-states"
	if after != uuid.Nil {
		target += "?" + url.Values{"after": {after.String()}}.Encode()
	}
	resp, err := c.do(ctx, "blob states", http.MethodGet, target)
	if err != nil {
		return StatesPage{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return StatesPage{}, statusError(ctx, "blob states", resp)
	}
	var body struct {
		Items     []State `json:"items"`
		Next      string  `json:"next"`
		Watermark int64   `json:"watermark"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxStatesBody)).Decode(&body); err != nil {
		return StatesPage{}, fmt.Errorf("decode blob states: %w", err)
	}
	page := StatesPage{Items: body.Items, Watermark: body.Watermark}
	if body.Next != "" {
		if page.Next, err = uuid.Parse(body.Next); err != nil {
			return StatesPage{}, fmt.Errorf("decode blob states: next: %w", err)
		}
	}
	return page, nil
}
