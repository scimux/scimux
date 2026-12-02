package findindex

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scimux/scimux/internal/sessionlog"
)

// Fixtures are synthetic: people Ada, Ben and Chen, chats such as "poller
// timeout", fixed fill ids, UTC stamps and /work/demo paths.

const (
	uidA = "aaaaaaaaaaaaaaaa"
	uidB = "bbbbbbbbbbbbbbbb"
	at0  = "2026-11-01T08:00:00Z"
	at1  = "2026-11-01T08:05:00Z"
	at2  = "2026-11-01T08:10:00Z"
	at3  = "2026-11-01T08:15:00Z"
)

func metaEv(node, uid string) sessionlog.Event {
	return sessionlog.Event{T: "meta", Time: at0, Meta: &sessionlog.MetaEvent{
		Node: node, UID: uid, Agent: "claude", Dir: "/work/demo/" + node, Created: at0,
	}}
}

func seamEv() sessionlog.Event {
	return sessionlog.Event{T: "source", Time: at0, Source: &sessionlog.SourceEvent{
		Path: "/work/demo/poller-timeout/session.jsonl", SessionID: "00000001",
	}}
}

func turnEv(role, at, text string) sessionlog.Event {
	return sessionlog.Event{T: role, Time: at, Text: text}
}

// writeLog writes evs with the production writer into a fresh file.
func writeLog(t *testing.T, evs ...sessionlog.Event) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "log.jsonl")
	appendLog(t, path, evs...)
	return path
}

