package team

import "encoding/json"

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
// replays People edits against the comments they change. It keeps, for each
// valid comment, only its author and whether it stores files: the original
// text is never kept, so an old text cannot outlive its replacement.
type CopyFold struct {
	targets map[uint64]foldTarget
}

type foldTarget struct {
	author   string
	hasFiles bool
}

// NewCopyFold returns an empty fold.
func NewCopyFold() *CopyFold { return &CopyFold{targets: make(map[uint64]foldTarget)} }

// Feed classifies one record of the named log ("mirror" or "comments"). ok is
// false for a record that is not searchable: structure, reactions, an invalid
// or superseded edit, or a record of an unknown log.
func (f *CopyFold) Feed(log string, rec MirrorRecord) (CopyEntry, bool) {
	switch log {
	case MirrorLog:
		return mirrorEntry(rec)
	case CommentsLog:
		return f.commentEntry(rec)
	}
	return CopyEntry{}, false
}

// mirrorBody is the part of a mirror turn the index reads.
type mirrorBody struct {
	V     *int    `json:"v"`
	T     *string `json:"t"`
	Text  *string `json:"text"`
	Agent string  `json:"agent"`
	Prov  bool    `json:"prov"`
}

// mirrorEntry classifies a mirror turn the way the browser projection does:
// start and source are structure, an omitted turn has no text, and only
// version 1 user and assistant turns are searchable.
func mirrorEntry(rec MirrorRecord) (CopyEntry, bool) {
	var body mirrorBody
	if json.Unmarshal(rec.Body, &body) != nil || body.V == nil || *body.V != 1 || body.T == nil || body.Text == nil || *body.Text == "" {
		return CopyEntry{}, false
	}
	entry := CopyEntry{Seq: rec.Seq, At: rec.At, Text: *body.Text}
	switch *body.T {
	case "user":
		entry.Kind = CopyUser
		if body.Prov {
			entry.Kind = CopyForwarded
		}
	case "assistant":
		entry.Kind, entry.Agent = CopyAssistant, body.Agent
	default:
		return CopyEntry{}, false
	}
	return entry, true
}

// commentEntry classifies one People comment or edit. A valid comment becomes
// a target for later edits; a valid edit names the target it changes.
func (f *CopyFold) commentEntry(rec MirrorRecord) (CopyEntry, bool) {
	var kind struct {
		Type *string `json:"t"`
	}
	if rec.Seq == 0 || rec.Author == "" || json.Unmarshal(rec.Body, &kind) != nil || kind.Type == nil {
		return CopyEntry{}, false
	}
	switch *kind.Type {
	case "comment":
		if !ValidPeopleCommentRecord(rec) {
			return CopyEntry{}, false
		}
		var body peopleCommentBody
		_ = json.Unmarshal(rec.Body, &body) // ValidPeopleCommentRecord decoded it
		f.targets[rec.Seq] = foldTarget{author: rec.Author, hasFiles: peopleCommentHasFiles(rec.Body)}
		return CopyEntry{Kind: CopyComment, Seq: rec.Seq, At: rec.At, Author: rec.Author, Text: *body.Text}, true
	case "edit":
		var body editBody
		if json.Unmarshal(rec.Body, &body) != nil || body.Target == nil {
			return CopyEntry{}, false
		}
		target, ok := f.targets[*body.Target]
		if !ok {
			return CopyEntry{}, false
		}
		event, ok := parseEditAgainst(rec, *body.Target, target.author, target.hasFiles)
		if !ok {
			return CopyEntry{}, false
		}
		return CopyEntry{Kind: CopyEdit, Seq: rec.Seq, At: rec.At, Author: rec.Author, Text: event.Text, Target: event.Target}, true
	}
	return CopyEntry{}, false
}

// Clone returns an independent copy of the fold, for a pass that may be discarded.
func (f *CopyFold) Clone() *CopyFold {
	c := &CopyFold{targets: make(map[uint64]foldTarget, len(f.targets))}
	for seq, target := range f.targets {
		c.targets[seq] = target
	}
	return c
}
