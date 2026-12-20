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
	"project/tgpool/internal/registry"
)

const (
	maxBackoff = 30 * time.Second

	opGetFile    = "getFile"
	opDownload   = "download"
	opDelete     = "deleteMessage"
	opSend       = "sendDocument"
	opForward    = "forwardMessage"
	opPin        = "pinChatMessage"
	opUnpin      = "unpinChatMessage"
	opPinnedGet  = "getChat"
	opGetMe      = "getMe"
	opChatMember = "getChatMember"
)

// callMode says what a permanent Telegram answer does to the registry.
type callMode int

const (
	// modeFixed is a call on a target the caller cannot change: a permanent answer marks health and fails the call.
	modeFixed callMode = iota
	// modeRepick is a call on a target chosen again for every attempt: a permanent answer marks health and the
	// call goes on with another target; it does not use up an attempt.
	modeRepick
	// modeProbe is a call whose caller judges the answer itself: health is never touched.
	modeProbe
)

// HealthSink records what a permanent Telegram answer proves. Its errors never contain a token.
type HealthSink interface {
	// MarkBot sets the health of a bot and the reason of it.
	MarkBot(ctx context.Context, botID int64, health, reason string) error
	// MarkLink sets the health of the link of a pair and the reason of it.
	MarkLink(ctx context.Context, botID, chatID int64, health, reason string) error
}

// Config configures the Telegram driver.
type Config struct {
	APIBase         string
	MaxAttempts     int
	RetryBaseDelay  time.Duration
	RetryAfterMax   time.Duration
	APITimeout      time.Duration
	TransferTimeout time.Duration
	// CacheMaxBytes is the size limit of the download cache; 0 disables it.
	CacheMaxBytes int64
	CacheDir      string
	TmpDir        string
}

// Driver implements driver.Driver over the Bot API. It takes the bots, their
// tokens and the choice of a target from the registry and reports what
// permanent answers prove to a HealthSink.
type Driver struct {
	cfg    Config
	api    *botAPI
	reg    *registry.Registry
	health HealthSink
	cache  *cache.Cache
	log    *slog.Logger
}

var _ driver.Driver = (*Driver)(nil)

