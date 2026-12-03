// Package findindex turns scimux's searchable sources into index items: chat
// titles, visible user and assistant turns, asset versions, current notes and
// saved bookmarks. Every address it emits is one that sessionlog.ReadTurnWindow
// and /api/preview resolve. It holds no matching, ranking or persistence yet.
package findindex

import (
	"github.com/scimux/scimux/internal/notestore"
	"github.com/scimux/scimux/internal/team"
)

// Kind names what an item is.
type Kind string

const (
	KindChat     Kind = "chat"
	KindMessage  Kind = "message"
	KindNote     Kind = "note"
	KindBookmark Kind = "bookmark"
	KindFile     Kind = "file"
	KindComment  Kind = "comment" // a People comment written by a seat (human)
)

// Availability says whether an asset version's bytes can be served.
type Availability string

const (
	AvailPresent Availability = "present"
	AvailMissing Availability = "missing"
)

// ChatRef names a chat. UID is the log's meta identity, and empty for a live
// header-less log, which is identified by Node.
type ChatRef struct {
	Node string
	UID  string
}

// ChatSource is one live log to project. The caller supplies the node's title and
// creation stamp. A deleted chat's log is never a source (U-5).
type ChatSource struct {
	Path       string // session log file
	Node       string // live node id
	Title      string // node record title
	Created    string // creation stamp: the chat title's timestamp
	AssetsRoot string // assets root for blob checks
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
	// People are the team copies this seat holds, read from PeopleDir under the
	// subscription list Subs. Find only reads them.
	People    []PeopleSource
	PeopleDir string
	Subs      []team.Subscription
	// PeopleFiles admits a comment's attachment manifest: the app's validated
	// view, never the raw body. A nil function admits no files.
	PeopleFiles func(rec team.MirrorRecord) (PeopleComment, bool)
}

// PeopleSource is one People copy: a shared chat, this seat's own share or a
// room. Access is the subscription's access ("owner" for this seat's own
// share). Title and Created are the chat's catalogue facts. Readable says
// whether the seat may read the copy's bytes now (a live subscription with
// read, write or owner access); it sets the availability of its files.
type PeopleSource struct {
	ID       team.CopyID
	Title    string
	Created  string
	Access   string
	Readable bool
}

// PeopleComment is the admitted view of one People comment: its content text
// without the attachment notice, and its files.
type PeopleComment struct {
	Text  string
	Files []PeopleFile
}

// PeopleFile is one admitted attachment of a People comment: its id within the
// comment, the SHA-256 of its bytes, size, visible name and MIME type.
type PeopleFile struct {
	ID     string
	SHA256 string
	Size   int64
	Name   string
	MIME   string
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
	Log        string `json:"log,omitempty"` // People rows: "mirror" or "comments"
	Seq        uint64 `json:"seq,omitempty"` // People rows: the copy record's sequence number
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
	Owner     *Address  // files: the turn that owns the file (F9); nil until resolved
	// People rows and chats only. Provenance: "" a person's words, "forwarded"
	// AI text the owner forwarded, "agent" agent output. Author is the writer's
	// installation id (comments); Agent the agent's name (agent output). People
	// is the chat's scope: "group", "shared" or "own".
	Provenance string
	Author     string
	Agent      string
	People     string
}
