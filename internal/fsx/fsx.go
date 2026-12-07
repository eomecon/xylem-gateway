// Package fsx holds the file-system primitives shared by the config writers,
// the agent editors and the self-updater. They all need the same two
// guarantees: the parent directory exists, and a crash mid-write cannot leave a
// truncated file behind.
package fsx

import (
	"os"
	"path/filepath"
)

// WriteFileAtomic writes data to path through a sibling temp file plus rename.
//
// The temp file is named "<path>.tmp" (the config writers already documented
// that name in their error messages) and is removed when the rename fails, so a
// failed save leaves the previous file untouched instead of a partial one.
// Missing parent directories are created 0700: every caller writes private
// config, and the file mode still controls readability.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
