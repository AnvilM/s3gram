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
	// modeCheck is a call whose caller judges the answer itself: health is never touched.
	modeCheck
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
	APITimeout      time.Duration
	TransferTimeout time.Duration
	// CacheMaxBytes is the size limit of the download cache; 0 disables it.
	CacheMaxBytes int64
	CacheDir      string
	TmpDir        string
	// Observer is told about the attempts and events of the driver; nil tells nobody.
	Observer Observer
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
	obs    Observer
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
		obs:    cfg.Observer,
		log:    log,
	}
	if d.obs == nil {
		d.obs = noObserver{}
	}
	if cfg.CacheMaxBytes > 0 {
		c, err := cache.New(cfg.CacheDir, cfg.TmpDir, cfg.CacheMaxBytes, d.obs.Event, log)
		if err != nil {
			return nil, fmt.Errorf("cache: %w", err)
		}
		d.cache = c
	}
	return d, nil
}

// Reserve takes the send slot of an upload.
func (d *Driver) Reserve(to driver.Lists) (driver.Pair, error) {
	t, err := d.reg.SelectUpload(to.BotIDs, to.ChatIDs)
	if err != nil {
		d.refused(err)
		return driver.Pair{}, err
	}
	return driver.Pair{BotID: t.BotID, ChatID: t.ChatID}, nil
}

// refused reports a send that was refused before Telegram was asked.
func (d *Driver) refused(err error) {
	var le *driver.LimitError
	switch {
	case errors.As(err, &le):
		d.obs.Event(eventLimitRefused, 0)
	case errors.Is(err, registry.ErrNoTarget):
		d.obs.Event(eventNoTarget, 0)
	}
}

// Put uploads a file through the pair that the registry selects: a usable bot and a usable inbox chat of opts.To.
func (d *Driver) Put(ctx context.Context, path string, size int64, opts driver.PutOptions) (driver.Location, error) {
	return d.send(ctx, path, size, opts.To, opts.Reserved)
}

// errRepick is the error of an attempt that proved a fault of an entity and marked its health: the next attempt
// chooses another target at once and no attempt is used.
var errRepick = errors.New("entity marked, choose again")

