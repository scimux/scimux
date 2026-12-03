package app

import (
	"os"
	"path/filepath"
)

// createOwnerTemp makes the temporary file an owner-only document is written
// through. Tests substitute a file that fails at one step.
var createOwnerTemp = func(dir, pattern string) (*os.File, error) {
	return os.CreateTemp(dir, pattern)
}

// closeOwnerTemp closes the temporary file. Tests substitute a failing close: a
// real close(2) after a successful write fails only on a filesystem fault.
var closeOwnerTemp = func(f *os.File) error { return f.Close() }

// writeOwnerFileAtomic publishes b at path through a unique owner-only temporary
// file beside it, then renames it into place. The rename is what publishes the
// value, so a failure at any earlier step leaves the old document and no debris.
// Concurrent writers never share a temporary name (see saveSettings).
func writeOwnerFileAtomic(path, pattern string, b []byte) error {
	f, err := createOwnerTemp(filepath.Dir(path), pattern)
	if err != nil {
		return err
	}
	tmp := f.Name()
	// Leave nothing behind on any failure after this point.
	defer func() { _ = os.Remove(tmp) }()
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := closeOwnerTemp(f); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
