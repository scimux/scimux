package team

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"
)

// maxEditTextBytes bounds the text of one edit, the same limit as a comment.
const maxEditTextBytes = 16384

// EditEvent is a validated edit of one People comment. The author comes from
// the authenticated comments-log envelope and must equal the target's author.
// Mine is left false here; a caller that knows the viewer sets it.
type EditEvent struct {
	Version int    `json:"v"`
	Type    string `json:"t"`
	Seq     uint64 `json:"seq"`
	Key     string `json:"key"`
	Target  uint64 `json:"target"`
	Text    string `json:"text"`
	At      string `json:"at"`
	Author  string `json:"author"`
	Mine    bool   `json:"mine"`
}

type editBody struct {
	Version *int    `json:"v"`
	Type    *string `json:"t"`
	Target  *uint64 `json:"target"`
	Text    *string `json:"text"`
}

// ParseEditEvent validates one edit against its exact earlier target comment.
// Only the target's author may edit it. Blank text is valid only when the
// target still has files (D6); the files themselves are never changed here.
func ParseEditEvent(record, target MirrorRecord) (EditEvent, bool) {
	if target.Seq == 0 || !ValidPeopleCommentRecord(target) {
		return EditEvent{}, false
	}
	return parseEditAgainst(record, target.Seq, target.Author, peopleCommentHasFiles(target.Body))
}

// parseEditAgainst applies the edit rules to a target known only by its
// sequence, its author and whether it stores files. A read-only fold uses it
// without keeping the target's original body.
func parseEditAgainst(record MirrorRecord, targetSeq uint64, targetAuthor string, targetHasFiles bool) (EditEvent, bool) {
	if record.Seq == 0 || !validEventKey(record.Key, "e/") || record.Author == "" || targetSeq == 0 || targetSeq >= record.Seq || targetAuthor != record.Author || !utf8.Valid(record.Body) {
		return EditEvent{}, false
	}
	var body editBody
	dec := json.NewDecoder(bytes.NewReader(record.Body))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || body.Version == nil || *body.Version != 1 || body.Type == nil || *body.Type != "edit" || body.Target == nil || *body.Target != targetSeq || body.Text == nil {
		return EditEvent{}, false
	}
	var extra json.RawMessage
	if dec.Decode(&extra) != io.EOF {
		return EditEvent{}, false
	}
	text := *body.Text
	if len(text) > maxEditTextBytes || (strings.TrimSpace(text) == "" && !targetHasFiles) {
		return EditEvent{}, false
	}
	return EditEvent{Version: 1, Type: "edit", Seq: record.Seq, Key: record.Key, Target: targetSeq, Text: text, At: record.At, Author: record.Author}, true
}

// ReplayEdits returns the current text of each edited People comment: the
// valid edit with the latest sequence number. Earlier versions stay in the
// log and are not returned. The map is keyed by the target comment sequence.
func ReplayEdits(records []MirrorRecord) map[uint64]EditEvent {
	log := newPeopleLog()
	current := make(map[uint64]EditEvent)
	for _, record := range records {
		if kind, ok := log.step(record); !ok || kind != "edit" {
			continue
		}
		var body editBody
		if json.Unmarshal(record.Body, &body) != nil || body.Target == nil {
			continue
		}
		target, exists := log.target(*body.Target)
		if !exists {
			continue
		}
		if event, valid := ParseEditEvent(record, target); valid {
			current[event.Target] = event
		}
	}
	return current
}

// peopleCommentHasFiles reports whether a body that already passed
// ValidPeopleCommentRecord carries at least one stored file. Files live under
// people_attachments, the key scimux writes for file comments.
func peopleCommentHasFiles(raw []byte) bool {
	var body struct {
		Files []json.RawMessage `json:"people_attachments"`
	}
	_ = json.Unmarshal(raw, &body)
	return len(body.Files) > 0
}
