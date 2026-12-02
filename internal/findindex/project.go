package findindex

import (
	"fmt"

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

// Project returns every item the input describes. It reads; it never writes.
// Log records are read through sessionlog.ReadEvents, so an item's (segment,
// record) address is the ordinal ScanLog and ReadTurnWindow assign.
func Project(in Input) ([]Item, error) {
	chats := make([]chat, 0, len(in.Chats))
	for _, src := range in.Chats {
		chats = append(chats, chat{src: src, ref: chatRef(src)})
	}
	var out []Item
	for _, c := range chats {
		out = append(out, chatItems(c)...)
	}
	if in.Notes != nil {
		notes, err := noteItems(in.Notes)
		if err != nil {
			return nil, err
		}
		out = append(out, notes...)
	}
	out = append(out, bookmarkItems(in.Bookmarks, chats)...)
	return out, nil
}

// chatRef names a log by its header UID. An archived log without a usable
// header is identified by its archive file name, as /api/search does today.
func chatRef(src ChatSource) ChatRef {
	ref := ChatRef{Node: src.Node, Archived: src.Archived}
	if id := sessionlog.ReadLogIdentity(src.Path); id.Status == sessionlog.IdentityOK {
		ref.UID = id.UID
	} else if src.Archived {
		ref.UID = "legacy:" + src.LegacyRef
	}
	return ref
}

// chatItems returns the chat's title item and every visible turn and asset of
// its log, in log order.
func chatItems(c chat) []Item {
	out := []Item{{
		Kind: KindChat, ID: "chat|" + c.ref.Key(), Chat: c.ref,
		Time: c.src.Created, Title: c.src.Title, Archived: c.src.Archived,
	}}
	// ReadAssets is the product's first-record-wins asset index; a backing
	// reference resolves through it, and a repeated id is never rendered.
	assets := sessionlog.ReadAssets(c.src.Path)
	seen := map[string]bool{}
	seg := 0
	for rec, ev := range sessionlog.ReadEvents(c.src.Path) {
		switch role, text := sessionlog.Searchable(ev); {
		case role == "user" || role == "assistant":
			out = append(out, Item{
				Kind: KindMessage, ID: fmt.Sprintf("message|%s|%d|%d", c.ref.Key(), seg, rec),
				Chat: c.ref, Time: ev.Time, Role: role, Body: text,
				Address: Address{Segment: seg, Record: rec}, Archived: c.src.Archived,
			})
		case ev.T == "asset" && ev.Asset != nil && ev.Asset.ID != "" && !seen[ev.Asset.ID]:
			seen[ev.Asset.ID] = true
			out = append(out, fileItem(c, seg, rec, ev, assets))
		}
		if ev.T == "source" {
			seg++
		}
	}
	return out
}

// fileItem is one asset version. Its source context is the visible text of
// the turn the asset belongs to, resolved by the same rule ReadTurnWindow uses.
func fileItem(c chat, seg, rec int, ev sessionlog.Event, assets map[string]sessionlog.AssetEvent) Item {
	eff := effectiveAsset(*ev.Asset, assets)
	ctx := ""
	if win, anchor, _, _, ok := sessionlog.ReadTurnWindow(c.src.Path, seg, rec, 0, 0); ok {
		ctx = win[anchor].Text
	}
	return Item{
		Kind: KindFile, ID: fmt.Sprintf("file|%s|%d|%d", c.ref.Key(), seg, rec),
		Chat: c.ref, Time: ev.Time, Title: ev.Asset.Name, Context: ctx,
		Address: Address{Segment: seg, Record: rec}, Archived: c.src.Archived,
		File: &FileInfo{
			AssetID:      ev.Asset.ID,
			Version:      eff.SHA256,
			Availability: availability(c, eff),
		},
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

// availability says whether an asset version's bytes can be served: archived
// chats never serve them, inline bytes are present when recorded, and a blob
// is present when it resolves to a regular file in the node's own directory.
func availability(c chat, eff sessionlog.AssetEvent) Availability {
	switch {
	case c.src.Archived:
		return AvailArchived
	case eff.Storage == "inline" && eff.Bytes != "":
		return AvailPresent
	case eff.Storage == "blob" && c.src.AssetsRoot != "":
		if _, err := asset.ResolveBlobPath(c.src.AssetsRoot, c.ref.Node, eff.BlobPath); err == nil {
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

// bookmarkItems returns one item per bookmark with a stamp. A bookmark owns the
// chat its stored address resolves in; a legacy one with no stored address owns
// the live chat named by its node. A bookmark whose source is gone keeps its
// stored text and has no owner.
func bookmarkItems(bms []Bookmark, chats []chat) []Item {
	var out []Item
	seen := map[string]bool{}
	for _, bm := range bms {
		if bm.T == "" {
			continue
		}
		id := fmt.Sprintf("bookmark|%s|%s|%d|%d", bm.T, bm.UID, bm.Segment, bm.Record)
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, Item{
			Kind: KindBookmark, ID: id, Chat: bookmarkOwner(bm, chats),
			Time: bm.T, Body: bm.Text,
			Address: Address{Segment: bm.Segment, Record: bm.Record, SourceUID: bm.UID, SourceNode: bm.Node},
		})
	}
	return out
}

// bookmarkOwner returns the chat a bookmark's stored address resolves to, or
// the live chat named by its node for a legacy bookmark, or the zero ref.
func bookmarkOwner(bm Bookmark, chats []chat) ChatRef {
	if bm.UID != "" {
		for _, c := range chats {
			if c.ref.UID == bm.UID {
				if _, _, _, _, ok := sessionlog.ReadTurnWindow(c.src.Path, bm.Segment, bm.Record, 0, 0); ok {
					return c.ref
				}
				return ChatRef{}
			}
		}
		return ChatRef{}
	}
	if bm.Node != "" {
		for _, c := range chats {
			if c.src.Node == bm.Node {
				return c.ref
			}
		}
	}
	return ChatRef{}
}

// Frontier is the resume point of one log's projection. (G3 red stub: only
// the offset exists yet.)
type Frontier struct {
	Offset int64
}

// Pass is the result of projecting one log from a frontier. (G3 red stub.)
type Pass struct {
	Items     []Item   // items to upsert by ID, in log order
	Next      Frontier // resume point for the next append
	BytesRead int64    // bytes read from the log by this pass
}

// ProjectFrom projects one log from a frontier. (G3 red stub.)
func ProjectFrom(src ChatSource, from Frontier, marks []Bookmark) (Pass, error) {
	return Pass{}, nil
}