// Copy forwards the message of src into the pair that the registry selects: a storage chat of to and a bot of to
// that has healthy links to the target and to the source chat. The forwarded message must carry the document of
// the source; otherwise it is deleted again and the copy is impossible by forwarding.
func (d *Driver) Copy(ctx context.Context, src driver.Location, size int64, to driver.Lists) (driver.Location, error) {
	// The bot of the source is not asked for: any bot with a link to the source chat can forward from it.
	if err := d.readableChat(src.ChatID); err != nil {
		return driver.Location{}, err
	}
	var loc driver.Location
	var last *driver.Pair
	err := d.retry(ctx, opForward, modeRepick, func() (driver.Pair, error) {
		// INV TGP-19: every attempt picks a target and a bot among the lists of the caller.
		pair, err := d.pickForward(src.ChatID, to, last)
		if errors.Is(err, registry.ErrNoTarget) {
			if d.reg.HasTarget(to.ChatIDs, to.BotIDs) {
				return driver.Pair{}, fmt.Errorf("%w: no usable bot with healthy links to a target chat and to chat %d", driver.ErrCannotForward, src.ChatID)
			}
			d.refused(registry.ErrNoTarget)
			return driver.Pair{}, registry.ErrNoTarget
		}
		if err != nil {
			d.refused(err)
			return driver.Pair{}, err
		}
		last = &pair
		token, err := d.token(pair.BotID)
		if err != nil {
			return pair, err
		}
		start := time.Now()
		msg, err := d.api.forwardMessage(ctx, token, pair.ChatID, src.ChatID, src.MessageID)
		d.observe(ctx, opForward, pair.BotID, pair.ChatID, start, err, 0)
		if err != nil {
			if class := classify(opForward, err); class == classLinkForbidden || class == classChatNotFound {
				return pair, d.blameForward(ctx, token, pair, src.ChatID, class)
			}
			return pair, err
		}
		chatID := msg.Chat.ID
		if chatID == 0 {
			chatID = pair.ChatID
		}
		doc := msg.Document
		if doc == nil || doc.FileSize != size || doc.FileUniqueID != src.FileUniqueID {
			d.dropForwarded(ctx, token, pair.BotID, chatID, msg.MessageID)
			return pair, fmt.Errorf("%w: the forwarded message is not the source file", driver.ErrCannotForward)
		}
		loc = driver.Location{
			BotID:        pair.BotID,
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

// blameForward settles whose fault a 403 or a missing chat of forwardMessage is: the fault may be in the source
// chat. It asks Telegram about the bot in the source chat first. When that fails for good, or the bot is not an
// administrator that may post there, the link (bot, source chat) is marked dead; otherwise the link (bot, target
// chat) is. It returns errRepick when it marked a link, so that another bot is chosen without using an attempt.
// A transient answer marks nothing and the error is an ordinary failed attempt.
func (d *Driver) blameForward(ctx context.Context, token string, pair driver.Pair, source int64, class errClass) error {
	member, err := d.ChatMember(ctx, token, pair.BotID, source)
	var dead *registry.LinkObservation
	switch {
	case err == nil:
		if o := registry.ObserveMember(driver.Pair{BotID: pair.BotID, ChatID: source}, member); o.Health == registry.HealthDead {
			dead = &o
		}
	case errors.Is(err, driver.ErrChatNotFound):
		dead = &registry.LinkObservation{Health: registry.HealthDead, Reason: registry.ReasonChatNotFound}
	case errors.Is(err, driver.ErrForbidden):
		dead = &registry.LinkObservation{Health: registry.HealthDead, Reason: registry.ReasonForbidden}
	case errors.Is(err, driver.ErrBotRejected):
		if err := d.health.MarkBot(ctx, pair.BotID, registry.HealthDead, registry.ReasonUnauthorized); err != nil {
			return fmt.Errorf("%w: mark bot: %v", driver.ErrUnavailable, err)
		}
		return errRepick
	default:
		return fmt.Errorf("check the source chat %d: %v", source, err)
	}
	// INV TGP-20: a permanent answer marks health at once, inside the failing call; a transient one never does.
	markChat, reason := pair.ChatID, class.reason()
	if dead != nil {
		markChat, reason = source, dead.Reason
	}
	if err := d.health.MarkLink(ctx, pair.BotID, markChat, registry.HealthDead, reason); err != nil {
		return fmt.Errorf("%w: mark link: %v", driver.ErrUnavailable, err)
	}
	d.log.Warn("forward answer marks health", "bot_id", pair.BotID, "chat_id", markChat, "reason", reason)
	return errRepick
}

// dropForwarded deletes a forwarded message that turned out to be unusable. A failure is logged and ignored.
func (d *Driver) dropForwarded(ctx context.Context, token string, botID, chatID, messageID int64) {
	params := map[string]int64{"chat_id": chatID, "message_id": messageID}
	start := time.Now()
	err := d.api.callJSON(ctx, token, opDelete, params, nil)
	d.observe(ctx, opDelete, botID, chatID, start, err, 0)
	if err != nil {
		d.log.Warn("delete of a rejected forward failed", "chat_id", chatID, "message_id", messageID, "err", err)
	}
}

// token returns the token of a bot for a call about its files. A bot that is
// not registered or is dead is driver.ErrUnavailable.
func (d *Driver) token(botID int64) (string, error) {
	view := d.reg.Load()
	bot, known := view.Bot(botID)
	// INV TGP-14: an unreadable bot is a failure of the storage, never a missing file.
	if !known {
		return "", fmt.Errorf("%w: bot %d is not registered", driver.ErrUnavailable, botID)
	}
	if bot.Unreadable() {
		return "", fmt.Errorf("%w: bot %d is unreadable", driver.ErrUnavailable, botID)
	}
	token, ok := view.Token(botID)
	if !ok {
		return "", fmt.Errorf("%w: bot %d has no token", driver.ErrUnavailable, botID)
	}
	return token, nil
}

// readableChat answers driver.ErrUnavailable for a chat that is not registered or is dead.
func (d *Driver) readableChat(chatID int64) error {
	// INV TGP-14: an unreadable chat is a failure of the storage, never a missing file.
	if chat, ok := d.reg.Load().Chat(chatID); !ok || chat.Unreadable() {
		return fmt.Errorf("%w: chat %d is unreadable", driver.ErrUnavailable, chatID)
	}
	return nil
}

// send uploads the file through the pair that the registry selects, choosing again on every attempt and
// after every permanent answer. The first attempt goes through reserved when it is set.
func (d *Driver) send(ctx context.Context, path string, size int64, to driver.Lists, reserved *driver.Pair) (driver.Location, error) {
	var loc driver.Location
	var last *driver.Pair
	err := d.retry(ctx, opSend, modeRepick, func() (driver.Pair, error) {
		var pair driver.Pair
		if reserved != nil {
			pair, reserved = *reserved, nil
		} else {
			var err error
			if pair, err = d.pickUpload(to, last); err != nil {
				d.refused(err)
				return driver.Pair{}, err
			}
		}
		last = &pair
		token, err := d.token(pair.BotID)
		if err != nil {
			return pair, err
		}
		start := time.Now()
		msg, err := d.api.sendDocument(ctx, token, pair.ChatID, path, size)
		d.observe(ctx, opSend, pair.BotID, pair.ChatID, start, err, size)
		if err != nil {
			return pair, err
		}
		if msg.Document == nil {
			return pair, errors.New("sendDocument answer has no document")
		}
		chatID := msg.Chat.ID
		if chatID == 0 {
			chatID = pair.ChatID
		}
		loc = driver.Location{
			BotID:        pair.BotID,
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

// pickUpload takes the pair of an attempt of an upload: a free one if there is one, otherwise the pair of the
// previous attempt, whose send is then recorded without being gated, when that pair can still carry the upload.
func (d *Driver) pickUpload(to driver.Lists, last *driver.Pair) (driver.Pair, error) {
	t, err := d.reg.SelectUpload(to.BotIDs, to.ChatIDs)
	if err == nil {
		return driver.Pair{BotID: t.BotID, ChatID: t.ChatID}, nil
	}
	var le *driver.LimitError
	if errors.As(err, &le) && last != nil && d.reg.ReuseUpload(*last, to.BotIDs, to.ChatIDs) {
		return *last, nil
	}
	return driver.Pair{}, err
}

// pickForward takes the pair of an attempt of a forward from the source chat into one of the chats of to, as
// pickUpload does for an upload.
func (d *Driver) pickForward(source int64, to driver.Lists, last *driver.Pair) (driver.Pair, error) {
	t, err := d.reg.SelectForward(source, to.ChatIDs, to.BotIDs)
	if err == nil {
		return driver.Pair{BotID: t.BotID, ChatID: t.ChatID}, nil
	}
	var le *driver.LimitError
	if errors.As(err, &le) && last != nil && d.reg.ReuseForward(*last, source, to.BotIDs) {
		return *last, nil
	}
	return driver.Pair{}, err
}

// Read serves a byte range: from the cache when the file is there, otherwise
// by getFile and a download of the range or of the whole file.
func (d *Driver) Read(ctx context.Context, loc driver.Location, offset, length int64) (driver.Stream, error) {
	s, err := d.read(ctx, loc, offset, length)
	if err != nil {
		return driver.Stream{}, err
	}
	s.Body = &countedBody{ReadCloser: s.Body, report: func(n int64) { d.obs.Event(eventBytesServed, n) }}
	return s, nil
}

func (d *Driver) read(ctx context.Context, loc driver.Location, offset, length int64) (driver.Stream, error) {
	token, err := d.token(loc.BotID)
	if err != nil {
		return driver.Stream{}, err
	}
	if err := d.readableChat(loc.ChatID); err != nil {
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
		start := time.Now()
		err := d.api.callJSON(ctx, token, opGetFile, map[string]string{"file_id": loc.FileID}, &fi)
		d.observe(ctx, opGetFile, loc.BotID, loc.ChatID, start, err, 0)
		return driver.Pair{BotID: loc.BotID}, err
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
			resp, err := d.open(ctx, loc.BotID, loc.ChatID, token, fi.FilePath, nil)
			if err != nil {
				return nil, err
			}
			return resp.Body, nil
		})
	}
	return d.direct(ctx, loc.BotID, loc.ChatID, token, fi.FilePath, offset, n)
}

// direct downloads n bytes from offset. It asks for the range and, when the
// endpoint ignores it and answers the whole file, skips the prefix and stops
// after n bytes.
func (d *Driver) direct(ctx context.Context, botID, chatID int64, token, filePath string, offset, n int64) (driver.Stream, error) {
	resp, err := d.open(ctx, botID, chatID, token, filePath, &byteRange{start: offset, end: offset + n - 1})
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
func (d *Driver) open(ctx context.Context, botID, chatID int64, token, filePath string, rng *byteRange) (*http.Response, error) {
	var resp *http.Response
	err := d.retry(ctx, opDownload, modeFixed, func() (driver.Pair, error) {
		start := time.Now()
		r, err := d.api.openFile(ctx, token, filePath, rng)
		d.observe(ctx, opDownload, botID, chatID, start, err, 0)
		if err != nil {
			return driver.Pair{BotID: botID}, err
		}
		// The bytes are counted on the body, so an aborted download and a skipped prefix are included.
		r.Body = &countedBody{ReadCloser: r.Body, report: func(n int64) {
			d.obs.Transferred(Call{BotID: botID, ChatID: chatID, Op: opNames[opDownload], Outcome: outcomeOK, Bytes: n})
		}}
		resp = r
		return driver.Pair{BotID: botID}, nil
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// Delete makes one attempt to delete the message of a file, with the bot that holds it, or with another bot
// that may delete in the chat when that one cannot act. A message that is gone already is a success.
func (d *Driver) Delete(ctx context.Context, loc driver.Location) driver.DeleteResult {
	botID, ok := d.reg.Load().Actor(loc.BotID, loc.ChatID)
	if !ok {
		return driver.DeleteResult{Outcome: driver.DeleteUnreachable, Err: fmt.Errorf("no bot can act in chat %d", loc.ChatID)}
	}
	if wait := d.reg.BlockedFor(botID); wait > 0 {
		d.obs.Event(eventLimitRefused, 0)
		return driver.DeleteResult{Outcome: driver.DeleteLimited, RetryAfter: wait, Err: fmt.Errorf("bot %d is blocked", botID)}
	}
	token, err := d.token(botID)
	if err != nil {
		return driver.DeleteResult{Outcome: driver.DeleteTransient, Err: err}
	}
	params := map[string]int64{"chat_id": loc.ChatID, "message_id": loc.MessageID}
	start := time.Now()
	err = d.api.callJSON(ctx, token, opDelete, params, nil)
	d.observe(ctx, opDelete, botID, loc.ChatID, start, err, 0)
	if err == nil {
		return driver.DeleteResult{Outcome: driver.DeleteDone}
	}
	var ae *apiError
	_ = errors.As(err, &ae)
	switch class := classify(opDelete, err); {
	case class == classTransient:
		return driver.DeleteResult{Outcome: driver.DeleteTransient, Err: err}
	case class == classRateLimited:
		ra := time.Duration(ae.RetryAfter) * time.Second
		if ra <= 0 {
			ra = d.cfg.RetryBaseDelay
		}
		// INV TGP-5: a 429 blocks the bot for the full retry_after.
		d.reg.Block(botID, ra)
		return driver.DeleteResult{Outcome: driver.DeleteLimited, RetryAfter: ra, Err: err}
	case class.permanent():
		d.markPermanent(ctx, driver.Pair{BotID: botID, ChatID: loc.ChatID}, class)
		return driver.DeleteResult{Outcome: driver.DeleteDenied, Err: err}
	case strings.Contains(strings.ToLower(ae.Description), "message to delete not found"):
		return driver.DeleteResult{Outcome: driver.DeleteDone}
	}
	return driver.DeleteResult{Outcome: driver.DeleteRefused, Err: err}
}

// GetMe asks Telegram who owns token.
func (d *Driver) GetMe(ctx context.Context, token string) (driver.BotInfo, error) {
	botID, _ := registry.BotID(token)
	var me botIdentity
	err := d.retry(ctx, opGetMe, modeCheck, func() (driver.Pair, error) {
		start := time.Now()
		var err error
		me, err = d.api.getMe(ctx, token)
		d.observe(ctx, opGetMe, botID, 0, start, err, 0)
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
	err := d.retry(ctx, opChatMember, modeCheck, func() (driver.Pair, error) {
		start := time.Now()
		var err error
		m, err = d.api.getChatMember(ctx, token, chatID, botID)
		d.observe(ctx, opChatMember, botID, chatID, start, err, 0)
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
		out.CanPost, out.CanDelete = true, true
	case "administrator":
		out.CanPost = m.CanPostMessages == nil || *m.CanPostMessages
		out.CanDelete = isTrue(m.CanDeleteMessages)
	}
	return out
}

func isTrue(b *bool) bool { return b != nil && *b }

// CacheStats reads the use of the download cache; all zero when the cache is disabled.
func (d *Driver) CacheStats() (cache.Stats, error) {
	if d.cache == nil {
		return cache.Stats{}, nil
	}
	return d.cache.Stats()
}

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
		if errors.Is(err, errRepick) {
			// A link or a bot was marked dead; the next attempt chooses another target and uses no attempt.
			attempt--
			continue
		}
		if errors.Is(err, driver.ErrCannotForward) {
			return err
		}
		var le *driver.LimitError
		if errors.As(err, &le) {
			return err
		}
		if errors.Is(err, registry.ErrNoTarget) {
			return fmt.Errorf("%s: %w", op, err)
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
			// INV TGP-5: a 429 blocks the bot for the full retry_after and goes to the caller at once.
			d.reg.Block(pair.BotID, ra)
			d.log.Warn("telegram rate limit", "op", op, "bot_id", pair.BotID, "retry_after", ra)
			return &driver.LimitError{RetryAfter: ra}
		case class == classSourceGone:
			return fmt.Errorf("%w: %s: %s", driver.ErrNotFound, op, ae.Description)
		case class == classRequestError:
			return d.fatal(op, ae)
		case class.permanent():
			if mode == modeCheck {
				return checkError(op, class)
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
	// INV TGP-20: a permanent answer marks health at once, inside the failing call; a transient one never does.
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

// checkError is the error of a check call that got a permanent answer.
func checkError(op string, class errClass) error {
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