// New builds the driver. It does not contact Telegram.
func New(cfg Config, reg *registry.Registry, health HealthSink, log *slog.Logger) (*Driver, error) {
	d := &Driver{
		cfg: cfg,
		api: &botAPI{
			base:     strings.TrimRight(cfg.APIBase, "/"),
			call:     &http.Client{Timeout: cfg.APITimeout},
			transfer: &http.Client{Timeout: cfg.TransferTimeout},
		},
		reg:    reg,
		health: health,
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

// Put uploads a file through the pair that the registry selects for opts.
func (d *Driver) Put(ctx context.Context, path string, size int64, opts driver.PutOptions) (driver.Location, error) {
	q := registry.Query{Purpose: registry.Duty(opts.Purpose), Pool: opts.Pool, Avoid: opts.Avoid}
	return d.send(ctx, path, size, func(ctx context.Context) (registry.Target, error) {
		return d.reg.Select(ctx, q)
	})
}

// Copy forwards the message of src into the pair that the registry selects: a link with the duty replicate in
// the pool whose bot is also a member of the source chat. The forwarded message must carry the document of the
// source; otherwise it is deleted again and the copy is impossible by forwarding.
func (d *Driver) Copy(ctx context.Context, src driver.Location, size int64, pool string, avoid []driver.Pair) (driver.Location, error) {
	q := registry.Query{Purpose: registry.DutyReplicate, Pool: pool, Avoid: avoid, SourceChat: src.ChatID}
	var loc driver.Location
	err := d.retry(ctx, opForward, modeRepick, func() (driver.Pair, error) {
		// INV TGP-12: a forward goes only through a link that is usable for the pool and the duty and whose bot can see the source chat.
		t, err := d.reg.Select(ctx, q)
		if errors.Is(err, registry.ErrNoTarget) {
			if _, err := d.reg.Plan(registry.Query{Purpose: q.Purpose, Pool: pool, Avoid: avoid}); err == nil {
				return driver.Pair{}, fmt.Errorf("%w: no bot of the pool is a member of chat %d", driver.ErrCannotForward, src.ChatID)
			}
			return driver.Pair{}, registry.ErrNoTarget
		}
		if err != nil {
			return driver.Pair{}, err
		}
		pair := driver.Pair{BotID: t.BotID, ChatID: t.ChatID}
		token, err := d.token(t.BotID)
		if err != nil {
			return pair, err
		}
		msg, err := d.api.forwardMessage(ctx, token, t.ChatID, src.ChatID, src.MessageID)
		if err != nil {
			return pair, err
		}
		chatID := msg.Chat.ID
		if chatID == 0 {
			chatID = t.ChatID
		}
		doc := msg.Document
		if doc == nil || doc.FileSize != size || doc.FileUniqueID != src.FileUniqueID {
			d.dropForwarded(ctx, token, chatID, msg.MessageID)
			return pair, fmt.Errorf("%w: the forwarded message is not the source file", driver.ErrCannotForward)
		}
		loc = driver.Location{
			BotID:        t.BotID,
			ChatID:       chatID,
			MessageID:    msg.MessageID,
			FileID:       doc.FileID,
			FileUniqueID: doc.FileUniqueID,
		}
		return pair, nil
	})
	if err != nil {
		return driver.Location{}, err
	}
	return loc, nil
}

// dropForwarded deletes a forwarded message that turned out to be unusable. A failure is logged and ignored.
func (d *Driver) dropForwarded(ctx context.Context, token string, chatID, messageID int64) {
	params := map[string]int64{"chat_id": chatID, "message_id": messageID}
	if err := d.api.callJSON(ctx, token, "deleteMessage", params, nil); err != nil {
		d.log.Warn("delete of a rejected forward failed", "chat_id", chatID, "message_id", messageID, "err", err)
	}
}

// ControlTargets lists the control targets that can take a document now.
func (d *Driver) ControlTargets() []driver.ControlTarget {
	return d.reg.Load().ControlTargets()
}

// PutControl uploads a file to the control chat chatID with the bot of its control target. The target is
// resolved again on every attempt, so a bot that died meanwhile is replaced by another bot of the chat.
func (d *Driver) PutControl(ctx context.Context, chatID int64, path string, size int64) (driver.Location, error) {
	return d.send(ctx, path, size, func(ctx context.Context) (registry.Target, error) {
		for _, t := range d.reg.Load().ControlTargets() {
			if t.ChatID == chatID {
				return registry.Target{BotID: t.BotID, ChatID: t.ChatID}, d.reg.Acquire(ctx, driver.Pair{BotID: t.BotID, ChatID: t.ChatID})
			}
		}
		return registry.Target{}, fmt.Errorf("control chat %d: %w", chatID, registry.ErrNoTarget)
	})
}

// token returns the token of a bot for a call about its files. A bot id that
// was never registered is driver.ErrNotFound; a bot that is deleted or dead is driver.ErrUnavailable.
func (d *Driver) token(botID int64) (string, error) {
	snap := d.reg.Load()
	bot, known := snap.Bot(botID)
	if !known {
		return "", driver.ErrNotFound
	}
	// INV TGP-14: an unreadable bot is a failure of the storage, never a missing file.
	if bot.Unreadable() {
		return "", fmt.Errorf("%w: bot %d is unreadable", driver.ErrUnavailable, botID)
	}
	token, ok := snap.Token(botID)
	if !ok {
		return "", fmt.Errorf("%w: bot %d has no token", driver.ErrUnavailable, botID)
	}
	return token, nil
}

// send uploads the file through the target that pick returns, choosing again on every attempt and
// after every permanent answer.
func (d *Driver) send(ctx context.Context, path string, size int64, pick func(context.Context) (registry.Target, error)) (driver.Location, error) {
	var loc driver.Location
	err := d.retry(ctx, opSend, modeRepick, func() (driver.Pair, error) {
		t, err := pick(ctx)
		if err != nil {
			return driver.Pair{}, err
		}
		pair := driver.Pair{BotID: t.BotID, ChatID: t.ChatID}
		token, err := d.token(t.BotID)
		if err != nil {
			return pair, err
		}
		msg, err := d.api.sendDocument(ctx, token, t.ChatID, path, size)
		if err != nil {
			return pair, err
		}
		if msg.Document == nil {
			return pair, errors.New("sendDocument answer has no document")
		}
		chatID := msg.Chat.ID
		if chatID == 0 {
			chatID = t.ChatID
		}
		loc = driver.Location{
			BotID:        t.BotID,
			ChatID:       chatID,
			MessageID:    msg.MessageID,
			FileID:       msg.Document.FileID,
			FileUniqueID: msg.Document.FileUniqueID,
		}
		return pair, nil
	})
	if err != nil {
		return driver.Location{}, err
	}
	return loc, nil
}

// Read serves a byte range: from the cache when the file is there, otherwise
// by getFile and a download of the range or of the whole file.
func (d *Driver) Read(ctx context.Context, loc driver.Location, offset, length int64) (driver.Stream, error) {
	token, err := d.token(loc.BotID)
	if err != nil {
		return driver.Stream{}, err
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
	err = d.retry(ctx, opGetFile, modeFixed, func() (driver.Pair, error) {
		return driver.Pair{BotID: loc.BotID}, d.api.callJSON(ctx, token, "getFile", map[string]string{"file_id": loc.FileID}, &fi)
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
	err := d.retry(ctx, opDownload, modeFixed, func() (driver.Pair, error) {
		r, err := d.api.openFile(ctx, token, filePath, rng)
		if err != nil {
			return driver.Pair{BotID: botID}, err
		}
		resp = r
		return driver.Pair{BotID: botID}, nil
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// Delete removes the message of a file with the bot that holds it, or with
// another bot that may delete in the chat when that one is not usable. It does
// nothing, and succeeds, when the chat is unreadable or no bot can act in it.
func (d *Driver) Delete(ctx context.Context, loc driver.Location) error {
	botID, ok := d.reg.Load().Actor(loc.BotID, loc.ChatID, func(l registry.Link) bool { return l.CanDelete })
	if !ok {
		d.log.Warn("delete skipped: no bot can act in the chat", "bot_id", loc.BotID, "chat_id", loc.ChatID)
		return nil
	}
	token, err := d.token(botID)
	if err != nil {
		return err
	}
	params := map[string]int64{"chat_id": loc.ChatID, "message_id": loc.MessageID}
	return d.retry(ctx, opDelete, modeFixed, func() (driver.Pair, error) {
		return driver.Pair{BotID: botID, ChatID: loc.ChatID}, d.api.callJSON(ctx, token, "deleteMessage", params, nil)
	})
}

// Pin pins a control message with the bot and in the chat of its location.
func (d *Driver) Pin(ctx context.Context, loc driver.Location) error {
	return d.pinCall(ctx, opPin, loc.BotID, loc)
}

// Unpin unpins a control message in the chat of its location, with the bot that holds it or, when that one is
// not usable, with another bot that may pin in the chat. It does nothing, and succeeds, when the chat is
// unreadable or no bot can act in it.
func (d *Driver) Unpin(ctx context.Context, loc driver.Location) error {
	botID, ok := d.reg.Load().Actor(loc.BotID, loc.ChatID, func(l registry.Link) bool { return l.CanPin })
	if !ok {
		d.log.Warn("unpin skipped: no bot can act in the chat", "bot_id", loc.BotID, "chat_id", loc.ChatID)
		return nil
	}
	return d.pinCall(ctx, opUnpin, botID, loc)
}

func (d *Driver) pinCall(ctx context.Context, method string, botID int64, loc driver.Location) error {
	token, err := d.token(botID)
	if err != nil {
		return err
	}
	params := map[string]any{
		"chat_id":              loc.ChatID,
		"message_id":           loc.MessageID,
		"disable_notification": true,
	}
	return d.retry(ctx, method, modeFixed, func() (driver.Pair, error) {
		return driver.Pair{BotID: botID, ChatID: loc.ChatID}, d.api.callJSON(ctx, token, method, params, nil)
	})
}

// Pinned reads the most recently pinned message of every control target with getChat. A target with nothing
// pinned is left out and a target that fails is reported in the failures; neither fails the call.
func (d *Driver) Pinned(ctx context.Context) ([]driver.PinnedFile, []driver.PinnedFailure) {
	files := []driver.PinnedFile{}
	failures := []driver.PinnedFailure{}
	for _, t := range d.reg.Load().ControlTargets() {
		f, err := d.pinnedOf(ctx, t)
		switch {
		case err == nil:
			files = append(files, f)
		case errors.Is(err, driver.ErrNotFound):
		default:
			reason := "error"
			if errors.Is(err, driver.ErrUnavailable) {
				reason = "unavailable"
			}
			d.log.Warn("pinned lookup failed", "bot_id", t.BotID, "chat_id", t.ChatID, "err", err)
			failures = append(failures, driver.PinnedFailure{ChatID: t.ChatID, BotID: t.BotID, Reason: reason})
		}
	}
	return files, failures
}

// pinnedOf reads the pinned document of one control target. Nothing pinned, or a pinned message that is not a
// document, is driver.ErrNotFound.
func (d *Driver) pinnedOf(ctx context.Context, t driver.ControlTarget) (driver.PinnedFile, error) {
	botID := t.BotID
	token, err := d.token(botID)
	if err != nil {
		return driver.PinnedFile{}, err
	}
	var chat struct {
		PinnedMessage *message `json:"pinned_message"`
	}
	err = d.retry(ctx, opPinnedGet, modeFixed, func() (driver.Pair, error) {
		return driver.Pair{BotID: botID, ChatID: t.ChatID}, d.api.callJSON(ctx, token, "getChat", map[string]int64{"chat_id": t.ChatID}, &chat)
	})
	if err != nil {
		return driver.PinnedFile{}, err
	}
	msg := chat.PinnedMessage
	if msg == nil || msg.Document == nil {
		return driver.PinnedFile{}, driver.ErrNotFound
	}
	chatID := msg.Chat.ID
	if chatID == 0 {
		chatID = t.ChatID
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
		err := d.retry(ctx, opGetFile, modeFixed, func() (driver.Pair, error) {
			return driver.Pair{BotID: botID}, d.api.callJSON(ctx, token, "getFile", map[string]string{"file_id": loc.FileID}, &fi)
		})
		if err != nil {
			return driver.PinnedFile{}, err
		}
		size = fi.FileSize
	}
	return driver.PinnedFile{ChatID: t.ChatID, BotID: botID, Location: loc, Size: size}, nil
}

// GetMe asks Telegram who owns token.
func (d *Driver) GetMe(ctx context.Context, token string) (driver.BotInfo, error) {
	botID, _ := registry.BotID(token)
	var me botIdentity
	err := d.retry(ctx, opGetMe, modeProbe, func() (driver.Pair, error) {
		var err error
		me, err = d.api.getMe(ctx, token)
		return driver.Pair{BotID: botID}, err
	})
	if err != nil {
		return driver.BotInfo{}, err
	}
	return driver.BotInfo{ID: me.ID, Username: me.Username}, nil
}

// ChatMember asks Telegram for the membership of bot botID in the chat.
func (d *Driver) ChatMember(ctx context.Context, token string, botID, chatID int64) (driver.Member, error) {
	var m chatMember
	err := d.retry(ctx, opChatMember, modeProbe, func() (driver.Pair, error) {
		var err error
		m, err = d.api.getChatMember(ctx, token, chatID, botID)
		return driver.Pair{BotID: botID, ChatID: chatID}, err
	})
	if err != nil {
		return driver.Member{}, err
	}
	return memberOf(m), nil
}

// memberOf turns the answer of getChatMember into the rights of the bot. A right that an administrator's
// answer leaves out is absent, not false, except that posting is allowed unless it is forbidden explicitly.
func memberOf(m chatMember) driver.Member {
	out := driver.Member{Status: m.Status}
	switch m.Status {
	case "creator":
		out.CanPost, out.CanDelete, out.CanPin = true, true, true
	case "administrator":
		out.CanPost = m.CanPostMessages == nil || *m.CanPostMessages
		out.CanDelete = isTrue(m.CanDeleteMessages)
		out.CanPin = isTrue(m.CanPinMessages) || isTrue(m.CanEditMessages)
	}
	return out
}

func isTrue(b *bool) bool { return b != nil && *b }

// Health is always healthy: the driver has no local dependency.
func (d *Driver) Health(context.Context) error { return nil }

// retry runs fn until it succeeds, fails for good or MaxAttempts is reached.
// fn returns the pair it used: the bot of a 429 is blocked, and a permanent
// answer marks the bot or the link of the pair according to mode.
func (d *Driver) retry(ctx context.Context, op string, mode callMode, fn func() (driver.Pair, error)) error {
	var last error
	for attempt := 1; attempt <= d.cfg.MaxAttempts; attempt++ {
		pair, err := fn()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, driver.ErrCannotForward) {
			return err
		}
		if errors.Is(err, registry.ErrNoTarget) {
			return fmt.Errorf("%w: %s: %v", driver.ErrUnavailable, op, err)
		}
		wait := d.backoff(attempt)
		var ae *apiError
		_ = errors.As(err, &ae)
		class := classify(op, err)
		switch {
		case class == classRateLimited:
			ra := time.Duration(ae.RetryAfter) * time.Second
			if ra <= 0 {
				ra = wait
			}
			// INV TGP-5: a 429 blocks the bot for retry_after; a longer wait fails the attempt.
			d.reg.Block(pair.BotID, ra)
			if ra <= d.cfg.RetryAfterMax {
				wait = ra
			}
		case class == classSourceGone:
			return fmt.Errorf("%w: %s: %s", driver.ErrNotFound, op, ae.Description)
		case class == classRequestError:
			return d.fatal(op, ae)
		case class.permanent():
			if mode == modeProbe {
				return probeError(op, class)
			}
			marked := d.markPermanent(ctx, pair, class)
			if mode == modeFixed || !marked {
				return fmt.Errorf("%w: %s: %s", driver.ErrUnavailable, op, class)
			}
			// The entity is out of the registry's choice now; the next target is chosen at once and no attempt is used.
			attempt--
			continue
		}
		d.log.Warn("telegram call failed", "op", op, "attempt", attempt, "bot_id", pair.BotID, "err", err)
		last = err
		if attempt < d.cfg.MaxAttempts {
			if err := driver.Sleep(ctx, wait); err != nil {
				return err
			}
		}
	}
	return fmt.Errorf("%w: %s: %v", driver.ErrUnavailable, op, last)
}

// markPermanent writes what a permanent answer proves: a refused token kills
// the bot, any other permanent answer kills the link of the pair. It reports
// whether the health was written; without a chat in the pair nothing is marked.
func (d *Driver) markPermanent(ctx context.Context, pair driver.Pair, class errClass) bool {
	// INV TGP-13: a permanent answer marks health at once, inside the failing call; a transient one never does.
	var err error
	switch {
	case class == classBotUnauthorized:
		err = d.health.MarkBot(ctx, pair.BotID, registry.HealthDead, class.reason())
	case pair.ChatID != 0:
		err = d.health.MarkLink(ctx, pair.BotID, pair.ChatID, registry.HealthDead, class.reason())
	default:
		return false
	}
	if err != nil {
		d.log.Error("mark health failed", "class", class.String(), "bot_id", pair.BotID, "chat_id", pair.ChatID, "err", err)
		return false
	}
	d.log.Warn("telegram answer marks health", "class", class.String(), "bot_id", pair.BotID, "chat_id", pair.ChatID)
	return true
}

// probeError is the error of a probe call that got a permanent answer.
func probeError(op string, class errClass) error {
	switch class {
	case classBotUnauthorized:
		return fmt.Errorf("%w: %s", driver.ErrBotRejected, op)
	case classLinkForbidden:
		return fmt.Errorf("%w: %s", driver.ErrForbidden, op)
	}
	return fmt.Errorf("%w: %s", driver.ErrChatNotFound, op)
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

// fatal maps an answer that retrying cannot change and that proves nothing about an entity.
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
