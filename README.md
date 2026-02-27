# Image Library Indexer (Go + PostgreSQL)

Standalone indexing service for a shared image/file library on a network drive.
It scans files incrementally into PostgreSQL, serves a multi-user REST API for search and metadata editing, and generates thumbnails asynchronously.

## Stack

- Go (HTTP API with `chi`)
- PostgreSQL
- SQL migrations with `goose`
- SQL access with `pgx` (`pgxpool`)
- In-process worker queue + DB-backed job state
- Structured JSON logging (`slog`)

## Features

- Incremental scanning of `INDEX_ROOT_PATH`
- Fast search by filename + filters + sort + pagination
- Editable user metadata with optimistic locking (`If-Match` or `version`)
- Async thumbnail generation (non-blocking indexing)
- `/healthz` endpoint
- Optional `pprof` (`ENABLE_PPROF=true`)

## Project Layout

```text
cmd/server/main.go
internal/config
internal/db
internal/http
internal/indexer
internal/jobs
internal/models
internal/preview
internal/util
migrations/
docker-compose.yml
Makefile
```

## Prerequisites

- Go (latest stable)
- Docker (for local PostgreSQL)
- `goose` CLI for migrations:

```bash
go install github.com/pressly/goose/v3/cmd/goose@latest
```

## Quick Start

1. Start PostgreSQL:

```bash
docker compose up -d
```

2. Copy env and adjust values:

```bash
cp .env.example .env
```

3. Run migrations:

```bash
make migrate-up
```

4. Run service:

```bash
make run
```

Server defaults to `http://localhost:8080`.

## Environment Variables

See `.env.example`. Main settings:

- `DATABASE_URL`
- `INDEX_ROOT_PATH` (network share or mounted path)
- `THUMB_CACHE_DIR` (thumbnail cache directory)
- `SCAN_BATCH_SIZE` (default 500)
- `ENABLE_CONTENT_HASH` (default `false`)
- `PREVIEW_WORKERS` (worker concurrency)
- `PREVIEW_POLL_INTERVAL` (queued-job poll interval)
- `ENABLE_PPROF`

## API

### Trigger scan

```bash
curl -X POST http://localhost:8080/scan
```

### Scan status

```bash
curl http://localhost:8080/scan/status
```

### Search assets

```bash
curl "http://localhost:8080/assets?query=cat&ext=jpg,png&dir=/mnt/share/photos&tag=favorite&sort=mtime:desc&page=1&page_size=50"
```

Supported filters:

- `query` (filename substring)
- `ext` (comma-separated extensions)
- `dir` (directory prefix)
- `tag`
- `mtime_from` / `mtime_to` (RFC3339)
- `size_min` / `size_max`
- `sort` (`filename|mtime|size` + `:asc|:desc`)
- `page`, `page_size`

### Get asset by ID

```bash
curl http://localhost:8080/assets/<asset-uuid>
```

Response includes `ETag` header with metadata version.

### Patch metadata (optimistic locking)

Use `If-Match` header with current version from `GET /assets/{id}`:

```bash
curl -X PATCH http://localhost:8080/assets/<asset-uuid>/metadata \
  -H "Content-Type: application/json" \
  -H 'If-Match: "1"' \
  -d '{
    "title": "Sunset 2025",
    "description": "Beach photoshoot",
    "tags": ["favorite", "client-a"],
    "rating": 5,
    "custom_fields": {"camera":"A7R5","lens":"24-70"}
  }'
```

### Thumbnail

```bash
curl -o thumb.jpg http://localhost:8080/assets/<asset-uuid>/thumbnail
```

Returns `404` if thumbnail is not ready.

### Health

```bash
curl http://localhost:8080/healthz
```

## Thumbnail Tooling Notes

The service supports:

- Internal generation for raster formats (jpg/png/bmp/tiff/gif/webp)
- SVG and complex formats (`psd`, `eps`, `ai`, `pdf`) via external tools when available

Runtime detection:

- ImageMagick: `magick` or `convert`
- Ghostscript: `gs` (EPS/PDF fallback path)

If required tools are missing, preview jobs fail with a clear error and the system continues indexing/serving.

## Schema Overview

- `assets`: file-derived metadata and index status flags
- `asset_user_metadata`: editable metadata (`title`, `description`, `tags`, `rating`, `custom_fields`) with `version`
- `preview_jobs`: thumbnail job queue state (`queued`, `running`, `succeeded`, `failed`)
- `scan_runs`: scan progress and history

Indexes include:

- `pg_trgm` GIN index on `assets.filename` (+ optional path trigram)
- GIN indexes for tags/custom JSONB
- btree indexes for extension, mtime, size, directory prefix

## Tests

```bash
make test
```

Included unit tests:

- Search query builder
- Metadata optimistic locking patch logic
- Job enqueue decision logic
