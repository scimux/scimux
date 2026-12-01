package team

import (
	"path/filepath"
	"sync"
	"sync/atomic"
)

// listedEnsure is a seam for overlap tests.
var listedEnsure = EnsurePeopleCopyInstance

// listedCopyInstances remembers, per copy directory, an identity this process
// has already returned durably. Subscription polling reads it without the
// per-directory sync walk. Only RemoveCopy changes a copy's identity.
var listedCopyInstances sync.Map

// listedCopyRemovals counts copy removals. A listing that overlapped one
// does not remember the identity it read.
var listedCopyRemovals atomic.Uint64

// ListedPeopleCopyInstance returns the copy identity for subscription
// listings. The first call for a copy establishes and syncs it like
// EnsurePeopleCopyInstance. Later calls in this process use memory until
// RemoveCopy forgets it. Failures are not remembered. Paths that check an
// identity as a write precondition must keep reading the persisted record.
func ListedPeopleCopyInstance(dataDir string, id CopyID) (string, error) {
	path, err := copyPath(dataDir, id)
	if err != nil {
		return "", err
	}
	key := filepath.Dir(path)
	if v, ok := listedCopyInstances.Load(key); ok {
		return v.(string), nil
	}
	removals := listedCopyRemovals.Load()
	value, err := listedEnsure(dataDir, id)
	if err != nil {
		return "", err
	}
	// RemoveCopy forgets under this lock, so either it runs after this store
	// and deletes it, or it already ran and changed the removal count.
	unlock := lockCopy(key)
	if listedCopyRemovals.Load() == removals {
		listedCopyInstances.Store(key, value)
	}
	unlock()
	return value, nil
}

// forgetListedCopyInstance runs under the copy lock before removal starts,
// so a removal that fails partway cannot leave a stale identity behind.
func forgetListedCopyInstance(key string) {
	listedCopyRemovals.Add(1)
	listedCopyInstances.Delete(key)
}
