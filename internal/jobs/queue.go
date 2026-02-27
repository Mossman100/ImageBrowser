package jobs

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Mossman100/ImageBrowser/internal/models"
	"github.com/Mossman100/ImageBrowser/internal/preview"
)

type Store interface {
	ListQueuedPreviewJobIDs(ctx context.Context, limit int) ([]int64, error)
	ClaimPreviewJob(ctx context.Context, jobID int64) (models.PreviewJobWorkItem, bool, error)
	MarkPreviewJobSucceeded(ctx context.Context, jobID int64) error
	MarkPreviewJobFailed(ctx context.Context, jobID int64, lastErr string) error
}

type Queue struct {
	store        Store
	generator    *preview.Generator
	logger       *slog.Logger
	workers      int
	maxAttempts  int
	pollInterval time.Duration
	jobsCh       chan int64
	wg           sync.WaitGroup
}

func NewQueue(store Store, generator *preview.Generator, logger *slog.Logger, workers, maxAttempts int, pollInterval time.Duration) *Queue {
	if workers < 1 {
		workers = 1
	}
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	if pollInterval <= 0 {
		pollInterval = 3 * time.Second
	}
	return &Queue{
		store:        store,
		generator:    generator,
		logger:       logger,
		workers:      workers,
		maxAttempts:  maxAttempts,
		pollInterval: pollInterval,
		jobsCh:       make(chan int64, workers*256),
	}
}

func (q *Queue) Start(ctx context.Context) {
	q.wg.Add(q.workers + 1)
	for i := 0; i < q.workers; i++ {
		workerID := i + 1
		go func() {
			defer q.wg.Done()
			q.runWorker(ctx, workerID)
		}()
	}
	go func() {
		defer q.wg.Done()
		q.runPoller(ctx)
	}()
}

func (q *Queue) Wait() {
	q.wg.Wait()
}

func (q *Queue) EnqueueIDs(ids []int64) {
	for _, id := range ids {
		select {
		case q.jobsCh <- id:
		default:
			q.logger.Warn("preview queue channel full; job will be picked up by poller", "job_id", id)
		}
	}
}

func (q *Queue) runPoller(ctx context.Context) {
	ticker := time.NewTicker(q.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			ids, err := q.store.ListQueuedPreviewJobIDs(ctx, q.workers*8)
			if err != nil {
				q.logger.Error("failed to poll queued preview jobs", "error", err)
				continue
			}
			q.EnqueueIDs(ids)
		}
	}
}

func (q *Queue) runWorker(ctx context.Context, workerID int) {
	for {
		select {
		case <-ctx.Done():
			return
		case jobID := <-q.jobsCh:
			q.processJob(ctx, workerID, jobID)
		}
	}
}

func (q *Queue) processJob(ctx context.Context, workerID int, jobID int64) {
	job, claimed, err := q.store.ClaimPreviewJob(ctx, jobID)
	if err != nil {
		q.logger.Error("failed to claim preview job", "worker_id", workerID, "job_id", jobID, "error", err)
		return
	}
	if !claimed {
		return
	}
	if job.Attempts > q.maxAttempts {
		if err := q.store.MarkPreviewJobFailed(ctx, job.JobID, "preview job exceeded max attempts"); err != nil {
			q.logger.Error("failed to mark max-attempt preview job as failed", "job_id", job.JobID, "error", err)
		}
		return
	}

	outputPath := q.generator.ThumbnailPath(job.AssetID)
	err = q.generator.GenerateThumbnail(ctx, job.AbsolutePath, outputPath)
	if err != nil {
		if markErr := q.store.MarkPreviewJobFailed(ctx, job.JobID, err.Error()); markErr != nil {
			q.logger.Error("failed to mark preview job failed", "job_id", job.JobID, "error", markErr)
		}
		q.logger.Warn("preview generation failed", "job_id", job.JobID, "asset_id", job.AssetID, "error", err)
		return
	}

	if err := q.store.MarkPreviewJobSucceeded(ctx, job.JobID); err != nil {
		q.logger.Error("failed to mark preview job succeeded", "job_id", job.JobID, "error", err)
		return
	}
	q.logger.Debug("preview generated", "job_id", job.JobID, "asset_id", job.AssetID)
}
