package service

import (
	"context"
	"errors"
	"sync"

	"project/blobstore/internal/repo"
)

// errPackerStopped is returned to a write that waits for a packer that has stopped.
var errPackerStopped = errors.New("packer stopped")

// packItem is one sealed chunk file of a small blob that waits to be packed.
type packItem struct {
	ctx   context.Context
	file  []byte
	chunk repo.NewChunk
	done  chan error
}

// packer concatenates the sealed chunk files of small blobs into one stored
// file. It is one goroutine with a queue: while no upload is in flight a queued
// file is uploaded at once, and while one is in flight new files accumulate, so
// the next upload carries as many of them as fit under the stored file limit.
// There is no artificial delay when it is idle.
type packer struct {
	svc      *Service
	maxBytes int64
	wake     chan struct{}

	mu     sync.Mutex
	queue  []*packItem
	closed bool
}

func newPacker(svc *Service, maxBytes int64) *packer {
	return &packer{svc: svc, maxBytes: maxBytes, wake: make(chan struct{}, 1)}
}

// submit queues a chunk file and waits until the pack that holds it is
// uploaded and recorded, or has failed.
func (p *packer) submit(ctx context.Context, file []byte, chunk repo.NewChunk) error {
	it := &packItem{ctx: ctx, file: file, chunk: chunk, done: make(chan error, 1)}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return errPackerStopped
	}
	p.queue = append(p.queue, it)
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
	select {
	case err := <-it.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// run packs until ctx ends, then fails the writes that still wait.
func (p *packer) run(ctx context.Context) {
	defer p.close()
	for {
		batch := p.take()
		if len(batch) == 0 {
			select {
			case <-ctx.Done():
				return
			case <-p.wake:
			}
			continue
		}
		p.flush(ctx, batch)
		if ctx.Err() != nil {
			return
		}
	}
}

// take removes from the queue the files of the next pack: the oldest ones that
// fit under the stored file limit, the first one always. A file whose write was
// cancelled is dropped.
func (p *packer) take() []*packItem {
	p.mu.Lock()
	defer p.mu.Unlock()
	var (
		batch []*packItem
		size  int64
		i     int
	)
	for ; i < len(p.queue); i++ {
		it := p.queue[i]
		if err := it.ctx.Err(); err != nil {
			it.done <- err
			continue
		}
		// INV BLB-1: a pack never exceeds the stored file limit; the first file alone is a chunk file below it.
		if len(batch) > 0 && size+int64(len(it.file)) > p.maxBytes {
			break
		}
		batch = append(batch, it)
		size += int64(len(it.file))
	}
	p.queue = p.queue[i:]
	return batch
}

// flush uploads one pack and records it with all its chunks in one transaction.
func (p *packer) flush(ctx context.Context, batch []*packItem) {
	// INV BLB-12: a pack holds whole sealed chunk files one after another, so a chunk never spans two stored files and no two chunks overlap.
	pack := batch[0].file
	if len(batch) > 1 {
		var total int
		for _, it := range batch {
			total += len(it.file)
		}
		pack = make([]byte, 0, total)
	}
	chunks := make([]repo.NewChunk, len(batch))
	var offset int64
	for i, it := range batch {
		c := it.chunk
		c.GroupOffset = offset
		offset += int64(len(it.file))
		if len(batch) > 1 {
			pack = append(pack, it.file...)
		}
		chunks[i] = c
	}

	err := p.record(ctx, pack, chunks)
	for _, it := range batch {
		it.done <- err
	}
}

// record uploads the pack and inserts its group; a file that was uploaded but not recorded is deleted.
func (p *packer) record(ctx context.Context, pack []byte, chunks []repo.NewChunk) error {
	locs, err := p.svc.putFile(ctx, pack)
	if err != nil {
		return err
	}
	err = p.svc.repo.InsertGroup(ctx, repo.NewGroup{Size: int64(len(pack)), Files: fromTG(locs), Chunks: chunks})
	if err != nil {
		p.svc.dropFiles(ctx, locs)
		return err
	}
	return nil
}

// close refuses new writes and fails the ones that wait.
func (p *packer) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for _, it := range p.queue {
		it.done <- errPackerStopped
	}
	p.queue = nil
}
