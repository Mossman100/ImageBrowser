//go:build windows

package util

import (
	"io/fs"
	"syscall"
	"time"
)

func CreationTime(info fs.FileInfo) *time.Time {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return nil
	}
	t := time.Unix(0, data.CreationTime.Nanoseconds()).UTC()
	return &t
}
