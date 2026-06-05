// Package worker runs the background thumbnail/metadata pipeline and triggers
// similarity reclustering when the queue drains.
package worker

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tingyuhuang/image-review/internal/config"
	"github.com/tingyuhuang/image-review/internal/domain"
	"github.com/tingyuhuang/image-review/internal/media"
	"github.com/tingyuhuang/image-review/internal/similarity"
	"github.com/tingyuhuang/image-review/internal/store"
)

// Pool processes queued photos with a bounded set of workers.
type Pool struct {
	st    *store.Store
	thumb *media.Thumbnailer
	cfg   config.Config
	log   *slog.Logger

	jobs    chan int64
	wg      sync.WaitGroup
	inFlight atomic.Int64
	queued   sync.Map // id -> struct{} to dedupe enqueues

	reclusterMu sync.Mutex
	dirty        atomic.Bool
}

// NewPool constructs a worker pool.
func NewPool(st *store.Store, thumb *media.Thumbnailer, cfg config.Config, log *slog.Logger) *Pool {
	return &Pool{
		st:    st,
		thumb: thumb,
		cfg:   cfg,
		log:   log,
		jobs:  make(chan int64, 4096),
	}
}

// Start launches the worker goroutines and a periodic recluster trigger.
func (p *Pool) Start(ctx context.Context) {
	for i := 0; i < p.cfg.WorkerCount; i++ {
		p.wg.Add(1)
		go p.worker(ctx)
	}
	// Periodic recluster when the pipeline has produced new hashes.
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if p.dirty.Swap(false) && p.inFlight.Load() == 0 {
					if err := p.Recluster(); err != nil {
						p.log.Warn("recluster failed", "err", err)
					}
				}
			}
		}
	}()
}

// Enqueue schedules a photo id for processing (deduped).
func (p *Pool) Enqueue(id int64) {
	if _, loaded := p.queued.LoadOrStore(id, struct{}{}); loaded {
		return
	}
	p.inFlight.Add(1)
	select {
	case p.jobs <- id:
	default:
		// Queue full: drop the in-memory hint; the periodic scan/Backfill will retry.
		p.queued.Delete(id)
		p.inFlight.Add(-1)
	}
}

// Backfill enqueues any photos still pending thumbnails (e.g. after a restart).
func (p *Pool) Backfill() {
	photos, err := p.st.PhotosNeedingThumbnails(100000)
	if err != nil {
		p.log.Warn("backfill query failed", "err", err)
		return
	}
	for _, ph := range photos {
		p.Enqueue(ph.ID)
	}
}

func (p *Pool) worker(ctx context.Context) {
	defer p.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-p.jobs:
			p.process(id)
			p.queued.Delete(id)
			p.inFlight.Add(-1)
		}
	}
}

// ProcessSync runs the thumbnail/metadata pipeline for one photo synchronously.
// Primarily useful for tests and one-off reprocessing.
func (p *Pool) ProcessSync(id int64) { p.process(id) }

func (p *Pool) process(id int64) {
	photo, err := p.st.GetPhoto(id)
	if err != nil {
		return
	}
	_ = p.st.SetThumbStatus(id, domain.ThumbProcessing, "")
	res := p.thumb.Process(photo)

	if res.Status == domain.ThumbReady {
		for size, out := range res.Thumbs {
			if err := p.st.UpsertThumbnail(id, size, out.Path, out.Format, out.W, out.H, out.Bytes); err != nil {
				p.log.Warn("save thumb failed", "id", id, "err", err)
			}
		}
		_ = p.st.SetMediaMeta(id, res.Width, res.Height, res.Orientation, res.ShotAt, res.Camera, res.DurationMs)
		if res.HasPHash {
			_ = p.st.SetPHash(id, res.PHash)
			p.dirty.Store(true)
		}
	}
	if err := p.st.SetThumbStatus(id, res.Status, res.Err); err != nil {
		p.log.Warn("set thumb status failed", "id", id, "err", err)
	}
	if res.Status == domain.ThumbError || res.Status == domain.ThumbUnsupported {
		p.log.Info("thumbnail not produced", "id", id, "status", res.Status, "err", res.Err)
	}
}

// Recluster recomputes similarity groups across all photos that have a pHash.
func (p *Pool) Recluster() error {
	p.reclusterMu.Lock()
	defer p.reclusterMu.Unlock()

	photos, err := p.st.AllWithPHash()
	if err != nil {
		return err
	}
	groups := similarity.Cluster(photos, p.cfg.Similarity.Threshold, p.cfg.Similarity.BurstWindow)
	for _, ph := range photos {
		newGroup, inGroup := groups[ph.ID]
		switch {
		case inGroup && (ph.SimilarGroupID == nil || *ph.SimilarGroupID != newGroup):
			_ = p.st.SetSimilarGroup(ph.ID, newGroup)
		case !inGroup && ph.SimilarGroupID != nil:
			_ = p.st.ClearSimilarGroup(ph.ID)
		}
	}
	p.log.Info("recluster complete", "photos", len(photos), "grouped", len(groups))
	return nil
}
