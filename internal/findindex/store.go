package findindex

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/scimux/scimux/internal/privatefs"
	"github.com/scimux/scimux/internal/sessionlog"
	"github.com/scimux/scimux/internal/storagebudget"
)

// The persisted snapshot (G4b-2, plan D4) is derived and disposable. It lives
// only in <data>/index/find-v1/, which older binaries never read. It holds each
// log's identity, frontier and items, and the IDs of the bookmarks the log owns,
// never bookmark text. Notes and bookmarks are read again at every start, and a
// log with a bookmark still waiting for its owner turn is left out, so that text
// never reaches the disk.
const (
	snapFormat = 1
	snapSchema = 3 // 2: items carry the owning turn's address (F9); 3: People copies persist their projection
	snapName   = "snapshot.json.gz"
	// FlushEvery bounds how often a dirty index is written (plan D2, G4b2-3): a
	// write costs about 1.3 s CPU, so an active chat is saved every 5 min. The
	// start-up catch-up covers the gap; removals still flush at once.
	FlushEvery = 5 * time.Minute
)

// errNotPrivate refuses a snapshot file that is not an owner-only regular file.
var errNotPrivate = errors.New("findindex: snapshot is not a private regular file")

// renameSnapshot publishes a written snapshot; tests replace it to simulate a
// crash before the rename.
var renameSnapshot = os.Rename

// snapFault makes one named step of a snapshot read or write fail, as a full disk
// or an I/O error would. Tests set it; production never does.
var snapFault = func(string) error { return nil }

// snapStep runs one named step of a snapshot read or write unless a fault is set
// for it.
func snapStep(name string, step func() error) error {
	if err := snapFault(name); err != nil {
		return err
	}
	return step()
}

// snapDir is the versioned directory of the persisted index.
func snapDir(dataDir string) string { return filepath.Join(dataDir, "index", "find-v1") }

// snapFile is the one snapshot file in dataDir.
func snapFile(dataDir string) string { return filepath.Join(snapDir(dataDir), snapName) }

// snapDoc is the snapshot document.
type snapDoc struct {
	Format int          `json:"format"`
	Schema int          `json:"schema"`
	Marked []string     `json:"marked,omitempty"`
	Logs   []snapLog    `json:"logs"`
	People []snapPeople `json:"people,omitempty"`
}

// snapLog is one log's state.
type snapLog struct {
	Src   ChatSource         `json:"src"`
	Fr    snapFrontier       `json:"frontier"`
	Items []Item             `json:"items"`
	Owned map[string]ChatRef `json:"owned,omitempty"`
}

// snapFrontier is a Frontier with exported fields.
type snapFrontier struct {
	Offset  int64                `json:"offset"`
	Record  int                  `json:"record"`
	Segment int                  `json:"segment"`
	UID     string               `json:"uid"`
	NextKey int                  `json:"next_key"`
	Rule    sessionlog.RuleState `json:"rule"`
	Assets  map[string]assetMeta `json:"assets,omitempty"`
	Waiting map[int]pending      `json:"waiting,omitempty"`
	Head    uint64               `json:"head"`
	Tail    uint64               `json:"tail"`
}

func (fr Frontier) snap() snapFrontier {
	return snapFrontier{Offset: fr.offset, Record: fr.record, Segment: fr.segment, UID: fr.uid,
		NextKey: fr.nextKey, Rule: fr.rule.State(), Assets: fr.assets, Waiting: fr.waiting, Head: fr.head, Tail: fr.tail}
}

func (s snapFrontier) frontier() Frontier {
	return Frontier{offset: s.Offset, record: s.Record, segment: s.Segment, uid: s.UID, nextKey: s.NextKey,
		rule: sessionlog.RuleFrom(s.Rule), assets: s.Assets, waiting: s.Waiting, head: s.Head, tail: s.Tail}
}

