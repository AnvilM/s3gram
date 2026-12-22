package service

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/platform/httpx"
	"project/blobstore/internal/repo"
)

// Members are the bots and chats of the placement.
type Members struct {
	UploadBotIDs   []int64 `json:"upload_bot_ids"`
	InboxChatIDs   []int64 `json:"inbox_chat_ids"`
	CopyBotIDs     []int64 `json:"copy_bot_ids"`
	StorageChatIDs []int64 `json:"storage_chat_ids"`
}

// Warning says what keeps the placement from doing its work.
type Warning struct {
	Code string `json:"code"`
	// ChatID is null when the warning is about the placement as a whole.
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

// Placement returns the members of the placement. No list is nil.
func (h *PoolHealth) Placement() (Members, error) {
	p, ok := h.current()
	if !ok {
		return Members{}, errPlacementUnknown()
	}
	return p.members(), nil
}

// Warnings says why the placement does not do all of its work. The result is never nil.
func (h *PoolHealth) Warnings() ([]Warning, error) {
	p, ok := h.current()
	if !ok {
		return nil, errPlacementUnknown()
	}
	return p.warnings(), nil
}

// PutPlacement replaces the members of the placement. They are judged by a fresh answer of tgpool, whose
// registrations are stored with them.
func (h *PoolHealth) PutPlacement(ctx context.Context, m Members) (Members, error) {
	h.refreshing.Lock()
	defer h.refreshing.Unlock()

	answer, err := h.tg.PoolHealth(ctx)
	if err != nil {
		return Members{}, fmt.Errorf("fetch pool health: %w", err)
	}
	row, err := resolveMembers(m, answer)
	if err != nil {
		return Members{}, err
	}
	if err := h.repo.PutPlacement(ctx, row); err != nil {
		return Members{}, err
	}
	if err := h.apply(ctx, answer); err != nil {
		return Members{}, err
	}
	return h.Placement()
}

// resolveMembers checks the lists against the registry and builds the rows of the placement.
func resolveMembers(m Members, answer tgpool.PoolHealth) (repo.Placement, error) {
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
	row := repo.Placement{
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

// members shows the members of the placement. No list is nil.
func (p *placement) members() Members {
	return Members{
		UploadBotIDs:   append([]int64{}, p.set.uploadBots...),
		InboxChatIDs:   append([]int64{}, p.set.inboxChats...),
		CopyBotIDs:     append([]int64{}, p.set.copyBots...),
		StorageChatIDs: append([]int64{}, p.set.storageChats...),
	}
}

// warnings lists what keeps the placement from doing its work. The result is never nil.
func (p *placement) warnings() []Warning {
	set := &p.set
	out := []Warning{}
	warn := func(code string) {
		out = append(out, Warning{Code: code})
	}
	warnChat := func(code string, chatID int64) {
		out = append(out, Warning{Code: code, ChatID: &chatID})
	}
	if len(set.uploadBots) == 0 {
		warn(warnNoUploadBot)
	}
	if len(set.inboxChats) == 0 {
		warn(warnNoInboxChat)
	}
	if len(set.storageChats) == 0 {
		warn(warnNoStorageChat)
	} else if len(set.copyBots) == 0 {
		warn(warnNoCopyBot)
	}
	linked := func(bots []int64, chatID int64) bool {
		return slices.ContainsFunc(bots, func(b int64) bool { return p.healthyLink(b, chatID) })
	}
	if len(set.uploadBots) > 0 {
		for _, chat := range set.inboxChats {
			if !linked(set.uploadBots, chat) {
				warnChat(warnInboxWithoutUploadBot, chat)
			}
		}
	}
	if len(set.copyBots) == 0 {
		return out
	}
	sources := slices.Concat(set.inboxChats, set.storageChats)
	for _, target := range set.storageChats {
		if !linked(set.copyBots, target) {
			warnChat(warnStorageWithoutCopyBot, target)
			continue
		}
		others := slices.DeleteFunc(slices.Clone(sources), func(id int64) bool { return id == target })
		reaches := func(bot int64) bool {
			return p.healthyLink(bot, target) &&
				slices.ContainsFunc(others, func(source int64) bool { return p.healthyLink(bot, source) })
		}
		if len(others) > 0 && !slices.ContainsFunc(set.copyBots, reaches) {
			warnChat(warnCopySourceUnreachable, target)
		}
	}
	return out
}
