package db

import (
	"fmt"
	"strings"

	"github.com/Mossman100/ImageBrowser/internal/models"
)

type searchSQL struct {
	QuerySQL  string
	QueryArgs []any
	CountSQL  string
	CountArgs []any
}

func buildAssetSearchSQL(params models.AssetSearchParams) (searchSQL, error) {
	if params.SortBy == "" {
		params.SortBy = "mtime"
	}
	if params.SortOrder == "" {
		params.SortOrder = "desc"
	}
	if params.Page <= 0 {
		params.Page = 1
	}
	if params.PageSize <= 0 {
		params.PageSize = 50
	}

	conditions := []string{
		"a.is_deleted = false",
		"a.is_missing = false",
	}
	args := make([]any, 0, 12)
	argPos := 1

	if q := strings.TrimSpace(params.Query); q != "" {
		conditions = append(conditions, fmt.Sprintf("a.filename ILIKE '%%' || $%d || '%%'", argPos))
		args = append(args, q)
		argPos++
	}
	if len(params.Extensions) > 0 {
		conditions = append(conditions, fmt.Sprintf("a.extension = ANY($%d::text[])", argPos))
		args = append(args, params.Extensions)
		argPos++
	}
	if dir := strings.TrimSpace(params.DirectoryPrefix); dir != "" {
		conditions = append(conditions, fmt.Sprintf("a.directory LIKE $%d || '%%'", argPos))
		args = append(args, dir)
		argPos++
	}
	if tag := strings.TrimSpace(params.Tag); tag != "" {
		conditions = append(conditions, fmt.Sprintf("m.tags @> ARRAY[$%d]::text[]", argPos))
		args = append(args, tag)
		argPos++
	}
	if params.MTimeFrom != nil {
		conditions = append(conditions, fmt.Sprintf("a.mtime >= $%d", argPos))
		args = append(args, params.MTimeFrom.UTC())
		argPos++
	}
	if params.MTimeTo != nil {
		conditions = append(conditions, fmt.Sprintf("a.mtime <= $%d", argPos))
		args = append(args, params.MTimeTo.UTC())
		argPos++
	}
	if params.SizeMin != nil {
		conditions = append(conditions, fmt.Sprintf("a.size_bytes >= $%d", argPos))
		args = append(args, *params.SizeMin)
		argPos++
	}
	if params.SizeMax != nil {
		conditions = append(conditions, fmt.Sprintf("a.size_bytes <= $%d", argPos))
		args = append(args, *params.SizeMax)
		argPos++
	}

	sortColumn, err := mapSortField(params.SortBy)
	if err != nil {
		return searchSQL{}, err
	}
	sortOrder := strings.ToUpper(params.SortOrder)
	if sortOrder != "ASC" {
		sortOrder = "DESC"
	}

	whereSQL := "WHERE " + strings.Join(conditions, " AND ")
	countSQL := `
SELECT COUNT(*)
FROM assets a
LEFT JOIN asset_user_metadata m ON m.asset_id = a.id
` + whereSQL

	queryArgs := append([]any{}, args...)
	limitPos := argPos
	offsetPos := argPos + 1
	queryArgs = append(queryArgs, params.PageSize, (params.Page-1)*params.PageSize)

	querySQL := `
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
` + whereSQL + fmt.Sprintf(`
ORDER BY %s %s, a.id
LIMIT $%d OFFSET $%d`, sortColumn, sortOrder, limitPos, offsetPos)

	return searchSQL{
		QuerySQL:  querySQL,
		QueryArgs: queryArgs,
		CountSQL:  countSQL,
		CountArgs: args,
	}, nil
}

func mapSortField(sortBy string) (string, error) {
	switch sortBy {
	case "filename":
		return "a.filename", nil
	case "mtime":
		return "a.mtime", nil
	case "size":
		return "a.size_bytes", nil
	default:
		return "", fmt.Errorf("unsupported sort field: %s", sortBy)
	}
}
