-- +goose Up
CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE IF NOT EXISTS assets (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    absolute_path TEXT NOT NULL UNIQUE,
    directory TEXT NOT NULL,
    filename TEXT NOT NULL,
    extension TEXT NOT NULL DEFAULT '',
    size_bytes BIGINT NOT NULL,
    mtime TIMESTAMPTZ NOT NULL,
    ctime TIMESTAMPTZ NULL,
    discovered_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_indexed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    content_hash TEXT NULL,
    is_missing BOOLEAN NOT NULL DEFAULT FALSE,
    is_deleted BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS asset_user_metadata (
    asset_id UUID PRIMARY KEY REFERENCES assets(id) ON DELETE CASCADE,
    title TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    tags TEXT[] NOT NULL DEFAULT '{}',
    rating INT NULL CHECK (rating BETWEEN 0 AND 5),
    custom_fields JSONB NOT NULL DEFAULT '{}'::jsonb,
    version INT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS preview_jobs (
    id BIGSERIAL PRIMARY KEY,
    asset_id UUID NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    job_type TEXT NOT NULL CHECK (job_type IN ('thumbnail')),
    state TEXT NOT NULL CHECK (state IN ('queued', 'running', 'succeeded', 'failed')),
    attempts INT NOT NULL DEFAULT 0,
    last_error TEXT NULL,
    source_mtime TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (asset_id, job_type)
);

CREATE TABLE IF NOT EXISTS scan_runs (
    id BIGSERIAL PRIMARY KEY,
    state TEXT NOT NULL CHECK (state IN ('running', 'succeeded', 'failed')),
    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at TIMESTAMPTZ NULL,
    files_scanned INT NOT NULL DEFAULT 0,
    files_upserted INT NOT NULL DEFAULT 0,
    files_missing INT NOT NULL DEFAULT 0,
    current_path TEXT NULL,
    last_error TEXT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE OR REPLACE FUNCTION create_asset_metadata_row()
RETURNS TRIGGER AS $$
BEGIN
    INSERT INTO asset_user_metadata (asset_id)
    VALUES (NEW.id)
    ON CONFLICT (asset_id) DO NOTHING;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_assets_create_metadata ON assets;
CREATE TRIGGER trg_assets_create_metadata
AFTER INSERT ON assets
FOR EACH ROW EXECUTE FUNCTION create_asset_metadata_row();

CREATE INDEX IF NOT EXISTS idx_assets_filename_trgm ON assets USING GIN (filename gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_assets_path_trgm ON assets USING GIN (absolute_path gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_assets_extension ON assets (extension);
CREATE INDEX IF NOT EXISTS idx_assets_directory_prefix ON assets (directory text_pattern_ops);
CREATE INDEX IF NOT EXISTS idx_assets_mtime ON assets (mtime DESC);
CREATE INDEX IF NOT EXISTS idx_assets_size ON assets (size_bytes);
CREATE INDEX IF NOT EXISTS idx_assets_last_indexed_at ON assets (last_indexed_at DESC);
CREATE INDEX IF NOT EXISTS idx_assets_missing ON assets (is_missing);

CREATE INDEX IF NOT EXISTS idx_asset_user_metadata_tags_gin ON asset_user_metadata USING GIN (tags);
CREATE INDEX IF NOT EXISTS idx_asset_user_metadata_custom_fields_gin ON asset_user_metadata USING GIN (custom_fields);

CREATE INDEX IF NOT EXISTS idx_preview_jobs_state ON preview_jobs (state, updated_at);
CREATE INDEX IF NOT EXISTS idx_scan_runs_updated ON scan_runs (updated_at DESC);

-- +goose Down
DROP INDEX IF EXISTS idx_scan_runs_updated;
DROP INDEX IF EXISTS idx_preview_jobs_state;
DROP INDEX IF EXISTS idx_asset_user_metadata_custom_fields_gin;
DROP INDEX IF EXISTS idx_asset_user_metadata_tags_gin;
DROP INDEX IF EXISTS idx_assets_missing;
DROP INDEX IF EXISTS idx_assets_last_indexed_at;
DROP INDEX IF EXISTS idx_assets_size;
DROP INDEX IF EXISTS idx_assets_mtime;
DROP INDEX IF EXISTS idx_assets_directory_prefix;
DROP INDEX IF EXISTS idx_assets_extension;
DROP INDEX IF EXISTS idx_assets_path_trgm;
DROP INDEX IF EXISTS idx_assets_filename_trgm;

DROP TRIGGER IF EXISTS trg_assets_create_metadata ON assets;
DROP FUNCTION IF EXISTS create_asset_metadata_row();

DROP TABLE IF EXISTS scan_runs;
DROP TABLE IF EXISTS preview_jobs;
DROP TABLE IF EXISTS asset_user_metadata;
DROP TABLE IF EXISTS assets;

DROP EXTENSION IF EXISTS pg_trgm;
DROP EXTENSION IF EXISTS pgcrypto;
