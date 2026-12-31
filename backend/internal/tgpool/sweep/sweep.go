// Package sweep empties the directory of temporary files.
package sweep

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Clean creates dir when it is missing and removes everything inside it. It
// runs at start, when no request can own a temporary file.
func Clean(dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("list directory: %w", err)
	}
	var errs []error
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
