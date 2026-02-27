package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Mossman100/ImageBrowser/internal/config"
	"github.com/Mossman100/ImageBrowser/internal/db"
	"github.com/Mossman100/ImageBrowser/internal/indexer"
	"github.com/Mossman100/ImageBrowser/internal/models"
	"github.com/Mossman100/ImageBrowser/internal/preview"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
)

const defaultPageSize = 50

type Server struct {
	cfg       config.Config
	store     *db.Store
	scanner   *indexer.Scanner
	generator *preview.Generator
	logger    *slog.Logger
}

func NewServer(cfg config.Config, store *db.Store, scanner *indexer.Scanner, generator *preview.Generator, logger *slog.Logger) *Server {
	return &Server{
		cfg:       cfg,
		store:     store,
		scanner:   scanner,
		generator: generator,
		logger:    logger,
	}
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(s.requestLogger)
	r.Use(middleware.Recoverer)

	r.Get("/healthz", s.handleHealthz)
	r.Post("/scan", s.handleScanTrigger)
	r.Get("/scan/status", s.handleScanStatus)

	r.Get("/assets", s.handleAssetsSearch)
	r.Get("/assets/{id}", s.handleAssetByID)
	r.Patch("/assets/{id}/metadata", s.handlePatchMetadata)
	r.Get("/assets/{id}/thumbnail", s.handleAssetThumbnail)

	if s.cfg.EnablePprof {
		r.HandleFunc("/debug/pprof/", pprof.Index)
		r.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
		r.HandleFunc("/debug/pprof/profile", pprof.Profile)
		r.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
		r.HandleFunc("/debug/pprof/trace", pprof.Trace)
		r.Handle("/debug/pprof/goroutine", pprof.Handler("goroutine"))
		r.Handle("/debug/pprof/heap", pprof.Handler("heap"))
		r.Handle("/debug/pprof/threadcreate", pprof.Handler("threadcreate"))
		r.Handle("/debug/pprof/block", pprof.Handler("block"))
	}

	return r
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := contextWithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	if err := s.store.Health(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status": "unhealthy",
			"error":  err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleScanTrigger(w http.ResponseWriter, r *http.Request) {
	runID, started, err := s.scanner.TriggerScan(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if !started {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "scan already running"})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"status": "started",
		"run_id": runID,
	})
}

func (s *Server) handleScanStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.store.GetLatestScanRun(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	jobCounts, err := s.store.GetPreviewJobStateCounts(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"scan":         status,
		"preview_jobs": jobCounts,
	})
}

