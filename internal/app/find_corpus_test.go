package app

// Universal Find acceptance corpus: a deterministic, synthetic scimux data
// directory, a brute-force oracle over the generator's own ground truth, and
// the parity witness that runs the real GET /api/search handler against that
// oracle.
//
// Every test here skips unless SCIMUX_FIND_CORPUS is set, so the normal suites
// are unchanged. SCIMUX_FIND_CORPUS names the output directory for
// TestFindCorpusGenerate (it writes <dir>/data, <dir>/home, <dir>/truth.jsonl
// and <dir>/corpus-stats.txt). The other tests use a small corpus generated
// into t.TempDir and only need the variable to be set.
//
// Writers reused, not re-implemented:
//   - sessionlog.Writer.Append for session logs (meta, source and clear seams,
//     user/assistant turns, asset records, and non-visible tool/usage/error/stop
//     records), sessionlog.DetectMIME and SHA256Hex;
//   - asset.WriteBlob and asset.StorageMode with the app's assetInlineCap for
//     blob bytes;
//   - (*app).appendRecord for nodes.jsonl (node records, never started);
//   - (*app).handleUIPut for ui.json (bookmarks, revisioned with If-Match: *);
//   - notestore.Note, Section, Reference types for note documents.
// The one deliberate exception is the note file write (writeFindCorpusNote):
// notestore.Save stamps a wall-clock edited_at, which would break the
// byte-identical same-seed requirement. TestFindCorpusNoteWriterMatchesSave
// proves the bytes are what Save writes apart from that stamp.
//
// Addresses follow sessionlog.ScanLog's rule: every parsed record advances
// Record, and a source seam advances Segment after it. The generator counts
// them independently and the parity witness checks the two agree.
//
// Content is synthetic: people Ada, Ben and Chen, chats such as "poller
// timeout", paths under /work/demo, ids from fixed patterns, UTC times, and a
// seeded PRNG. The one named zone, Europe/Berlin, appears only in the DST
// comment on the chat that crosses 2026-10-25T01:00Z.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"math/rand"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/scimux/scimux/internal/asset"
	"github.com/scimux/scimux/internal/findindex"
	"github.com/scimux/scimux/internal/findquery"
	"github.com/scimux/scimux/internal/notestore"
	"github.com/scimux/scimux/internal/sessionlog"
	"github.com/scimux/scimux/internal/team"
	"github.com/scimux/scimux/internal/tmuxsession"
)

const (
	findCorpusEnv     = "SCIMUX_FIND_CORPUS"
	findCorpusSizeEnv = "SCIMUX_FIND_CORPUS_SIZE"
	findCorpusSeed    = 20261201
)

// findProfile sizes one corpus. Acceptance is the G1 corpus; small keeps the
// deep-token invariant (a log past 8 MiB), so it is about 12 MB, not 5 MB.
type findProfile struct {
	name      string
	chats     int   // log files, live and archived, including header-less ones
	live      int   // chats whose node record is in nodes.jsonl (never started)
	legacy    int   // archived header-less logs (the last ones)
	turns     int   // user/assistant turns per ordinary chat (±12 % per chat)
	deepBytes int64 // the deep log keeps filling past this many bytes before its token turn
	assets    int   // file references (asset records) in total
	blobs     int   // how many of those are blob-stored (the rest are inline)
	notes     int
	bookmarks int
	// The bulk profile (G3-12, corpus-v2) only. turnBytes is the average prose
	// of an ordinary turn (0 keeps the sentence writer); toolBytes pads each
	// ordinary log with non-visible tool records to this size; deep48 is where
	// the deep log's second token sits and deepEnd where its filler stops (both
	// 0 for the other profiles).
	turnBytes int
	toolBytes int64
	deep48    int64
	deepEnd   int64
	// people adds the People copies and their attachments (G13c S7, G13e).
	people bool
}

var findProfiles = map[string]findProfile{
	"acceptance": {name: "acceptance", chats: 170, live: 45, legacy: 5, turns: 84,
		deepBytes: 8<<20 + 512<<10, assets: 2200, blobs: 750, notes: 14, bookmarks: 60},
	// people: the acceptance corpus plus the People copies (G13c S7, corpus-v3)
	"people": {name: "people", chats: 170, live: 45, legacy: 5, turns: 84,
		deepBytes: 8<<20 + 512<<10, assets: 2200, blobs: 750, notes: 14, bookmarks: 60, people: true},
	"small": {name: "small", chats: 24, live: 8, legacy: 1, turns: 40,
		deepBytes: 8<<20 + 256<<10, assets: 60, blobs: 6, notes: 6, bookmarks: 12},
	// small-people: the small corpus plus the People copies, for the in-process tests (G13e).
	"small-people": {name: "small-people", chats: 24, live: 8, legacy: 1, turns: 40,
		deepBytes: 8<<20 + 256<<10, assets: 60, blobs: 6, notes: 6, bookmarks: 12, people: true},
	"bulk": {name: "bulk", chats: 170, live: 45, legacy: 5, turns: 96,
		deepBytes: 8<<20 + 512<<10, assets: 2300, blobs: 750, notes: 14, bookmarks: 60,
		turnBytes: 420, toolBytes: 1<<20 + 64<<10, deep48: 48 << 20, deepEnd: 64<<20 + 512<<10},
}

// findToolRecordBytes is the size of one filler tool record in the bulk profile.
// Tool records are never visible, so the filler carries no searchable text
// beyond a never-match token.
const findToolRecordBytes = 32 << 10

// findLexicon is the body vocabulary. It holds no rare, deep, absent or
// never-match token; "retry" appears twice, so it is the common term.
var findLexicon = []string{
	"poller", "timeout", "queue", "lane", "branch", "cache", "retry", "widget",
	"socket", "lease", "digest", "frame", "render", "budget", "merge", "sample",
	"parser", "window", "replay", "fence", "buffer", "stall", "signal", "ledger",
	"batch", "gate", "probe", "retry", "rollout", "notebook", "outline", "bookmark",
	"upload", "harvest", "anchor", "cursor", "session", "orbit", "river", "maple",
	"copper",
}

var (
	findSpeakers = []string{"Ada", "Ben", "Chen"}
	// Chat titles. "harbor" is kept out of the cycle and used only by the
	// harbor chats, so the title term has a known set of chats.
	findTitles = []string{"poller timeout", "widget rollout", "lane tidy",
		"notes outline", "bookmark sweep", "upload retry", "cache warmup",
		"replay fence", "ledger review", "budget check"}
	findAssetNames = []string{"README.md", "notes.csv", "ledger.txt", "trace.pdf",
		"diagram.png", "budget.csv", "photo.png", "outline.md"}
)

// Synthetic markers. Each has one known placement.
const (
	findDeepToken   = "marzipanvault"  // only in the deep log, after 8 MiB
	findDeep48Token = "saffronlantern" // bulk profile only: the deep log, after 48 MiB
	findRareTerm    = "quillfish"      // a few user turns in a few chats
	findTitleTerm   = "harbor"         // chat titles and one turn
	findFileTerm    = "figwhistle"     // one asset name in three chats
	findAbsentTerm  = "zzqxnonexistent"
	findNeverToken1 = "tokenvelvet"   // tool record title only
	findNeverToken2 = "tokenquarry"   // error record only
	findNeverToken3 = "tokenmeridian" // stop reason only
)

var findNeverTokens = []string{findNeverToken1, findNeverToken2, findNeverToken3}

// findTruth is one line of truth.jsonl: a searchable item, or the final
// never_match line that lists the tokens which must not match anything.
type findTruth struct {
	Kind    string   `json:"kind"`
	Chat    string   `json:"chat,omitempty"`
	Segment int      `json:"segment"`
	Record  int      `json:"record"`
	ID      string   `json:"id,omitempty"`
	Text    string   `json:"text,omitempty"`
	Time    string   `json:"time,omitempty"`
	Tokens  []string `json:"tokens,omitempty"`
	// G13c S7: People items (kind "people") only; empty and omitted for every other kind.
	Log        string `json:"log,omitempty"`
	Seq        uint64 `json:"seq,omitempty"`
	Scope      string `json:"scope,omitempty"`
	Role       string `json:"role,omitempty"`
	Provenance string `json:"prov,omitempty"`
	Agent      string `json:"agent,omitempty"`
	Author     string `json:"author,omitempty"`
}

