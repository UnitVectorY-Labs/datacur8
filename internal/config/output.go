package config

import (
	"fmt"
	"path/filepath"
)

// NormalizeOutputPath returns a canonical repository-relative output filename.
func NormalizeOutputPath(path string) (string, error) {
	clean := filepath.Clean(path)
	if path == "" || clean == "." || !filepath.IsLocal(clean) {
		return "", fmt.Errorf("output.path %q must be a file path within the repository root", path)
	}
	return filepath.ToSlash(clean), nil
}
