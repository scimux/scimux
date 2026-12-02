package findindex

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"math"
	"os"
	"sort"

	"github.com/scimux/scimux/internal/asset"
	"github.com/scimux/scimux/internal/notestore"
	"github.com/scimux/scimux/internal/sessionlog"
)

// Key is the chat's identity inside item identities: the UID when there is
// one, otherwise "node:<id>" for a live header-less log.
func (c ChatRef) Key() string {
	if c.UID != "" {
		return c.UID
	}
	return "node:" + c.Node
}

// chat pairs a source with the identity its log proves.
type chat struct {
	src ChatSource
	ref ChatRef
}

// Frontier is the resume point of one log's projection: the bytes consumed, the
// ordinals the next record gets, the identity so far, the owner rule's state,
// the asset records seen (for dedup backings) and the items still waiting for
// an owner turn or a backing record. A pass takes ownership of the frontier it
// is given; keep only the Next it returns.
type Frontier struct {
	offset  int64
	record  int
	segment int
	uid     string
	nextKey int
	rule    sessionlog.OwnerRule
	assets  map[string]assetMeta
	waiting map[int]pending
	head    uint64 // fingerprint of the first fpWindow bytes of the prefix
	tail    uint64 // fingerprint of the last fpWindow bytes before offset
}

// assetMeta is what a file version needs from an asset record: its digest,
// storage, blob path, backing and whether inline bytes exist. The bytes
// themselves never reach the frontier (G3-10).
type assetMeta struct {
	SHA256, Storage, BlobPath, BackingID string
	HasBytes                             bool
}

// metaOf keeps the fields of a record a version reads, never its payload.
func metaOf(a sessionlog.AssetEvent) assetMeta {
	return assetMeta{SHA256: a.SHA256, Storage: a.Storage, BlobPath: a.BlobPath,
		BackingID: a.BackingID, HasBytes: a.Bytes != ""}
}

// clone copies the frontier's maps, so a pass that fails leaves the frontier it
// started from untouched.
func (fr Frontier) clone() Frontier {
	c := fr
	c.assets = make(map[string]assetMeta, len(fr.assets))
	for k, v := range fr.assets {
		c.assets[k] = v
	}
	c.waiting = make(map[int]pending, len(fr.waiting))
	for k, v := range fr.waiting {
		c.waiting[k] = v
	}
	return c
}

// pending is an item whose final form waits for a later record: a file for its
// owner turn or a dedup backing, a bookmark for its owner turn. Owner is true
// while the owner rule still holds the item's key; Backing names the asset a
// dedup reference still waits for.
type pending struct {
	Owner   bool
	Backing string
	Asset   assetMeta
	Item    Item
}

// Pass is the result of projecting one log from a frontier. Items holds each
// item ID at most once, in the order it was first emitted, with its state
// after this pass: a file or bookmark that gains its owner or its backing
// later is emitted again with the same ID. Rebuilt says the pass ignored the
// frontier it was given (the prefix or the identity changed) and started the
// log again. Missing says the log does not exist. BytesRead counts the log
// bytes the pass consumed; VerifyBytes counts the prefix fingerprint reads.
type Pass struct {
	Items       []Item
	Next        Frontier
	BytesRead   int64
	VerifyBytes int64
	Missing     bool
	Rebuilt     bool
}

// openLog opens a session log for a projection pass. Tests replace it to make a
// read fail as an access loss.
var openLog = os.Open

// fpWindow is how many bytes at each end of the indexed prefix the fingerprint
// covers.
const fpWindow = 4096

// errRestart says the frontier no longer describes this log: the caller starts
// the log again from zero.
var errRestart = errors.New("findindex: frontier no longer matches the log")

