package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withTempSeam substitutes the temporary-file maker for one test.
func withTempSeam(t *testing.T, seam func(dir, pattern string) (*os.File, error)) {
	t.Helper()
	old := createOwnerTemp
	createOwnerTemp = seam
	t.Cleanup(func() { createOwnerTemp = old })
}

// leftoverTemps lists temporary files a failed write left beside the target.
func leftoverTemps(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".doc-") {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestOwnerFilePublishesOwnerOnlyContent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.json")
	if err := writeOwnerFileAtomic(path, ".doc-*.tmp", []byte(`{"v":1}`)); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != `{"v":1}` {
		t.Fatalf("published content = %q, %v; want the bytes written", got, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("published mode = %v, want owner-only 0600", info.Mode().Perm())
	}
	if left := leftoverTemps(t, dir); len(left) != 0 {
		t.Fatalf("a successful write left temporary files: %v", left)
	}
}

func TestOwnerFileReplacesExistingContent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.json")
	if err := writeOwnerFileAtomic(path, ".doc-*.tmp", []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := writeOwnerFileAtomic(path, ".doc-*.tmp", []byte("two")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "two" {
		t.Fatalf("content after replace = %q, want two", got)
	}
}

func TestOwnerFileRefusesAMissingDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "doc.json")
	if err := writeOwnerFileAtomic(path, ".doc-*.tmp", []byte("x")); err == nil {
		t.Fatal("write into a missing directory succeeded")
	}
}

// A target that is a non-empty directory cannot be replaced by the rename. The
// failure must leave the directory and no temporary file behind.
func TestOwnerFileRenameFailureLeavesTargetAndNoDebris(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "keep"), []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeOwnerFileAtomic(path, ".doc-*.tmp", []byte("x")); err == nil {
		t.Fatal("rename over a directory succeeded")
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Fatalf("target after failed rename = %v, %v; want the directory untouched", info, err)
	}
	if left := leftoverTemps(t, dir); len(left) != 0 {
		t.Fatalf("a failed rename left temporary files: %v", left)
	}
}

func TestOwnerFileChmodFailureLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.json")
	withTempSeam(t, func(d, pattern string) (*os.File, error) {
		f, err := os.CreateTemp(d, pattern)
		if err != nil {
			return nil, err
		}
		_ = f.Close() // a closed file cannot be made private
		return f, nil
	})
	if err := writeOwnerFileAtomic(path, ".doc-*.tmp", []byte("x")); err == nil {
		t.Fatal("chmod failure was not reported")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("target exists after a chmod failure: %v", err)
	}
	if left := leftoverTemps(t, dir); len(left) != 0 {
		t.Fatalf("a chmod failure left temporary files: %v", left)
	}
}

func TestOwnerFileWriteFailureLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.json")
	withTempSeam(t, func(d, pattern string) (*os.File, error) {
		f, err := os.CreateTemp(d, pattern)
		if err != nil {
			return nil, err
		}
		_ = f.Close()
		// Read-only: chmod still works on it, but a write must fail.
		return os.Open(f.Name())
	})
	if err := writeOwnerFileAtomic(path, ".doc-*.tmp", []byte("x")); err == nil {
		t.Fatal("write failure was not reported")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("target exists after a write failure: %v", err)
	}
	if left := leftoverTemps(t, dir); len(left) != 0 {
		t.Fatalf("a write failure left temporary files: %v", left)
	}
}

// A failing close (a filesystem fault at close) leaves no target and no temporary
// file: the write is not published.
func TestOwnerFileCloseFailureLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.json")
	old := closeOwnerTemp
	closeOwnerTemp = func(f *os.File) error {
		_ = f.Close()
		return errors.New("close failed")
	}
	t.Cleanup(func() { closeOwnerTemp = old })
	if err := writeOwnerFileAtomic(path, ".doc-*.tmp", []byte("x")); err == nil {
		t.Fatal("close failure was not reported")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("target exists after a close failure: %v", err)
	}
	if left := leftoverTemps(t, dir); len(left) != 0 {
		t.Fatalf("a close failure left temporary files: %v", left)
	}
}