// snapshotable reports whether the log can be persisted: a bookmark still waiting
// for its owner turn would carry its text, so such a log is built again instead.
func (st *logState) snapshotable() bool {
	for _, p := range st.fr.waiting {
		if p.Item.Kind == KindBookmark {
			return false
		}
	}
	return true
}

// snap returns the log's persisted state; owned bookmarks keep only their owner.
func (st *logState) snap() snapLog {
	d := snapLog{Src: st.src, Fr: st.fr.snap(), Items: st.items}
	if len(st.owned) > 0 {
		d.Owned = make(map[string]ChatRef, len(st.owned))
		for id, it := range st.owned {
			d.Owned[id] = it.Chat
		}
	}
	return d
}

// state rebuilds the log state a snapshot holds; the items are applied again, so
// the chunks and the chat item come out as a projection leaves them.
func (d snapLog) state() *logState {
	st := newLogState(d.Src, d.Fr.frontier())
	items := d.Items
	for id, ref := range d.Owned {
		items = append(items, Item{Kind: KindBookmark, ID: id, Chat: ref})
	}
	st.apply(items, true)
	st.chat = st.chatItem()
	return st
}

// encodeSnapshot is the snapshot file's bytes: a gzip stream over the JSON
// document. The bookmark IDs are sorted, so equal states give equal bytes.
func encodeSnapshot(states []*logState, people []*peopleState, marked map[string]bool) []byte {
	doc := snapDoc{Format: snapFormat, Schema: snapSchema}
	for id := range marked {
		doc.Marked = append(doc.Marked, id)
	}
	sort.Strings(doc.Marked)
	for _, st := range states {
		if st.snapshotable() {
			doc.Logs = append(doc.Logs, st.snap())
		}
	}
	for _, st := range people {
		doc.People = append(doc.People, st.snap())
	}
	raw, _ := json.Marshal(doc) // every field is plain data: Marshal cannot fail
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed) // a valid level cannot fail
	_, _ = zw.Write(raw)                               // a write to a bytes.Buffer cannot fail
	_ = zw.Close()
	return buf.Bytes()
}

// decodeSnapshot reads a snapshot's bytes. A torn, corrupt or foreign stream, or
// another format or schema, is an error, and the caller rebuilds from the logs.
func decodeSnapshot(raw []byte) (map[string]*logState, []snapPeople, map[string]bool, error) {
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, nil, err
	}
	body, err := io.ReadAll(zr)
	if err != nil {
		return nil, nil, nil, err
	}
	var doc snapDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, nil, nil, err
	}
	if doc.Format != snapFormat || doc.Schema != snapSchema {
		return nil, nil, nil, fmt.Errorf("findindex: snapshot format %d schema %d is not this build's", doc.Format, doc.Schema)
	}
	logs := make(map[string]*logState, len(doc.Logs))
	for _, d := range doc.Logs {
		logs[d.Src.Path] = d.state()
	}
	marked := make(map[string]bool, len(doc.Marked))
	for _, id := range doc.Marked {
		marked[id] = true
	}
	return logs, doc.People, marked, nil
}

// readSnapshot loads the snapshot of dataDir. A missing file is no snapshot. A
// file that is not an owner-only regular file is refused, never repaired.
func readSnapshot(dataDir string) (map[string]*logState, []snapPeople, map[string]bool, error) {
	path := snapFile(dataDir)
	fi, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil, nil, nil
	case err != nil:
		return nil, nil, nil, err
	case !fi.Mode().IsRegular() || fi.Mode().Perm()&0o077 != 0:
		return nil, nil, nil, errNotPrivate
	}
	var raw []byte
	err = snapStep("read", func() (err error) { raw, err = os.ReadFile(path); return err })
	if err != nil {
		return nil, nil, nil, err
	}
	return decodeSnapshot(raw)
}

