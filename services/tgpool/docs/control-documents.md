---
covers: [services/tgpool/internal/driver/telegram/telegram.go, services/tgpool/internal/registry/snapshot.go]
---
# Control documents

Documents that are not data: the snapshot parts and the manifests of `recovery`. They are kept apart from data files so that the latest snapshot can be found with nothing but a bot token and a chat id.

## Control target
- A control chat is a chat of role `control`; its links carry the duty `control` only.
- A control target is a control chat with the bot that acts in it: the eligible bot with the lowest id.
- A link is eligible when the bot, the chat and the link are active and not dead, and, once the link was probed, it holds the rights to post and to pin.
- A link that was not probed yet is eligible, so that a restore can start before the first probe.
- A control upload names its control chat and uses the bot of that chat's target; a chat that is not a target is `422 validation_failed`, and a target that disappears during the upload is `503 upstream_unavailable`.

## Control chat
- A control document is sent to the control chat named by the caller, by that chat's control bot, as an ordinary document with a random name and no caption.
- Sending does not pin it. The caller sends the parts first and the manifest last, then pins the manifest.
- Pinning and unpinning use the bot and the chat of the location they are given, with a silent notification setting; a location cannot redirect a pin to another chat.
- The pinned document of a target is found with `getChat` of its control chat: the answer holds the most recent pinned message and its document.
- The list of pinned documents holds one entry per target that has one, and one failure per target that could not be looked up; a failing target never fails the call.
- The pinned location carries the control bot id, because a file id belongs to the bot that received it.
- Reading the pinned file uses the same read as for data files, with that location.
- A control chat with nothing pinned, or whose pinned message is not a document, is left out of the list.
- Deleting a control file is the same best-effort delete as for data files.

## Registry document
- The registry travels in recovery snapshots as one JSON document: bots (tombstones included), chats and links. Its shape is the Go type in `internal/registry/export.go` (BD-0011).
- Bot tokens are in the document only as the sealed bytes that are stored; no token is opened for the export (TGP-15).
- Health and observed rights are not exported.
- An import is an upsert by id: label, domain, role, duties and `admin_state` of the document win, health becomes `pending`, a bot gets its sealed token; entities that exist only locally stay.
- An import never revives a tombstone, and a probe round follows it (TGP-15).
- An invalid document is `422 validation_failed`; the body of an import is bounded.
