package service

import (
	"context"
	"fmt"

	"project/tgpool/internal/registry"
)

// ExportRegistry returns the registry as a document for a recovery snapshot. Tokens stay sealed.
func (a *Admin) ExportRegistry() registry.Document {
	return registry.Export(a.reg.Load())
}

// ImportRegistry validates a registry document, applies it as an upsert, rebuilds the snapshot and then runs a
// probe round, so that what the document brings in is judged by Telegram. A document that is malformed, or holds
// a token that the master key cannot open, is refused as a whole before anything is written.
func (a *Admin) ImportRegistry(ctx context.Context, doc registry.Document) error {
	p := doc.Validate()
	for i, b := range doc.Bots {
		if b.DeletedAt != nil {
			continue
		}
		if _, err := a.sealer.Open(b.ID, b.TokenSealed); err != nil {
			p.Addf("bots", "entry %d: the sealed token cannot be opened with the master key", i)
		}
	}
	if err := p.Err(); err != nil {
		return err
	}
	if err := a.importDocument(ctx, doc); err != nil {
		return err
	}
	a.log.Info("registry imported", "bots", len(doc.Bots), "chats", len(doc.Chats), "links", len(doc.Links))
	if err := a.prober.Round(ctx); err != nil {
		a.log.Warn("probe after the registry import failed", "err", err)
	}
	return nil
}

// importDocument writes the document and rebuilds the snapshot.
func (a *Admin) importDocument(ctx context.Context, doc registry.Document) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.repo.ImportRegistry(ctx, doc); err != nil {
		return fmt.Errorf("import registry: %w", err)
	}
	return a.reload(ctx)
}

