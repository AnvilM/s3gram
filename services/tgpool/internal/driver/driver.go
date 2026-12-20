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

// ControlTarget is a pair that holds recovery snapshots: a control chat and the bot that acts in it.
type ControlTarget struct {
	// ChatID is the control chat.
	ChatID int64 `json:"chat_id"`
	// BotID is the bot that stores, pins and reads documents in the chat.
	BotID int64 `json:"bot_id"`
}

// PinnedFile is the document pinned in one control target.
type PinnedFile struct {
	// ChatID is the control chat.
	ChatID int64 `json:"chat_id"`
	// BotID is the bot that reads the chat; the file id of the location belongs to it.
	BotID int64 `json:"bot_id"`
	// Location is where the pinned document is stored.
	Location Location `json:"location"`
	// Size is the size of the pinned document in bytes.
	Size int64 `json:"size"`
}

// PinnedFailure is a control target whose pinned document could not be looked up.
type PinnedFailure struct {
	// ChatID is the control chat.
	ChatID int64 `json:"chat_id"`
	// BotID is the bot that tried.
	BotID int64 `json:"bot_id"`
	// Reason says in a word why: unavailable or error. It never holds a token or an address.
	Reason string `json:"reason"`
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
	// CanPin is the right to pin messages.
	CanPin bool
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
	// Put stores the file at path in a pair chosen from the registry by opts.
	Put(ctx context.Context, path string, size int64, opts PutOptions) (Location, error)
	// Copy forwards the message of the file at src into a chat of the pool that a link with the duty replicate can
	// reach, avoiding avoid as Put does. size and the file unique id of src must equal those of the forwarded document.
	// It answers ErrNotFound when the source message is gone and ErrCannotForward when forwarding cannot work.
	Copy(ctx context.Context, src Location, size int64, pool string, avoid []Pair) (Location, error)
	// ControlTargets lists the control targets that can take a document now, in chat id order.
	ControlTargets() []ControlTarget
	// PutControl stores the file in the control chat chatID, with the bot of its target, without pinning it.
	// It answers ErrUnavailable when the chat has no target.
	PutControl(ctx context.Context, chatID int64, path string, size int64) (Location, error)
	// Read returns Length bytes of the file starting at offset. A negative length
	// means up to the end; a length beyond the end is clamped.
	Read(ctx context.Context, loc Location, offset, length int64) (Stream, error)
	// Delete removes the file. It succeeds without effect when the chat is unreadable or no bot can act in it.
	Delete(ctx context.Context, loc Location) error
	// Pin marks a control file as the pinned one, with the bot and in the chat of its location.
	Pin(ctx context.Context, loc Location) error
	// Unpin clears the pin when it names loc. It succeeds without effect when the chat is unreadable or no bot can act in it.
	Unpin(ctx context.Context, loc Location) error
	// Pinned looks up the most recently pinned document of every control target. A target with nothing pinned is
	// left out; a target that cannot be looked up is listed in the failures. One target never fails the call.
	Pinned(ctx context.Context) ([]PinnedFile, []PinnedFailure)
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
