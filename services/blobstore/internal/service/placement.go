package service

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/repo"
)

// namespace is a placement configuration as the running service reads it. Every list is in id order.
type namespace struct {
	// bucket is empty for the default namespace.
	bucket     string
	uploadBots []int64
	copyBots   []int64
	// inboxChats and storageChats are the chats of the namespace by their type in the registry.
	inboxChats   []int64
	storageChats []int64
	createdAt    time.Time
	updatedAt    time.Time
}

// has reports whether the chat is in the namespace.
func (n *namespace) has(chatID int64) bool {
	return slices.Contains(n.inboxChats, chatID) || slices.Contains(n.storageChats, chatID)
}

type linkKey struct{ botID, chatID int64 }

// placement is one answer of tgpool about the registry together with the namespaces. It is immutable.
type placement struct {
	answer tgpool.PoolHealth
	bots   map[int64]tgpool.Bot
	chats  map[int64]tgpool.Chat
	// links holds the healthy links.
	links map[linkKey]bool
	// namespaces lists the default namespace first, then those of buckets in name order.
	namespaces []*namespace
	byBucket   map[string]*namespace
}

func newPlacement(answer tgpool.PoolHealth, namespaces []repo.Namespace) *placement {
	p := &placement{
		answer:   answer,
		bots:     make(map[int64]tgpool.Bot, len(answer.Bots)),
		chats:    make(map[int64]tgpool.Chat, len(answer.Chats)),
		links:    make(map[linkKey]bool, len(answer.Links)),
		byBucket: make(map[string]*namespace, len(namespaces)),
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
	for _, n := range namespaces {
		ns := &namespace{
			bucket:     n.Bucket,
			uploadBots: memberIDs(n.UploadBots),
			copyBots:   memberIDs(n.CopyBots),
			createdAt:  n.CreatedAt,
			updatedAt:  n.UpdatedAt,
		}
		for _, m := range n.Chats {
			switch p.chats[m.ID].Type {
			case tgpool.ChatInbox:
				ns.inboxChats = append(ns.inboxChats, m.ID)
			case tgpool.ChatStorage:
				ns.storageChats = append(ns.storageChats, m.ID)
			}
		}
		p.namespaces = append(p.namespaces, ns)
		p.byBucket[n.Bucket] = ns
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

// namespaceOf returns the namespace of the bucket, else the default one. It is asked at the time of each
// operation and never stored.
func (p *placement) namespaceOf(bucket string) *namespace {
	if n, ok := p.byBucket[bucket]; ok {
		return n
	}
	if n, ok := p.byBucket[""]; ok {
		return n
	}
	return &namespace{}
}

// botReadable reports whether the bot is registered and not dead.
func (p *placement) botReadable(id int64) bool {
	b, ok := p.bots[id]
	return ok && b.Health != tgpool.HealthDead
}

// chatReadable reports whether the chat is registered and not dead.
func (p *placement) chatReadable(id int64) bool {
	c, ok := p.chats[id]
	return ok && c.Health != tgpool.HealthDead
}

// readable reports whether a file at loc can be read for the namespace.
func (p *placement) readable(n *namespace, loc repo.Location) bool {
	// INV BLB-20: only a readable file in a chat of the namespace counts.
	return n.has(loc.ChatID) && p.botReadable(loc.BotID) && p.chatReadable(loc.ChatID)
}

// compareSources orders two files of one group for reading and forwarding: files in inbox chats first, then files
// in storage chats; inside a class by chat id, then file row id.
func (n *namespace) compareSources(aChat, aFile, bChat, bFile int64) int {
	class := func(chatID int64) int {
		if slices.Contains(n.inboxChats, chatID) {
			return 0
		}
		return 1
	}
	return cmp.Or(cmp.Compare(class(aChat), class(bChat)), cmp.Compare(aChat, bChat), cmp.Compare(aFile, bFile))
}

// healthyLink reports whether the healthy bot may post in the healthy chat.
func (p *placement) healthyLink(botID, chatID int64) bool {
	return p.bots[botID].Health == tgpool.HealthOK && p.chats[chatID].Health == tgpool.HealthOK &&
		p.links[linkKey{botID, chatID}]
}

// requirements is what the repository judges groups with. Every slice is non-nil.
func (p *placement) requirements() repo.Requirements {
	need := repo.Requirements{StorageChats: []int64{}, LiveBots: []int64{}, LiveChats: []int64{}}
	for _, id := range slices.Sorted(maps.Keys(p.chats)) {
		if p.chats[id].Type == tgpool.ChatStorage {
			need.StorageChats = append(need.StorageChats, id)
		}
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
func registered(answer tgpool.PoolHealth) (bots, chats []repo.Member) {
	for _, b := range answer.Bots {
		bots = append(bots, repo.Member{ID: b.ID, Registration: b.Registration})
	}
	for _, c := range answer.Chats {
		chats = append(chats, repo.Member{ID: c.ID, Registration: c.Registration})
	}
	return bots, chats
}
