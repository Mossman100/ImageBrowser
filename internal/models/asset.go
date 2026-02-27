package models

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

var ErrVersionConflict = errors.New("version conflict")

type Asset struct {
	ID            uuid.UUID         `json:"id"`
	AbsolutePath  string            `json:"absolute_path"`
	Directory     string            `json:"directory"`
	Filename      string            `json:"filename"`
	Extension     string            `json:"extension"`
	SizeBytes     int64             `json:"size_bytes"`
	MTime         time.Time         `json:"mtime"`
	CTime         *time.Time        `json:"ctime,omitempty"`
	DiscoveredAt  time.Time         `json:"discovered_at"`
	LastIndexedAt time.Time         `json:"last_indexed_at"`
	ContentHash   *string           `json:"content_hash,omitempty"`
	IsMissing     bool              `json:"is_missing"`
	IsDeleted     bool              `json:"is_deleted"`
	Metadata      AssetUserMetadata `json:"metadata"`
}

type AssetUserMetadata struct {
	Title        string                 `json:"title"`
	Description  string                 `json:"description"`
	Tags         []string               `json:"tags"`
	Rating       *int                   `json:"rating,omitempty"`
	CustomFields map[string]any         `json:"custom_fields"`
	Version      int                    `json:"version"`
	UpdatedAt    time.Time              `json:"updated_at"`
}

type MetadataPatch struct {
	Title        *string          `json:"title,omitempty"`
	Description  *string          `json:"description,omitempty"`
	Tags         *[]string        `json:"tags,omitempty"`
	Rating       *int             `json:"rating,omitempty"`
	CustomFields *map[string]any  `json:"custom_fields,omitempty"`
	Version      *int             `json:"version,omitempty"`
}

func (p MetadataPatch) Validate() error {
	if p.Title != nil && len(*p.Title) > 256 {
		return errors.New("title exceeds 256 characters")
	}
	if p.Description != nil && len(*p.Description) > 4000 {
		return errors.New("description exceeds 4000 characters")
	}
	if p.Tags != nil {
		if len(*p.Tags) > 64 {
			return errors.New("tags exceed 64 entries")
		}
		for _, tag := range *p.Tags {
			if len(strings.TrimSpace(tag)) == 0 {
				return errors.New("tags cannot contain empty values")
			}
			if len(tag) > 64 {
				return errors.New("tag exceeds 64 characters")
			}
		}
	}
	if p.Rating != nil && (*p.Rating < 0 || *p.Rating > 5) {
		return errors.New("rating must be between 0 and 5")
	}
	if p.CustomFields != nil && len(*p.CustomFields) > 128 {
		return errors.New("custom_fields exceed 128 keys")
	}
	return nil
}

func ApplyMetadataPatch(current AssetUserMetadata, patch MetadataPatch, expectedVersion int, now time.Time) (AssetUserMetadata, error) {
	if expectedVersion != current.Version {
		return AssetUserMetadata{}, ErrVersionConflict
	}
	next := current
	if patch.Title != nil {
		next.Title = *patch.Title
	}
	if patch.Description != nil {
		next.Description = *patch.Description
	}
	if patch.Tags != nil {
		next.Tags = append([]string(nil), (*patch.Tags)...)
	}
	if patch.Rating != nil {
		next.Rating = patch.Rating
	}
	if patch.CustomFields != nil {
		next.CustomFields = *patch.CustomFields
	}
	next.Version = current.Version + 1
	next.UpdatedAt = now.UTC()
	return next, nil
}

type AssetSearchParams struct {
	Query           string
	Extensions      []string
	DirectoryPrefix string
	Tag             string
	MTimeFrom       *time.Time
	MTimeTo         *time.Time
	SizeMin         *int64
	SizeMax         *int64
	SortBy          string
	SortOrder       string
	Page            int
	PageSize        int
}

func (p *AssetSearchParams) Normalize(defaultPageSize, maxPageSize int) error {
	if p.Page <= 0 {
		p.Page = 1
	}
	if p.PageSize <= 0 {
		p.PageSize = defaultPageSize
	}
	if p.PageSize > maxPageSize {
		p.PageSize = maxPageSize
	}
	switch p.SortBy {
	case "", "filename", "mtime", "size":
		if p.SortBy == "" {
			p.SortBy = "mtime"
		}
	default:
		return fmt.Errorf("invalid sort field %q", p.SortBy)
	}
	switch strings.ToLower(p.SortOrder) {
	case "", "desc", "asc":
		if p.SortOrder == "" {
			p.SortOrder = "desc"
		}
	default:
		return fmt.Errorf("invalid sort order %q", p.SortOrder)
	}
	return nil
}

type AssetSearchResult struct {
	Items    []Asset `json:"items"`
	Page     int     `json:"page"`
	PageSize int     `json:"page_size"`
	Total    int64   `json:"total"`
}

type IndexedAsset struct {
	AbsolutePath string
	Directory    string
	Filename     string
	Extension    string
	SizeBytes    int64
	MTime        time.Time
	CTime        *time.Time
	ContentHash  *string
}

type IndexedAssetRef struct {
	ID    uuid.UUID
	MTime time.Time
}

type ScanRunStatus struct {
	ID          int64      `json:"id"`
	State       string     `json:"state"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	FilesScanned int       `json:"files_scanned"`
	FilesUpserted int      `json:"files_upserted"`
	FilesMissing int       `json:"files_missing"`
	CurrentPath string     `json:"current_path,omitempty"`
	LastError   *string    `json:"last_error,omitempty"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
}

type PreviewJobWorkItem struct {
	JobID        int64
	AssetID      uuid.UUID
	AbsolutePath string
	SourceMTime  *time.Time
	Attempts     int
}
