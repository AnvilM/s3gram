package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"time"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/platform/httpx"
	"project/blobstore/internal/repo"
)

var bucketName = regexp.MustCompile(`^[a-z0-9.-]{3,63}$`)

// ValidateBucket adds a problem unless name is 3 to 63 characters of a-z, 0-9, dot and hyphen.
func ValidateBucket(p *httpx.Problems, field, name string) {
	if !bucketName.MatchString(name) {
		p.Add(field, "must be 3 to 63 characters of a-z, 0-9, '.' and '-'")
	}
}

// Members are the bots and chats of a namespace.
type Members struct {
	UploadBotIDs   []int64 `json:"upload_bot_ids"`
	InboxChatIDs   []int64 `json:"inbox_chat_ids"`
	CopyBotIDs     []int64 `json:"copy_bot_ids"`
	StorageChatIDs []int64 `json:"storage_chat_ids"`
}

// Namespace is a namespace as the management API shows it.
type Namespace struct {
	// Bucket is null for the default namespace.
	Bucket *string `json:"bucket"`
	Members
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Warning says what keeps a namespace from doing its work.
type Warning struct {
	// Bucket is null for the default namespace.
	Bucket *string `json:"bucket"`
	Code   string  `json:"code"`
	// ChatID is null when the warning is about the namespace as a whole.
	ChatID *int64 `json:"chat_id"`
}

// The codes of a Warning.
const (
	warnNoUploadBot           = "no_upload_bot"
	warnNoInboxChat           = "no_inbox_chat"
	warnNoStorageChat         = "no_storage_chat"
	warnNoCopyBot             = "no_copy_bot"
	warnInboxWithoutUploadBot = "inbox_without_upload_bot"
	warnStorageWithoutCopyBot = "storage_without_copy_bot"
	warnCopySourceUnreachable = "copy_source_unreachable"
)

func errPlacementUnknown() error {
	return httpx.UpstreamUnavailable(http.StatusServiceUnavailable, "pool health is not read yet")
}

// Namespaces returns every namespace, the default one first.
func (h *PoolHealth) Namespaces() ([]Namespace, error) {
	p, ok := h.current()
	if !ok {
		return nil, errPlacementUnknown()
	}
	out := make([]Namespace, len(p.namespaces))
	for i, n := range p.namespaces {
		out[i] = p.describe(n)
	}
	return out, nil
}

// Namespace returns the namespace of a bucket, or the default one for an empty bucket.
func (h *PoolHealth) Namespace(bucket string) (Namespace, error) {
	p, ok := h.current()
	if !ok {
		return Namespace{}, errPlacementUnknown()
	}
	n, ok := p.byBucket[bucket]
	if !ok {
		return Namespace{}, httpx.NotFound("namespace not found")
	}
	return p.describe(n), nil
}

// Warnings says why namespaces do not do all of their work, those of the default namespace first. The result is
// never nil.
func (h *PoolHealth) Warnings() ([]Warning, error) {
	p, ok := h.current()
	if !ok {
		return nil, errPlacementUnknown()
	}
	out := []Warning{}
	for _, n := range p.namespaces {
		out = append(out, p.warnings(n)...)
	}
	return out, nil
}

// PutNamespace replaces the members of the namespace of a bucket, or of the default one for an empty bucket, and
// creates the namespace of a bucket that has none. The members are judged by a fresh answer of tgpool, whose
// registrations are stored with them.
func (h *PoolHealth) PutNamespace(ctx context.Context, bucket string, m Members) (Namespace, error) {
	h.refreshing.Lock()
	defer h.refreshing.Unlock()

	answer, err := h.tg.PoolHealth(ctx)
	if err != nil {
		return Namespace{}, fmt.Errorf("fetch pool health: %w", err)
	}
	row, err := resolveMembers(bucket, m, answer)
	if err != nil {
		return Namespace{}, err
	}
	if err := h.repo.PutNamespace(ctx, row); err != nil {
		return Namespace{}, err
	}
	if err := h.apply(ctx, answer); err != nil {
		return Namespace{}, err
	}
	return h.Namespace(bucket)
}

// EraseNamespace deletes the namespace of a bucket together with every blob of the bucket.
func (h *PoolHealth) EraseNamespace(ctx context.Context, bucket string) error {
	h.refreshing.Lock()
	defer h.refreshing.Unlock()

	blobs, err := h.repo.EraseNamespace(ctx, bucket)
	if errors.Is(err, repo.ErrNoNamespace) {
		return httpx.NotFound("namespace not found")
	}
	if err != nil {
		return err
	}
	h.log.InfoContext(ctx, "namespace erased", "bucket", bucket, "blobs", blobs)
	h.onErase()
	p, ok := h.current()
	if !ok {
		return nil
	}
	return h.publish(ctx, p.answer)
}

// resolveMembers checks the lists against the registry and builds the rows of the namespace.
func resolveMembers(bucket string, m Members, answer tgpool.PoolHealth) (repo.Namespace, error) {
	bots := make(map[int64]int64, len(answer.Bots))
	for _, b := range answer.Bots {
		bots[b.ID] = b.Registration
	}
	chats := make(map[int64]tgpool.Chat, len(answer.Chats))
	for _, c := range answer.Chats {
		chats[c.ID] = c
	}
	var problems httpx.Problems
	botMembers := func(field string, ids []int64) []repo.Member {
		var out []repo.Member
		for _, id := range unique(ids) {
			registration, ok := bots[id]
			if !ok {
				problems.Addf(field, "bot %d is not registered", id)
				continue
			}
			out = append(out, repo.Member{ID: id, Registration: registration})
		}
		return out
	}
	row := repo.Namespace{
		Bucket:     bucket,
		UploadBots: botMembers("upload_bot_ids", m.UploadBotIDs),
		CopyBots:   botMembers("copy_bot_ids", m.CopyBotIDs),
	}
	for _, list := range []struct {
		field, chatType string
		ids             []int64
	}{
		{"inbox_chat_ids", tgpool.ChatInbox, m.InboxChatIDs},
		{"storage_chat_ids", tgpool.ChatStorage, m.StorageChatIDs},
	} {
		for _, id := range unique(list.ids) {
			c, ok := chats[id]
			switch {
			case !ok:
				problems.Addf(list.field, "chat %d is not registered", id)
			case c.Type != list.chatType:
				problems.Addf(list.field, "chat %d is not of the type %s", id, list.chatType)
			default:
				row.Chats = append(row.Chats, repo.Member{ID: id, Registration: c.Registration})
			}
		}
	}
	return row, problems.Err()
}

func unique(ids []int64) []int64 {
	out := slices.Clone(ids)
	slices.Sort(out)
	return slices.Compact(out)
}

// describe shows a namespace of the placement. No list is nil.
func (p *placement) describe(n *namespace) Namespace {
	out := Namespace{
		Members: Members{
			UploadBotIDs:   append([]int64{}, n.uploadBots...),
			InboxChatIDs:   append([]int64{}, n.inboxChats...),
			CopyBotIDs:     append([]int64{}, n.copyBots...),
			StorageChatIDs: append([]int64{}, n.storageChats...),
		},
		CreatedAt: n.createdAt,
		UpdatedAt: n.updatedAt,
	}
	if n.bucket != "" {
		bucket := n.bucket
		out.Bucket = &bucket
	}
	return out
}

// warnings lists what keeps a namespace from doing its work.
func (p *placement) warnings(n *namespace) []Warning {
	var out []Warning
	var bucket *string
	if n.bucket != "" {
		name := n.bucket
		bucket = &name
	}
	warn := func(code string) {
		out = append(out, Warning{Bucket: bucket, Code: code})
	}
	warnChat := func(code string, chatID int64) {
		out = append(out, Warning{Bucket: bucket, Code: code, ChatID: &chatID})
	}
	if len(n.uploadBots) == 0 {
		warn(warnNoUploadBot)
	}
	if len(n.inboxChats) == 0 {
		warn(warnNoInboxChat)
	}
	if len(n.storageChats) == 0 {
		warn(warnNoStorageChat)
	} else if len(n.copyBots) == 0 {
		warn(warnNoCopyBot)
	}
	linked := func(bots []int64, chatID int64) bool {
		return slices.ContainsFunc(bots, func(b int64) bool { return p.healthyLink(b, chatID) })
	}
	if len(n.uploadBots) > 0 {
		for _, chat := range n.inboxChats {
			if !linked(n.uploadBots, chat) {
				warnChat(warnInboxWithoutUploadBot, chat)
			}
		}
	}
	if len(n.copyBots) == 0 {
		return out
	}
	sources := slices.Concat(n.inboxChats, n.storageChats)
	for _, target := range n.storageChats {
		if !linked(n.copyBots, target) {
			warnChat(warnStorageWithoutCopyBot, target)
			continue
		}
		others := slices.DeleteFunc(slices.Clone(sources), func(id int64) bool { return id == target })
		reaches := func(bot int64) bool {
			return p.healthyLink(bot, target) &&
				slices.ContainsFunc(others, func(source int64) bool { return p.healthyLink(bot, source) })
		}
		if len(others) > 0 && !slices.ContainsFunc(n.copyBots, reaches) {
			warnChat(warnCopySourceUnreachable, target)
		}
	}
	return out
}
