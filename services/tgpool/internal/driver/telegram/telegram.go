// Package telegram is the Telegram driver of tgpool. It stores files as
// documents in Telegram chats through the cloud Bot API.
package telegram

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"project/tgpool/internal/cache"
	"project/tgpool/internal/driver"
	"project/tgpool/internal/pool"
)

const (
	maxBackoff = 30 * time.Second

	opGetFile   = "getFile"
	opDownload  = "download"
	opDelete    = "deleteMessage"
	opSend      = "sendDocument"
	opPinnedGet = "getChat"
)

// Bot is a bot of the pool.
type Bot struct {
	ID    int64
	Token string
}

// Config configures the Telegram driver.
type Config struct {
	APIBase               string
	Bots                  []Bot
	DataChats             []int64
	ControlChat           int64
	ControlBotID          int64
	BotMessagesPerSecond  int
	ChatMinInterval       time.Duration
	ChatMessagesPerMinute int
	MaxAttempts           int
	RetryBaseDelay        time.Duration
	RetryAfterMax         time.Duration
	APITimeout            time.Duration
	TransferTimeout       time.Duration
	// CacheMaxBytes is the size limit of the download cache; 0 disables it.
	CacheMaxBytes int64
	CacheDir      string
	TmpDir        string
}

// Driver implements driver.Driver over the Bot API.
type Driver struct {
	cfg    Config
	api    *botAPI
	pool   *pool.Pool
	tokens map[int64]string
	cache  *cache.Cache
	log    *slog.Logger
}

var _ driver.Driver = (*Driver)(nil)

// New builds the driver. It does not contact Telegram.
func New(cfg Config, log *slog.Logger) (*Driver, error) {
	tokens := make(map[int64]string, len(cfg.Bots))
	botIDs := make([]int64, 0, len(cfg.Bots))
	for _, b := range cfg.Bots {
		tokens[b.ID] = b.Token
		botIDs = append(botIDs, b.ID)
	}
	if _, ok := tokens[cfg.ControlBotID]; !ok {
		return nil, errors.New("the control bot is not one of the configured bots")
	}
	d := &Driver{
		cfg: cfg,
		api: &botAPI{
			base:     strings.TrimRight(cfg.APIBase, "/"),
			call:     &http.Client{Timeout: cfg.APITimeout},
			transfer: &http.Client{Timeout: cfg.TransferTimeout},
		},
		pool: pool.New(botIDs, cfg.DataChats, pool.Limits{
			BotInterval:   time.Second / time.Duration(cfg.BotMessagesPerSecond),
			ChatInterval:  cfg.ChatMinInterval,
			ChatPerMinute: cfg.ChatMessagesPerMinute,
		}),
		tokens: tokens,
		log:    log,
	}
	if cfg.CacheMaxBytes > 0 {
		c, err := cache.New(cfg.CacheDir, cfg.TmpDir, cfg.CacheMaxBytes, log)
		if err != nil {
			return nil, fmt.Errorf("cache: %w", err)
		}
		d.cache = c
	}
	return d, nil
}

// Put uploads a data file through the next available (bot, chat) pair.
func (d *Driver) Put(ctx context.Context, path string, size int64, exclude []driver.Pair) (driver.Location, error) {
	return d.send(ctx, path, size, func(ctx context.Context) (driver.Pair, error) {
		return d.pool.Acquire(ctx, exclude)
	})
}

// PutControl uploads a file to the control chat with the control bot.
func (d *Driver) PutControl(ctx context.Context, path string, size int64) (driver.Location, error) {
	ctl := driver.Pair{BotID: d.cfg.ControlBotID, ChatID: d.cfg.ControlChat}
	return d.send(ctx, path, size, func(ctx context.Context) (driver.Pair, error) {
		return d.pool.AcquireFixed(ctx, ctl)
	})
}

func (d *Driver) send(ctx context.Context, path string, size int64, acquire func(context.Context) (driver.Pair, error)) (driver.Location, error) {
	var loc driver.Location
	err := d.retry(ctx, opSend, func() (int64, error) {
		pr, err := acquire(ctx)
		if err != nil {
			return 0, err
		}
		msg, err := d.api.sendDocument(ctx, d.tokens[pr.BotID], pr.ChatID, path, size)
		if err != nil {
			return pr.BotID, err
		}
		if msg.Document == nil {
			return pr.BotID, errors.New("sendDocument answer has no document")
		}
		chatID := msg.Chat.ID
		if chatID == 0 {
			chatID = pr.ChatID
		}
		loc = driver.Location{
			BotID:        pr.BotID,
			ChatID:       chatID,
			MessageID:    msg.MessageID,
			FileID:       msg.Document.FileID,
			FileUniqueID: msg.Document.FileUniqueID,
		}
		return pr.BotID, nil
	})
	if err != nil {
		return driver.Location{}, err
	}
	return loc, nil
}