// Project returns every item the input describes. It reads; it never writes.
// Each log is read once, by ProjectFrom; a bookmark's owner is the chat whose
// first header UID it names, if its stored address resolves there. A missing
// log keeps its chat item (the catalogue still lists the chat) and has no
// messages, files or owned bookmarks.
func Project(in Input) ([]Item, error) {
	marks := bookmarkMarks(in.Bookmarks)
	var states []*logState
	for _, src := range in.Chats {
		pass, err := ProjectFrom(src, Frontier{}, marks)
		if err != nil {
			return nil, err
		}
		st := newLogState(src, pass.Next)
		st.apply(pass.Items, true)
		states = append(states, st)
	}
	return assemble(states, in)
}

// ProjectFrom projects the log at src from a frontier: the items of the records
// after it, and the frontier to resume from. marks are the bookmarks that may
// own a record of this log; each is owned here only when its UID is this log's
// identity. A log that has not grown since the frontier is not read. A resumed
// log is checked against its frontier first: a shorter log, a changed prefix or
// a changed identity starts the log again from zero (Pass.Rebuilt). A missing
// log yields no items and Pass.Missing. A read error is returned; the caller
// keeps the frontier it started from.
func ProjectFrom(src ChatSource, from Frontier, marks []Bookmark) (Pass, error) {
	f, err := openLog(src.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return Pass{Next: from, Missing: true}, nil
	}
	if err != nil {
		return Pass{Next: from}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Pass{Next: from}, err
	}
	if from.offset > 0 && st.Size() == from.offset {
		return Pass{Next: from}, nil
	}
	pass, err := passFrom(f, f, src, from, marks)
	if errors.Is(err, errRestart) {
		pass, err = passFrom(f, f, src, Frontier{}, marks)
		pass.Rebuilt = true
	}
	return pass, err
}

// passFrom is one pass from a frontier, or errRestart when the frontier no
// longer describes the log. ra reads the fingerprint windows; it is f itself
// outside tests.
func passFrom(f *os.File, ra io.ReaderAt, src ChatSource, from Frontier, marks []Bookmark) (Pass, error) {
	var verify int64
	if from.offset > 0 {
		st, err := f.Stat()
		if err != nil {
			return Pass{}, err
		}
		if st.Size() < from.offset {
			return Pass{}, errRestart
		}
		head, tail, n, err := fingerprint(ra, from.offset)
		verify = n
		if err != nil {
			return Pass{VerifyBytes: verify}, err
		}
		if head != from.head || tail != from.tail {
			return Pass{VerifyBytes: verify}, errRestart
		}
	}
	fr := from.clone()
	p := &projector{src: src, fr: &fr, marks: marksAt(marks)}
	cr := &countingReader{r: io.NewSectionReader(f, fr.offset, math.MaxInt64-fr.offset)}
	consumed, err := sessionlog.ReadEventsFrom(cr, fr.offset, func(ev sessionlog.Event, _ int64) bool {
		p.record(ev)
		return true
	})
	if err != nil {
		return Pass{BytesRead: cr.n, VerifyBytes: verify}, err
	}
	if from.offset > 0 && fr.uid != from.uid {
		return Pass{VerifyBytes: verify}, errRestart
	}
	fr.offset = consumed
	fr.head, fr.tail, _, err = fingerprint(ra, consumed)
	if err != nil {
		return Pass{VerifyBytes: verify}, err
	}
	return Pass{Items: dedupeLast(p.out), Next: fr, BytesRead: cr.n, VerifyBytes: verify}, nil
}

// fingerprint hashes the first and the last fpWindow bytes before off. It also
// returns how many bytes it read.
func fingerprint(f io.ReaderAt, off int64) (head, tail uint64, n int64, err error) {
	hash := func(from, to int64) (uint64, error) {
		h := fnv.New64a()
		_, err := io.Copy(h, io.NewSectionReader(f, from, to-from))
		return h.Sum64(), err
	}
	first := min(off, fpWindow)
	last := max(0, off-fpWindow)
	if head, err = hash(0, first); err != nil {
		return 0, 0, 0, err
	}
	if tail, err = hash(last, off); err != nil {
		return 0, 0, 0, err
	}
	return head, tail, first + (off - last), nil
}

