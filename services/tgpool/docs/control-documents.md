---
covers: [services/tgpool/internal/driver/telegram/telegram.go]
---
# Control documents

Documents that are not data: the snapshot parts and the manifest of `recovery`. They are kept apart from data files so that the latest snapshot can be found with nothing but a bot token and a chat id.

## Control chat
- A control document is sent to the control chat by the control bot, as an ordinary document with a random name and no caption.
- Sending does not pin it. The caller sends the parts first and the manifest last, then pins the manifest.
- Pinning and unpinning use the control bot, the control chat and a silent notification setting.
- The pinned document is found with `getChat` of the control chat: the answer holds the most recent pinned message and its document.
- The pinned location carries the control bot id, because a file id belongs to the bot that received it.
- Reading the pinned file uses the same read as for data files, with that location.
- A control chat with nothing pinned, or whose pinned message is not a document, answers not found.
- The control chat id comes from configuration, not from a location: a location cannot redirect a pin to another chat.
- Deleting a control file is the same best-effort delete as for data files.
