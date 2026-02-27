package util

import (
	"fmt"
	"path/filepath"
	"strings"
)

func NormalizeAbsPath(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("path is empty")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}

func SplitPath(absPath string) (directory, filename, extension string) {
	filename = filepath.Base(absPath)
	directory = filepath.Dir(absPath)
	extension = strings.TrimPrefix(strings.ToLower(filepath.Ext(filename)), ".")
	return directory, filename, extension
}