// identity names an item the way a search response does: a message or file by
// chat and address, a chat by its identity, a note by its id, a bookmark by
// its stored t.
func (f findTruth) identity() string {
	switch f.Kind {
	case "chat":
		return "chat|" + f.Chat
	case "note", "bookmark":
		return f.Kind + "|" + f.ID
	}
	return fmt.Sprintf("%s|%s|%d|%d", f.Kind, f.Chat, f.Segment, f.Record)
}

func findCorpusSkip(t *testing.T) string {
	t.Helper()
	dir := os.Getenv(findCorpusEnv)
	if dir == "" {
		t.Skipf("set %s to run the Find corpus tests", findCorpusEnv)
	}
	return dir
}

// newFindCorpusApp opens an application over root/data with root/home as its
// home, as the existing app test harness does. No tmux or agent process runs.
func newFindCorpusApp(t *testing.T, root string) *app {
	t.Helper()
	f := &fakeTmux{}
	a, err := newApp(Config{
		Home:        filepath.Join(root, "home"),
		DataDir:     filepath.Join(root, "data"),
		LaunchGrace: 40 * time.Millisecond,
		LaunchPoll:  5 * time.Millisecond,
	}, appDeps{
		Server:               tmuxsession.NewServerWithRunner("testsock", f.run),
		DeliverClaudeInitial: func(*Node) initialDelivery { return initialAcknowledged },
	})
	if err != nil {
		t.Fatal(err)
	}
	a.usage = nil
	return a
}

// findCorpusStats is what corpus-stats.txt reports. Every field is deterministic.
type findCorpusStats struct {
	Profile                            string
	Logs, Turns, Assets, Blobs, Inline int
	Notes, Bookmarks, Items, Files     int
	Bytes                              int64
	LogBytes, LargestLog, VisibleBytes int64
	TruthSHA                           string
}

// findGen is the state of one generation run.
type findGen struct {
	t         *testing.T
	app       *app
	p         findProfile
	rng       *rand.Rand
	dataDir   string
	truth     []findTruth
	messages  []findTruth       // user/assistant items of ordinary chats, for notes and bookmarks
	nodeOfUID map[string]string // live chat identity -> node id
	assetN    int               // file references written so far
	nBlob     int               // asset records stored as blobs (including the missing one)
	nInline   int               // asset records stored inline
}

// findChat describes one log before it is written.
type findChat struct {
	index    int
	slug     string
	uid      string // meta UID, or "legacy:<file>" for a header-less log
	title    string
	agent    string
	created  time.Time
	gap      time.Duration
	live     bool
	legacy   bool
	deep     bool
	figFile  bool
	path     string
	fileName string
}

// findLog appends one chat's records and mirrors each record into truth. Its
// counters match sessionlog.ScanLog's addressing.
type findLog struct {
	g        *findGen
	c        *findChat
	w        *sessionlog.Writer
	seg, rec int
}

// add appends ev and returns the record's address before it advances.
func (l *findLog) add(ev sessionlog.Event) (seg, rec int) {
	if err := l.w.Append(ev); err != nil {
		l.g.t.Fatalf("append %s: %v", ev.T, err)
	}
	seg, rec = l.seg, l.rec
	l.rec++
	if ev.T == "source" {
		l.seg++
	}
	return seg, rec
}

func (l *findLog) size() int64 {
	st, err := os.Stat(l.w.Path)
	if err != nil {
		return 0
	}
	return st.Size()
}

func findTime(ts time.Time) string { return ts.UTC().Format(time.RFC3339) }

// findSentence returns a capitalised, dot-ended run of n lexicon words.
func (g *findGen) findSentence(n int) string {
	words := make([]string, n)
	for i := range words {
		words[i] = findLexicon[g.rng.Intn(len(findLexicon))]
	}
	s := strings.Join(words, " ")
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

// findBody returns about n bytes of synthetic prose.
func (g *findGen) findBody(n int) string {
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(g.findSentence(8 + g.rng.Intn(8)))
		b.WriteByte(' ')
	}
	return b.String()
}

// proseFor is the prose of an ordinary turn: one sentence of sentenceWords
// words, or in the bulk profile about turnBytes of prose.
func (g *findGen) proseFor(sentenceWords int) string {
	if g.p.turnBytes > 0 {
		return g.findBody(g.p.turnBytes*3/4 + g.rng.Intn(g.p.turnBytes/2))
	}
	return g.findSentence(sentenceWords)
}

// padTools appends non-visible tool records, stamped ts, until the log holds
// at least size bytes. Each record names the never-match token and filler.
func (g *findGen) padTools(l *findLog, ts time.Time, size int64) {
	for l.size() < size {
		l.add(sessionlog.Event{T: "tool", Time: findTime(ts), Tool: &sessionlog.ToolEvent{
			ID: fmt.Sprintf("tool-%s-%d", l.c.slug, l.rec), Title: findNeverToken1 + " " + g.findBody(findToolRecordBytes),
			Kind: "execute", Status: "completed"}})
	}
}

// turn appends a visible user or assistant record, and its truth item when
// it is searchable prose.
func (g *findGen) turn(l *findLog, role, text string, ts time.Time) (seg, rec int) {
	seg, rec = l.add(sessionlog.Event{T: role, Time: findTime(ts), Text: text})
	it := findTruth{Kind: "message", Chat: l.c.uid, Segment: seg, Record: rec,
		Text: text, Time: findTime(ts)}
	g.truth = append(g.truth, it)
	if !l.c.deep {
		g.messages = append(g.messages, it)
	}
	return seg, rec
}

func (g *findGen) openLog(c *findChat) *findLog {
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		g.t.Fatal(err)
	}
	return &findLog{g: g, c: c, w: &sessionlog.Writer{Path: c.path}}
}

// header writes the meta record (none for a legacy log) and the first source seam.
func (g *findGen) header(l *findLog, ts time.Time) {
	if !l.c.legacy {
		l.add(sessionlog.Event{T: "meta", Time: findTime(ts), Meta: &sessionlog.MetaEvent{
			Node: l.c.slug, UID: l.c.uid, Agent: l.c.agent,
			Dir: "/work/demo/" + l.c.slug, Created: findTime(ts),
		}})
	}
	src := sessionlog.NewSource("/work/demo/"+l.c.slug+"/session.jsonl", fmt.Sprintf("%08x", 0x51d00000+l.c.index))
	src.Time = findTime(ts)
	l.add(src)
}

// assetAt writes one file reference after a user turn and returns the next
// asset ordinal. Blob-or-inline is spread evenly over the whole corpus, so the
// totals are exact: Bresenham over the global ordinal.
func (g *findGen) assetAt(l *findLog, name string, ts time.Time) {
	a := g.assetN
	g.assetN++
	isBlob := (a+1)*g.p.blobs/g.p.assets != a*g.p.blobs/g.p.assets
	var size int
	if isBlob {
		size = 260<<10 + g.rng.Intn(180<<10)
	} else {
		size = 512 + g.rng.Intn(11264)
	}
	data := make([]byte, size)
	g.rng.Read(data)
	if got := asset.StorageMode(int64(size), assetInlineCap); (got == "blob") != isBlob {
		g.t.Fatalf("size %d stores as %s, want blob=%v", size, got, isBlob)
	}
	id := fmt.Sprintf("as%06d", a)
	ae := sessionlog.AssetEvent{
		ID: id, Name: name, Mime: sessionlog.DetectMIME(name, data),
		Size: int64(size), SHA256: sessionlog.SHA256Hex(data), SourceKind: "upload",
	}
	missing := a == g.p.assets/2 // one reference whose blob is never written
	switch {
	case missing:
		ae.Storage = "blob"
		ae.BlobPath = l.c.slug + "/" + id + "-" + sessionlog.SanitizeAssetName(name)
		ae.SHA256 = ""
		g.nBlob++
	case isBlob:
		rel, err := asset.WriteBlob(filepath.Join(g.dataDir, "assets"), l.c.slug, id, name, data)
		if err != nil {
			g.t.Fatal(err)
		}
		ae.Storage, ae.BlobPath = "blob", rel
		g.nBlob++
	default:
		ae.Storage, ae.Bytes = "inline", base64.StdEncoding.EncodeToString(data)
		g.nInline++
	}
	seg, rec := l.add(sessionlog.Event{T: "asset", Time: findTime(ts), Asset: &ae})
	g.truth = append(g.truth, findTruth{Kind: "file", Chat: l.c.uid, Segment: seg,
		Record: rec, Text: name, Time: findTime(ts)})
}

