package findindex

import (
	"github.com/scimux/scimux/internal/findquery"
)

// Index is one immutable snapshot of projected items, built once by Build and
// read by Search. Nothing mutates it after Build returns.
type Index struct{}

// Build indexes items. The slice order is the tie-break of nothing: ranking
// ties fall back to the stable item ID.
func Build(items []Item) *Index {
	return &Index{}
}

// Options shapes one answer. Origin is the frozen chat of the Find visit when
// HasOrigin is set. Limit bounds the rows of the flat list, or of the Other
// chats section; Limit <= 0 returns every row. Full also fills Result.All with
// every match in rank order, without excerpts (the parity witness reads it).
// Before and After bound an excerpt's context in runes.
type Options struct {
	Origin    ChatRef
	HasOrigin bool
	Limit     int
	Full      bool
	Before    int
	After     int
}

// Status is the state of one answer. Zero matches with StatusOK is a valid
// answer, distinct from every chat-scope status.
type Status string

// Answer statuses.
const (
	StatusOK            Status = "ok"
	StatusEmpty         Status = "empty"
	StatusNoCurrentChat Status = "no_current_chat"
	StatusUnknownChat   Status = "unknown_chat"
	StatusAmbiguousChat Status = "ambiguous_chat"
)

// Section names of the grouped view.
const (
	SectionThisChat   = "this_chat"
	SectionOtherChats = "other_chats"
)

// Evidence fields: which searchable field the row matched.
const (
	FieldTitle    = "title"
	FieldFilename = "filename"
	FieldText     = "text"
	FieldSource   = "source"
)

// Excerpt is the raw text around a match: before, the match as written, after.
type Excerpt struct {
	Before, Match, After string
}

// Row is one ranked hit.
type Row struct {
	Kind       Kind
	ID         string
	Chat       ChatRef
	Time       string
	Title      string
	Field      string
	Excerpt    Excerpt
	Address    Address
	File       *FileInfo
	Archived   bool
	Bookmarked bool
	Tier       int
}

// Section is one group of the grouped view.
type Section struct {
	Name  string
	Rows  []Row
	Total int
}

// Candidate is one chat a title scope could mean.
type Candidate struct {
	Key      string
	Title    string
	Time     string
	Archived bool
}

// Result is one answer. Total counts every match after filters and the
// bookmark merge; Rows (flat) or Sections (grouped) hold the page.
type Result struct {
	Status     Status
	Candidates []Candidate
	Total      int
	Sections   []Section
	Rows       []Row
	All        []Row
}

// Search answers q against the snapshot. It is a stub until the green commit.
func (ix *Index) Search(q findquery.Query, opt Options) Result {
	return Result{}
}