// writeSnapshot publishes raw as dataDir's snapshot. The write is reserved under
// the free-space reserve (index bytes are derived, so no history budget counts
// them), made in a private temporary file, synced, renamed over the old snapshot
// and its directory synced. Leftover temporaries from a crash are removed first.
func writeSnapshot(dataDir string, raw []byte) error {
	dir := snapDir(dataDir)
	if err := privatefs.EnsureDir(dir, 0o700); err != nil {
		return err
	}
	release, err := storagebudget.ReserveFreeSerializedAfter(dataDir, int64(len(raw)), nil)
	if err != nil {
		return err
	}
	defer release()
	stale, _ := filepath.Glob(filepath.Join(dir, "snapshot-*.tmp"))
	for _, s := range stale {
		_ = os.Remove(s)
	}
	var tmp *os.File
	err = snapStep("create", func() (err error) { tmp, err = os.CreateTemp(dir, "snapshot-*.tmp"); return err })
	if err != nil {
		return err
	}
	err = snapStep("write", func() error { _, err := tmp.Write(raw); return err })
	if err == nil {
		err = snapStep("sync", tmp.Sync)
	}
	if cerr := snapStep("close", tmp.Close); err == nil {
		err = cerr
	}
	if err == nil {
		err = snapStep("rename", func() error { return renameSnapshot(tmp.Name(), snapFile(dataDir)) })
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return snapStep("dirsync", func() error { return sessionlog.SyncParentDir(snapFile(dataDir)) })
}

// Persisted reports the last load or write failure: nil while the snapshot is
// current or none has been tried.
func (r *Runner) Persisted() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

// restore starts the maintainer from the snapshot, if one can be used. The
// first sweep verifies every restored log against its file before anything is
// published (strict), so no snapshot is served past canonical storage.
func (r *Runner) restore() {
	if r.src.DataDir == "" {
		return
	}
	logs, people, marked, err := readSnapshot(r.src.DataDir)
	r.status = err
	if logs != nil {
		r.m.logs, r.m.marked, r.strict = logs, marked, true
		r.m.restored = make(map[string]snapPeople, len(people))
		for _, d := range people {
			r.m.restored[peopleRef(d.Src.ID).Key()] = d
		}
	}
}

// snapshotJob is one snapshot to write, captured under the runner's lock: the
// states and bookmark identities as of the capture, and whether a removal made
// the write urgent.
type snapshotJob struct {
	seq    uint64
	states []*logState
	people []*peopleState
	marked map[string]bool
	purge  bool
}

// capture decides under the lock whether a snapshot is due: at once after a pass
// that removed text, at shutdown, or else at most every FlushEvery while dirty.
func (r *Runner) capture(now time.Time, rep Report, shutdown bool) *snapshotJob {
	// A pass that changed no log leaves the persisted state as it was, so the
	// first publish after a restart does not rewrite an unchanged snapshot.
	r.dirty = r.dirty || len(rep.Changed) > 0 || rep.Purged || rep.PeopleChanged
	if !r.dirty || r.src.DataDir == "" || !(shutdown || rep.Purged || now.Sub(r.flushed) >= FlushEvery) {
		return nil
	}
	r.seq++
	r.dirty, r.flushed = false, now
	return &snapshotJob{seq: r.seq, states: r.m.states, people: r.m.peopleSt, marked: r.m.marked, purge: rep.Purged}
}

// flush writes a captured snapshot outside the lock. A failed write keeps the
// runner serving from memory and is reported; a failed write of a removal pass
// also removes the previous snapshot, so deleted text cannot outlive the pass.
// A snapshot older than one already written is dropped.
func (r *Runner) flush(j *snapshotJob) {
	if j == nil {
		return
	}
	r.wmu.Lock()
	defer r.wmu.Unlock()
	if j.seq < r.written {
		return
	}
	err := writeSnapshot(r.src.DataDir, encodeSnapshot(j.states, j.people, j.marked))
	if err != nil && j.purge {
		_ = os.Remove(snapFile(r.src.DataDir))
	}
	r.mu.Lock()
	r.status = err
	r.dirty = r.dirty || err != nil
	r.mu.Unlock()
	if err == nil {
		r.written = j.seq
	}
}