// ordinaryChat writes one chat: header, turns with a clear seam, file
// references, and the non-visible records that carry the never-match tokens.
func (g *findGen) ordinaryChat(c *findChat, quota int) {
	l := g.openLog(c)
	ts := c.created
	g.header(l, ts)
	n := g.p.turns - g.p.turns/8 + g.rng.Intn(g.p.turns/4+1)
	attached := 0
	for j := 0; j < n; j++ {
		ts = ts.Add(c.gap)
		if j == n/2 {
			seam := sessionlog.NewClearSource(fmt.Sprintf("%08x", 0xc1ea0000+c.index))
			seam.Time = findTime(ts)
			l.add(seam)
		}
		speaker := findSpeakers[(c.index+j)%len(findSpeakers)]
		if j%2 == 1 {
			g.turn(l, "assistant", "Agent: "+g.proseFor(9+g.rng.Intn(6)), ts)
			continue
		}
		text := speaker + ": " + g.proseFor(7+g.rng.Intn(8))
		if c.index%19 == 4 && j == 8 {
			text = speaker + ": " + findRareTerm + " handoff " + g.findSentence(5)
		}
		if c.index == 5 && j == 8 {
			text = speaker + ": " + findTitleTerm + " checkpoint " + g.findSentence(5)
		}
		g.turn(l, "user", text, ts)
		if attached < quota {
			name := findAssetNames[g.assetN%len(findAssetNames)]
			if c.figFile && attached == 0 {
				name = "figwhistle-plan.md"
			}
			g.assetAt(l, name, ts)
			attached++
		}
	}
	ts = ts.Add(c.gap)
	if c.index%3 == 0 {
		l.add(sessionlog.Event{T: "tool", Time: findTime(ts), Tool: &sessionlog.ToolEvent{
			ID: "tool-" + c.slug, Title: findNeverToken1 + " audit", Kind: "execute", Status: "completed"}})
	}
	if c.index%5 == 0 {
		l.add(sessionlog.Event{T: "error", Time: findTime(ts), Error: findNeverToken2 + " refused"})
	}
	if c.index%4 == 0 {
		l.add(sessionlog.Event{T: "stop", Time: findTime(ts), StopReason: findNeverToken3})
	}
	if c.index%6 == 0 {
		l.add(sessionlog.Event{T: "usage", Time: findTime(ts), Usage: &sessionlog.UsageEvent{
			Used: 100, Size: 200, Model: "fixture-model"}})
	}
	if g.p.toolBytes > 0 {
		g.padTools(l, ts, g.p.toolBytes)
	}
	g.chatItem(c)
}

// deepChat writes the log past 8 MiB of filler, then the deep token turn, so the
// one token sits beyond the 8 MiB per-file read cap of the search handler.
func (g *findGen) deepChat(c *findChat) {
	l := g.openLog(c)
	ts := c.created
	g.header(l, ts)
	for i := 0; l.size() < g.p.deepBytes; i++ {
		ts = ts.Add(c.gap)
		speaker := findSpeakers[i%len(findSpeakers)]
		if i%2 == 1 {
			g.turn(l, "assistant", "Agent: "+g.findBody(3800), ts)
		} else {
			g.turn(l, "user", speaker+": "+g.findBody(3800), ts)
		}
	}
	ts = ts.Add(c.gap)
	g.turn(l, "user", "Ben: "+findDeepToken+" checkpoint moved to the lane.", ts)
	ts = ts.Add(c.gap)
	g.turn(l, "assistant", "Agent: "+g.findSentence(9), ts)
	if g.p.deep48 > 0 {
		// Bulk: non-visible filler to 48 MiB, the second token, filler to 64 MiB.
		g.padTools(l, ts, g.p.deep48)
		ts = ts.Add(c.gap)
		g.turn(l, "user", "Chen: "+findDeep48Token+" checkpoint kept in the ledger.", ts)
		g.padTools(l, ts, g.p.deepEnd)
		ts = ts.Add(c.gap)
		g.turn(l, "assistant", "Agent: "+g.findSentence(9), ts)
	}
	g.chatItem(c)
}

func (g *findGen) chatItem(c *findChat) {
	g.truth = append(g.truth, findTruth{Kind: "chat", Chat: c.uid, Text: c.title,
		Time: findTime(c.created)})
}

// chats writes every log, and a node record for each live chat.
func (g *findGen) chats() {
	base := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	ordinary := g.p.chats - 1
	perChatAssets := g.p.assets / ordinary
	for i := 0; i < g.p.chats; i++ {
		c := &findChat{index: i, slug: fmt.Sprintf("chat-%03d", i), agent: "claude"}
		if i%3 == 0 {
			c.agent = "codex"
		}
		c.live = i < g.p.live
		c.legacy = i >= g.p.chats-g.p.legacy
		c.deep = i == 0
		c.figFile = i%50 == 2
		c.uid = fmt.Sprintf("%016x", 0x5c000000+i)
		c.title = findTitles[i%len(findTitles)]
		if i%29 == 5 {
			c.title = "harbor sync"
		}
		if i%29 == 17 {
			c.title = "harbor migration"
		}
		c.created = base.Add(time.Duration(g.rng.Intn(89*24*60)) * time.Minute)
		c.gap = time.Duration(1+g.rng.Intn(25)) * time.Minute
		if c.deep {
			c.title = "poller timeout"
			c.created = time.Date(2026, 9, 20, 12, 0, 0, 0, time.UTC)
			c.gap = time.Minute
		}
		if i == 11 {
			// The Europe/Berlin DST change is 2026-10-25T01:00Z; this chat's turns
			// cross it, so its timestamps straddle the local clock change.
			c.created = time.Date(2026, 10, 24, 23, 40, 0, 0, time.UTC)
			c.gap = 2 * time.Minute
		}
		switch {
		case c.legacy:
			c.fileName = fmt.Sprintf("legacy-%03d.jsonl", i)
			c.path = filepath.Join(g.dataDir, "sessions", "archive", c.fileName)
			c.uid = "legacy:" + c.fileName
			c.title = strings.TrimSuffix(c.fileName, ".jsonl")
		case c.live:
			c.path = filepath.Join(g.dataDir, "sessions", c.slug+".jsonl")
		default:
			c.fileName = c.slug + ".jsonl"
			c.path = filepath.Join(g.dataDir, "sessions", "archive", c.fileName)
		}
		if c.live {
			g.nodeOfUID[c.uid] = c.slug
			g.nodeRecord(c)
		}
		if c.deep {
			g.deepChat(c)
			continue
		}
		// The deep chat carries no file references, so the quota is shared by
		// the ordinary chats only and sums to exactly p.assets.
		quota := perChatAssets
		if i-1 < g.p.assets%ordinary {
			quota++
		}
		g.ordinaryChat(c, quota)
	}
}

// nodeRecord appends the live node to nodes.jsonl through the app's own store
// writer. Nothing is started; the node only has its history.
func (g *findGen) nodeRecord(c *findChat) {
	n := &Node{ID: c.slug, Title: c.title, Prompt: c.title, Agent: c.agent,
		Dir: "/work/demo/" + c.slug, CreatedAt: findTime(c.created)}
	if err := g.app.appendRecord(storeRecord{Type: "node", Node: n}); err != nil {
		g.t.Fatal(err)
	}
}

