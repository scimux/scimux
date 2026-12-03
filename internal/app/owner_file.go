package app

import "os"

// createOwnerTemp makes the temporary file an owner-only document is written
// through. Tests substitute a file that fails at one step.
var createOwnerTemp = func(dir, pattern string) (*os.File, error) {
	return os.CreateTemp(dir, pattern)
}

// writeOwnerFileAtomic is the red stub: it publishes nothing yet.
func writeOwnerFileAtomic(path, pattern string, b []byte) error {
	return nil
}
