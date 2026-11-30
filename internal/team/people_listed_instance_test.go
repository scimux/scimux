package team

import (
	"errors"
	"os"
	"testing"
)

// countPeopleSyncs counts directory and file syncs on the People record path.
func countPeopleSyncs(t *testing.T) *int {
	t.Helper()
	original := peopleRecordIO
	t.Cleanup(func() { peopleRecordIO = original })
	count := new(int)
	sync := original.sync
	peopleRecordIO.sync = func(f *os.File) error {
		*count++
		return sync(f)
	}
	return count
}

func TestListedPeopleCopyInstanceSkipsDiskAfterFirstDurableRead(t *testing.T) {
	dir, id := t.TempDir(), sampleCopyID()
	syncs := countPeopleSyncs(t)
	first, err := ListedPeopleCopyInstance(dir, id)
	if err != nil || !validHex(first, 32) {
		t.Fatalf("first listing: %q %v", first, err)
	}
	if *syncs == 0 {
		t.Fatal("first listing did not establish durability")
	}
	if persisted, err := ReadPeopleCopyInstance(dir, id); err != nil || persisted != first {
		t.Fatalf("listed identity is not the persisted one: %v", err)
	}
	*syncs = 0
	for range 3 {
		again, err := ListedPeopleCopyInstance(dir, id)
		if err != nil || again != first {
			t.Fatalf("repeat listing: %q %v", again, err)
		}
	}
	if *syncs != 0 {
		t.Fatalf("repeat listings synced %d times", *syncs)
	}
}

func TestListedPeopleCopyInstanceRejectsInvalidCopy(t *testing.T) {
	if got, err := ListedPeopleCopyInstance(t.TempDir(), CopyID{}); err == nil || got != "" {
		t.Fatalf("invalid copy listed: %q %v", got, err)
	}
}

func TestListedPeopleCopyInstanceDoesNotRememberFailure(t *testing.T) {
	dir, id := t.TempDir(), sampleCopyID()
	original := peopleRecordIO
	t.Cleanup(func() { peopleRecordIO = original })
	boom := errors.New("synthetic sync failure")
	peopleRecordIO.sync = func(*os.File) error { return boom }
	if got, err := ListedPeopleCopyInstance(dir, id); err == nil || got != "" {
		t.Fatalf("failed sync listed: %q %v", got, err)
	}
	peopleRecordIO = original
	syncs := countPeopleSyncs(t)
	got, err := ListedPeopleCopyInstance(dir, id)
	if err != nil || !validHex(got, 32) {
		t.Fatalf("retry after failure: %q %v", got, err)
	}
	if *syncs == 0 {
		t.Fatal("retry after failure was served from memory")
	}
}

func TestListedPeopleCopyInstanceForgetsRemovedCopy(t *testing.T) {
	dir, id := t.TempDir(), sampleCopyID()
	first, err := ListedPeopleCopyInstance(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := RemoveCopy(dir, id); err != nil {
		t.Fatal(err)
	}
	next, err := ListedPeopleCopyInstance(dir, id)
	if err != nil || !validHex(next, 32) || next == first {
		t.Fatalf("recreated copy reused identity: first=%q next=%q %v", first, next, err)
	}
}

func TestListedPeopleCopyInstanceForgetsPartlyRemovedCopy(t *testing.T) {
	dir, id := t.TempDir(), sampleCopyID()
	first, err := ListedPeopleCopyInstance(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	original := copyOps
	t.Cleanup(func() { copyOps = original })
	boom := errors.New("synthetic removal failure")
	copyOps.removeAll = func(root *os.Root, name string) error {
		if err := root.RemoveAll(name); err != nil {
			t.Fatal(err)
		}
		return boom
	}
	if err := RemoveCopy(dir, id); !errors.Is(err, boom) {
		t.Fatalf("partial removal: %v", err)
	}
	copyOps = original
	next, err := ListedPeopleCopyInstance(dir, id)
	if err != nil || !validHex(next, 32) || next == first {
		t.Fatalf("partly removed copy kept stale identity: first=%q next=%q %v", first, next, err)
	}
}

func TestListedPeopleCopyInstanceDropsReadOverlappingRemoval(t *testing.T) {
	dir, id := t.TempDir(), sampleCopyID()
	original := listedEnsure
	t.Cleanup(func() { listedEnsure = original })
	var raced string
	listedEnsure = func(dataDir string, copyID CopyID) (string, error) {
		value, err := original(dataDir, copyID)
		raced = value
		if removeErr := RemoveCopy(dataDir, copyID); removeErr != nil {
			t.Fatal(removeErr)
		}
		return value, err
	}
	if got, err := ListedPeopleCopyInstance(dir, id); err != nil || got != raced {
		t.Fatalf("overlapping listing: %q %v", got, err)
	}
	listedEnsure = original
	next, err := ListedPeopleCopyInstance(dir, id)
	if err != nil || !validHex(next, 32) || next == raced {
		t.Fatalf("identity read before an overlapping removal was remembered: raced=%q next=%q %v", raced, next, err)
	}
}
