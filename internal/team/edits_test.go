package team

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

// editVector is one case of testdata/people-edit-vectors.json, which the
// browser suite reads too. A body that is a JSON string is raw body text;
// a body object may carry "text" as {"fill","bytes"}, a repeated string of
// exactly that many bytes. Expected text uses the same forms. A vector with
// "go_only" set depends on Go decoder semantics (raw body bytes, last
// duplicate wins, lone surrogates decoded to U+FFFD) and the browser skips it.
type editVector struct {
	Name   string `json:"name"`
	Record struct {
		Seq    uint64          `json:"seq"`
		Key    string          `json:"key"`
		Author string          `json:"author"`
		At     string          `json:"at"`
		Body   json.RawMessage `json:"body"`
	} `json:"record"`
	Target *struct {
		Seq    uint64          `json:"seq"`
		Author string          `json:"author"`
		Body   json.RawMessage `json:"body"`
	} `json:"target"`
	Valid bool            `json:"valid"`
	Text  json.RawMessage `json:"text"`
}

func TestEditVectorsMatchSharedFixture(t *testing.T) {
	raw, err := os.ReadFile("testdata/people-edit-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []editVector
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors) < 40 {
		t.Fatalf("shared vector file has %d cases, want the full matrix", len(vectors))
	}
	seen := make(map[string]bool, len(vectors))
	for _, vector := range vectors {
		if seen[vector.Name] {
			t.Fatalf("duplicate vector name %q", vector.Name)
		}
		seen[vector.Name] = true
		t.Run(vector.Name, func(t *testing.T) {
			record := MirrorRecord{Seq: vector.Record.Seq, Key: vector.Record.Key, Author: vector.Record.Author, At: vector.Record.At, Body: vectorBody(t, vector.Record.Body)}
			var target MirrorRecord
			if vector.Target != nil {
				target = MirrorRecord{Seq: vector.Target.Seq, Author: vector.Target.Author, Body: vectorBody(t, vector.Target.Body)}
			}
			got, ok := ParseEditEvent(record, target)
			if ok != vector.Valid {
				t.Fatalf("ParseEditEvent() valid = %v, want %v (got %+v)", ok, vector.Valid, got)
			}
			if !ok {
				return
			}
			want := EditEvent{Version: 1, Type: "edit", Seq: record.Seq, Key: record.Key, Target: target.Seq, Text: vectorString(t, vector.Text), At: record.At, Author: record.Author}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("ParseEditEvent() = %#v, want %#v", got, want)
			}
		})
	}
}

func vectorString(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var fill struct {
		Fill  string `json:"fill"`
		Bytes int    `json:"bytes"`
	}
	if err := json.Unmarshal(raw, &fill); err != nil || fill.Fill == "" || fill.Bytes%len(fill.Fill) != 0 {
		t.Fatalf("invalid text vector %s", raw)
	}
	return strings.Repeat(fill.Fill, fill.Bytes/len(fill.Fill))
}

func vectorBody(t *testing.T, raw json.RawMessage) json.RawMessage {
	t.Helper()
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return json.RawMessage(text)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("invalid vector body %s: %v", raw, err)
	}
	if fill, ok := fields["text"]; ok && strings.HasPrefix(string(fill), "{") {
		expanded, err := json.Marshal(vectorString(t, fill))
		if err != nil {
			t.Fatal(err)
		}
		fields["text"] = expanded
	}
	body, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestEditParserRejectsRawEncodingAndExactByteBounds(t *testing.T) {
	target := comment(1, "Ada", `{"v":1,"t":"comment","text":"draft v1","anchor":0}`)
	// encoding/json silently replaces raw invalid UTF-8 with U+FFFD, so the
	// raw body bytes must be checked before decoding.
	invalidRaw := MirrorRecord{Seq: 3, Key: "e/aaaaaaaaaaaaaaaa", Author: "Ada", Body: []byte("{\"v\":1,\"t\":\"edit\",\"target\":1,\"text\":\"bad \xff\"}")}
	if _, ok := ParseEditEvent(invalidRaw, target); ok {
		t.Fatal("accepted raw invalid UTF-8 in the edit body")
	}
	// Bounds count bytes, not characters: 8192 two-byte runes are exactly 16384 bytes.
	exact := strings.Repeat("é", 8192)
	if got, ok := ParseEditEvent(edit(3, "Ada", 1, exact), target); !ok || len(got.Text) != 16384 {
		t.Fatalf("exact 16384-byte multibyte text: ok=%v len=%d", ok, len(got.Text))
	}
	if _, ok := ParseEditEvent(edit(3, "Ada", 1, exact+"é"), target); ok {
		t.Fatal("accepted 16386-byte multibyte text")
	}
}

func TestValidEventKeyServesReactionsAndEdits(t *testing.T) {
	for _, test := range []struct {
		key, prefix string
		want        bool
	}{
		{"r/0123456789abcdef", "r/", true},
		{"e/0123456789abcdef", "e/", true},
		{"e/0123456789abcdef", "r/", false},
		{"r/0123456789abcdef", "e/", false},
		{"e/0123456789abcdeG", "e/", false},
		{"e/0123456789abcdef0", "e/", false},
		{"", "e/", false},
	} {
		if got := validEventKey(test.key, test.prefix); got != test.want {
			t.Errorf("validEventKey(%q, %q) = %v, want %v", test.key, test.prefix, got, test.want)
		}
	}
	if !validEventKey(reaction(2, "Ben", 1, "heart", true).Key, "r/") {
		t.Fatal("reaction record key rejected by the shared key check")
	}
	if !validEventKey(edit(2, "Ada", 1, "x").Key, "e/") {
		t.Fatal("edit record key rejected by the shared key check")
	}
}