func (s *Server) handleAssetsSearch(w http.ResponseWriter, r *http.Request) {
	queryValues := r.URL.Query()
	params := models.AssetSearchParams{
		Query:           queryValues.Get("query"),
		Extensions:      parseCSV(queryValues.Get("ext")),
		DirectoryPrefix: queryValues.Get("dir"),
		Tag:             queryValues.Get("tag"),
		SortBy:          "mtime",
		SortOrder:       "desc",
		Page:            parseIntOrDefault(queryValues.Get("page"), 1),
		PageSize:        parseIntOrDefault(queryValues.Get("page_size"), defaultPageSize),
	}

	if sortParam := strings.TrimSpace(queryValues.Get("sort")); sortParam != "" {
		sortBy, sortOrder := parseSort(sortParam)
		params.SortBy = sortBy
		params.SortOrder = sortOrder
	}
	if v := queryValues.Get("mtime_from"); v != "" {
		ts, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "mtime_from must be RFC3339"})
			return
		}
		params.MTimeFrom = &ts
	}
	if v := queryValues.Get("mtime_to"); v != "" {
		ts, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "mtime_to must be RFC3339"})
			return
		}
		params.MTimeTo = &ts
	}
	if v := queryValues.Get("size_min"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "size_min must be an integer"})
			return
		}
		params.SizeMin = &n
	}
	if v := queryValues.Get("size_max"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "size_max must be an integer"})
			return
		}
		params.SizeMax = &n
	}
	if err := params.Normalize(defaultPageSize, s.cfg.MaxPageSize); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	result, err := s.store.SearchAssets(r.Context(), params)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleAssetByID(w http.ResponseWriter, r *http.Request) {
	assetID, err := parseAssetID(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid asset id"})
		return
	}
	asset, err := s.store.GetAssetByID(r.Context(), assetID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "asset not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("ETag", strconv.Quote(strconv.Itoa(asset.Metadata.Version)))
	writeJSON(w, http.StatusOK, asset)
}

func (s *Server) handlePatchMetadata(w http.ResponseWriter, r *http.Request) {
	assetID, err := parseAssetID(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid asset id"})
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	defer r.Body.Close()

	var patch models.MetadataPatch
	if err := json.Unmarshal(body, &patch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON payload"})
		return
	}
	if err := patch.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	expectedVersion, err := expectedVersionFromRequest(r, patch)
	if err != nil {
		writeJSON(w, http.StatusPreconditionRequired, map[string]string{"error": err.Error()})
		return
	}

	metadata, err := s.store.PatchAssetMetadata(r.Context(), assetID, expectedVersion, patch)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "asset not found"})
		case errors.Is(err, db.ErrVersionConflict):
			writeJSON(w, http.StatusConflict, map[string]string{"error": "metadata version conflict"})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		}
		return
	}

	w.Header().Set("ETag", strconv.Quote(strconv.Itoa(metadata.Version)))
	writeJSON(w, http.StatusOK, metadata)
}

func (s *Server) handleAssetThumbnail(w http.ResponseWriter, r *http.Request) {
	assetID, err := parseAssetID(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid asset id"})
		return
	}
	path := s.generator.ThumbnailPath(assetID)
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "thumbnail not ready"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if info.IsDir() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "thumbnail not ready"})
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeFile(w, r, filepath.Clean(path))
}

func parseAssetID(raw string) (uuid.UUID, error) {
	return uuid.Parse(strings.TrimSpace(raw))
}

func parseCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	chunks := strings.Split(raw, ",")
	out := make([]string, 0, len(chunks))
	for _, chunk := range chunks {
		v := strings.ToLower(strings.TrimSpace(chunk))
		if v == "" {
			continue
		}
		out = append(out, strings.TrimPrefix(v, "."))
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func parseSort(raw string) (field, order string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "mtime", "desc"
	}
	if strings.HasPrefix(raw, "-") {
		return strings.ToLower(strings.TrimPrefix(raw, "-")), "desc"
	}
	if strings.HasPrefix(raw, "+") {
		return strings.ToLower(strings.TrimPrefix(raw, "+")), "asc"
	}
	parts := strings.Split(raw, ":")
	field = strings.ToLower(strings.TrimSpace(parts[0]))
	order = "desc"
	if len(parts) > 1 {
		order = strings.ToLower(strings.TrimSpace(parts[1]))
	}
	return field, order
}

func parseIntOrDefault(raw string, fallback int) int {
	if strings.TrimSpace(raw) == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return n
}

func expectedVersionFromRequest(r *http.Request, patch models.MetadataPatch) (int, error) {
	ifMatch := strings.TrimSpace(r.Header.Get("If-Match"))
	if ifMatch != "" {
		if strings.HasPrefix(ifMatch, "W/") {
			ifMatch = strings.TrimPrefix(ifMatch, "W/")
		}
		if strings.HasPrefix(ifMatch, "\"") && strings.HasSuffix(ifMatch, "\"") {
			ifMatch = strings.Trim(ifMatch, "\"")
		}
		n, err := strconv.Atoi(ifMatch)
		if err != nil {
			return 0, fmt.Errorf("If-Match must be a quoted or plain integer version")
		}
		return n, nil
	}
	if patch.Version != nil {
		return *patch.Version, nil
	}
	return 0, fmt.Errorf("missing optimistic-lock version: provide If-Match header or body.version")
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}
