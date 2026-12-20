package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"strconv"
	"strings"

	"project/tgpool/internal/driver"
)

// apiError is a failed Bot API call. The text comes from Telegram and never holds a token.
type apiError struct {
	Code        int
	Description string
	RetryAfter  int
	// Unparsable marks an answer that is not a Bot API envelope, for example a page of a proxy.
	Unparsable bool
}

func (e *apiError) Error() string {
	return fmt.Sprintf("telegram error %d: %s", e.Code, e.Description)
}

type envelope struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

type document struct {
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
	FileSize     int64  `json:"file_size"`
}

type message struct {
	MessageID int64 `json:"message_id"`
	Chat      struct {
		ID int64 `json:"id"`
	} `json:"chat"`
	Document *document `json:"document"`
}

// botIdentity is the answer of getMe.
type botIdentity struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

// chatMember is the answer of getChatMember. The right fields are present only for an administrator;
// an absent field is nil, which is not the same as false.
type chatMember struct {
	Status            string `json:"status"`
	CanPostMessages   *bool  `json:"can_post_messages"`
	CanDeleteMessages *bool  `json:"can_delete_messages"`
	CanPinMessages    *bool  `json:"can_pin_messages"`
	CanEditMessages   *bool  `json:"can_edit_messages"`
}

type fileInfo struct {
	FileUniqueID string `json:"file_unique_id"`
	FileSize     int64  `json:"file_size"`
	FilePath     string `json:"file_path"`
}

type byteRange struct {
	start int64
	end   int64
}

// botAPI talks to the Bot API. It is the only code that handles a bot token.
type botAPI struct {
	base     string
	call     *http.Client
	transfer *http.Client
}

// botURL builds the request URL of a bot: base + prefix + token + "/" + tail.
// INV TGP-1: this is the only place that puts a token into a URL; the URL never leaves this package.
func (b *botAPI) botURL(token, prefix, tail string) string {
	return b.base + prefix + token + "/" + tail
}

// stripURL reduces an HTTP client error to its underlying error.
// INV TGP-1: a *url.Error carries the request URL, which holds the token.
func stripURL(err error) error {
	var ue *url.Error
	for errors.As(err, &ue) {
		err = ue.Err
	}
	return err
}

func (b *botAPI) do(client *http.Client, req *http.Request) (*http.Response, error) {
	resp, err := client.Do(req)
	if err != nil {
		return nil, stripURL(err)
	}
	return resp, nil
}

// callJSON performs one Bot API call with a JSON body and decodes the result into out (may be nil).
func (b *botAPI) callJSON(ctx context.Context, token, method string, params, out any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("encode %s parameters: %w", method, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.botURL(token, "/bot", method), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build %s request: %w", method, stripURL(err))
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.do(b.call, req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return decodeEnvelope(resp, out)
}

// getMe asks who owns the token.
func (b *botAPI) getMe(ctx context.Context, token string) (botIdentity, error) {
	var me botIdentity
	if err := b.callJSON(ctx, token, "getMe", struct{}{}, &me); err != nil {
		return botIdentity{}, err
	}
	return me, nil
}

// getChatMember asks for the membership of the user in the chat.
func (b *botAPI) getChatMember(ctx context.Context, token string, chatID, userID int64) (chatMember, error) {
	var m chatMember
	params := map[string]int64{"chat_id": chatID, "user_id": userID}
	if err := b.callJSON(ctx, token, "getChatMember", params, &m); err != nil {
		return chatMember{}, err
	}
	return m, nil
}

// forwardMessage forwards a message into chatID without a notification and returns the new message.
func (b *botAPI) forwardMessage(ctx context.Context, token string, chatID, fromChatID, messageID int64) (message, error) {
	var msg message
	params := map[string]any{
		"chat_id":              chatID,
		"from_chat_id":         fromChatID,
		"message_id":           messageID,
		"disable_notification": true,
	}
	if err := b.callJSON(ctx, token, "forwardMessage", params, &msg); err != nil {
		return message{}, err
	}
	return msg, nil
}

func decodeEnvelope(resp *http.Response, out any) error {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read response: %w", stripURL(err))
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return &apiError{Code: resp.StatusCode, Description: "unexpected response", Unparsable: true}
	}
	if !env.OK {
		code := env.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		return &apiError{Code: code, Description: env.Description, RetryAfter: env.Parameters.RetryAfter}
	}
	if out != nil {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return fmt.Errorf("decode result: %w", err)
		}
	}
	return nil
}

// sendDocument uploads the file at path as one multipart document.
// INV TGP-6: the file name is random and there is no caption.
func (b *botAPI) sendDocument(ctx context.Context, token string, chatID int64, path string, size int64) (message, error) {
	name, err := driver.RandomName()
	if err != nil {
		return message{}, err
	}
	head, tail, contentType, err := multipartFrame(chatID, name+".bin")
	if err != nil {
		return message{}, fmt.Errorf("build multipart body: %w", err)
	}
	f, err := os.Open(path)
	if err != nil {
		return message{}, fmt.Errorf("open spool file: %w", err)
	}
	defer f.Close()
	body := io.MultiReader(bytes.NewReader(head), f, bytes.NewReader(tail))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.botURL(token, "/bot", "sendDocument"), io.NopCloser(body))
	if err != nil {
		return message{}, fmt.Errorf("build sendDocument request: %w", stripURL(err))
	}
	req.ContentLength = int64(len(head)) + size + int64(len(tail))
	req.Header.Set("Content-Type", contentType)
	resp, err := b.do(b.transfer, req)
	if err != nil {
		return message{}, err
	}
	defer resp.Body.Close()
	var msg message
	if err := decodeEnvelope(resp, &msg); err != nil {
		return message{}, err
	}
	return msg, nil
}

// multipartFrame returns the bytes that precede and follow the file content in
// a sendDocument body, so that the content length is known without buffering the file.
func multipartFrame(chatID int64, fileName string) (head, tail []byte, contentType string, err error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err = mw.WriteField("chat_id", strconv.FormatInt(chatID, 10)); err != nil {
		return nil, nil, "", err
	}
	if err = mw.WriteField("disable_notification", "true"); err != nil {
		return nil, nil, "", err
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="document"; filename="%s"`, fileName))
	h.Set("Content-Type", "application/octet-stream")
	if _, err = mw.CreatePart(h); err != nil {
		return nil, nil, "", err
	}
	head = append([]byte(nil), buf.Bytes()...)
	buf.Reset()
	if err = mw.Close(); err != nil {
		return nil, nil, "", err
	}
	tail = append([]byte(nil), buf.Bytes()...)
	return head, tail, mw.FormDataContentType(), nil
}

// openFile starts the download of a file. A status other than 200 or 206 is an error.
func (b *botAPI) openFile(ctx context.Context, token, filePath string, rng *byteRange) (*http.Response, error) {
	u := b.botURL(token, "/file/bot", strings.TrimLeft(filePath, "/"))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("build download request: %w", stripURL(err))
	}
	if rng != nil {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(rng.start, 10)+"-"+strconv.FormatInt(rng.end, 10))
	}
	resp, err := b.do(b.transfer, req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent {
		return resp, nil
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	ae := &apiError{Code: resp.StatusCode, Description: "download failed"}
	if resp.StatusCode == http.StatusTooManyRequests {
		ae.RetryAfter, _ = strconv.Atoi(resp.Header.Get("Retry-After"))
	}
	return nil, ae
}
