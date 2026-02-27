package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Mossman100/ImageBrowser/internal/models"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound        = errors.New("not found")
	ErrVersionConflict = errors.New("version conflict")
)

type Store struct {
	pool *pgxpool.Pool
}

func NewPool(ctx context.Context, databaseURL string, maxConns int32) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse db config: %w", err)
	}
	cfg.MaxConns = maxConns

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping db: %w", err)
	}
	return pool, nil
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

func (s *Store) Close() {
	s.pool.Close()
}

func (s *Store) Health(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

func (s *Store) UpsertAssetsBatch(ctx context.Context, assets []models.IndexedAsset, scanTime time.Time) ([]models.IndexedAssetRef, error) {
	if len(assets) == 0 {
		return nil, nil
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	batch := &pgx.Batch{}
	for _, asset := range assets {
		batch.Queue(`
INSERT INTO assets (
	absolute_path,
	directory,
	filename,
	extension,
	size_bytes,
	mtime,
	ctime,
	content_hash,
	discovered_at,
	last_indexed_at,
	is_missing,
	is_deleted,
	updated_at
) VALUES (
	$1, $2, $3, $4, $5, $6, $7, $8, $9, $9, false, false, NOW()
)
ON CONFLICT (absolute_path) DO UPDATE
SET
	directory = EXCLUDED.directory,
	filename = EXCLUDED.filename,
	extension = EXCLUDED.extension,
	size_bytes = EXCLUDED.size_bytes,
	mtime = EXCLUDED.mtime,
	ctime = COALESCE(EXCLUDED.ctime, assets.ctime),
	content_hash = COALESCE(EXCLUDED.content_hash, assets.content_hash),
	last_indexed_at = EXCLUDED.last_indexed_at,
	is_missing = false,
	is_deleted = false,
	updated_at = NOW()
RETURNING id, mtime
`,
			asset.AbsolutePath,
			asset.Directory,
			asset.Filename,
			asset.Extension,
			asset.SizeBytes,
			asset.MTime.UTC(),
			asset.CTime,
			asset.ContentHash,
			scanTime.UTC(),
		)
	}

	br := tx.SendBatch(ctx, batch)

	results := make([]models.IndexedAssetRef, 0, len(assets))
	for range assets {
		var ref models.IndexedAssetRef
		if err := br.QueryRow().Scan(&ref.ID, &ref.MTime); err != nil {
			return nil, err
		}
		results = append(results, ref)
	}
	if err := br.Close(); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return results, nil
}

func (s *Store) MarkMissingAssets(ctx context.Context, rootPrefix string, scanTime time.Time) (int64, error) {
	normalized := strings.TrimRight(rootPrefix, `\/`)
	prefix := normalized + string(os.PathSeparator)
	res, err := s.pool.Exec(ctx, `
UPDATE assets
SET is_missing = true, updated_at = NOW()
WHERE (absolute_path = $1 OR LEFT(absolute_path, LENGTH($2)) = $2)
  AND last_indexed_at < $3
  AND is_deleted = false
  AND is_missing = false
`, normalized, prefix, scanTime.UTC())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected(), nil
}

func (s *Store) SearchAssets(ctx context.Context, params models.AssetSearchParams) (models.AssetSearchResult, error) {
	sqlParts, err := buildAssetSearchSQL(params)
	if err != nil {
		return models.AssetSearchResult{}, err
	}

	var total int64
	if err := s.pool.QueryRow(ctx, sqlParts.CountSQL, sqlParts.CountArgs...).Scan(&total); err != nil {
		return models.AssetSearchResult{}, err
	}

	rows, err := s.pool.Query(ctx, sqlParts.QuerySQL, sqlParts.QueryArgs...)
	if err != nil {
		return models.AssetSearchResult{}, err
	}
	defer rows.Close()

	items := make([]models.Asset, 0, params.PageSize)
	for rows.Next() {
		item, err := scanAssetRow(rows)
		if err != nil {
			return models.AssetSearchResult{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return models.AssetSearchResult{}, err
	}

	return models.AssetSearchResult{
		Items:    items,
		Page:     params.Page,
		PageSize: params.PageSize,
		Total:    total,
	}, nil
}

func (s *Store) GetAssetByID(ctx context.Context, id uuid.UUID) (models.Asset, error) {
	row := s.pool.QueryRow(ctx, `
SELECT
	a.id,
	a.absolute_path,
	a.directory,
	a.filename,
	a.extension,
	a.size_bytes,
	a.mtime,
	a.ctime,
	a.discovered_at,
	a.last_indexed_at,
	a.content_hash,
	a.is_missing,
	a.is_deleted,
	COALESCE(m.title, ''),
	COALESCE(m.description, ''),
	COALESCE(m.tags, ARRAY[]::text[]),
	m.rating,
	COALESCE(m.custom_fields, '{}'::jsonb),
	COALESCE(m.version, 1),
	COALESCE(m.updated_at, a.updated_at)
FROM assets a
LEFT JOIN asset_user_metadata m ON m.asset_id = a.id
WHERE a.id = $1
`, id)

	var item models.Asset
	if err := scanAssetQueryRow(row, &item); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return models.Asset{}, ErrNotFound
		}
		return models.Asset{}, err
	}
	return item, nil
}

func (s *Store) PatchAssetMetadata(ctx context.Context, assetID uuid.UUID, expectedVersion int, patch models.MetadataPatch) (models.AssetUserMetadata, error) {
	var customFieldsJSON []byte
	if patch.CustomFields != nil {
		buf, err := json.Marshal(patch.CustomFields)
		if err != nil {
			return models.AssetUserMetadata{}, err
		}
		customFieldsJSON = buf
	}
	var title any
	if patch.Title != nil {
		title = *patch.Title
	}
	var description any
	if patch.Description != nil {
		description = *patch.Description
	}
	var tags any
	if patch.Tags != nil {
		tags = *patch.Tags
	}
	var rating any
	if patch.Rating != nil {
		rating = *patch.Rating
	}
	var customFields any
	if patch.CustomFields != nil {
		customFields = customFieldsJSON
	}

	var metadata models.AssetUserMetadata
	err := s.pool.QueryRow(ctx, `
UPDATE asset_user_metadata
SET
	title = COALESCE($3, title),
	description = COALESCE($4, description),
	tags = COALESCE($5::text[], tags),
	rating = COALESCE($6::int, rating),
	custom_fields = COALESCE($7::jsonb, custom_fields),
	version = version + 1,
	updated_at = NOW()
WHERE asset_id = $1 AND version = $2
RETURNING title, description, tags, rating, custom_fields, version, updated_at
`,
		assetID,
		expectedVersion,
		title,
		description,
		tags,
		rating,
		customFields,
	).Scan(
		&metadata.Title,
		&metadata.Description,
		&metadata.Tags,
		&metadata.Rating,
		&customFieldsJSON,
		&metadata.Version,
		&metadata.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			var exists bool
			if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM asset_user_metadata WHERE asset_id = $1)`, assetID).Scan(&exists); err != nil {
				return models.AssetUserMetadata{}, err
			}
			if !exists {
				return models.AssetUserMetadata{}, ErrNotFound
			}
			return models.AssetUserMetadata{}, ErrVersionConflict
		}
		return models.AssetUserMetadata{}, err
	}

	if err := decodeCustomFields(customFieldsJSON, &metadata.CustomFields); err != nil {
		return models.AssetUserMetadata{}, err
	}
	return metadata, nil
}

func (s *Store) StartScanRun(ctx context.Context) (int64, error) {
	var runID int64
	err := s.pool.QueryRow(ctx, `
INSERT INTO scan_runs (state, started_at, updated_at)
VALUES ('running', NOW(), NOW())
RETURNING id
`).Scan(&runID)
	return runID, err
}

func (s *Store) UpdateScanRunProgress(ctx context.Context, runID int64, scanned, upserted int, currentPath string) error {
	_, err := s.pool.Exec(ctx, `
UPDATE scan_runs
SET
	files_scanned = $2,
	files_upserted = $3,
	current_path = $4,
	updated_at = NOW()
WHERE id = $1
`, runID, scanned, upserted, currentPath)
	return err
}

func (s *Store) FinishScanRun(ctx context.Context, runID int64, state string, missing int, lastError *string) error {
	_, err := s.pool.Exec(ctx, `
UPDATE scan_runs
SET
	state = $2,
	files_missing = $3,
	last_error = $4,
	finished_at = NOW(),
	updated_at = NOW()
WHERE id = $1
`, runID, state, missing, lastError)
	return err
}

func (s *Store) GetLatestScanRun(ctx context.Context) (models.ScanRunStatus, error) {
	row := s.pool.QueryRow(ctx, `
SELECT
	id,
	state,
	started_at,
	finished_at,
	files_scanned,
	files_upserted,
	files_missing,
	current_path,
	last_error,
	updated_at
FROM scan_runs
ORDER BY id DESC
LIMIT 1
`)

	var status models.ScanRunStatus
	err := row.Scan(
		&status.ID,
		&status.State,
		&status.StartedAt,
		&status.FinishedAt,
		&status.FilesScanned,
		&status.FilesUpserted,
		&status.FilesMissing,
		&status.CurrentPath,
		&status.LastError,
		&status.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return models.ScanRunStatus{State: "idle"}, nil
		}
		return models.ScanRunStatus{}, err
	}
	return status, nil
}

func (s *Store) EnqueuePreviewJobsBatch(ctx context.Context, refs []models.IndexedAssetRef) ([]int64, error) {
	if len(refs) == 0 {
		return nil, nil
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	batch := &pgx.Batch{}
	for _, ref := range refs {
		batch.Queue(`
INSERT INTO preview_jobs (
	asset_id,
	job_type,
	state,
	attempts,
	last_error,
	source_mtime,
	created_at,
	updated_at
) VALUES (
	$1,
	'thumbnail',
	'queued',
	0,
	NULL,
	$2,
	NOW(),
	NOW()
)
ON CONFLICT (asset_id, job_type) DO UPDATE
SET
	state = CASE
		WHEN preview_jobs.source_mtime IS DISTINCT FROM EXCLUDED.source_mtime THEN 'queued'
		WHEN preview_jobs.state = 'failed' THEN 'queued'
		ELSE preview_jobs.state
	END,
	attempts = CASE
		WHEN preview_jobs.source_mtime IS DISTINCT FROM EXCLUDED.source_mtime OR preview_jobs.state = 'failed' THEN 0
		ELSE preview_jobs.attempts
	END,
	last_error = CASE
		WHEN preview_jobs.source_mtime IS DISTINCT FROM EXCLUDED.source_mtime OR preview_jobs.state = 'failed' THEN NULL
		ELSE preview_jobs.last_error
	END,
	source_mtime = EXCLUDED.source_mtime,
	updated_at = CASE
		WHEN preview_jobs.source_mtime IS DISTINCT FROM EXCLUDED.source_mtime OR preview_jobs.state = 'failed' THEN NOW()
		ELSE preview_jobs.updated_at
	END
RETURNING id, state
`, ref.ID, ref.MTime.UTC())
	}

	br := tx.SendBatch(ctx, batch)

	queued := make([]int64, 0, len(refs))
	for range refs {
		var id int64
		var state string
		if err := br.QueryRow().Scan(&id, &state); err != nil {
			return nil, err
		}
		if state == "queued" {
			queued = append(queued, id)
		}
	}
	if err := br.Close(); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return queued, nil
}

func (s *Store) ListQueuedPreviewJobIDs(ctx context.Context, limit int) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id
FROM preview_jobs
WHERE state = 'queued'
ORDER BY updated_at ASC
LIMIT $1
`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	ids := make([]int64, 0, limit)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) ClaimPreviewJob(ctx context.Context, jobID int64) (models.PreviewJobWorkItem, bool, error) {
	row := s.pool.QueryRow(ctx, `
WITH claimed AS (
	UPDATE preview_jobs
	SET
		state = 'running',
		attempts = attempts + 1,
		updated_at = NOW()
	WHERE id = $1
	  AND state = 'queued'
	RETURNING id, asset_id, source_mtime, attempts
)
SELECT c.id, c.asset_id, a.absolute_path, c.source_mtime, c.attempts
FROM claimed c
JOIN assets a ON a.id = c.asset_id
`, jobID)

	var item models.PreviewJobWorkItem
	err := row.Scan(
		&item.JobID,
		&item.AssetID,
		&item.AbsolutePath,
		&item.SourceMTime,
		&item.Attempts,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return models.PreviewJobWorkItem{}, false, nil
		}
		return models.PreviewJobWorkItem{}, false, err
	}
	return item, true, nil
}

func (s *Store) MarkPreviewJobSucceeded(ctx context.Context, jobID int64) error {
	_, err := s.pool.Exec(ctx, `
UPDATE preview_jobs
SET
	state = 'succeeded',
	last_error = NULL,
	updated_at = NOW()
WHERE id = $1
`, jobID)
	return err
}

func (s *Store) MarkPreviewJobFailed(ctx context.Context, jobID int64, lastErr string) error {
	if len(lastErr) > 1000 {
		lastErr = lastErr[:1000]
	}
	_, err := s.pool.Exec(ctx, `
UPDATE preview_jobs
SET
	state = 'failed',
	last_error = $2,
	updated_at = NOW()
WHERE id = $1
`, jobID, lastErr)
	return err
}

func (s *Store) GetPreviewJobStateCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, `
SELECT state, COUNT(*)
FROM preview_jobs
GROUP BY state
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]int{
		"queued":    0,
		"running":   0,
		"succeeded": 0,
		"failed":    0,
	}
	for rows.Next() {
		var state string
		var count int
		if err := rows.Scan(&state, &count); err != nil {
			return nil, err
		}
		out[state] = count
	}
	return out, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAssetQueryRow(row rowScanner, out *models.Asset) error {
	var (
		customFieldsJSON []byte
		rating           *int
		contentHash      *string
		ctime            *time.Time
	)
	err := row.Scan(
		&out.ID,
		&out.AbsolutePath,
		&out.Directory,
		&out.Filename,
		&out.Extension,
		&out.SizeBytes,
		&out.MTime,
		&ctime,
		&out.DiscoveredAt,
		&out.LastIndexedAt,
		&contentHash,
		&out.IsMissing,
		&out.IsDeleted,
		&out.Metadata.Title,
		&out.Metadata.Description,
		&out.Metadata.Tags,
		&rating,
		&customFieldsJSON,
		&out.Metadata.Version,
		&out.Metadata.UpdatedAt,
	)
	if err != nil {
		return err
	}
	out.Metadata.Rating = rating
	out.ContentHash = contentHash
	out.CTime = ctime
	return decodeCustomFields(customFieldsJSON, &out.Metadata.CustomFields)
}

func scanAssetRow(rows pgx.Rows) (models.Asset, error) {
	var item models.Asset
	if err := scanAssetQueryRow(rows, &item); err != nil {
		return models.Asset{}, err
	}
	return item, nil
}

func decodeCustomFields(raw []byte, out *map[string]any) error {
	if len(raw) == 0 {
		*out = map[string]any{}
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	*out = m
	return nil
}