// projector carries one pass: the frontier being advanced, the log's source and
// its bookmark targets, and the items emitted so far.
type projector struct {
	src   ChatSource
	fr    *Frontier
	marks map[[2]int][]Bookmark
	out   []Item
}

// record advances the pass past one parsed record. Its ordinal is the record
// and segment the frontier holds, exactly as ReadEvents and ReadTurnWindow
// count them.
func (p *projector) record(ev sessionlog.Event) {
	fr := p.fr
	seg, rec := fr.segment, fr.record
	fr.uid = sessionlog.NoteHeaderUID(fr.uid, ev)
	ref := refOf(p.src, fr.uid)

	var targets []int
	if ev.T == "asset" && ev.Asset != nil && ev.Asset.ID != "" {
		if _, seen := fr.assets[ev.Asset.ID]; !seen {
			meta := metaOf(*ev.Asset)
			fr.assets[ev.Asset.ID] = meta
			p.backingArrived(ev.Asset.ID)
			k := fr.newKey()
			eff := effectiveAsset(meta, fr.assets)
			entry := pending{
				Owner: true, Backing: backingWait(meta, fr.assets), Asset: meta,
				Item: Item{
					Kind: KindFile, ID: fmt.Sprintf("file|%s|%d|%d", ref.Key(), seg, rec),
					Chat: ref, Time: ev.Time, Title: ev.Asset.Name,
					Address: Address{Segment: seg, Record: rec}, Archived: p.src.Archived,
					File: &FileInfo{AssetID: ev.Asset.ID, Version: eff.SHA256, Availability: availability(p.src, eff)},
				},
			}
			fr.waiting[k] = entry
			p.out = append(p.out, entry.Item)
			targets = append(targets, k)
		}
	}
	for _, m := range p.marks[[2]int{seg, rec}] {
		if m.UID == fr.uid {
			k := fr.newKey()
			fr.waiting[k] = pending{Owner: true, Item: bookmarkItem(m, ChatRef{})}
			targets = append(targets, k)
		}
	}

	resolved, dropped := fr.rule.Step(ev, targets)
	for _, r := range resolved {
		e := fr.waiting[r.Key]
		e.Owner = false
		if e.Item.Kind == KindBookmark {
			e.Item.Chat = ref
		} else {
			e.Item.Context = r.Owner.Text
		}
		fr.waiting[r.Key] = e
		p.out = append(p.out, e.Item)
	}
	for _, k := range dropped {
		e := fr.waiting[k]
		e.Owner = false
		fr.waiting[k] = e
	}
	for k, e := range fr.waiting {
		if !e.Owner && e.Backing == "" {
			delete(fr.waiting, k)
		}
	}

	if role, text := sessionlog.Searchable(ev); role == "user" || role == "assistant" {
		p.out = append(p.out, Item{
			Kind: KindMessage, ID: fmt.Sprintf("message|%s|%d|%d", ref.Key(), seg, rec),
			Chat: ref, Time: ev.Time, Role: role, Body: text,
			Address: Address{Segment: seg, Record: rec}, Archived: p.src.Archived,
		})
	}
	if ev.T == "source" {
		fr.segment++
	}
	fr.record++
}

// backingArrived completes the dedup references that were waiting for asset
// id: their availability and version now come from its record. They are
// emitted again under the same IDs.
func (p *projector) backingArrived(id string) {
	var keys []int
	for k, e := range p.fr.waiting {
		if e.Backing == id {
			keys = append(keys, k)
		}
	}
	sort.Ints(keys)
	for _, k := range keys {
		e := p.fr.waiting[k]
		e.Backing = ""
		eff := effectiveAsset(e.Asset, p.fr.assets)
		e.Item.File = &FileInfo{AssetID: e.Item.File.AssetID, Version: eff.SHA256, Availability: availability(p.src, eff)}
		p.fr.waiting[k] = e
		p.out = append(p.out, e.Item)
	}
}