// Read serves a byte range: from the cache when the file is there, otherwise
// by getFile and a download of the range or of the whole file.
func (d *Driver) Read(ctx context.Context, loc driver.Location, offset, length int64) (driver.Stream, error) {
	token, ok := d.tokens[loc.BotID]
	if !ok {
		return driver.Stream{}, driver.ErrNotFound
	}
	if d.cache != nil && loc.FileUniqueID != "" {
		s, found, err := d.cache.Cached(loc.FileUniqueID, offset, length)
		if err != nil {
			return driver.Stream{}, err
		}
		if found {
			return s, nil
		}
	}
	var fi fileInfo
	err := d.retry(ctx, opGetFile, func() (int64, error) {
		return loc.BotID, d.api.callJSON(ctx, token, "getFile", map[string]string{"file_id": loc.FileID}, &fi)
	})
	if err != nil {
		return driver.Stream{}, err
	}
	if fi.FileSize <= 0 || fi.FilePath == "" {
		return driver.Stream{}, fmt.Errorf("%w: getFile answer has no file size or path", driver.ErrUnavailable)
	}
	if offset >= fi.FileSize {
		return driver.Stream{}, driver.ErrOutOfRange
	}
	n := fi.FileSize - offset
	if length >= 0 && length < n {
		n = length
	}
	if d.cache != nil && fi.FileUniqueID != "" && fi.FileSize <= d.cache.MaxBytes() {
		return d.cache.Open(ctx, fi.FileUniqueID, fi.FileSize, offset, n, func(ctx context.Context) (io.ReadCloser, error) {
			resp, err := d.open(ctx, loc.BotID, token, fi.FilePath, nil)
			if err != nil {
				return nil, err
			}
			return resp.Body, nil
		})
	}
	return d.direct(ctx, loc.BotID, token, fi.FilePath, offset, n)
}

// direct downloads n bytes from offset. It asks for the range and, when the
// endpoint ignores it and answers the whole file, skips the prefix and stops
// after n bytes.
func (d *Driver) direct(ctx context.Context, botID int64, token, filePath string, offset, n int64) (driver.Stream, error) {
	resp, err := d.open(ctx, botID, token, filePath, &byteRange{start: offset, end: offset + n - 1})
	if err != nil {
		return driver.Stream{}, err
	}
	if resp.StatusCode == http.StatusOK && offset > 0 {
		if _, err := io.CopyN(io.Discard, resp.Body, offset); err != nil {
			_ = resp.Body.Close()
			if ctx.Err() != nil {
				return driver.Stream{}, ctx.Err()
			}
			return driver.Stream{}, fmt.Errorf("%w: download: skip prefix: %v", driver.ErrUnavailable, stripURL(err))
		}
	}
	return driver.Stream{Body: driver.Limit(resp.Body, n), Length: n}, nil
}

