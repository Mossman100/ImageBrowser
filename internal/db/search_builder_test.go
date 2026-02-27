package db

import (
	"strings"
	"testing"
	"time"

	"github.com/Mossman100/ImageBrowser/internal/models"
)

func TestBuildAssetSearchSQL_WithFilters(t *testing.T) {
	from := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC)
	min := int64(100)
	max := int64(10_000)

	params := models.AssetSearchParams{
		Query:           "cat",
		Extensions:      []string{"jpg", "png"},
		DirectoryPrefix: `\\nas\images`,
		Tag:             "favorite",
		MTimeFrom:       &from,
		MTimeTo:         &to,
		SizeMin:         &min,
		SizeMax:         &max,
		SortBy:          "filename",
		SortOrder:       "asc",
		Page:            2,
		PageSize:        25,
	}

	sqlParts, err := buildAssetSearchSQL(params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, want := range []string{
		"a.filename ILIKE",
		"a.extension = ANY",
		"a.directory LIKE",
		"m.tags @>",
		"a.mtime >=",
		"a.mtime <=",
		"a.size_bytes >=",
		"a.size_bytes <=",
		"ORDER BY a.filename ASC",
		"LIMIT $9 OFFSET $10",
	} {
		if !strings.Contains(sqlParts.QuerySQL, want) {
			t.Fatalf("query does not contain %q", want)
		}
	}

	if len(sqlParts.QueryArgs) != 10 {
		t.Fatalf("expected 10 query args, got %d", len(sqlParts.QueryArgs))
	}
	if len(sqlParts.CountArgs) != 8 {
		t.Fatalf("expected 8 count args, got %d", len(sqlParts.CountArgs))
	}
}

func TestBuildAssetSearchSQL_InvalidSort(t *testing.T) {
	params := models.AssetSearchParams{
		SortBy:    "random",
		SortOrder: "desc",
		Page:      1,
		PageSize:  20,
	}
	_, err := buildAssetSearchSQL(params)
	if err == nil {
		t.Fatal("expected an error for invalid sort field")
	}
}