// newKey returns a rule key no pending item holds.
func (fr *Frontier) newKey() int {
	fr.nextKey++
	return fr.nextKey
}

// countingReader counts the bytes a pass reads from its log.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// marksAt indexes the bookmarks that can own a record, by segment and record.
func marksAt(marks []Bookmark) map[[2]int][]Bookmark {
	out := map[[2]int][]Bookmark{}
	for _, m := range bookmarkMarks(marks) {
		k := [2]int{m.Segment, m.Record}
		out[k] = append(out[k], m)
	}
	return out
}

// bookmarkMarks returns the bookmarks a log pass may own, in input order. Only
// a bookmark with a UID and a stamp can own a record of a log; a legacy one is
// owned by its node in Project.
func bookmarkMarks(bms []Bookmark) []Bookmark {
	var out []Bookmark
	for _, bm := range bms {
		if bm.UID != "" && bm.T != "" {
			out = append(out, bm)
		}
	}
	return out
}

// dedupeLast keeps each ID once, at its first position, with its last state.
func dedupeLast(items []Item) []Item {
	first := map[string]int{}
	var out []Item
	for _, it := range items {
		if i, ok := first[it.ID]; ok {
			out[i] = it
			continue
		}
		first[it.ID] = len(out)
		out = append(out, it)
	}
	return out
}

// refOf names a chat from its log's first header UID. An archived log without a
// header is identified by its archive file name, as /api/search does today.
func refOf(src ChatSource, uid string) ChatRef {
	ref := ChatRef{Node: src.Node, Archived: src.Archived, UID: uid}
	if uid == "" && src.Archived {
		ref.UID = "legacy:" + src.LegacyRef
	}
	return ref
}

// chatItem is the chat's title item.
func chatItem(c chat) Item {
	return Item{
		Kind: KindChat, ID: "chat|" + c.ref.Key(), Chat: c.ref,
		Time: c.src.Created, Title: c.src.Title, Archived: c.src.Archived,
	}
}

// effectiveAsset is the record whose bytes a version names: its own, or for a
// dedup reference with no bytes of its own, the backing record's.
func effectiveAsset(a assetMeta, assets map[string]assetMeta) assetMeta {
	if a.BackingID == "" || a.Storage != "" {
		return a
	}
	if b, ok := assets[a.BackingID]; ok {
		return b
	}
	return a
}

// backingWait is the backing asset a dedup reference still waits for, or "".
func backingWait(a assetMeta, assets map[string]assetMeta) string {
	if a.BackingID != "" && a.Storage == "" {
		if _, ok := assets[a.BackingID]; !ok {
			return a.BackingID
		}
	}
	return ""
}

// availability says whether an asset version's bytes can be served: archived
// chats never serve them, inline bytes are present when recorded, and a blob
// is present when it resolves to a regular file in the node's own directory.
func availability(src ChatSource, eff assetMeta) Availability {
	switch {
	case src.Archived:
		return AvailArchived
	case eff.Storage == "inline" && eff.HasBytes:
		return AvailPresent
	case eff.Storage == "blob" && src.AssetsRoot != "":
		if _, err := asset.ResolveBlobPath(src.AssetsRoot, src.Node, eff.BlobPath); err == nil {
			return AvailPresent
		}
	}
	return AvailMissing
}

// noteItems returns one item per current note section, or one item for a note
// without sections. Archived notes are not listed by the store.
func noteItems(notes []notestore.Note) []Item {
	var out []Item
	for _, n := range notes {
		if len(n.Sections) == 0 {
			out = append(out, Item{
				Kind: KindNote, ID: "note|" + n.ID + "|", Time: n.Edited, Title: n.Title,
				Address: Address{NoteID: n.ID},
			})
			continue
		}
		for _, sec := range n.Sections {
			var rel []ChatRef
			for _, r := range sec.References {
				ref := ChatRef{Node: r.Source.Node, UID: r.Source.UID}
				if ref != (ChatRef{}) && !containsRef(rel, ref) {
					rel = append(rel, ref)
				}
			}
			out = append(out, Item{
				Kind: KindNote, ID: "note|" + n.ID + "|" + sec.ID, Time: n.Edited,
				Title: n.Title, Heading: sec.Title, Body: sec.Body, Relations: rel,
				Address: Address{NoteID: n.ID, SectionID: sec.ID},
			})
		}
	}
	return out
}

