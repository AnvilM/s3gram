package service

import (
	"context"
	"log/slog"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/repo"
)

// dropFile asks tgpool to delete a file that no row refers to. When the call fails, a group that holds the file
// and no chunk is recorded, so that the purge repeats the deletion. When the database fails too, the location is
// logged.
func dropFile(ctx context.Context, tg *tgpool.Client, rp *repo.Repo, log *slog.Logger, loc tgpool.Location, pool string, size int64) {
	ctx = context.WithoutCancel(ctx)
	err := tg.Delete(ctx, loc)
	if err == nil {
		return
	}
	log.WarnContext(ctx, "delete unreferenced stored file failed, left to the purge", "err", err)
	g := repo.NewGroup{Size: size, Files: []repo.NewFile{{Location: fromTG(loc), Pool: pool}}}
	if err := rp.InsertGroup(ctx, g); err != nil {
		log.ErrorContext(ctx, "record unreferenced stored file failed, the file stays in Telegram",
			"bot_id", loc.BotID, "chat_id", loc.ChatID, "message_id", loc.MessageID, "err", err)
	}
}