// writeFindCorpusNote writes a note document with a fixed edited_at. It is the
// notestore.Save format (indented JSON, trailing newline, 0600 file in a 0700
// folder, tmp then rename) with the stamp fixed.
func writeFindCorpusNote(notesDir string, n notestore.Note) error {
	dir := filepath.Join(notesDir, n.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(n, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	doc := filepath.Join(dir, "note.json")
	tmp := doc + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, doc)
}

// notes writes the note documents. The first two thirds are bound to real
// turns through references; the rest are unbound. Note truth is the current
// text only (title, section titles and bodies), never the referenced snapshots.
func (g *findGen) notes() {
	edited0 := time.Date(2026, 9, 5, 9, 0, 0, 0, time.UTC)
	notesDir := filepath.Join(g.dataDir, "notes")
	for n := 0; n < g.p.notes; n++ {
		ed := edited0.Add(time.Duration(n) * 5 * 24 * time.Hour)
		id := fmt.Sprintf("202609%02dT%06d-%08x", n+1, 120000+n, 0xa0000000+n)
		note := notestore.Note{ID: id, Title: fmt.Sprintf("Outline %02d", n),
			Created: findTime(ed.Add(-24 * time.Hour)), Edited: findTime(ed),
			Order: n}
		text := []string{note.Title}
		for k := 0; k < 2; k++ {
			body := g.findSentence(10) + " " + g.findSentence(8)
			if n == 3 && k == 0 {
				body = findRareTerm + " follow-up. " + body
			}
			sec := notestore.Section{
				ID:    fmt.Sprintf("202609%02dT%06d-%08x", n+1, 130000+n*10+k, 0xb0000000+n*10+k),
				Title: fmt.Sprintf("Section %d", k+1), Body: body, Order: k,
				Created: note.Created,
			}
			if n < g.p.notes*2/3 {
				m := g.messages[g.rng.Intn(len(g.messages))]
				sec.References = []notestore.Reference{{
					ID: fmt.Sprintf("202609%02dT%06d-%08x", n+1, 140000+n*10+k, 0xc0000000+n*10+k),
					Source: notestore.Source{UID: m.Chat, Segment: m.Segment, Record: m.Record,
						Node: g.nodeOf(m.Chat), TurnTime: m.Time},
					Snapshot: notestore.Snapshot{Role: "user", Time: m.Time, Text: m.Text},
				}}
			}
			note.Sections = append(note.Sections, sec)
			text = append(text, sec.Title, sec.Body)
		}
		if err := writeFindCorpusNote(notesDir, note); err != nil {
			g.t.Fatal(err)
		}
		g.truth = append(g.truth, findTruth{Kind: "note", ID: id,
			Text: strings.Join(text, "\n"), Time: findTime(ed)})
	}
}

// nodeOf returns the live node id for a chat identity, or "" for an archived
// or header-less one.
func (g *findGen) nodeOf(uid string) string {
	return g.nodeOfUID[uid]
}

// bookmarks writes the ui.json bookmark list through the app's own UI writer.
// Each bookmark copies a real turn; one points at a source that no longer
// exists, and its text stays searchable.
func (g *findGen) bookmarks() {
	type bm struct {
		T        string `json:"t"`
		Text     string `json:"text"`
		Node     string `json:"node"`
		TurnTime string `json:"turnTime"`
		UID      string `json:"uid"`
		Segment  int    `json:"segment"`
		Record   int    `json:"record"`
	}
	var list []bm
	base := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	for k := 0; k < g.p.bookmarks; k++ {
		t := findTime(base.Add(time.Duration(k) * 37 * time.Minute))
		if k == g.p.bookmarks-1 {
			list = append(list, bm{T: t, Text: "Ada: " + findRareTerm + " source was removed",
				Node: "chat-gone", TurnTime: t, UID: "0000000000000000", Segment: 0, Record: 999999})
			g.truth = append(g.truth, findTruth{Kind: "bookmark", ID: t,
				Text: "Ada: " + findRareTerm + " source was removed", Time: t})
			continue
		}
		m := g.messages[g.rng.Intn(len(g.messages))]
		list = append(list, bm{T: t, Text: m.Text, Node: g.nodeOf(m.Chat), TurnTime: m.Time,
			UID: m.Chat, Segment: m.Segment, Record: m.Record})
		g.truth = append(g.truth, findTruth{Kind: "bookmark", ID: t, Text: m.Text, Time: t})
	}
	body, err := json.Marshal(map[string]any{"bookmarks": list})
	if err != nil {
		g.t.Fatal(err)
	}
	req := httptest.NewRequest("PUT", "/api/ui", bytes.NewReader(body))
	req.Header.Set("If-Match", "*")
	rec := httptest.NewRecorder()
	g.app.handleUIPut(rec, req)
	if rec.Code != 200 {
		g.t.Fatalf("ui put: %d %s", rec.Code, rec.Body.String())
	}
}

// findCorpusGenerate writes root/data, root/home, root/truth.jsonl and
// root/corpus-stats.txt, and returns the counts. It refuses an existing data
// directory, so a run never mixes two corpora.
func findCorpusGenerate(t *testing.T, root string, p findProfile) findCorpusStats {
	t.Helper()
	data := filepath.Join(root, "data")
	if _, err := os.Stat(data); err == nil {
		t.Fatalf("%s exists; remove it before regenerating", data)
	}
	for _, d := range []string{root, filepath.Join(root, "home"), data,
		filepath.Join(data, "sessions", "archive")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	g := &findGen{t: t, p: p, rng: rand.New(rand.NewSource(findCorpusSeed)), dataDir: data,
		nodeOfUID: map[string]string{}}
	// The app opens over the same data directory the writers use; generation
	// does not start anything in it.
	g.app = newFindCorpusApp(t, root)
	g.chats()
	g.notes()
	g.bookmarks()
	if p.people {
		g.people()
	}

	st := findCorpusStats{Profile: p.name}
	var truth bytes.Buffer
	for _, it := range g.truth {
		b, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		truth.Write(b)
		truth.WriteByte('\n')
		switch it.Kind {
		case "message":
			st.Turns++
			st.VisibleBytes += int64(len(it.Text))
		case "file":
			st.Assets++
		case "note":
			st.Notes++
		case "bookmark":
			st.Bookmarks++
		}
	}
	for _, tok := range findNeverTokens {
		if bytes.Contains(truth.Bytes(), []byte(tok)) {
			t.Fatalf("never-match token %q leaked into searchable truth", tok)
		}
	}
	never, err := json.Marshal(findTruth{Kind: "never_match", Tokens: findNeverTokens})
	if err != nil {
		t.Fatal(err)
	}
	truth.Write(never)
	truth.WriteByte('\n')
	if err := os.WriteFile(filepath.Join(root, "truth.jsonl"), truth.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	st.Items = len(g.truth)
	st.TruthSHA = fmt.Sprintf("%x", sha256.Sum256(truth.Bytes()))
	st.Logs, st.LogBytes, st.LargestLog = findLogSizes(t, data)
	st.Blobs, st.Inline = g.nBlob, g.nInline
	st.Files, st.Bytes = findTreeSize(t, data)
	findWriteStats(t, root, st)
	switch p.name {
	case "acceptance", "people":
		findCheckAcceptance(t, st)
	case "bulk":
		findCheckBulk(t, st)
	}
	return st
}

// findLogSizes counts session logs (live and archived), and sums and maxes
// their sizes.
func findLogSizes(t *testing.T, data string) (n int, total, largest int64) {
	t.Helper()
	err := filepath.WalkDir(filepath.Join(data, "sessions"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".jsonl") {
			info, err := d.Info()
			if err != nil {
				return err
			}
			n++
			total += info.Size()
			largest = max(largest, info.Size())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n, total, largest
}

// findTreeSize returns the file count and total bytes of the data directory.
func findTreeSize(t *testing.T, data string) (int, int64) {
	t.Helper()
	var files int
	var bytesN int64
	err := filepath.WalkDir(data, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		files++
		bytesN += info.Size()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files, bytesN
}

func findWriteStats(t *testing.T, root string, st findCorpusStats) {
	t.Helper()
	text := fmt.Sprintf("profile %s\nseed %d\nlogs %d\nbytes %d\nfiles %d\nturns %d\n"+
		"assets %d\nblobs %d\ninline %d\nnotes %d\nbookmarks %d\nitems %d\ntruth.jsonl sha256 %s\n"+
		"log bytes %d\nlargest log bytes %d\nvisible text bytes %d\n",
		st.Profile, findCorpusSeed, st.Logs, st.Bytes, st.Files, st.Turns,
		st.Assets, st.Blobs, st.Inline, st.Notes, st.Bookmarks, st.Items, st.TruthSHA,
		st.LogBytes, st.LargestLog, st.VisibleBytes)
	if err := os.WriteFile(filepath.Join(root, "corpus-stats.txt"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// findCheckAcceptance enforces the G1 floors on the acceptance corpus.
func findCheckAcceptance(t *testing.T, st findCorpusStats) {
	t.Helper()
	if st.Logs < 155 || st.Bytes < 235<<20 || st.Turns < 15500 || st.Assets < 2200 {
		t.Fatalf("acceptance floors missed: logs %d (≥155) bytes %d (≥235 MB) turns %d (≥15500) assets %d (≥2200)",
			st.Logs, st.Bytes, st.Turns, st.Assets)
	}
}

// findCheckBulk enforces the G3-12 floors on the bulk corpus (corpus-v2).
func findCheckBulk(t *testing.T, st findCorpusStats) {
	t.Helper()
	if st.LogBytes < 240<<20 || st.VisibleBytes < 15<<20 || st.Turns < 18000 ||
		st.Assets < 2300 || st.LargestLog < 64<<20 {
		t.Fatalf("bulk floors missed: log bytes %d (≥240 MB) visible %d (≥15 MB) turns %d (≥18000) assets %d (≥2300) largest log %d (≥64 MB)",
			st.LogBytes, st.VisibleBytes, st.Turns, st.Assets, st.LargestLog)
	}
}

// TestFindCorpusGenerate writes the corpus to $SCIMUX_FIND_CORPUS. The size is
// the acceptance profile unless SCIMUX_FIND_CORPUS_SIZE=small.
func TestFindCorpusGenerate(t *testing.T) {
	root := findCorpusSkip(t)
	name := os.Getenv(findCorpusSizeEnv)
	if name == "" {
		name = "acceptance"
	}
	p, ok := findProfiles[name]
	if !ok {
		t.Fatalf("%s=%q: want acceptance, people or small", findCorpusSizeEnv, name)
	}
	start := time.Now()
	st := findCorpusGenerate(t, root, p)
	t.Logf("generated %s corpus in %s: %+v", name, time.Since(start).Round(time.Millisecond), st)
}

// findOracle is the brute-force expectation. It reads truth.jsonl and returns
// the identities whose text contains the query, case-insensitively. It uses
// neither sessionlog nor the search code.
func findOracle(t *testing.T, truthPath, query string, byID map[string]findTruth) []string {
	t.Helper()
	f, err := os.Open(truthPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	q := strings.ToLower(strings.TrimSpace(query))
	set := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		var it findTruth
		if err := json.Unmarshal(sc.Bytes(), &it); err != nil {
			t.Fatal(err)
		}
		if it.Kind == "never_match" {
			continue
		}
		byID[it.identity()] = it
		if strings.Contains(strings.ToLower(it.Text), q) {
			set[it.identity()] = true
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return sortedFindKeys(set)
}

func sortedFindKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// findHandlerIdentities runs the real GET /api/search handler and names every
// hit the way the oracle does. It also reports the partial flag.
func findHandlerIdentities(t *testing.T, a *app, query string) ([]string, bool) {
	t.Helper()
	rec := httptest.NewRecorder()
	a.handleSearch(rec, httptest.NewRequest("GET", "/api/search?q="+url.QueryEscape(query), nil))
	if rec.Code != 200 {
		t.Fatalf("search %q: %d %s", query, rec.Code, rec.Body.String())
	}
	var out searchResp
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	set := map[string]bool{}
	for _, g := range out.Groups {
		for _, h := range g.Hits {
			switch h.Role {
			case "user", "assistant":
				set[fmt.Sprintf("message|%s|%d|%d", g.UID, h.Segment, h.Record)] = true
			case "asset":
				set[fmt.Sprintf("file|%s|%d|%d", g.UID, h.Segment, h.Record)] = true
			case "bookmark":
				set["bookmark|"+h.BookmarkID] = true
			}
		}
	}
	return sortedFindKeys(set), out.Partial
}

// findParityQueries covers the seven classes the acceptance run reports. The
// never-match class has one query per never token.
var findParityQueries = []struct{ class, text string }{
	{"deep-token", findDeepToken},
	{"rare-body", findRareTerm},
	{"title", findTitleTerm},
	{"filename", findFileTerm},
	{"common", "retry"},
	{"never-match", findNeverToken1},
	{"never-match", findNeverToken2},
	{"never-match", findNeverToken3},
	{"absent", findAbsentTerm},
}

// findSetDiff returns the members of a not in b.
func findSetDiff(a, b []string) []string {
	in := map[string]bool{}
	for _, x := range b {
		in[x] = true
	}
	var out []string
	for _, x := range a {
		if !in[x] {
			out = append(out, x)
		}
	}
	return out
}

// TestFindCorpusOracleParity runs the real GET /api/search handler on a small
// corpus and compares every query with the brute-force oracle. Missing and
// extra identities are reported with their truth text. This is the G1 red
// witness: at base it fails on the deep token (8 MiB read cap), on titles and
// notes (not searched at base), and on the common term (per-file and per-group
// caps).
func TestFindCorpusOracleParity(t *testing.T) {
	findCorpusSkip(t)
	root := t.TempDir()
	findCorpusGenerate(t, root, findProfiles["small"])
	a := newFindCorpusApp(t, root)
	truthPath := filepath.Join(root, "truth.jsonl")
	byID := map[string]findTruth{}
	for _, q := range findParityQueries {
		q := q
		t.Run(q.class+"/"+q.text, func(t *testing.T) {
			want := findOracle(t, truthPath, q.text, byID)
			got, partial := findHandlerIdentities(t, a, q.text)
			missing := findSetDiff(want, got)
			extra := findSetDiff(got, want)
			t.Logf("query %q (%s): oracle %d, handler %d, partial %v", q.text, q.class, len(want), len(got), partial)
			if len(missing) == 0 && len(extra) == 0 {
				return
			}
			t.Errorf("query %q: oracle %d, handler %d (partial=%v); missing %d, extra %d",
				q.text, len(want), len(got), partial, len(missing), len(extra))
			for i, id := range missing {
				if i == findReportLimit {
					t.Errorf("  ... %d more missing", len(missing)-findReportLimit)
					break
				}
				t.Errorf("  missing %s: %s", id, findDescribe(byID[id]))
			}
			for i, id := range extra {
				if i == findReportLimit {
					t.Errorf("  ... %d more extra", len(extra)-findReportLimit)
					break
				}
				t.Errorf("  extra   %s", id)
			}
		})
	}
}

// findReportLimit bounds the items a failure lists per query.
const findReportLimit = 8

// findDescribe names a truth item for a failure message.
func findDescribe(it findTruth) string {
	text := it.Text
	if len(text) > 60 {
		text = text[:60] + "..."
	}
	return fmt.Sprintf("%s %q", it.Kind, text)
}

// TestFindCorpusNeverTokensStayOutOfTruth asserts on the small corpus that the
// never-match tokens appear in no searchable item and every one of them has
// an oracle answer of zero.
func TestFindCorpusNeverTokensStayOutOfTruth(t *testing.T) {
	findCorpusSkip(t)
	root := t.TempDir()
	findCorpusGenerate(t, root, findProfiles["small"])
	truthPath := filepath.Join(root, "truth.jsonl")
	for _, tok := range findNeverTokens {
		if got := findOracle(t, truthPath, tok, map[string]findTruth{}); len(got) != 0 {
			t.Errorf("never-match %q has oracle answers %v", tok, got)
		}
	}
}

// TestFindCorpusIsDeterministic generates the small corpus twice and compares
// every file byte for byte.
func TestFindCorpusIsDeterministic(t *testing.T) {
	findCorpusSkip(t)
	a, b := t.TempDir(), t.TempDir()
	findCorpusGenerate(t, a, findProfiles["small"])
	findCorpusGenerate(t, b, findProfiles["small"])
	ha, hb := findTreeHashes(t, a), findTreeHashes(t, b)
	if len(ha) != len(hb) {
		t.Fatalf("file count %d vs %d", len(ha), len(hb))
	}
	for name, h := range ha {
		if hb[name] != h {
			t.Errorf("%s differs between two runs of seed %d", name, findCorpusSeed)
		}
	}
}

// findTreeHashes maps each file under root (relative path) to its sha256.
func findTreeHashes(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		sum := sha256.Sum256(b)
		out[rel] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestFindCorpusNoteWriterMatchesSave checks that writeFindCorpusNote writes the
// bytes notestore.Save writes, apart from the edited_at stamp.
func TestFindCorpusNoteWriterMatchesSave(t *testing.T) {
	findCorpusSkip(t)
	n := notestore.Note{ID: "20260901T120000-a0000001", Title: "Outline",
		Created: "2026-09-01T12:00:00Z", Edited: "2026-09-02T12:00:00Z", Order: 0,
		Sections: []notestore.Section{{ID: "20260901T120000-b0000001", Title: "S", Body: "Body", Order: 0}}}
	saveDir, fixedDir := t.TempDir(), t.TempDir()
	if err := notestore.New(saveDir).Save(n); err != nil {
		t.Fatal(err)
	}
	if err := writeFindCorpusNote(fixedDir, n); err != nil {
		t.Fatal(err)
	}
	sb, err := os.ReadFile(filepath.Join(saveDir, n.ID, "note.json"))
	if err != nil {
		t.Fatal(err)
	}
	fb, err := os.ReadFile(filepath.Join(fixedDir, n.ID, "note.json"))
	if err != nil {
		t.Fatal(err)
	}
	stamp := regexp.MustCompile(`"edited_at": "[^"]*"`)
	sb, fb = stamp.ReplaceAll(sb, []byte(`"edited_at": ""`)), stamp.ReplaceAll(fb, []byte(`"edited_at": ""`))
	if !bytes.Equal(sb, fb) {
		t.Errorf("fixed-stamp note differs from Save beyond edited_at:\n%s\n---\n%s", sb, fb)
	}
	fi, err := os.Stat(filepath.Join(fixedDir, n.ID, "note.json"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("note mode %v, want 0600", fi.Mode().Perm())
	}
}

// findCorpusProjectionInput builds the projection's sources from the app the
// way the search handler does: live nodes from memory, notes from the store,
// bookmarks from ui.json. Deleted chats (sessions/archive) are not sources (U-5).
// Each chat's creation stamp comes from its node record.
func findCorpusProjectionInput(a *app) findindex.Input {
	src := a.findSources()
	return findindex.Input{Notes: src.Notes, Bookmarks: src.ReadUI(), Chats: src.Live()}
}

// findIndexTruthID maps a projected item identity onto the truth identity of
// the same source. A note section names its note, and a bookmark is named by
// its stored t; every other identity already has the truth form.
func findIndexTruthID(id string) string {
	parts := strings.Split(id, "|")
	if parts[0] == "note" || parts[0] == "bookmark" {
		return parts[0] + "|" + parts[1]
	}
	return id
}

// TestFindCorpusProjectionParity projects the generated corpus with findindex
// and compares the identity set with truth.jsonl item for item. A note with
// several sections is one truth item and several projected items, so the
// comparison is of sets. No never-match token may appear in any projected
// field.
func TestFindCorpusProjectionParity(t *testing.T) {
	findCorpusSkip(t)
	root := t.TempDir()
	findCorpusGenerate(t, root, findProfiles["small"])
	findProjectionParity(t, root)
}

// TestFindCorpusProjectionParityOnCorpus runs the same parity against an
// existing corpus root named by SCIMUX_FIND_BUILD_CORPUS (for example the
// read-only bulk corpus). The app opens a scratch copy, so the corpus is not
// written.
func TestFindCorpusProjectionParityOnCorpus(t *testing.T) {
	root := os.Getenv(findBuildCorpusEnv)
	if root == "" {
		t.Skipf("set %s to an existing corpus root to check the projection parity", findBuildCorpusEnv)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	findProjectionParity(t, abs)
}

// findProjectionParity projects the corpus at root and compares the identity
// set with its truth.jsonl item for item.
func findProjectionParity(t *testing.T, root string) {
	t.Helper()
	a := newFindCorpusApp(t, findCorpusWorkCopy(t, root))
	items, err := findindex.Project(findCorpusProjectionInput(a))
	if err != nil {
		t.Fatalf("project: %v", err)
	}

	var truth []string
	f, err := os.Open(filepath.Join(root, "truth.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var it findTruth
		if err := json.Unmarshal(sc.Bytes(), &it); err != nil {
			t.Fatal(err)
		}
		if it.Kind != "never_match" {
			truth = append(truth, it.identity())
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}

	kinds := map[string]int{}
	var got []string
	seen := map[string]bool{}
	for _, it := range items {
		kinds[string(it.Kind)]++
		id := findIndexTruthID(it.ID)
		if !seen[id] {
			seen[id] = true
			got = append(got, id)
		}
		for _, field := range []string{it.Title, it.Heading, it.Body, it.Context} {
			for _, tok := range findNeverTokens {
				if strings.Contains(field, tok) {
					t.Errorf("item %s carries never-match token %q", it.ID, tok)
				}
			}
		}
	}
	missing := findSetDiff(truth, got)
	extra := findSetDiff(got, truth)
	t.Logf("items %d by kind %v; truth identities %d; projected identities %d; missing %d; extra %d",
		len(items), kinds, len(truth), len(got), len(missing), len(extra))
	for i, id := range missing {
		if i == findReportLimit {
			break
		}
		t.Errorf("missing from projection: %s", id)
	}
	for i, id := range extra {
		if i == findReportLimit {
			break
		}
		t.Errorf("extra in projection: %s", id)
	}
}

// findCorpusWorkCopy returns a scratch root whose data directory links every
// entry of root/data. The small files the app may rewrite when it starts
// (nodes.jsonl, ui.json, the storage lock) are copied, so opening the app never
// writes into the corpus. Logs are read in place through the links.
func findCorpusWorkCopy(t *testing.T, root string) string {
	t.Helper()
	work := t.TempDir()
	dst := filepath.Join(work, "data")
	if err := os.Mkdir(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(root, "data"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		src := filepath.Join(root, "data", e.Name())
		switch e.Name() {
		case "nodes.jsonl", "ui.json", ".storage.lock":
			data, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dst, e.Name()), data, 0o600); err != nil {
				t.Fatal(err)
			}
		case "sessions":
			// A directory of its own, with a link per log: a log can then be
			// replaced inside the scratch copy without touching the corpus.
			linked := filepath.Join(dst, e.Name())
			if err := os.Mkdir(linked, 0o700); err != nil {
				t.Fatal(err)
			}
			logs, err := os.ReadDir(src)
			if err != nil {
				t.Fatal(err)
			}
			for _, l := range logs {
				if err := os.Symlink(filepath.Join(src, l.Name()), filepath.Join(linked, l.Name())); err != nil {
					t.Fatal(err)
				}
			}
		case team.CopiesDir:
			// The team reader refuses symlinks on a copy's path (G14), so the People
			// tree is copied as files and directories, with the modes the writer uses.
			copyTeamCopies(t, src, filepath.Join(dst, e.Name()))
		default:
			if err := os.Symlink(src, filepath.Join(dst, e.Name())); err != nil {
				t.Fatal(err)
			}
		}
	}
	return work
}

// copyTeamCopies copies the team-copies tree under dst: directories 0700, files
// 0600 (the modes the team writer creates). The corpus holds its files read-only,
// and the reader accepts only the writer's modes, so the copy writes its own.
func copyTeamCopies(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// findBuildCorpusEnv names an existing corpus root (data, home, truth.jsonl)
// for TestFindCorpusProjectionBuildCost. The test only reads it: the data tree
// must be unchanged afterwards.
const findBuildCorpusEnv = "SCIMUX_FIND_BUILD_CORPUS"

// TestFindCorpusProjectionBuildCost projects an existing corpus from scratch and
// reports what the build costs: wall time, the number of logs, the bytes read
// against the sum of log sizes (each log is read once, by one ProjectFrom pass,
// which is exactly what Project runs per log), and item counts by kind. It is a
// measurement; the item set is checked by TestFindCorpusProjectionParity.
func TestFindCorpusProjectionBuildCost(t *testing.T) {
	root := os.Getenv(findBuildCorpusEnv)
	if root == "" {
		t.Skipf("set %s to an existing corpus root to measure the projection build", findBuildCorpusEnv)
	}
	root, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(root, "data")
	filesBefore, bytesBefore := findTreeSize(t, dataDir)
	a := newFindCorpusApp(t, findCorpusWorkCopy(t, root))
	in := findCorpusProjectionInput(a)

	start := time.Now()
	items, err := findindex.Project(in)
	wall := time.Since(start)
	if err != nil {
		t.Fatalf("project: %v", err)
	}
	kinds := map[string]int{}
	for _, it := range items {
		kinds[string(it.Kind)]++
	}

	var logBytes, readBytes int64
	for _, src := range in.Chats {
		fi, err := os.Stat(src.Path)
		if err != nil {
			t.Fatal(err)
		}
		logBytes += fi.Size()
		pass, err := findindex.ProjectFrom(src, findindex.Frontier{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		readBytes += pass.BytesRead
	}
	filesAfter, bytesAfter := findTreeSize(t, dataDir)
	t.Logf("build: wall %s; logs %d; bytes read %d; sum of log sizes %d; items %d by kind %v",
		wall.Round(time.Millisecond), len(in.Chats), readBytes, logBytes, len(items), kinds)
	if readBytes != logBytes {
		t.Errorf("bytes read %d, sum of log sizes %d: a log was read more or less than once", readBytes, logBytes)
	}
	if filesBefore != filesAfter || bytesBefore != bytesAfter {
		t.Errorf("the corpus changed during the measurement: files %d->%d, bytes %d->%d", filesBefore, filesAfter, bytesBefore, bytesAfter)
	}
}

// findIndexCorpusEnv names an existing corpus root for the index parity
// (TestFindCorpusIndexParity) and the speed checkpoint (find_perf_test.go). The
// app opens a scratch copy, so the corpus is never written.
const findIndexCorpusEnv = "SCIMUX_FIND_INDEX_CORPUS"

// findIndexNow is the clock the corpus queries are parsed with. Relative time is
// not used by any class, so the value only has to be fixed.
var findIndexNow = time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)

// findOriginUID is the chat the timed queries are asked from: chat-000, the deep
// chat titled "poller timeout" (live).
var findOriginUID = fmt.Sprintf("%016x", 0x5c000000)

// findIndexClass is one query class of the G4a checkpoint, asked from the origin
// chat when origin is set.
type findIndexClass struct {
	class, text string
	origin      bool
}

// findIndexClasses are the query classes of the checkpoint. The scope class
// names a title that two chats carry, so it resolves to ambiguous_chat (the
// duplicate-title rule); the here class is the resolvable scope.
var findIndexClasses = []findIndexClass{
	{"rare-body", findRareTerm, true},
	{"common-3plus", "retry", true},
	{"two-rune", "re", true},
	{"title", findTitleTerm, true},
	{"filename", findFileTerm, true},
	{"absent", findAbsentTerm, true},
	{"deep-token", findDeepToken, true},
	{"deep-token-48mib", findDeep48Token, true},
	{"type-file", "type:file", true},
	{"files-browse", "files:", true},
	{"scope-title-term", `in:"poller timeout" retry`, true},
	{"scope-here-term", "in:here retry", true},
	{"from-until-term", "from:2026-10-01 until:2026-11-15 retry", true},
}

// findIndexQuery parses a class text the way the product does.
func findIndexQuery(text string, origin bool) findquery.Query {
	return findquery.Parse(text, findquery.Env{Now: findIndexNow, Loc: time.UTC, HasOrigin: origin})
}

// findIndexCorpusRoot returns the corpus named by findIndexCorpusEnv, absolute.
func findIndexCorpusRoot(t *testing.T) string {
	t.Helper()
	root := os.Getenv(findIndexCorpusEnv)
	if root == "" {
		t.Skipf("set %s to an existing corpus root for the index parity and checkpoint", findIndexCorpusEnv)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

// findOracleItem is one searchable unit as the brute force sees it: its truth
// identity, kind, owning chat uid, note relation uids, its searchable texts and
// its stamp. A bookmark names the message it marks, for the merge rule.
type findOracleItem struct {
	id, kind, chat string
	rels           []string
	fields         []string
	time           string
	name           string
	bmSource       string
}

// findQueryOracle answers a parsed query by brute force over the corpus files. It
// reads truth.jsonl, the note documents and ui.json, and shares no code with
// findindex or sessionlog. A file's context is its owner turn, read off the
// record order: the nearest visible turn before it in its segment, else the
// next one.
type findQueryOracle struct {
	items []findOracleItem
	chats []findOracleItem
}

func loadFindQueryOracle(t *testing.T, root string) *findQueryOracle {
	t.Helper()
	data := filepath.Join(root, "data")
	o := &findQueryOracle{}
	// Deleted chats (sessions/archive) are never presented nor indexed (U-5): their
	// records are not oracle items, so no answer can name them.
	deleted := archiveTitles(t, filepath.Join(data, "sessions", "archive"))
	turnsByChat := map[string][]findTruth{}
	var files []findTruth
	f, err := os.Open(filepath.Join(root, "truth.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		var tr findTruth
		if err := json.Unmarshal(sc.Bytes(), &tr); err != nil {
			t.Fatal(err)
		}
		if _, gone := deleted[tr.Chat]; gone {
			continue
		}
		switch tr.Kind {
		case "message":
			turnsByChat[tr.Chat] = append(turnsByChat[tr.Chat], tr)
			o.items = append(o.items, findOracleItem{id: tr.identity(), kind: "message", chat: tr.Chat,
				fields: []string{tr.Text}, time: tr.Time})
		case "file":
			files = append(files, tr)
		case "chat":
			it := findOracleItem{id: tr.identity(), kind: "chat", chat: tr.Chat, fields: []string{tr.Text}, time: tr.Time}
			o.items = append(o.items, it)
			o.chats = append(o.chats, it)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	for _, tr := range files {
		ctx := findOwnerText(turnsByChat[tr.Chat], tr.Segment, tr.Record)
		o.items = append(o.items, findOracleItem{id: tr.identity(), kind: "file", chat: tr.Chat,
			fields: []string{tr.Text, ctx}, time: tr.Time, name: tr.Text})
	}
	o.addNotes(t, filepath.Join(data, "notes"))
	o.addBookmarks(t, filepath.Join(data, "ui.json"), turnsByChat)
	return o
}

// archiveTitles maps each archived chat's uid to the title the search catalogue
// shows for it: the meta node, or the file name without .jsonl for a header-less
// log (the legacy:<file> identity).
func archiveTitles(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		first, _ := bufio.NewReader(f).ReadBytes('\n')
		f.Close()
		var rec struct {
			T    string `json:"t"`
			Meta *struct {
				Node string `json:"node"`
				UID  string `json:"uid"`
			} `json:"meta"`
		}
		title := strings.TrimSuffix(e.Name(), ".jsonl")
		if json.Unmarshal(first, &rec) == nil && rec.T == "meta" && rec.Meta != nil {
			if rec.Meta.Node != "" {
				title = rec.Meta.Node
			}
			out[rec.Meta.UID] = title
			continue
		}
		out["legacy:"+e.Name()] = title
	}
	return out
}

// findOwnerText is the text of the owner turn of the record at (seg, rec): the
// nearest visible turn before it in its segment, else the next one.
func findOwnerText(turns []findTruth, seg, rec int) string {
	var prev, next *findTruth
	for i := range turns {
		tr := &turns[i]
		if tr.Segment != seg {
			continue
		}
		if tr.Record < rec {
			prev = tr
		} else if tr.Record > rec && next == nil {
			next = tr
		}
	}
	switch {
	case prev != nil:
		return prev.Text
	case next != nil:
		return next.Text
	}
	return ""
}

// addNotes reads the current note documents. Each section is one oracle item
// under its note's identity, with the note's title and the section's title and
// body; its relations are the chats its references name.
func (o *findQueryOracle) addNotes(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name(), "note.json"))
		if err != nil {
			t.Fatal(err)
		}
		var n notestore.Note
		if err := json.Unmarshal(b, &n); err != nil {
			t.Fatal(err)
		}
		id := "note|" + n.ID
		if len(n.Sections) == 0 {
			o.items = append(o.items, findOracleItem{id: id, kind: "note", fields: []string{n.Title}, time: n.Edited})
			continue
		}
		for _, sec := range n.Sections {
			var rels []string
			for _, r := range sec.References {
				rels = append(rels, r.Source.UID)
			}
			o.items = append(o.items, findOracleItem{id: id, kind: "note", rels: rels,
				fields: []string{n.Title, sec.Title, sec.Body}, time: n.Edited})
		}
	}
}

// addBookmarks reads ui.json. A bookmark belongs to the chat its uid names when
// its address is a visible turn of that chat; otherwise it has no owner.
func (o *findQueryOracle) addBookmarks(t *testing.T, path string, turnsByChat map[string][]findTruth) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var ui struct {
		Bookmarks []struct {
			T       string `json:"t"`
			Text    string `json:"text"`
			UID     string `json:"uid"`
			Segment int    `json:"segment"`
			Record  int    `json:"record"`
		} `json:"bookmarks"`
	}
	if err := json.Unmarshal(b, &ui); err != nil {
		t.Fatal(err)
	}
	for _, bm := range ui.Bookmarks {
		it := findOracleItem{id: "bookmark|" + bm.T, kind: "bookmark", fields: []string{bm.Text}, time: bm.T}
		for _, tr := range turnsByChat[bm.UID] {
			if tr.Segment == bm.Segment && tr.Record == bm.Record {
				it.chat = bm.UID
				it.bmSource = tr.identity()
			}
		}
		o.items = append(o.items, it)
	}
}

// answer returns the status and the sorted identities a query must give. The
// bookmark merge applies to unscoped answers, as it does in findindex.
func (o *findQueryOracle) answer(q findquery.Query, origin string, hasOrigin bool) (string, []string) {
	scope := ""
	switch q.Scope.Kind {
	case findquery.ScopeHere:
		if !hasOrigin {
			return string(findindex.StatusNoCurrentChat), nil
		}
		scope = origin
	case findquery.ScopeTitle:
		var uids []string
		for _, c := range o.chats {
			if strings.EqualFold(c.fields[0], q.Scope.Title) {
				uids = append(uids, c.chat)
			}
		}
		switch len(uids) {
		case 0:
			return string(findindex.StatusUnknownChat), nil
		case 1:
			scope = uids[0]
		default:
			return string(findindex.StatusAmbiguousChat), nil
		}
	}
	if q.Terms == "" && scope == "" && len(q.Kinds) == 0 && len(q.Formats) == 0 && !q.From.Set && !q.Until.Set {
		return string(findindex.StatusEmpty), nil
	}
	hit := map[string]bool{}
	for _, it := range o.items {
		if o.passes(it, q, scope) && (q.Terms == "" || oracleContains(it.fields, q.Terms)) {
			hit[it.id] = true
		}
	}
	if scope == "" {
		for _, it := range o.items {
			if it.kind == "bookmark" && it.bmSource != "" && hit[it.bmSource] {
				delete(hit, it.id)
			}
		}
	}
	return string(findindex.StatusOK), sortedFindKeys(hit)
}

// passes applies the kind, format, scope and stamp filters to one item.
func (o *findQueryOracle) passes(it findOracleItem, q findquery.Query, scope string) bool {
	if len(q.Kinds) > 0 {
		ok := false
		for _, k := range q.Kinds {
			ok = ok || string(k) == it.kind
		}
		if !ok {
			return false
		}
	}
	if len(q.Formats) > 0 {
		ok := false
		for _, f := range q.Formats {
			ok = ok || (it.kind == "file" && oracleFormat(it.name) == f)
		}
		if !ok {
			return false
		}
	}
	if scope != "" {
		inScope := it.chat == scope
		if it.kind == "note" {
			inScope = false
			for _, r := range it.rels {
				inScope = inScope || r == scope
			}
		}
		if !inScope {
			return false
		}
	}
	if q.From.Set || q.Until.Set {
		at, err := time.Parse(time.RFC3339, it.time)
		if err != nil {
			return false
		}
		if q.From.Set && at.Before(q.From.Time) {
			return false
		}
		if q.Until.Set && !at.Before(q.Until.Time) {
			return false
		}
	}
	return true
}

// oracleContains reports whether any text contains needle, rune for rune and
// case-insensitively, by the legacy rule.
func oracleContains(texts []string, needle string) bool {
	n := []rune(needle)
	for i, r := range n {
		n[i] = unicode.ToLower(r)
	}
	for _, text := range texts {
		h := []rune(text)
		for i, r := range h {
			h[i] = unicode.ToLower(r)
		}
		for i := 0; i+len(n) <= len(h); i++ {
			if string(h[i:i+len(n)]) == string(n) {
				return true
			}
		}
	}
	return false
}

// oracleFormat is the file subset of a name, by its extension.
func oracleFormat(name string) findquery.Format {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".pdf":
		return findquery.FormatPDF
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return findquery.FormatImage
	case ".md", ".markdown":
		return findquery.FormatMarkdown
	case ".csv":
		return findquery.FormatCSV
	}
	return ""
}

// findIndexIdentities maps index rows onto truth identities, unique and sorted.
func findIndexIdentities(rows []findindex.Row) []string {
	set := map[string]bool{}
	for _, r := range rows {
		set[findIndexTruthID(r.ID)] = true
	}
	return sortedFindKeys(set)
}

// TestFindCorpusIndexParity checks the in-memory index against the brute-force
// oracle for every checkpoint class. The full answer (every match, not a page)
// must hold the oracle's identity set and status. It is the correctness witness
// for the timed checkpoint.
func TestFindCorpusIndexParity(t *testing.T) {
	root := findIndexCorpusRoot(t)
	oracle := loadFindQueryOracle(t, root)
	a := newFindCorpusApp(t, findCorpusWorkCopy(t, root))
	in := findCorpusProjectionInput(a)
	items, err := findindex.Project(in)
	if err != nil {
		t.Fatal(err)
	}
	ix := findindex.Build(items)
	// The resolvable title scope (G4a-14) is picked as the speed checkpoint picks
	// it, from an incremental state built on the same input.
	m := findindex.NewMaintainer()
	if _, err := m.Update(in); err != nil {
		t.Fatal(err)
	}
	classes := append(slices.Clip(findIndexClasses), findUniqueTitleClass(t, m, in))
	for _, c := range classes {
		q := findIndexQuery(c.text, c.origin)
		opt := findindex.Options{Origin: chatRefOf(findOriginUID), HasOrigin: c.origin, Limit: findindex.MaxLimit}
		res := ix.Search(q, opt)
		wantStatus, want := oracle.answer(q, findOriginUID, c.origin)
		if c.class == "title-scope" && res.Status != findindex.StatusOK {
			t.Errorf("class %s is not resolvable: status %q", c.class, res.Status)
		}
		got := findIndexIdentities(findIndexAllRows(t, ix, q, opt))
		t.Logf("class %-17s %-32q status %s (oracle %s) matches %d (oracle %d) total %d",
			c.class, c.text, res.Status, wantStatus, len(got), len(want), res.Total)
		if string(res.Status) != wantStatus {
			t.Errorf("class %s: status %q, oracle %q", c.class, res.Status, wantStatus)
		}
		missing := findSetDiff(want, got)
		extra := findSetDiff(got, want)
		if len(missing) == 0 && len(extra) == 0 {
			continue
		}
		t.Errorf("class %s (%q): missing %d, extra %d", c.class, c.text, len(missing), len(extra))
		for i, id := range missing {
			if i == findReportLimit {
				break
			}
			t.Errorf("  missing %s", id)
		}
		for i, id := range extra {
			if i == findReportLimit {
				break
			}
			t.Errorf("  extra   %s", id)
		}
	}
}

// findIndexAllRows is the union of every page of one answer from an Index
// (DECISIONS G1-1).
func findIndexAllRows(t *testing.T, ix *findindex.Index, q findquery.Query, opt findindex.Options) []findindex.Row {
	t.Helper()
	return findAllRows(t, func(cursor string) findindex.Result {
		o := opt
		o.Cursor = cursor
		res, err := ix.SearchCtx(context.Background(), q, o)
		if err != nil {
			t.Fatalf("page %q: %v", cursor, err)
		}
		return res
	})
}

// findAllRows walks every page of one answer. page answers the request for a
// cursor ("" is the first page). The flat rows are followed by their cursor; a
// grouped answer's every section is followed by its own cursor.
func findAllRows(t *testing.T, page func(cursor string) findindex.Result) []findindex.Row {
	t.Helper()
	checked := func(cursor string) findindex.Result {
		res := page(cursor)
		if res.Status == findindex.StatusBadCursor || res.Status == findindex.StatusRestart {
			t.Fatalf("page %q refused: %s", cursor, res.Status)
		}
		return res
	}
	res := checked("")
	var rows []findindex.Row
	if len(res.Sections) == 0 {
		rows = append(rows, res.Rows...)
		for next := res.Next; next != ""; {
			r := checked(next)
			rows = append(rows, r.Rows...)
			next = r.Next
		}
		return rows
	}
	for _, sec := range res.Sections {
		rows = append(rows, sec.Rows...)
		for next := sec.Next; next != ""; {
			r := checked(next)
			rows = append(rows, r.Sections[0].Rows...)
			next = r.Sections[0].Next
		}
	}
	return rows
}

// chatRefOf names the chat of a uid the way the projection does: by its UID.
func chatRefOf(uid string) findindex.ChatRef {
	return findindex.ChatRef{UID: uid}
}
