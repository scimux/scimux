package findindex

import (
	"fmt"
	"io"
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
	assets  map[string]sessionlog.AssetEvent
	waiting map[int]pending
}

// pending is an item whose final form waits for a later record: a file for its
// owner turn or a dedup backing, a bookmark for its owner turn. Owner is true
// while the owner rule still holds the item's key; Backing names the asset a
// dedup reference still waits for.
type pending struct {
	Owner   bool
	Backing string
	Asset   sessionlog.AssetEvent
	Item    Item
}

// Pass is the result of projecting one log from a frontier. Items holds each
// item ID at most once, in the order it was first emitted, with its state
// after this pass: a file or bookmark that gains its owner or its backing
// later is emitted again with the same ID.
type Pass struct {
	Items     []Item
	Next      Frontier
	BytesRead int64
	Missing   bool
	Rebuilt   bool
}

// Project returns every item the input describes. It reads; it never writes.
// Each log is read once, by ProjectFrom; a bookmark's owner is the chat whose
// first header UID it names, if its stored address resolves there.
func Project(in Input) ([]Item, error) {
	marks := bookmarkMarks(in.Bookmarks)
	var out []Item
	var chats []chat
	owners := map[string]ChatRef{}
	decided := map[string]bool{}
	for _, src := range in.Chats {
		pass, err := ProjectFrom(src, Frontier{}, marks)
		if err != nil {
			return nil, err
		}
		c := chat{src: src, ref: refOf(src, pass.Next.uid)}
		chats = append(chats, c)
		out = append(out, chatItem(c))
		// The first chat with a UID decides the bookmarks that name it.
		first := pass.Next.uid != "" && !decided[pass.Next.uid]
		if first {
			decided[pass.Next.uid] = true
		}
		for _, it := range pass.Items {
			if it.Kind == KindBookmark {
				if first {
					owners[it.ID] = it.Chat
				}
				continue
			}
			out = append(out, it)
		}
	}
	if in.Notes != nil {
		notes, err := noteItems(in.Notes)
		if err != nil {
			return nil, err
		}
		out = append(out, notes...)
	}
	out = append(out, bookmarkItems(in.Bookmarks, chats, owners)...)
	return out, nil
}

// ProjectFrom projects the log at src from a frontier: the items of the records
// after it, and the frontier to resume from. marks are the bookmarks that may
// own a record of this log; each is owned here only when its UID is this log's
// identity. A missing log yields no items and the frontier unchanged. A read
// error is returned, and the frontier must then be discarded.
func ProjectFrom(src ChatSource, from Frontier, marks []Bookmark) (Pass, error) {
	f, err := os.Open(src.Path)
	if err != nil {
		return Pass{Next: from}, nil
	}
	defer f.Close()
	fr := from
	if fr.assets == nil {
		fr.assets = map[string]sessionlog.AssetEvent{}
	}
	if fr.waiting == nil {
		fr.waiting = map[int]pending{}
	}
	p := &projector{src: src, fr: &fr, marks: marksAt(marks)}
	cr := &countingReader{r: io.NewSectionReader(f, fr.offset, math.MaxInt64-fr.offset)}
	consumed, err := sessionlog.ReadEventsFrom(cr, fr.offset, func(ev sessionlog.Event, _ int64) bool {
		p.record(ev)
		return true
	})
	if err != nil {
		return Pass{}, err
	}
	fr.offset = consumed
	return Pass{Items: dedupeLast(p.out), Next: fr, BytesRead: cr.n}, nil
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
			fr.assets[ev.Asset.ID] = *ev.Asset
			p.backingArrived(ev.Asset.ID)
			k := fr.newKey()
			eff := effectiveAsset(*ev.Asset, fr.assets)
			entry := pending{
				Owner: true, Backing: backingWait(*ev.Asset, fr.assets), Asset: *ev.Asset,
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
func effectiveAsset(a sessionlog.AssetEvent, assets map[string]sessionlog.AssetEvent) sessionlog.AssetEvent {
	if a.BackingID == "" || a.Storage != "" {
		return a
	}
	if b, ok := assets[a.BackingID]; ok {
		return b
	}
	return a
}

// backingWait is the backing asset a dedup reference still waits for, or "".
func backingWait(a sessionlog.AssetEvent, assets map[string]sessionlog.AssetEvent) string {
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
func availability(src ChatSource, eff sessionlog.AssetEvent) Availability {
	switch {
	case src.Archived:
		return AvailArchived
	case eff.Storage == "inline" && eff.Bytes != "":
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
func noteItems(s *notestore.Store) ([]Item, error) {
	notes, err := s.List()
	if err != nil {
		return nil, err
	}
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
	return out, nil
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
