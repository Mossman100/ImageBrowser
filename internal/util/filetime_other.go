//go:build !windows

package util

import (
	"io/fs"
	"time"
)

func CreationTime(_ fs.FileInfo) *time.Time {
	return nil
}
