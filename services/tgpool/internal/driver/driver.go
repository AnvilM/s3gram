// Package driver defines the storage interface served by tgpool and the types
// shared by the code that implements and uses it.
package driver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"
)

// Location identifies one stored file. Callers keep it and hand it back to read
// or delete the file.
type Location struct {
	BotID        int64  `json:"bot_id"`
	ChatID       int64  `json:"chat_id"`
	MessageID    int64  `json:"message_id"`
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
}

// Pair is a (bot, chat) combination a file is sent through.
type Pair struct {
	BotID  int64
	ChatID int64
}

// Purpose says why a file is uploaded; it decides which links may carry the upload.
type Purpose string

const (
	// PurposeIngest is a new file that comes from the host.
	PurposeIngest Purpose = "ingest"
	// PurposeReplicate is an extra copy of a stored file.
	PurposeReplicate Purpose = "replicate"
)

// PutOptions tell Put where a file may go.
type PutOptions struct {
	// Purpose is the duty a link must carry to take the upload.
	Purpose Purpose
	// Pool is the role of the chats that may receive the upload.
	Pool string
	// Avoid lists pairs whose chat is never used and whose bot and domains are avoided while another choice exists.
	Avoid []Pair
	// Reserved, when set, is the pair that Reserve gave for this upload; the first attempt goes through it.
	Reserved *Pair
}

// LimitError reports that a send limit stands in the way; nothing was sent.
type LimitError struct {
	// RetryAfter is the wait after which the call may be tried again.
	RetryAfter time.Duration
}

func (e *LimitError) Error() string { return "send limit: retry after " + e.RetryAfter.String() }

// DeleteOutcome says what one attempt to delete a message came to.
type DeleteOutcome int

const (
	// DeleteDone: the message is gone.
	DeleteDone DeleteOutcome = iota
	// DeleteLimited: the bot must wait; nothing was done.
	DeleteLimited
	// DeleteTransient: the call failed for a reason that may pass.
	DeleteTransient
	// DeleteDenied: Telegram refused the bot or its link to the chat, and health is marked, so that another bot
	// may be chosen.
	DeleteDenied
	// DeleteUnreachable: the chat is unreadable or no bot can act in it.
	DeleteUnreachable
	// DeleteRefused: Telegram refuses to delete the message, and retrying cannot change that.
	DeleteRefused
)

// DeleteResult is the answer of Delete.
type DeleteResult struct {
	Outcome DeleteOutcome
	// RetryAfter is the wait of DeleteLimited.
	RetryAfter time.Duration
	// Err is the cause of every outcome but DeleteDone.
	Err error
}

// BotInfo is what Telegram reports about a bot token.
type BotInfo struct {
	// ID is the bot id.
	ID int64
	// Username is the name of the bot in Telegram.
	Username string
}

// Member is the membership of a bot in a chat as Telegram reports it.
type Member struct {
	// Status is creator, administrator, member, restricted, left or kicked.
	Status string
	// CanPost is the right to post: true for the creator and for an administrator that is not forbidden to post.
	CanPost bool
	// CanDelete is the right to delete messages of others.
	CanDelete bool
}

var (
	// ErrNotFound reports that the file does not exist.
	ErrNotFound = errors.New("file not found")
	// ErrOutOfRange reports an offset at or after the end of the file.
	ErrOutOfRange = errors.New("offset is at or after the end of the file")
	// ErrUnavailable reports that the storage failed after all retries, or that no pair can take an upload.
	ErrUnavailable = errors.New("storage unavailable")
	// ErrBotRejected reports that Telegram refused a bot token.
	ErrBotRejected = errors.New("bot token rejected")
	// ErrCannotForward reports that a message cannot be copied by forwarding: no bot that can post into the pool
	// is a member of the source chat, or the forwarded document is not the source file. The caller sends the bytes itself.
	ErrCannotForward = errors.New("forwarding is impossible")
	// ErrForbidden reports that Telegram does not let the bot act in the chat.
	ErrForbidden = errors.New("bot may not act in the chat")
	// ErrChatNotFound reports that Telegram does not know the chat for the bot.
	ErrChatNotFound = errors.New("chat not found")
)

// Stream is the answer of Read: Length bytes that follow from Body.
type Stream struct {
	Body   io.ReadCloser
	Length int64
}

// Driver stores and serves stored files. Files are given as paths of local
// spool files so that every attempt of an upload can reopen its source.
type Driver interface {
	// Reserve takes a send slot for an upload by opts without waiting. It answers a LimitError when no slot is free.
	Reserve(opts PutOptions) (Pair, error)
	// Put stores the file at path in a pair chosen from the registry by opts.
	Put(ctx context.Context, path string, size int64, opts PutOptions) (Location, error)
	// Copy forwards the message of the file at src into a chat of the pool that a link with the duty replicate can
	// reach, avoiding avoid as Put does. size and the file unique id of src must equal those of the forwarded document.
	// It answers ErrNotFound when the source message is gone and ErrCannotForward when forwarding cannot work.
	Copy(ctx context.Context, src Location, size int64, pool string, avoid []Pair) (Location, error)
	// Read returns Length bytes of the file starting at offset. A negative length
	// means up to the end; a length beyond the end is clamped.
	Read(ctx context.Context, loc Location, offset, length int64) (Stream, error)
	// Delete makes one attempt to delete the message of the file at loc, without waiting or retrying.
	Delete(ctx context.Context, loc Location) DeleteResult
	// GetMe asks Telegram who owns token. It answers ErrBotRejected when Telegram refuses the token.
	GetMe(ctx context.Context, token string) (BotInfo, error)
	// ChatMember asks Telegram for the membership of the bot botID in the chat, with token of that bot. It answers
	// ErrBotRejected when Telegram refuses the token, ErrForbidden when the bot may not look into the chat and
	// ErrChatNotFound when Telegram does not know the chat for the bot. It never changes the registry.
	ChatMember(ctx context.Context, token string, botID, chatID int64) (Member, error)
	// Health checks what the driver needs to work.
	Health(ctx context.Context) error
}

// RandomName returns 32 random lower-case hex characters.
func RandomName() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("random name: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}
