package models

import (
	"errors"
	"testing"
	"time"
)

func TestApplyMetadataPatch_OptimisticLocking(t *testing.T) {
	now := time.Now().UTC()
	current := AssetUserMetadata{
		Title:        "Old",
		Description:  "Old desc",
		Tags:         []string{"one"},
		CustomFields: map[string]any{"camera": "A"},
		Version:      3,
		UpdatedAt:    now.Add(-time.Hour),
	}
	title := "New"
	patch := MetadataPatch{Title: &title}

	if _, err := ApplyMetadataPatch(current, patch, 2, now); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("expected version conflict, got %v", err)
	}

	updated, err := ApplyMetadataPatch(current, patch, 3, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if updated.Title != "New" {
		t.Fatalf("expected updated title, got %q", updated.Title)
	}
	if updated.Version != 4 {
		t.Fatalf("expected version 4, got %d", updated.Version)
	}
}
