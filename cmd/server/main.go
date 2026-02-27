package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Mossman100/ImageBrowser/internal/config"
	"github.com/Mossman100/ImageBrowser/internal/db"
	httpapi "github.com/Mossman100/ImageBrowser/internal/http"
	"github.com/Mossman100/ImageBrowser/internal/indexer"
	"github.com/Mossman100/ImageBrowser/internal/jobs"
	"github.com/Mossman100/ImageBrowser/internal/preview"
)

func main() {
	cfg := config.Load()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: cfg.LogLevel,
	}))

	if err := os.MkdirAll(cfg.ThumbCacheDir, 0o755); err != nil {
		logger.Error("failed to create thumbnail cache directory", "path", cfg.ThumbCacheDir, "error", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(cfg.IndexRoot, 0o755); err != nil {
		logger.Error("failed to create index root directory", "path", cfg.IndexRoot, "error", err)
		os.Exit(1)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	pool, err := db.NewPool(ctx, cfg.DatabaseURL, cfg.DBMaxConns)
	if err != nil {
		logger.Error("failed to initialize database pool", "error", err)
		os.Exit(1)
	}
	store := db.NewStore(pool)
	defer store.Close()

	generator := preview.NewGenerator(cfg.ThumbCacheDir, logger)
	queue := jobs.NewQueue(store, generator, logger, cfg.PreviewWorkers, cfg.PreviewMaxAttempts, cfg.PreviewPollInterval)
	queue.Start(ctx)

	scanner := indexer.NewScanner(ctx, store, queue, logger, cfg.IndexRoot, cfg.ScanBatchSize, cfg.EnableContentHash)
	server := httpapi.NewServer(cfg, store, scanner, generator, logger)

	httpServer := &http.Server{
		Addr:              cfg.ServerAddr,
		Handler:           server.Router(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		logger.Info("server starting", "addr", cfg.ServerAddr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server exited with error", "error", err)
			cancel()
		}
	}()

	<-ctx.Done()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("failed to gracefully shutdown server", "error", err)
	}

	queue.Wait()
	logger.Info("shutdown complete")
}
