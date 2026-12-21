package service

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/repo"
)

// errPackerStopped is returned to a write that waits for a packer that has stopped.
var errPackerStopped = errors.New("packer stopped")

// packItem is one sealed chunk file of a small blob that waits to be packed.
type packItem struct {
	ctx    context.Context
	bucket string
	file   []byte
	chunk repo.NewChunk
	done  chan error
}

// packer concatenates the sealed chunk files of small blobs of one bucket into
// one stored file. It is one goroutine with a queue: while no upload is in flight a queued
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
func (p *packer) submit(ctx context.Context, bucket string, file []byte, chunk repo.NewChunk) error {
	it := &packItem{ctx: ctx, bucket: bucket, file: file, chunk: chunk, done: make(chan error, 1)}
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

// take removes from the queue the files of the next pack.
func (p *packer) take() []*packItem {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.fill(nil, 0)
}

// refill drops the cancelled files of a pack that waited for a send limit and appends the queued ones that fit.
func (p *packer) refill(batch []*packItem) []*packItem {
	p.mu.Lock()
	defer p.mu.Unlock()
	kept := batch[:0]
	var size int64
	for _, it := range batch {
		if err := it.ctx.Err(); err != nil {
			it.done <- err
			continue
		}
		kept = append(kept, it)
		size += int64(len(it.file))
	}
	return p.fill(kept, size)
}

// fill moves files from the queue to a pack of size bytes: the oldest ones of the bucket of the pack that fit
// under the stored file limit, the first one of an empty pack always, which also sets its bucket. Files of other
// buckets keep their place. A file whose write was cancelled is dropped. p.mu is held.
func (p *packer) fill(batch []*packItem, size int64) []*packItem {
	rest := p.queue[:0]
	for i, it := range p.queue {
		if err := it.ctx.Err(); err != nil {
			it.done <- err
			continue
		}
		// INV BLB-25: a stored file holds chunks of one bucket only.
		if len(batch) > 0 && it.bucket != batch[0].bucket {
			rest = append(rest, it)
			continue
		}
		// INV BLB-1: a pack never exceeds the stored file limit; the first file alone is a chunk file below it.
		if len(batch) > 0 && size+int64(len(it.file)) > p.maxBytes {
			rest = append(rest, p.queue[i:]...)
			break
		}
		batch = append(batch, it)
		size += int64(len(it.file))
	}
	clear(p.queue[len(rest):])
	p.queue = rest
	return batch
}

// flush uploads one pack and records it, and gives every file of it the result. While a send limit stands in
// the way the pack waits and takes in what was queued meanwhile.
func (p *packer) flush(ctx context.Context, batch []*packItem) {
	var waited time.Duration
	started := time.Now()
	for len(batch) > 0 {
		pack, chunks := assemble(batch)
		refused, err := p.record(ctx, batch[0].bucket, pack, chunks)
		var limit *tgpool.LimitError
		if errors.As(err, &limit) {
			if err = p.svc.waitLimit(ctx, &waited, limit); err == nil {
				batch = p.refill(batch)
				continue
			}
		}
		var stored int64
		if err == nil {
			stored = int64(len(pack))
		}
		p.svc.traffic.operation(ctx, opPack, started, stored, err)
		for _, it := range batch {
			switch {
			case errors.Is(err, repo.ErrNotWriting), err == nil && refused[it.chunk.BlobID]:
				it.done <- errDeletedWhileWritten()
			default:
				it.done <- err
			}
		}
		return
	}
}

// assemble concatenates the files of a pack and places their chunks in it.
func assemble(batch []*packItem) ([]byte, []repo.NewChunk) {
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
	return pack, chunks
}

// record uploads the pack once and inserts its group; a file that was uploaded but not recorded is deleted.
// refused are the blobs of the pack that are not being written any more.
func (p *packer) record(ctx context.Context, bucket string, pack []byte, chunks []repo.NewChunk) (map[uuid.UUID]bool, error) {
	loc, err := p.svc.sendFile(ctx, bucket, pack)
	if err != nil {
		return nil, err
	}
	group := p.svc.newGroup(bucket, int64(len(pack)), loc, chunks)
	group.Packed = true
	refused, err := p.svc.repo.InsertGroup(ctx, group)
	if err != nil {
		p.svc.dropFile(ctx, loc, int64(len(pack)))
		return nil, err
	}
	return refused, nil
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
