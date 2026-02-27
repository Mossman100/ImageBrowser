package config

import (
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	ServerAddr          string
	DatabaseURL         string
	IndexRoot           string
	ThumbCacheDir       string
	ScanBatchSize       int
	EnableContentHash   bool
	PreviewWorkers      int
	PreviewPollInterval time.Duration
	PreviewMaxAttempts  int
	MaxPageSize         int
	DBMaxConns          int32
	EnablePprof         bool
	LogLevel            slog.Level
}

func Load() Config {
	_ = godotenv.Load()

	return Config{
		ServerAddr:          envString("SERVER_ADDR", ":8080"),
		DatabaseURL:         envString("DATABASE_URL", "postgres://postgres:postgres@localhost:5432/image_indexer?sslmode=disable"),
		IndexRoot:           envString("INDEX_ROOT_PATH", "./data/library"),
		ThumbCacheDir:       envString("THUMB_CACHE_DIR", "./data/thumbs"),
		ScanBatchSize:       envInt("SCAN_BATCH_SIZE", 500),
		EnableContentHash:   envBool("ENABLE_CONTENT_HASH", false),
		PreviewWorkers:      envInt("PREVIEW_WORKERS", 4),
		PreviewPollInterval: envDuration("PREVIEW_POLL_INTERVAL", 3*time.Second),
		PreviewMaxAttempts:  envInt("PREVIEW_MAX_ATTEMPTS", 3),
		MaxPageSize:         envInt("MAX_PAGE_SIZE", 200),
		DBMaxConns:          int32(envInt("DB_MAX_CONNS", 12)),
		EnablePprof:         envBool("ENABLE_PPROF", false),
		LogLevel:            envLogLevel("LOG_LEVEL", slog.LevelInfo),
	}
}

func envString(key, fallback string) string {
	v, ok := os.LookupEnv(key)
	if !ok {
		return fallback
	}
	trimmed := strings.TrimSpace(v)
	if trimmed == "" {
		return fallback
	}
	return trimmed
}

func envInt(key string, fallback int) int {
	v := envString(key, "")
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func envBool(key string, fallback bool) bool {
	v := strings.ToLower(envString(key, ""))
	if v == "" {
		return fallback
	}
	switch v {
	case "1", "true", "yes", "y", "on":
		return true
	case "0", "false", "no", "n", "off":
		return false
	default:
		return fallback
	}
}

func envDuration(key string, fallback time.Duration) time.Duration {
	v := envString(key, "")
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}

func envLogLevel(key string, fallback slog.Level) slog.Level {
	switch strings.ToLower(envString(key, "")) {
	case "debug":
		return slog.LevelDebug
	case "info":
		return slog.LevelInfo
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return fallback
	}
}
