package team

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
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
	if record.Seq == 0 || !validEventKey(record.Key, "e/") || record.Author == "" || target.Seq == 0 || target.Seq >= record.Seq || !ValidPeopleCommentRecord(target) || target.Author != record.Author || !utf8.Valid(record.Body) {
		return EditEvent{}, false
	}
	var body editBody
	dec := json.NewDecoder(bytes.NewReader(record.Body))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || body.Version == nil || *body.Version != 1 || body.Type == nil || *body.Type != "edit" || body.Target == nil || *body.Target != target.Seq || body.Text == nil || duplicateField(record.Body) {
		return EditEvent{}, false
	}
	var extra json.RawMessage
	if dec.Decode(&extra) != io.EOF || loneSurrogate(record.Body) {
		return EditEvent{}, false
	}
	text := *body.Text
	if len(text) > maxEditTextBytes || (strings.TrimSpace(text) == "" && !peopleCommentHasFiles(target.Body)) {
		return EditEvent{}, false
	}
	return EditEvent{Version: 1, Type: "edit", Seq: record.Seq, Key: record.Key, Target: target.Seq, Text: text, At: record.At, Author: record.Author}, true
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
// ValidPeopleCommentRecord carries at least one attachment.
func peopleCommentHasFiles(raw []byte) bool {
	var body peopleCommentBody
	_ = json.Unmarshal(raw, &body)
	return len(body.Attachments) > 0
}

// duplicateField reports whether a top-level JSON object repeats a field
// name. encoding/json keeps the last value without error, so the raw object
// is scanned. It runs only after the body has decoded as an object.
func duplicateField(raw []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	_, _ = dec.Token() // opening brace
	seen := make(map[string]bool)
	for dec.More() {
		token, _ := dec.Token()
		name, _ := token.(string)
		if seen[name] {
			return true
		}
		seen[name] = true
		var skip json.RawMessage
		_ = dec.Decode(&skip)
	}
	return false
}

// loneSurrogate reports whether a string escape in raw is an unpaired UTF-16
// surrogate. encoding/json replaces such escapes with U+FFFD, which would
// hide invalid text, so the escapes are checked in the raw body.
func loneSurrogate(raw []byte) bool {
	for i := 0; i+6 <= len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		if raw[i+1] == '\\' {
			i++
			continue
		}
		if raw[i+1] != 'u' {
			continue
		}
		unit := hex4(raw[i+2 : i+6])
		switch {
		case unit >= 0xdc00 && unit <= 0xdfff:
			return true
		case unit >= 0xd800 && unit <= 0xdbff:
			if len(raw) < i+12 || raw[i+6] != '\\' || raw[i+7] != 'u' {
				return true
			}
			if low := hex4(raw[i+8 : i+12]); low < 0xdc00 || low > 0xdfff {
				return true
			}
			i += 11
		}
	}
	return false
}

// hex4 decodes four hex digits. Callers pass only bytes of a body that
// already decoded as JSON, so every \u escape has four valid digits.
func hex4(digits []byte) uint16 {
	value, _ := strconv.ParseUint(string(digits), 16, 16)
	return uint16(value)
}