func appendLog(t *testing.T, path string, evs ...sessionlog.Event) {
	t.Helper()
	w := &sessionlog.Writer{Path: path}
	for _, ev := range evs {
		if err := w.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
}

// appendRaw appends bytes verbatim: malformed or torn lines the writer never
// produces.
func appendRaw(t *testing.T, path, raw string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(raw); err != nil {
		t.Fatal(err)
	}
}

// oracle is the address rule the product uses: the turn ReadTurnWindow
// resolves for (segment, record), or ok=false.
func oracle(t *testing.T, path string, seg, rec int) (string, bool) {
	t.Helper()
	win, anchor, _, _, ok := sessionlog.ReadTurnWindow(path, seg, rec, 0, 0)
	if !ok {
		return "", false
	}
	return win[anchor].Text, true
}

// ofKind keeps the items of one kind, in projection order.
func ofKind(items []Item, k Kind) []Item {
	var out []Item
	for _, it := range items {
		if it.Kind == k {
			out = append(out, it)
		}
	}
	return out
}

func mustProject(t *testing.T, in Input) []Item {
	t.Helper()
	items, err := Project(in)
	if err != nil {
		t.Fatalf("Project: %v", err)
	}
	return items
}

func TestChatKeyNamesTheChatByItsUIDOrNode(t *testing.T) {
	cases := map[string]struct {
		ref  ChatRef
		want string
	}{
		"uid wins":          {ChatRef{Node: "poller-timeout", UID: uidA}, uidA},
		"archived uid":      {ChatRef{UID: uidB, Archived: true}, uidB},
		"legacy identity":   {ChatRef{UID: "legacy:legacy-001.jsonl", Archived: true}, "legacy:legacy-001.jsonl"},
		"live header-less":  {ChatRef{Node: "poller-timeout"}, "node:poller-timeout"},
		"zero is node-less": {ChatRef{}, "node:"},
	}
	for name, c := range cases {
		if got := c.ref.Key(); got != c.want {
			t.Errorf("%s: Key() = %q, want %q", name, got, c.want)
		}
	}
}

func TestMessagesAddressTheTurnsTheyAreAcrossSeams(t *testing.T) {
	path := writeLog(t,
		metaEv("poller-timeout", uidA),
		seamEv(),
		turnEv("user", at1, "Ada: poller timeout first"),
		turnEv("assistant", at2, "Agent: checking the poller"),
		seamEv(), // /clear page turn: same log, new segment
		turnEv("user", at3, "Ben: second chat turn"),
		turnEv("assistant", at3, "Agent: done"),
	)
	src := ChatSource{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0}
	msgs := ofKind(mustProject(t, Input{Chats: []ChatSource{src}}), KindMessage)

	// Records: meta 0 (seg 0), source 1 (seg 0), user 2 and assistant 3 (seg 1),
	// source 4 (seg 1), user 5 and assistant 6 (seg 2).
	want := []struct {
		seg, rec int
		role     string
		text     string
		at       string
	}{
		{1, 2, "user", "Ada: poller timeout first", at1},
		{1, 3, "assistant", "Agent: checking the poller", at2},
		{2, 5, "user", "Ben: second chat turn", at3},
		{2, 6, "assistant", "Agent: done", at3},
	}
	if len(msgs) != len(want) {
		t.Fatalf("got %d message items, want %d: %+v", len(msgs), len(want), msgs)
	}
	for i, w := range want {
		m := msgs[i]
		if m.Address.Segment != w.seg || m.Address.Record != w.rec {
			t.Errorf("item %d address = (%d,%d), want (%d,%d)", i, m.Address.Segment, m.Address.Record, w.seg, w.rec)
		}
		if m.Role != w.role || m.Body != w.text || m.Time != w.at {
			t.Errorf("item %d = role %q body %q time %q, want %q %q %q", i, m.Role, m.Body, m.Time, w.role, w.text, w.at)
		}
		if m.Chat.UID != uidA || m.Chat.Node != "poller-timeout" {
			t.Errorf("item %d chat = %+v, want the live chat", i, m.Chat)
		}
		if got, ok := oracle(t, path, m.Address.Segment, m.Address.Record); !ok || got != m.Body {
			t.Errorf("item %d: ReadTurnWindow(%d,%d) = %q ok=%v, want the item body", i, m.Address.Segment, m.Address.Record, got, ok)
		}
		if want := fmt.Sprintf("message|%s|%d|%d", uidA, w.seg, w.rec); m.ID != want {
			t.Errorf("item %d id = %q, want %q", i, m.ID, want)
		}
	}
}

func TestMessagesBeyondTheEightMiBByteCapAreProjected(t *testing.T) {
	// 130 filler turns of 64 KiB put the final turn past 8 MiB of log bytes.
	evs := []sessionlog.Event{metaEv("poller-timeout", uidA), seamEv()}
	filler := "Ada: filler " + strings.Repeat("a", 64<<10)
	for i := 0; i < 130; i++ {
		evs = append(evs, turnEv("user", at1, filler))
	}
	evs = append(evs, turnEv("assistant", at3, "Agent: deep needle reply"))
	path := writeLog(t, evs...)
	info, err := os.Stat(path)
	if err != nil || info.Size() <= 8<<20 {
		t.Fatalf("fixture is %d bytes (err %v), want more than 8 MiB", info.Size(), err)
	}

	msgs := ofKind(mustProject(t, Input{Chats: []ChatSource{{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0}}}), KindMessage)
	if len(msgs) != 131 {
		t.Fatalf("got %d message items, want 131", len(msgs))
	}
	last := msgs[len(msgs)-1]
	if last.Body != "Agent: deep needle reply" || last.Address.Segment != 1 || last.Address.Record != 132 {
		t.Fatalf("deep turn = %q at (%d,%d), want the final turn at (1,132)", last.Body, last.Address.Segment, last.Address.Record)
	}
	if got, ok := oracle(t, path, 1, 132); !ok || got != last.Body {
		t.Fatalf("ReadTurnWindow(1,132) = %q ok=%v, want the deep turn", got, ok)
	}
}

func TestNonVisibleRecordsAndMalformedLinesNeverBecomeItems(t *testing.T) {
	path := writeLog(t,
		metaEv("poller-timeout", uidA),
		seamEv(),
		turnEv("user", at1, "Ada: visible one"),
		sessionlog.Event{T: "tool", Time: at1, Text: "neverTokenTool"},
		sessionlog.Event{T: "usage", Time: at1},
		sessionlog.Event{T: "reasoning", Time: at1, Text: "neverTokenReasoning"},
		turnEv("user", at1, "   "),
		turnEv("assistant", at1, ""),
		sessionlog.NewAssetImport(sessionlog.AssetImportEvent{TurnRecord: 2, Ref: "neverTokenRef", Reason: "missing"}),
	)
	// A malformed line is skipped and does not advance the record ordinal.
	appendRaw(t, path, "{not json\n")
	appendLog(t, path, turnEv("assistant", at2, "Agent: visible two"))
	// A torn last line is not a record until its newline arrives.
	appendRaw(t, path, `{"t":"user","time":"`+at3+`","text":"neverTokenTorn"`)

	items := mustProject(t, Input{Chats: []ChatSource{{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0}}})
	msgs := ofKind(items, KindMessage)
	if len(msgs) != 2 {
		t.Fatalf("got %d message items, want 2: %+v", len(msgs), msgs)
	}
	if msgs[0].Body != "Ada: visible one" || msgs[0].Address.Record != 2 {
		t.Errorf("first message = %q at record %d", msgs[0].Body, msgs[0].Address.Record)
	}
	// Records: meta 0, source 1, user 2, tool 3, usage 4, reasoning 5, blank
	// user 6, blank assistant 7, asset_import 8; the malformed line is not
	// counted, so the assistant is record 9.
	if msgs[1].Body != "Agent: visible two" || msgs[1].Address.Record != 9 {
		t.Errorf("second message = %q at record %d, want record 9", msgs[1].Body, msgs[1].Address.Record)
	}
	for _, it := range items {
		if strings.Contains(it.Body+it.Title+it.Heading+it.Context, "neverToken") {
			t.Errorf("item %s carries a never-match token: %+v", it.ID, it)
		}
	}
}

func TestArchivedAndHeaderlessLogsKeepTheirIdentity(t *testing.T) {
	legacy := writeLog(t, seamEv(), turnEv("user", at1, "Ben: archived legacy line"))
	archivedWithHeader := writeLog(t, metaEv("poller-timeout", uidB), seamEv(), turnEv("assistant", at1, "Agent: archived reply"))
	items := mustProject(t, Input{Chats: []ChatSource{
		{Path: legacy, Title: "poller timeout", Created: at0, Archived: true, LegacyRef: "legacy-001.jsonl"},
		{Path: archivedWithHeader, Title: "poller timeout", Created: at0, Archived: true},
	}})

	msgs := ofKind(items, KindMessage)
	if len(msgs) != 2 {
		t.Fatalf("got %d message items, want 2", len(msgs))
	}
	if msgs[0].Chat.UID != "legacy:legacy-001.jsonl" || msgs[0].Chat.Node != "" || !msgs[0].Archived {
		t.Errorf("legacy message chat = %+v archived=%v", msgs[0].Chat, msgs[0].Archived)
	}
	if msgs[1].Chat.UID != uidB || !msgs[1].Archived {
		t.Errorf("archived message chat = %+v archived=%v", msgs[1].Chat, msgs[1].Archived)
	}
	if got, ok := oracle(t, legacy, 1, 1); !ok || got != "Ben: archived legacy line" {
		t.Errorf("legacy address does not resolve: %q ok=%v", got, ok)
	}
}

func TestChatTitlesAreOneItemEachAndDuplicatesStayDistinct(t *testing.T) {
	a := writeLog(t, metaEv("poller-timeout", uidA), seamEv())
	b := writeLog(t, metaEv("poller-timeout-2", uidB), seamEv())
	items := mustProject(t, Input{Chats: []ChatSource{
		{Path: a, Node: "poller-timeout", Title: "poller timeout", Created: at0},
		{Path: b, Node: "poller-timeout-2", Title: "poller timeout", Created: at1},
		{Path: filepath.Join(t.TempDir(), "missing.jsonl"), Node: "gone", Title: "lane notes", Created: at2},
	}})

	chats := ofKind(items, KindChat)
	if len(chats) != 3 {
		t.Fatalf("got %d chat items, want 3", len(chats))
	}
	if chats[0].ID == chats[1].ID {
		t.Errorf("duplicate titles share identity %q", chats[0].ID)
	}
	if chats[0].ID != "chat|"+uidA || chats[1].ID != "chat|"+uidB {
		t.Errorf("chat ids = %q, %q", chats[0].ID, chats[1].ID)
	}
	if chats[0].Title != "poller timeout" || chats[0].Time != at0 || chats[0].Chat.Node != "poller-timeout" {
		t.Errorf("first chat = %+v", chats[0])
	}
	// A live node with no log yet is still a chat item, with no messages.
	if chats[2].Title != "lane notes" || chats[2].Time != at2 || chats[2].Chat.UID != "" || chats[2].Chat.Node != "gone" {
		t.Errorf("missing-log chat = %+v", chats[2])
	}
	if msgs := ofKind(items, KindMessage); len(msgs) != 0 {
		t.Errorf("empty logs projected %d messages", len(msgs))
	}
}

func TestRenamedChatKeepsItsItemIdentities(t *testing.T) {
	path := writeLog(t, metaEv("poller-timeout", uidA), seamEv(),
		turnEv("user", at1, "Ada: before the rename"))
	before := mustProject(t, Input{Chats: []ChatSource{{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0}}})
	after := mustProject(t, Input{Chats: []ChatSource{{Path: path, Node: "poller-timeout", Title: "poller timeout v2", Created: at0}}})
	if len(before) != 2 || len(after) != 2 {
		t.Fatalf("items before %d after %d, want 2 each", len(before), len(after))
	}
	if before[0].Title != "poller timeout" || after[0].Title != "poller timeout v2" {
		t.Errorf("chat title did not follow the rename: %q then %q", before[0].Title, after[0].Title)
	}
	if before[0].ID != after[0].ID {
		t.Errorf("rename changed the chat identity: %q then %q", before[0].ID, after[0].ID)
	}
	if before[1].ID != after[1].ID || before[1].Body != after[1].Body {
		t.Errorf("rename changed the message identity: %q then %q", before[1].ID, after[1].ID)
	}
}

func TestLiveHeaderlessLogIsIdentifiedByItsNode(t *testing.T) {
	path := writeLog(t, seamEv(), turnEv("user", at1, "Ben: no header yet"))
	items := mustProject(t, Input{Chats: []ChatSource{{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0}}})
	if len(items) != 2 {
		t.Fatalf("got %d items, want chat and message", len(items))
	}
	msg := items[1]
	if msg.Chat.UID != "" || msg.Chat.Node != "poller-timeout" || msg.Archived {
		t.Errorf("live header-less message chat = %+v archived=%v", msg.Chat, msg.Archived)
	}
	if msg.ID != "message|node:poller-timeout|1|1" || items[0].ID != "chat|node:poller-timeout" {
		t.Errorf("ids = %q and %q", msg.ID, items[0].ID)
	}
}
