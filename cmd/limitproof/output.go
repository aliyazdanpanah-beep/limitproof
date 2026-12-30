package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// outputDir is where reports are written, relative to the working directory.
// It is a variable so that tests can redirect it.
var outputDir = "output"

// createReport creates a new, uniquely named report file. An earlier report is
// never overwritten. Only the owner can read the file.
func createReport(method string, target *url.URL, now time.Time) (*os.File, error) {
	_, statErr := os.Stat(outputDir)
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return nil, fmt.Errorf("create the output folder: %w", err)
	}
	// A new folder ignores itself, so reports cannot be committed by accident
	// wherever the tool is run.
	if errors.Is(statErr, fs.ErrNotExist) {
		if err := os.WriteFile(filepath.Join(outputDir, ".gitignore"), []byte("*\n"), 0o644); err != nil {
			return nil, fmt.Errorf("protect the output folder: %w", err)
		}
	}
	base := now.Format("20060102-150405") + "-" + method + "-" + slug(safePath(target.Path))
	for n := 1; ; n++ {
		name := base + ".json"
		if n > 1 {
			name = fmt.Sprintf("%s-%d.json", base, n)
		}
		f, err := os.OpenFile(filepath.Join(outputDir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if !errors.Is(err, fs.ErrExist) {
			return f, err
		}
	}
}

// slug turns a URL path into a part of a file name. The query string is never
// used, because it may hold secrets.
func slug(path string) string {
	words := strings.FieldsFunc(strings.ToLower(path), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
	s := strings.Join(words, "-")
	if len(s) > 60 {
		s = strings.TrimRight(s[:60], "-")
	}
	if s == "" {
		return "root"
	}
	return s
}
