// Package findindex turns scimux's searchable sources into index items: chat
// titles, visible user and assistant turns, asset versions, current notes and
// saved bookmarks. Every address it emits is one that sessionlog.ReadTurnWindow
// and /api/preview resolve. It holds no matching, ranking or persistence yet.
package findindex

import (
	"github.com/scimux/scimux/internal/notestore"
)

// Kind names what an item is.
type Kind string

const (
	KindChat     Kind = "chat"
	KindMessage  Kind = "message"
	KindNote     Kind = "note"
	KindBookmark Kind = "bookmark"
	KindFile     Kind = "file"
)

// Availability says whether an asset version's bytes can be served.
type Availability string

const (
	AvailPresent  Availability = "present"
	AvailMissing  Availability = "missing"
	AvailArchived Availability = "archived"
)

// ChatRef names a chat. UID is the log's meta identity; it is "legacy:<ref>"
// for an archived header-less log, and empty for a live header-less log, which
// is identified by Node. Node is the live node id, empty once archived.
type ChatRef struct {
	Node     string
	UID      string
	Archived bool
}

// ChatSource is one log to project. The caller supplies the title, the
// creation stamp and the archived chat's header facts (agent, fork eligibility)
// from the same places /api/search takes them today.
type ChatSource struct {
	Path       string // session log file
	Node       string // live node id; "" when archived
	Title      string // node record title, or archived meta node name
	Created    string // creation stamp: the chat title's timestamp
	Archived   bool
	LegacyRef  string // archived file name, the identity of a header-less archived log
	AssetsRoot string // assets root for blob checks; live chats only
	Agent      string // archived chats: the agent named by the header
	Forkable   bool   // archived chats: whether the header's directory still exists
}

// Bookmark is the narrow projection of a ui.json bookmark the index reads. The
// client owns ui.json's shape; the reader takes only these fields. T is the
// bookmark's stored stamp and its identity together with the stored address.
type Bookmark struct {
	T        string `json:"t"`
	Text     string `json:"text"`
	Node     string `json:"node"`
	Lane     string `json:"lane"`
	TurnTime string `json:"turnTime"`
	Anchor   string `json:"anchor"`
	UID      string `json:"uid"`
	Segment  int    `json:"segment"`
	Record   int    `json:"record"`
}

// Input is everything one projection reads.
type Input struct {
	Chats     []ChatSource
	Notes     *notestore.Store // nil: no notes
	Bookmarks []Bookmark
}

// Address locates an item inside its source. Messages and files carry the log
// ordinals; notes carry the note and section ids; bookmarks carry the stored
// source uid and address.
type Address struct {
	Segment    int    `json:"segment"`
	Record     int    `json:"record"`
	NoteID     string `json:"note_id,omitempty"`
	SectionID  string `json:"section_id,omitempty"`
	SourceUID  string `json:"source_uid,omitempty"`
	SourceNode string `json:"source_node,omitempty"`
}

// FileInfo describes one asset version.
type FileInfo struct {
	AssetID      string       `json:"asset_id"`
	Version      string       `json:"version"` // SHA-256 of the bytes; "" when the record carries none
	Availability Availability `json:"availability"`
}

// Item is one searchable unit. Title, Heading, Body, Context are the separately
// searchable fields: a chat or note title, a section heading, message, section
// or bookmark text, and for a file its source-bubble context.
type Item struct {
	Kind      Kind
	ID        string
	Chat      ChatRef   // owning chat; zero when none
	Relations []ChatRef // notes: the chats their stored references name
	Time      string    // per-kind timestamp
	Role      string    // messages: user | assistant
	Title     string    // chat title, note title, or file name
	Heading   string    // note section title
	Body      string    // message text, section body, bookmark text
	Context   string    // file: visible text of the turn the asset belongs to
	Address   Address   // where the item lives
	File      *FileInfo // files only
	Archived  bool
}
