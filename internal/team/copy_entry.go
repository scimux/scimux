package team

// Searchable record kinds of a copy log.
const (
	CopyUser      = "user"      // mirror: the sharer's typed prompt
	CopyForwarded = "forwarded" // mirror: AI text the sharer forwarded (prov)
	CopyAssistant = "assistant" // mirror: agent output
	CopyComment   = "comment"   // comments: a seat's own words
	CopyEdit      = "edit"      // comments: the current text of an earlier comment
)

// CopyEntry is one searchable record of a copy log, in sequence order.
type CopyEntry struct {
	Kind   string
	Seq    uint64
	At     string
	Author string // comments and edits: the writer's installation id
	Text   string // the visible text; an edit carries the text it sets
	Agent  string // assistant entries only
	Target uint64 // edit entries only: the comment whose text changes
}

// CopyFold classifies the records of one copy's logs in sequence order and
// replays People edits against the comments they change.
type CopyFold struct{}

// NewCopyFold returns an empty fold.
func NewCopyFold() *CopyFold { return &CopyFold{} }

// Feed classifies one record of the named log ("mirror" or "comments"). ok is
// false for a record that is not searchable.
func (f *CopyFold) Feed(log string, rec MirrorRecord) (CopyEntry, bool) {
	return CopyEntry{}, false
}