// open starts a download with retries until the response headers.
func (d *Driver) open(ctx context.Context, botID int64, token, filePath string, rng *byteRange) (*http.Response, error) {
	var resp *http.Response
	err := d.retry(ctx, opDownload, func() (int64, error) {
		r, err := d.api.openFile(ctx, token, filePath, rng)
		if err != nil {
			return botID, err
		}
		resp = r
		return botID, nil
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// Delete removes the message of a file with the bot that holds it.
func (d *Driver) Delete(ctx context.Context, loc driver.Location) error {
	token, ok := d.tokens[loc.BotID]
	if !ok {
		return driver.ErrNotFound
	}
	params := map[string]int64{"chat_id": loc.ChatID, "message_id": loc.MessageID}
	return d.retry(ctx, opDelete, func() (int64, error) {
		return loc.BotID, d.api.callJSON(ctx, token, "deleteMessage", params, nil)
	})
}

// Pin pins a control message in the control chat.
func (d *Driver) Pin(ctx context.Context, loc driver.Location) error {
	return d.pinCall(ctx, "pinChatMessage", loc)
}

// Unpin unpins a control message in the control chat.
func (d *Driver) Unpin(ctx context.Context, loc driver.Location) error {
	return d.pinCall(ctx, "unpinChatMessage", loc)
}

func (d *Driver) pinCall(ctx context.Context, method string, loc driver.Location) error {
	botID := d.cfg.ControlBotID
	token := d.tokens[botID]
	params := map[string]any{
		"chat_id":              d.cfg.ControlChat,
		"message_id":           loc.MessageID,
		"disable_notification": true,
	}
	return d.retry(ctx, method, func() (int64, error) {
		return botID, d.api.callJSON(ctx, token, method, params, nil)
	})
}

// Pinned reads the most recently pinned message of the control chat with getChat.
func (d *Driver) Pinned(ctx context.Context) (driver.Location, int64, error) {
	botID := d.cfg.ControlBotID
	token := d.tokens[botID]
	var chat struct {
		PinnedMessage *message `json:"pinned_message"`
	}
	err := d.retry(ctx, opPinnedGet, func() (int64, error) {
		return botID, d.api.callJSON(ctx, token, "getChat", map[string]int64{"chat_id": d.cfg.ControlChat}, &chat)
	})
	if err != nil {
		return driver.Location{}, 0, err
	}
	msg := chat.PinnedMessage
	if msg == nil || msg.Document == nil {
		return driver.Location{}, 0, driver.ErrNotFound
	}
	chatID := msg.Chat.ID
	if chatID == 0 {
		chatID = d.cfg.ControlChat
	}
	loc := driver.Location{
		BotID:        botID,
		ChatID:       chatID,
		MessageID:    msg.MessageID,
		FileID:       msg.Document.FileID,
		FileUniqueID: msg.Document.FileUniqueID,
	}
	size := msg.Document.FileSize
	if size <= 0 {
		var fi fileInfo
		err := d.retry(ctx, opGetFile, func() (int64, error) {
			return botID, d.api.callJSON(ctx, token, "getFile", map[string]string{"file_id": loc.FileID}, &fi)
		})
		if err != nil {
			return driver.Location{}, 0, err
		}
		size = fi.FileSize
	}
	return loc, size, nil
}

// Health is always healthy: the driver has no local dependency.
func (d *Driver) Health(context.Context) error { return nil }

// retry runs fn until it succeeds, fails for good or MaxAttempts is reached.
// fn returns the bot it used, so that a 429 can block that bot.
func (d *Driver) retry(ctx context.Context, op string, fn func() (int64, error)) error {
	var last error
	for attempt := 1; attempt <= d.cfg.MaxAttempts; attempt++ {
		botID, err := fn()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		wait := d.backoff(attempt)
		var ae *apiError
		if errors.As(err, &ae) {
			switch {
			case ae.Code == http.StatusTooManyRequests:
				ra := time.Duration(ae.RetryAfter) * time.Second
				if ra <= 0 {
					ra = wait
				}
				// INV TGP-5: a 429 blocks the bot for retry_after; a longer wait fails the attempt.
				d.pool.Block(botID, ra)
				if ra <= d.cfg.RetryAfterMax {
					wait = ra
				}
			case ae.Code >= http.StatusInternalServerError:
			default:
				return d.fatal(op, ae)
			}
		}
		d.log.Warn("telegram call failed", "op", op, "attempt", attempt, "bot_id", botID, "err", err)
		last = err
		if attempt < d.cfg.MaxAttempts {
			if err := driver.Sleep(ctx, wait); err != nil {
				return err
			}
		}
	}
	return fmt.Errorf("%w: %s: %v", driver.ErrUnavailable, op, last)
}

func (d *Driver) backoff(attempt int) time.Duration {
	delay := d.cfg.RetryBaseDelay
	for i := 1; i < attempt && delay < maxBackoff; i++ {
		delay *= 2
	}
	if delay > maxBackoff {
		delay = maxBackoff
	}
	return delay
}

// fatal maps an answer that retrying cannot change.
func (d *Driver) fatal(op string, ae *apiError) error {
	if (op == opGetFile || op == opDownload) && isNotFound(ae) {
		return fmt.Errorf("%w: %s: %s", driver.ErrNotFound, op, ae.Description)
	}
	return fmt.Errorf("%w: %s: %v", driver.ErrUnavailable, op, ae)
}

func isNotFound(ae *apiError) bool {
	if ae.Code == http.StatusNotFound {
		return true
	}
	if ae.Code != http.StatusBadRequest {
		return false
	}
	desc := strings.ToLower(ae.Description)
	return strings.Contains(desc, "file_id") || strings.Contains(desc, "not found")
}
