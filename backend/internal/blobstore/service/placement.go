package service

import (
	"cmp"
	"maps"
	"slices"

	"s3gram/internal/blobstore/repo"
	"s3gram/internal/tgpool/registry"
)

// memberSet is the members of the placement as the package reads them. Every list is in id order.
type memberSet struct {
	uploadBots []int64
	copyBots   []int64
	// inboxChats and storageChats are the chats of the placement by their type in the registry.
	inboxChats   []int64
	storageChats []int64
}

// has reports whether the chat is in the set.
func (m *memberSet) has(chatID int64) bool {
	return slices.Contains(m.inboxChats, chatID) || slices.Contains(m.storageChats, chatID)
}

type linkKey struct{ botID, chatID int64 }

// placement is one answer of tgpool about the registry together with the members of the placement. It is immutable.
type placement struct {
	answer registry.PoolHealth
	bots   map[int64]registry.PoolBot
	chats  map[int64]registry.PoolChat
	// links holds the healthy links.
	links map[linkKey]bool
	set   memberSet
}

func newPlacement(answer registry.PoolHealth, stored repo.Placement) *placement {
	p := &placement{
		answer: answer,
		bots:   make(map[int64]registry.PoolBot, len(answer.Bots)),
		chats:  make(map[int64]registry.PoolChat, len(answer.Chats)),
		links:  make(map[linkKey]bool, len(answer.Links)),
		set: memberSet{
			uploadBots: memberIDs(stored.UploadBots),
			copyBots:   memberIDs(stored.CopyBots),
		},
	}
	for _, b := range answer.Bots {
		p.bots[b.ID] = b
	}
	for _, c := range answer.Chats {
		p.chats[c.ID] = c
	}
	for _, l := range answer.Links {
		if l.Healthy {
			p.links[linkKey{l.BotID, l.ChatID}] = true
		}
	}
	for _, m := range stored.Chats {
		switch p.chats[m.ID].Type {
		case registry.ChatInbox:
			p.set.inboxChats = append(p.set.inboxChats, m.ID)
		case registry.ChatStorage:
			p.set.storageChats = append(p.set.storageChats, m.ID)
		}
	}
	return p
}

func memberIDs(members []repo.Member) []int64 {
	out := make([]int64, len(members))
	for i, m := range members {
		out[i] = m.ID
	}
	return out
}

// botReadable reports whether the bot is registered and not dead.
func (p *placement) botReadable(id int64) bool {
	b, ok := p.bots[id]
	return ok && b.Health != registry.HealthDead
}

// chatReadable reports whether the chat is registered and not dead.
func (p *placement) chatReadable(id int64) bool {
	c, ok := p.chats[id]
	return ok && c.Health != registry.HealthDead
}

// readable reports whether a file at loc can be read.
func (p *placement) readable(loc repo.Location) bool {
	// INV BLB-20: only a readable file in a chat of the placement counts.
	return p.set.has(loc.ChatID) && p.botReadable(loc.BotID) && p.chatReadable(loc.ChatID)
}

// compareSources orders two files of one group for reading and forwarding: files in inbox chats first, then files
// in storage chats; inside a class by chat id, then file row id.
func (m *memberSet) compareSources(aChat, aFile, bChat, bFile int64) int {
	class := func(chatID int64) int {
		if slices.Contains(m.inboxChats, chatID) {
			return 0
		}
		return 1
	}
	return cmp.Or(cmp.Compare(class(aChat), class(bChat)), cmp.Compare(aChat, bChat), cmp.Compare(aFile, bFile))
}

// healthyLink reports whether the healthy bot may post in the healthy chat.
func (p *placement) healthyLink(botID, chatID int64) bool {
	return p.bots[botID].Health == registry.HealthOK && p.chats[chatID].Health == registry.HealthOK &&
		p.links[linkKey{botID, chatID}]
}

// requirements is what the repository judges groups with. Every slice is non-nil.
func (p *placement) requirements() repo.Requirements {
	need := repo.Requirements{
		StorageChats: append([]int64{}, p.set.storageChats...),
		LiveBots:     []int64{},
		LiveChats:    []int64{},
	}
	for _, id := range slices.Sorted(maps.Keys(p.chats)) {
		if p.chatReadable(id) {
			need.LiveChats = append(need.LiveChats, id)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(p.bots)) {
		if p.botReadable(id) {
			need.LiveBots = append(need.LiveBots, id)
		}
	}
	return need
}

// registered returns the members that the registry knows.
func registered(answer registry.PoolHealth) (bots, chats []repo.Member) {
	for _, b := range answer.Bots {
		bots = append(bots, repo.Member{ID: b.ID, Registration: b.Registration})
	}
	for _, c := range answer.Chats {
		chats = append(chats, repo.Member{ID: c.ID, Registration: c.Registration})
	}
	return bots, chats
}