func containsRef(refs []ChatRef, ref ChatRef) bool {
	for _, r := range refs {
		if r == ref {
			return true
		}
	}
	return false
}

// bookmarkID is the identity of a bookmark: its stamp, stored source and address.
func bookmarkID(bm Bookmark) string {
	return fmt.Sprintf("bookmark|%s|%s|%d|%d", bm.T, bm.UID, bm.Segment, bm.Record)
}

// bookmarkItem is one bookmark with its owner.
func bookmarkItem(bm Bookmark, owner ChatRef) Item {
	return Item{
		Kind: KindBookmark, ID: bookmarkID(bm), Chat: owner,
		Time: bm.T, Body: bm.Text,
		Address: Address{Segment: bm.Segment, Record: bm.Record, SourceUID: bm.UID, SourceNode: bm.Node},
	}
}

// bookmarkItems returns one item per bookmark with a stamp. A bookmark with a
// stored UID takes the owner its log's pass resolved, or none when its source is
// gone. A legacy bookmark with no stored address owns the live chat named by its
// node. Duplicates are merged, the first wins.
func bookmarkItems(bms []Bookmark, chats []chat, owners map[string]ChatRef) []Item {
	var out []Item
	seen := map[string]bool{}
	for _, bm := range bms {
		if bm.T == "" {
			continue
		}
		id := bookmarkID(bm)
		if seen[id] {
			continue
		}
		seen[id] = true
		owner := owners[id]
		if bm.UID == "" && bm.Node != "" {
			owner = nodeOwner(bm.Node, chats)
		}
		out = append(out, bookmarkItem(bm, owner))
	}
	return out
}

// nodeOwner is the chat of the live node, or the zero ref.
func nodeOwner(node string, chats []chat) ChatRef {
	for _, c := range chats {
		if c.src.Node == node {
			return c.ref
		}
	}
	return ChatRef{}
}

// logState is one log's projection: its identity and frontier, the chat item,
// the items the log emitted (upserted by ID, first position kept) and the
// bookmarks it owned. States are copied before they change, so a failed update
// leaves the state it started from.
type logState struct {
	src   ChatSource
	fr    Frontier
	chat  Item
	items []Item
	pos   map[string]int
	owned map[string]Item
	segs  []*Index // one per chunk, the first with the chat item; nil = stale
	cuts  []int    // the first item of each chunk; cuts[0] is 0
	open  int      // the text weight of the last chunk
}

// Chunks close at chunkItems items or at chunkWeight of text, whichever comes
// first; an item weighs its text plus itemOverhead. An append rebuilds only the
// segment of the last chunk, so neither a log's size nor a few large turns set
// the cost of an update.
const (
	chunkItems   = 256
	chunkWeight  = 32 << 10
	itemOverhead = 64
)

// newLogState starts a log's state at fr.
func newLogState(src ChatSource, fr Frontier) *logState {
	return &logState{src: src, fr: fr, pos: map[string]int{}, owned: map[string]Item{}, cuts: []int{0}}
}

// clone copies a state's slices and maps.
func (st *logState) clone() *logState {
	c := &logState{src: st.src, fr: st.fr, chat: st.chat, segs: append([]*Index(nil), st.segs...),
		items: append([]Item(nil), st.items...), pos: make(map[string]int, len(st.pos)),
		owned: make(map[string]Item, len(st.owned)), cuts: append([]int(nil), st.cuts...), open: st.open}
	for k, v := range st.pos {
		c.pos[k] = v
	}
	for k, v := range st.owned {
		c.owned[k] = v
	}
	return c
}