func TestReplayEditsLatestValidWins(t *testing.T) {
	records := []MirrorRecord{
		comment(1, "Ada", `{"v":1,"t":"comment","text":"draft v1","anchor":0}`),
		edit(2, "Ada", 1, "draft v2"),
		edit(3, "Ada", 1, "draft v3"),
	}
	got := ReplayEdits(records)
	want := map[uint64]EditEvent{1: {Version: 1, Type: "edit", Seq: 3, Key: "e/0000000000000003", Target: 1, Text: "draft v3", At: "tick-03", Author: "Ada"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ReplayEdits() = %#v, want %#v", got, want)
	}
	if len(ReplayEdits(nil)) != 0 {
		t.Fatal("ReplayEdits(nil) should be empty")
	}
}

func TestReplayEditsIgnoresOutOfOrderDuplicatesAndInvalidTargets(t *testing.T) {
	records := []MirrorRecord{
		comment(1, "Ada", `{"v":1,"t":"comment","text":"draft v1","anchor":0}`),
		comment(2, "Ben", `{"v":1,"t":"comment","text":"ben text","anchor":0}`),
		edit(4, "Ada", 1, "v4"),
		edit(3, "Ada", 1, "out of order"), // sequence goes backwards
		edit(4, "Ada", 1, "duplicate"),    // same sequence again
		edit(5, "Ada", 2, "not Ada's"),    // Ada cannot edit Ben's comment
		edit(6, "Ada", 9, "no target"),    // target never appeared
		comment(8, "Ada", `{"v":1,"t":"comment","text":"later","anchor":0}`),
		edit(9, "Ada", 8, "v9"),
		edit(11, "Ada", 12, "before its target"),
		comment(12, "Ada", `{"v":1,"t":"comment","text":"target","anchor":0}`),
		edit(13, "Ada", 12, "v13"),
		edit(14, "Ben", 12, "wrong author after a valid edit"),
		reaction(15, "Ben", 1, "heart", true),
		edit(16, "Ada", 15, "a reaction is not a target"),
		comment(17, "Ada", `{"v":1,"t":"comment","text":"","anchor":0}`),
		edit(18, "Ada", 17, "target is not a valid comment"),
		edit(19, "Ada", 19, "self target"),
		{Seq: 20, Key: "e/0000000000000014", Author: "Ada", Body: json.RawMessage(`{"v":1,"t":"edit","text":"no target field"}`)},
		{Seq: 21, Key: "e/0000000000000015", Author: "Ada", Body: json.RawMessage(`{"v":1,"t":"edit","target":"1","text":"string target"}`)},
	}
	got := ReplayEdits(records)
	texts := make(map[uint64]string, len(got))
	for target, event := range got {
		texts[target] = fmt.Sprintf("%d:%s", event.Seq, event.Text)
	}
	want := map[uint64]string{1: "4:v4", 8: "9:v9", 12: "13:v13"}
	if !reflect.DeepEqual(texts, want) {
		t.Fatalf("ReplayEdits() current texts = %#v, want %#v", texts, want)
	}
}

func TestReplayReactionsIgnoresEditsAndCountsEditedTargets(t *testing.T) {
	records := []MirrorRecord{
		comment(1, "Ada", `{"v":1,"t":"comment","text":"draft v1","anchor":0}`),
		edit(2, "Ada", 1, "draft v2"),
		reaction(3, "Ben", 1, "heart", true),
		edit(4, "Ada", 1, "draft v3"),
		reaction(5, "Chen", 1, "heart", true),
	}
	got := ReplayReactions(records, "Ben")
	want := []ReactionCount{{Target: 1, Emoji: "heart", Glyph: "❤️", Count: 2, Mine: true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ReplayReactions() = %#v, want %#v", got, want)
	}
	if got := ReplayReactions(records[:2], "Ben"); len(got) != 0 {
		t.Fatalf("edit records alone produced reactions: %#v", got)
	}
}

// edit builds a well-formed edit record for tests; the key is the sequence
// number as 16 hex digits.
func edit(seq uint64, author string, target uint64, text string) MirrorRecord {
	body, _ := json.Marshal(map[string]any{"v": 1, "t": "edit", "target": target, "text": text})
	return MirrorRecord{Seq: seq, Key: fmt.Sprintf("e/%016x", seq), Author: author, At: fmt.Sprintf("tick-%02d", seq), Body: body}
}

// A stored file comment carries its files under people_attachments and its
// text is the attachment notice when the caption is empty. D6 allows the
// caption to be cleared on such a comment, so the blank edit is valid.
func TestParseEditEventBlankEditAllowedForStoredFileComment(t *testing.T) {
	target := MirrorRecord{Seq: 1, Key: "c/aaaaaaaaaaaaaaaa", Author: "Ada", Body: []byte(`{"v":1,"t":"comment","text":"[Attachments unavailable in this version of scimux.]","anchor":0,"people_attachments_version":1,"people_attachments":[{"id":"aaaaaaaaaaaaaaaa"}]}`)}
	record := MirrorRecord{Seq: 2, Key: "e/aaaaaaaaaaaaaaaa", Author: "Ada", Body: []byte(`{"v":1,"t":"edit","target":1,"text":""}`)}
	if event, ok := ParseEditEvent(record, target); !ok || event.Text != "" {
		t.Fatalf("blank edit of a stored file comment = %+v, %t", event, ok)
	}
}
