package indexer

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Mossman100/ImageBrowser/internal/models"
	"github.com/Mossman100/ImageBrowser/internal/util"
)

type Store interface {
	StartScanRun(ctx context.Context) (int64, error)
	UpdateScanRunProgress(ctx context.Context, runID int64, scanned, upserted int, currentPath string) error
	FinishScanRun(ctx context.Context, runID int64, state string, missing int, lastError *string) error
	UpsertAssetsBatch(ctx context.Context, assets []models.IndexedAsset, scanTime time.Time) ([]models.IndexedAssetRef, error)
	MarkMissingAssets(ctx context.Context, rootPrefix string, scanTime time.Time) (int64, error)
	EnqueuePreviewJobsBatch(ctx context.Context, refs []models.IndexedAssetRef) ([]int64, error)
}

type JobNotifier interface {
	EnqueueIDs(ids []int64)
}

type Scanner struct {
	baseCtx       context.Context
	store         Store
	notifier      JobNotifier
	logger        *slog.Logger
	rootPath      string
	batchSize     int
	enableHashing bool

	mu      sync.Mutex
	running bool
}

func NewScanner(baseCtx context.Context, store Store, notifier JobNotifier, logger *slog.Logger, rootPath string, batchSize int, enableHashing bool) *Scanner {
	if batchSize < 50 {
		batchSize = 50
	}
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	return &Scanner{
		baseCtx:       baseCtx,
		store:         store,
		notifier:      notifier,
		logger:        logger,
		rootPath:      rootPath,
		batchSize:     batchSize,
		enableHashing: enableHashing,
	}
}

func (s *Scanner) TriggerScan(ctx context.Context) (runID int64, started bool, err error) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return 0, false, nil
	}
	s.running = true
	s.mu.Unlock()

	runID, err = s.store.StartScanRun(ctx)
	if err != nil {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
		return 0, false, err
	}

	go s.runScan(runID)
	return runID, true, nil
}

func (s *Scanner) runScan(runID int64) {
	defer func() {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()

	ctx := s.baseCtx
	scanTime := time.Now().UTC()

	rootAbs, err := util.NormalizeAbsPath(s.rootPath)
	if err != nil {
		msg := err.Error()
		_ = s.store.FinishScanRun(ctx, runID, "failed", 0, &msg)
		return
	}

	s.logger.Info("starting filesystem scan", "run_id", runID, "root_path", rootAbs)

	var (
		batch      = make([]models.IndexedAsset, 0, s.batchSize)
		filesSeen  int
		upserted   int
		missing    int64
		current    string
		flushError error
	)

	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		refs, err := s.store.UpsertAssetsBatch(ctx, batch, scanTime)
		if err != nil {
			return err
		}
		upserted += len(refs)

		jobIDs, err := s.store.EnqueuePreviewJobsBatch(ctx, refs)
		if err != nil {
			return err
		}
		if len(jobIDs) > 0 {
			s.notifier.EnqueueIDs(jobIDs)
		}
		batch = batch[:0]
		return s.store.UpdateScanRunProgress(ctx, runID, filesSeen, upserted, current)
	}

	walkErr := filepath.WalkDir(rootAbs, func(path string, d fs.DirEntry, walkErr error) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		current = path
		if walkErr != nil {
			s.logger.Warn("walk error", "path", path, "error", walkErr)
			return nil
		}
		if d.IsDir() {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			s.logger.Warn("failed to read file info", "path", path, "error", err)
			return nil
		}

		absPath, err := util.NormalizeAbsPath(path)
		if err != nil {
			s.logger.Warn("failed to normalize path", "path", path, "error", err)
			return nil
		}
		dir, name, ext := util.SplitPath(absPath)
		if strings.TrimSpace(ext) == "" {
			ext = "unknown"
		}

		var hash *string
		if s.enableHashing {
			sum, err := util.ComputeSHA256(absPath)
			if err != nil {
				s.logger.Warn("failed to compute content hash", "path", absPath, "error", err)
			} else {
				hash = &sum
			}
		}

		item := models.IndexedAsset{
			AbsolutePath: absPath,
			Directory:    dir,
			Filename:     name,
			Extension:    ext,
			SizeBytes:    info.Size(),
			MTime:        info.ModTime().UTC(),
			CTime:        util.CreationTime(info),
			ContentHash:  hash,
		}
		batch = append(batch, item)
		filesSeen++

		if len(batch) >= s.batchSize {
			if err := flush(); err != nil {
				flushError = err
				return fmt.Errorf("flush failed: %w", err)
			}
		}
		return nil
	})
	if walkErr != nil && flushError == nil {
		flushError = walkErr
	}
	if flushError == nil {
		flushError = flush()
	}
	if flushError == nil {
		missing, flushError = s.store.MarkMissingAssets(ctx, rootAbs, scanTime)
	}

	if flushError != nil {
		msg := flushError.Error()
		_ = s.store.FinishScanRun(ctx, runID, "failed", int(missing), &msg)
		s.logger.Error("scan failed", "run_id", runID, "error", flushError)
		return
	}

	if err := s.store.UpdateScanRunProgress(ctx, runID, filesSeen, upserted, current); err != nil {
		s.logger.Warn("failed to update final scan progress", "run_id", runID, "error", err)
	}
	if err := s.store.FinishScanRun(ctx, runID, "succeeded", int(missing), nil); err != nil {
		s.logger.Error("failed to finalize scan run", "run_id", runID, "error", err)
		return
	}
	s.logger.Info("scan complete", "run_id", runID, "files_scanned", filesSeen, "upserted", upserted, "missing_marked", missing)
}