// apply folds a pass's items into the state. Bookmarks are kept apart; a
// replacing pass starts the state again. Each item that changes stales the
// segment of its chunk.
func (st *logState) apply(items []Item, replace bool) {
	if replace {
		st.items, st.pos, st.owned, st.segs, st.cuts, st.open = nil, map[string]int{}, map[string]Item{}, nil, []int{0}, 0
	}
	for _, it := range items {
		if it.Kind == KindBookmark {
			st.owned[it.ID] = it
			continue
		}
		if i, ok := st.pos[it.ID]; ok {
			st.items[i] = it
			st.stale(i)
			continue
		}
		st.pos[it.ID] = len(st.items)
		st.items = append(st.items, it)
		st.place(it)
		st.stale(len(st.items) - 1)
	}
}

// place closes the last chunk when it is full and counts the new item into the
// chunk that now ends the state.
func (st *logState) place(it Item) {
	n := len(st.items) - 1
	if n-st.cuts[len(st.cuts)-1] >= chunkItems || st.open >= chunkWeight {
		st.cuts = append(st.cuts, n)
		st.open = 0
	}
	st.open += len(it.Title) + len(it.Heading) + len(it.Body) + len(it.Context) + itemOverhead
}

// stale marks the segment that holds item i for rebuilding.
func (st *logState) stale(i int) {
	k := sort.Search(len(st.cuts), func(k int) bool { return st.cuts[k] > i }) - 1
	for len(st.segs) <= k {
		st.segs = append(st.segs, nil)
	}
	st.segs[k] = nil
}

// segments returns the state's segments, building the stale ones. The first
// segment carries the chat item.
func (st *logState) segments() []*Index {
	n := len(st.cuts)
	for len(st.segs) < n {
		st.segs = append(st.segs, nil)
	}
	for k := 0; k < n; k++ {
		if st.segs[k] != nil {
			continue
		}
		hi := len(st.items)
		if k+1 < n {
			hi = st.cuts[k+1]
		}
		var items []Item
		if k == 0 {
			items = append(items, st.chatItem())
		}
		st.segs[k] = Build(append(items, st.items[st.cuts[k]:hi]...))
	}
	return st.segs[:n]
}

// ref is the chat the state names: its identity as far as the log proves it.
func (st *logState) ref() ChatRef { return refOf(st.src, st.fr.uid) }

// chatRef pairs the state with its chat reference.
func (st *logState) chatRef() chat { return chat{src: st.src, ref: st.ref()} }

// assemble is the whole answer's items: each log's chat item and its items,
// then the notes and the bookmarks, which take their owner from the first
// chat whose identity holds the bookmark's UID.
func assemble(states []*logState, in Input) ([]Item, error) {
	var out []Item
	for _, st := range states {
		out = append(out, st.chatItem())
		out = append(out, st.items...)
	}
	notes, err := storeNotes(in.Notes)
	if err != nil {
		return nil, err
	}
	return append(out, centralItems(states, in.Bookmarks, notes)...), nil
}

// storeNotes lists a store's notes for a one-shot projection; nil means no notes.
func storeNotes(s *notestore.Store) ([]notestore.Note, error) {
	if s == nil {
		return nil, nil
	}
	return s.List()
}

// chatItem is the state's chat title item.
func (st *logState) chatItem() Item { return chatItem(st.chatRef()) }

// centralItems are the notes and bookmarks of the answer: every bookmark, owned
// by the chat its first-identity log resolved it in.
func centralItems(states []*logState, bms []Bookmark, notes []notestore.Note) []Item {
	out := noteItems(notes)
	chats := make([]chat, len(states))
	owners := map[string]ChatRef{}
	decided := map[string]bool{}
	for i, st := range states {
		chats[i] = st.chatRef()
		uid := st.fr.uid
		if uid == "" || decided[uid] {
			continue
		}
		decided[uid] = true
		for id, it := range st.owned {
			owners[id] = it.Chat
		}
	}
	return append(out, bookmarkItems(bms, chats, owners)...)
}
