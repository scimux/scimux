package app

// Packet 2C characterization: pure node-lifecycle matrix covering the gaps
// left by the existing lifecycle, API, and agents_test.go coverage.
// No production code is moved or changed here; Packet 2D extracts
// node_lifecycle.go against this matrix.
//
// Intentionally not re-covered (already characterized elsewhere):
// - newUUID / randSource failure (TestNewUUID, TestNewUUIDRNGFailure)
// - sessionArgFromCmdline (TestSessionArgFromCmdline)
// - Claude model cache / probe (agents_test.go)
// - handler-level create validation, wrapper use, launch failure surfacing
//   (node_api_test.go)
// - session-log dead-slug blocking and post-archive reuse
//   (TestArchiveSessionLogNamingAndSlugReuse in store_test.go — Packet 2A)
// - protocol-specific ACP/Codex argv (internal/acp, internal/codex)

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/scimux/scimux/internal/acp/muse"
	"github.com/scimux/scimux/internal/tmuxsession"
)

// ---------- 1. ID allocation matrix ----------

func TestUniqueIDNormalizationMatrix(t *testing.T) {
	a := &app{byID: map[string]*Node{}}
	// Exact normalization: punctuation, whitespace, repeated separators, dots,
	// Unicode, empty/all-invalid titles. Underscores are allowed and preserved.
	cases := map[string]string{
		"a   b":                  "a-b",
		"a--b":                   "a-b",
		"  hello  world  ":       "hello-world",
		"foo/bar:baz":            "foo-bar-baz",
		"foo___bar":              "foo___bar",
		"foo...bar":              "foo-bar",
		"Review notes-design.md": "Review-notes-design-md",
		"v2.0 baseline":          "v2-0-baseline",
		"häßliche Umlaute":       "h-liche-Umlaute",
		"ünïcode 🚗 notes":        "n-code-notes",
		"":                       "chat",
		"!!!":                    "chat",
		"---":                    "chat",
		"  .  ":                  "chat",
		"--leading-dashes":       "leading-dashes",
		"trailing-dashes--":      "trailing-dashes",
		"mix___and---seps":       "mix___and-seps",
	}
	for title, want := range cases {
		got := a.uniqueID(title, nil)
		if got != want {
			t.Errorf("uniqueID(%q) = %q, want %q", title, got, want)
		}
		if !tmuxsession.ValidName(got) {
			t.Errorf("uniqueID(%q) = %q is not tmux-safe", title, got)
		}
	}
}

func TestUniqueIDTruncationBoundary(t *testing.T) {
	a := &app{byID: map[string]*Node{}}
	exact40 := strings.Repeat("x", 40)
	if got := a.uniqueID(exact40, nil); got != exact40 {
		t.Errorf("exact-40 base = %q (len %d), want unchanged", got, len(got))
	}
	over := strings.Repeat("x", 41)
	if got := a.uniqueID(over, nil); got != exact40 {
		t.Errorf("41-char base = %q (len %d), want first 40 x's", got, len(got))
	}
	// Boundary is applied to the slug, not the title: punctuation-expanded
	// titles still truncate at 40 after normalization.
	// "a.b" -> "a-b"; build a long dotted title whose slug exceeds 40.
	longDots := strings.Repeat("ab.", 20) // "ab.ab...." -> slug "ab-ab-..." length > 40
	got := a.uniqueID(longDots, nil)
	if len(got) != 40 {
		t.Errorf("normalized long title id len = %d, want exactly 40; id=%q", len(got), got)
	}
	if !tmuxsession.ValidName(got) {
		t.Errorf("truncated id %q is not tmux-safe", got)
	}
}

// Current behavior: the 40-character limit applies only to the base slug.
// A collision suffix is appended after truncation, so the returned id can
// exceed 40 characters. Characterize rather than "fix" this.
func TestUniqueIDCollisionSuffixAfter40CharBase(t *testing.T) {
	base := strings.Repeat("y", 40)
	a := &app{byID: map[string]*Node{base: {}}}
	got := a.uniqueID(base, nil)
	want := base + "-2"
	if got != want {
		t.Fatalf("collision after 40-char base = %q, want %q", got, want)
	}
	if len(got) != 42 {
		t.Errorf("suffixed id len = %d, want 42 (current: suffix is not re-capped at 40)", len(got))
	}
	// Suffixed form remains a valid tmux session name (alphanumeric + hyphen).
	if !tmuxsession.ValidName(got) {
		t.Errorf("suffixed id %q is not tmux-safe", got)
	}
}

func TestUniqueIDCollisionSourcesAndChains(t *testing.T) {
	// Combined chain: byID, taken (tmux sessions), and reserved (in-flight create)
	// all count as occupied; the first free numeric suffix wins.
	a := &app{
		byID:     map[string]*Node{"slot": {}},
		reserved: map[string]bool{"slot-2": true},
	}
	taken := map[string]bool{"slot-3": true}
	if got := a.uniqueID("slot", taken); got != "slot-4" {
		t.Errorf("combined collision chain = %q, want slot-4", got)
	}

	// In-flight reserved id alone is skipped even when byID and taken are clear.
	b := &app{
		byID:     map[string]*Node{},
		reserved: map[string]bool{"inflight": true},
	}
	if got := b.uniqueID("inflight", nil); got != "inflight-2" {
		t.Errorf("reserved-only collision = %q, want inflight-2", got)
	}

	// Taken set alone (unadopted tmux session names).
	c := &app{byID: map[string]*Node{}}
	if got := c.uniqueID("live", map[string]bool{"live": true, "live-2": true}); got != "live-3" {
		t.Errorf("taken chain = %q, want live-3", got)
	}

	// byID chain alone advances past occupied suffixes.
	d := &app{byID: map[string]*Node{
		"chain":   {},
		"chain-2": {},
		"chain-3": {},
	}}
	if got := d.uniqueID("chain", nil); got != "chain-4" {
		t.Errorf("byID chain = %q, want chain-4", got)
	}
}

func TestUniqueIDEveryMatrixIDIsTmuxSafe(t *testing.T) {
	a := &app{byID: map[string]*Node{}}
	titles := []string{
		"Sweep thresholds for RQ2",
		"häßliche Umlaute",
		"",
		"!!!",
		"--leading-dashes",
		"Review notes-design.md - 2",
		"v2.0 baseline",
		"a   b",
		"foo/bar:baz",
		"foo___bar",
		strings.Repeat("z", 100),
		"  spaced\ttitle\n",
		"end.",
		"...start",
	}
	// Occupy a few so collision suffixes also get checked.
	a.byID["Sweep-thresholds-for-RQ2"] = &Node{}
	a.reserved = map[string]bool{"chat": true}
	for _, title := range titles {
		got := a.uniqueID(title, map[string]bool{"v2-0-baseline": true})
		if !tmuxsession.ValidName(got) {
			t.Errorf("uniqueID(%q) = %q is not a valid tmux session name", title, got)
		}
		if strings.Contains(got, ".") {
			t.Errorf("uniqueID(%q) = %q contains '.', which breaks pane targeting", title, got)
		}
		if strings.HasPrefix(got, "-") {
			t.Errorf("uniqueID(%q) = %q has leading '-', which parses as a flag", title, got)
		}
	}
}

// ---------- 2. Transport and fork inheritance matrix ----------

func TestNodeTransportEmptyIsTmuxForAllAgents(t *testing.T) {
	// Legacy records with an absent Transport migrate to tmux regardless of
	// agent name — the field predates pi/opencode/codex structured transports.
	for _, agent := range []string{"claude", "codex", "pi", "opencode", "vibe", "anything"} {
		n := &Node{Agent: agent, Transport: ""}
		if got := n.transport(); got != "tmux" {
			t.Errorf("empty Transport on agent %q = %q, want tmux", agent, got)
		}
	}
	// Explicit values pass through unchanged.
	for _, tr := range []string{"tmux", "acp", "codex", "muse"} {
		if got := (&Node{Transport: tr}).transport(); got != tr {
			t.Errorf("explicit transport %q = %q", tr, got)
		}
	}
}

func TestResolveNodeRootTransportByAgent(t *testing.T) {
	dir := t.TempDir()
	a := &app{home: dir, byID: map[string]*Node{}}
	cases := []struct {
		agent, want string
	}{
		{"claude", "tmux"},
		{"codex", "codex"},
		{"pi", "acp"},
		{"opencode", "acp"},
		// cursor speaks ACP over stdio like pi/opencode/grok, so it shares
		// their transport rather than earning one of its own.
		{"cursor", "acp"},
		{"dsh", "acp"},
		{"vibe", "acp"},
		{"copilot", "acp"},
		{"muse", "muse"},
	}
	for _, c := range cases {
		n := Node{Title: "T", Prompt: "p", Agent: c.agent, Dir: dir}
		if status, err := a.resolveNode(&n); err != nil {
			t.Fatalf("resolveNode agent=%s: %d %v", c.agent, status, err)
		}
		if n.Transport != c.want {
			t.Errorf("root agent %q: Transport = %q, want %q", c.agent, n.Transport, c.want)
		}
	}
}

func TestResolveNodeForkInheritanceMatrix(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	a := &app{home: dir, byID: map[string]*Node{
		"cx": {
			ID: "cx", Agent: "codex", Model: "gpt-5.5", Effort: "high",
			Dir: dir, LaneID: "lane-a", Transport: "codex",
			// Conversation / identity fields that must never transfer.
			SessionID: "thread-1", Transcript: "/tmp/rollout.jsonl",
			EndedAt: "2026-01-01T00:00:00Z", Adopted: true,
			Rationale: "parent reason", CreatedAt: "2026-01-01T00:00:00Z",
			Prompt: "parent prompt", Description: "parent desc", Title: "Parent",
		},
		// Legacy pi parent: empty Transport means tmux after migration.
		"pi-legacy": {
			ID: "pi-legacy", Agent: "pi", Model: "mistral/devstral-latest",
			Dir: dir, LaneID: "lane-pi", Transport: "",
			SessionID: "acp-sess", Transcript: "",
		},
		"cl": {
			ID: "cl", Agent: "claude", Model: "opus", Effort: "medium",
			Dir: dir, LaneID: "lane-cl", Transport: "tmux",
		},
	}}

	// Same-agent fork inherits model, effort, transport, directory, and lane.
	same := Node{Title: "Fork", Prompt: "fresh", Parent: "cx"}
	if status, err := a.resolveNode(&same); err != nil {
		t.Fatalf("same-agent fork: %d %v", status, err)
	}
	if same.Agent != "codex" || same.Model != "gpt-5.5" || same.Effort != "high" {
		t.Errorf("same-agent fork agent/model/effort = %q/%q/%q", same.Agent, same.Model, same.Effort)
	}
	if same.Transport != "codex" || same.Dir != dir || same.LaneID != "lane-a" {
		t.Errorf("same-agent fork transport/dir/lane = %q/%q/%q", same.Transport, same.Dir, same.LaneID)
	}
	// No conversation identity / history fields are inherited.
	if same.SessionID != "" || same.Transcript != "" || same.EndedAt != "" || same.Adopted {
		t.Errorf("fork inherited conversation identity: session=%q transcript=%q ended=%q adopted=%v",
			same.SessionID, same.Transcript, same.EndedAt, same.Adopted)
	}
	if same.Rationale != "" || same.CreatedAt != "" {
		t.Errorf("fork inherited rationale/created_at: %q / %q", same.Rationale, same.CreatedAt)
	}
	// Child keeps its own prompt/title, not the parent's.
	if same.Prompt != "fresh" || same.Title != "Fork" {
		t.Errorf("fork overwrote prompt/title: %q / %q", same.Prompt, same.Title)
	}

	// Same-agent fork from a legacy empty-Transport parent inherits migrated tmux.
	legacy := Node{Title: "T", Prompt: "p", Parent: "pi-legacy"}
	if status, err := a.resolveNode(&legacy); err != nil {
		t.Fatalf("legacy fork: %d %v", status, err)
	}
	if legacy.Transport != "tmux" || legacy.Agent != "pi" || legacy.Model != "mistral/devstral-latest" {
		t.Errorf("legacy empty-Transport fork = agent=%q model=%q transport=%q",
			legacy.Agent, legacy.Model, legacy.Transport)
	}

	// Explicit same-agent overrides remain respected.
	over := Node{
		Title: "T", Prompt: "p", Parent: "cx",
		Model: "gpt-other", Effort: "low", Transport: "codex", Dir: other, LaneID: "lane-b",
	}
	if status, err := a.resolveNode(&over); err != nil {
		t.Fatalf("override fork: %d %v", status, err)
	}
	if over.Model != "gpt-other" || over.Effort != "low" || over.Dir != other || over.LaneID != "lane-b" {
		t.Errorf("explicit overrides not kept: model=%q effort=%q dir=%q lane=%q",
			over.Model, over.Effort, over.Dir, over.LaneID)
	}

	// Switching agent does not inherit model, effort, or transport; derives the
	// selected agent's transport; retains cross-agent fields (dir/lane).
	sw := Node{Title: "T", Prompt: "p", Parent: "cx", Agent: "claude"}
	if status, err := a.resolveNode(&sw); err != nil {
		t.Fatalf("agent-switch fork: %d %v", status, err)
	}
	if sw.Agent != "claude" {
		t.Errorf("agent-switch agent = %q, want claude", sw.Agent)
	}
	if sw.Model != "" || sw.Effort != "" {
		t.Errorf("agent-switch must not inherit model/effort, got %q/%q", sw.Model, sw.Effort)
	}
	if sw.Transport != "tmux" {
		t.Errorf("agent-switch transport = %q, want claude's tmux", sw.Transport)
	}
	if sw.Dir != dir || sw.LaneID != "lane-a" {
		t.Errorf("agent-switch should retain dir/lane, got %q/%q", sw.Dir, sw.LaneID)
	}

	// Switch onto pi derives acp, still without the parent's codex model.
	swPi := Node{Title: "T", Prompt: "p", Parent: "cx", Agent: "pi"}
	if status, err := a.resolveNode(&swPi); err != nil {
		t.Fatalf("switch-to-pi: %d %v", status, err)
	}
	if swPi.Transport != "acp" || swPi.Model != "" || swPi.Effort != "" {
		t.Errorf("switch-to-pi transport/model/effort = %q/%q/%q", swPi.Transport, swPi.Model, swPi.Effort)
	}

	// Switch from claude to codex derives codex transport.
	swCx := Node{Title: "T", Prompt: "p", Parent: "cl", Agent: "codex"}
	if status, err := a.resolveNode(&swCx); err != nil {
		t.Fatalf("switch-to-codex: %d %v", status, err)
	}
	if swCx.Transport != "codex" || swCx.Model != "" || swCx.Effort != "" {
		t.Errorf("switch-to-codex transport/model/effort = %q/%q/%q", swCx.Transport, swCx.Model, swCx.Effort)
	}
}

func TestResolveNodeIdempotent(t *testing.T) {
	dir := t.TempDir()
	a := &app{home: dir, byID: map[string]*Node{
		"p": {ID: "p", Agent: "codex", Model: "gpt-5.5", Effort: "high", Dir: dir, LaneID: "L", Transport: "codex"},
	}}
	n := Node{Title: "  Fork  ", Prompt: "  hi  ", Description: "  d  ", Parent: "p"}
	if status, err := a.resolveNode(&n); err != nil {
		t.Fatalf("first resolve: %d %v", status, err)
	}
	// Snapshot every field resolveNode mutates (or leaves alone).
	snap := n
	if status, err := a.resolveNode(&n); err != nil {
		t.Fatalf("second resolve: %d %v", status, err)
	}
	if n != snap {
		t.Errorf("resolveNode is not idempotent:\n first  = %+v\n second = %+v", snap, n)
	}
}

// ---------- 3. Request-resolution validation / default matrix ----------

func TestResolveNodeTrimmingAndFallbacks(t *testing.T) {
	dir := t.TempDir()
	a := &app{home: dir, byID: map[string]*Node{}}

	// Title / prompt / description / lane trimming.
	n := Node{
		Title: "  My Title  ", Prompt: "  the prompt  ",
		Description: "  the desc  ", LaneID: "  lane-1  ", Dir: dir, Agent: "claude",
	}
	if status, err := a.resolveNode(&n); err != nil {
		t.Fatalf("trim: %d %v", status, err)
	}
	if n.Title != "My Title" || n.Prompt != "the prompt" || n.Description != "the desc" || n.LaneID != "lane-1" {
		t.Errorf("trimming failed: title=%q prompt=%q desc=%q lane=%q",
			n.Title, n.Prompt, n.Description, n.LaneID)
	}

	// Prompt falls back from description when prompt is empty/whitespace.
	fromDesc := Node{Title: "T", Description: "  use me  ", Dir: dir}
	if status, err := a.resolveNode(&fromDesc); err != nil {
		t.Fatalf("prompt from description: %d %v", status, err)
	}
	if fromDesc.Prompt != "use me" {
		t.Errorf("prompt fallback from description = %q, want %q", fromDesc.Prompt, "use me")
	}
	// Description already set (after trim) is kept; prompt was empty so took description.
	if fromDesc.Description != "use me" {
		t.Errorf("description = %q after prompt-from-desc path", fromDesc.Description)
	}

	// Prompt falls back from title when both prompt and description are empty.
	fromTitle := Node{Title: "Only Title", Dir: dir}
	if status, err := a.resolveNode(&fromTitle); err != nil {
		t.Fatalf("prompt from title: %d %v", status, err)
	}
	if fromTitle.Prompt != "Only Title" {
		t.Errorf("prompt fallback from title = %q", fromTitle.Prompt)
	}
	// Description falls back from the resolved prompt.
	if fromTitle.Description != "Only Title" {
		t.Errorf("description fallback from prompt = %q", fromTitle.Description)
	}

	// Description falls back from an explicit prompt.
	fromPrompt := Node{Title: "T", Prompt: "explicit prompt", Dir: dir}
	if status, err := a.resolveNode(&fromPrompt); err != nil {
		t.Fatalf("desc from prompt: %d %v", status, err)
	}
	if fromPrompt.Description != "explicit prompt" {
		t.Errorf("description fallback = %q, want explicit prompt", fromPrompt.Description)
	}

	// Defaults: agent claude, directory home.
	def := Node{Title: "T", Prompt: "p"}
	if status, err := a.resolveNode(&def); err != nil {
		t.Fatalf("defaults: %d %v", status, err)
	}
	if def.Agent != "claude" {
		t.Errorf("default agent = %q, want claude", def.Agent)
	}
	absHome, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if def.Dir != absHome {
		t.Errorf("default dir = %q, want home %q", def.Dir, absHome)
	}
}

func TestResolveNodeRelativeDirectory(t *testing.T) {
	// Relative directories become absolute according to filepath.Abs (cwd-based).
	// Isolate under t.TempDir + t.Chdir so the test never writes into the repo
	// worktree. Not parallel: Chdir is process-global.
	base := t.TempDir()
	t.Chdir(base)
	relName := "project"
	if err := os.Mkdir(relName, 0o755); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.Abs(relName)
	if err != nil {
		t.Fatal(err)
	}

	a := &app{home: t.TempDir(), byID: map[string]*Node{}}
	n := Node{Title: "T", Prompt: "p", Dir: relName, Agent: "claude"}
	if status, err := a.resolveNode(&n); err != nil {
		t.Fatalf("relative dir: %d %v", status, err)
	}
	if n.Dir != want {
		t.Errorf("relative dir resolved to %q, want %q", n.Dir, want)
	}
	if !filepath.IsAbs(n.Dir) {
		t.Errorf("resolved dir is not absolute: %q", n.Dir)
	}
}

func TestResolveNodeValidationFailuresAre400(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(filePath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &app{home: dir, byID: map[string]*Node{
		"exists": {ID: "exists", Agent: "claude", Dir: dir},
	}}

	bad := []struct {
		name string
		n    Node
	}{
		{"empty title", Node{Prompt: "p", Dir: dir}},
		{"whitespace-only title", Node{Title: "   \t  ", Prompt: "p", Dir: dir}},
		{"missing parent", Node{Title: "T", Prompt: "p", Parent: "nope", Dir: dir}},
		{"missing parent with explicit agent", Node{Title: "T", Prompt: "p", Parent: "nope", Agent: "codex", Dir: dir}},
		{"unknown agent", Node{Title: "T", Prompt: "p", Agent: "gemini", Dir: dir}},
		{"missing directory", Node{Title: "T", Prompt: "p", Dir: filepath.Join(dir, "missing")}},
		{"file as directory", Node{Title: "T", Prompt: "p", Dir: filePath}},
	}
	for _, c := range bad {
		n := c.n // copy
		status, err := a.resolveNode(&n)
		if err == nil || status != 400 {
			t.Errorf("%s: status/err = %d, %v; want 400 and error", c.name, status, err)
		}
		// Pure validation: no side effects on the app maps.
		if len(a.byID) != 1 {
			t.Errorf("%s: resolveNode mutated byID", c.name)
		}
	}

	// Valid root and fork combinations still succeed (sanity against the matrix).
	root := Node{Title: "Root", Prompt: "p", Agent: "claude", Dir: dir}
	if status, err := a.resolveNode(&root); err != nil || status != 0 {
		t.Fatalf("valid root: %d %v", status, err)
	}
	fork := Node{Title: "Child", Prompt: "p", Parent: "exists"}
	if status, err := a.resolveNode(&fork); err != nil || status != 0 {
		t.Fatalf("valid fork: %d %v", status, err)
	}
}

// ---------- 4. Agent launch-command matrix ----------

func TestShellQuoteMatrix(t *testing.T) {
	// Extends TestShellQuote with empty string and additional metacharacters.
	// Existing cases in this file remain the primary coverage for the rest.
	cases := map[string]string{
		"":                 "''",
		"plain":            "'plain'",
		"two words":        "'two words'",
		"don't":            `'don'\''t'`,
		"a'b'c":            `'a'\''b'\''c'`,
		"line1\nline2":     "'line1\nline2'",
		"ünïcode 🚗":        "'ünïcode 🚗'",
		"$HOME `id` \"x\"": "'$HOME `id` \"x\"'",
		"a;b|c&d":          "'a;b|c&d'",
		"$(rm -rf /)":      "'$(rm -rf /)'",
		"`echo hi`":        "'`echo hi`'",
		"end\\slash":       "'end\\slash'",
	}
	for in, want := range cases {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestAgentCommandClaudeMatrix(t *testing.T) {
	// Exact Claude command with and without title/model/effort. Every owned
	// Claude launch carries exactly one --ax-screen-reader (screen-reader default).
	full := &Node{
		Agent: "claude", SessionID: "uuid-1", Title: "My Session",
		Model: "opus", Effort: "high", Prompt: "hello world",
	}
	got, err := agentCommand(full, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1 claude --session-id uuid-1 --ax-screen-reader --remote-control 'My Session' --model 'opus' --effort 'high'`
	if got != want {
		t.Errorf("full claude =\n  %s\nwant\n  %s", got, want)
	}
	if strings.Count(got, "--ax-screen-reader") != 1 {
		t.Errorf("full claude must contain exactly one --ax-screen-reader, got %s", got)
	}

	// Title only (no model, no effort).
	titleOnly := &Node{Agent: "claude", SessionID: "u", Title: "T", Prompt: "p"}
	if got, _ := agentCommand(titleOnly, nil); got != `CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1 claude --session-id u --ax-screen-reader --remote-control 'T'` {
		t.Errorf("title-only claude = %s", got)
	}

	// Model only (empty title omits the remote-control argument value slot's
	// extra quoting path — title empty means the --remote-control flag still
	// appears but with no following quoted title; characterize current argv).
	modelOnly := &Node{Agent: "claude", SessionID: "u", Model: "sonnet", Prompt: "p"}
	got, _ = agentCommand(modelOnly, nil)
	// The first prompt is deliberately absent: owned Claude waits for its
	// bridge_status record and receives it through tmux after startup.
	// because empty Title skips the shellQuote(title) append only.
	wantModel := `CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1 claude --session-id u --ax-screen-reader --remote-control --model 'sonnet'`
	if got != wantModel {
		t.Errorf("model-only claude =\n  %s\nwant\n  %s", got, wantModel)
	}

	bare := &Node{Agent: "claude", SessionID: "uuid-2", Prompt: "p"}
	if got, _ := agentCommand(bare, nil); got != `CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1 claude --session-id uuid-2 --ax-screen-reader --remote-control` {
		t.Errorf("bare claude = %s", got)
	}
	for _, cmd := range []string{got, want, wantModel} {
		if strings.Contains(cmd, "hello world") || strings.HasSuffix(cmd, " 'p'") {
			t.Errorf("Claude launch leaked the deferred prompt into argv: %s", cmd)
		}
	}
}

func TestAgentCommandClaudeDisablesFeedbackSurvey(t *testing.T) {
	const suppression = "CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1"
	got, err := agentCommand(&Node{Agent: "claude", SessionID: "survey-off"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, suppression+" claude ") {
		t.Fatalf("owned Claude launch does not narrowly suppress the feedback survey: %q", got)
	}
	if strings.Count(got, suppression) != 1 {
		t.Fatalf("owned Claude launch must set the survey suppression exactly once: %q", got)
	}

	for _, agent := range []string{"pi", "opencode", "grok"} {
		cmd, err := agentCommand(&Node{Agent: agent, Prompt: "synthetic prompt"}, nil)
		if err != nil {
			t.Fatalf("agentCommand(%s): %v", agent, err)
		}
		if strings.Contains(cmd, "CLAUDE_CODE_") {
			t.Errorf("%s launch inherited a Claude-only environment setting: %q", agent, cmd)
		}
	}
}

func TestDeliverClaudeInitialPromptWaitsForBridgeAndTranscript(t *testing.T) {
	f := &fakeTmux{captureAfterEnter: "pane moved but that is not delivery proof"}
	a := newTestApp(t, f)
	a.claudeReadyTimeout = testReadyBudget
	a.claudeDeliveryTimeout = testDeliverBudget
	a.claudeInitialPoll = testInitialPoll
	n := &Node{ID: "claude-ready", Agent: "claude", SessionID: "sid-ready", Prompt: "long\ninitial prompt"}
	path := writeClaudeTranscript(t, a.home, n.SessionID)
	n.Transcript = path
	a.byID[n.ID] = n
	a.nodes = append(a.nodes, n)
	installPreparedClaudeHook(t, a, n)
	// The confirming turn must land after the paste, never before: the delivery
	// scan only counts turns appearing past its pre-paste watermark.
	f.appendOnEnter(t, path,
		`{"type":"user","timestamp":"2026-08-13T15:00:00Z","message":{"role":"user","content":"long\ninitial prompt"}}`)
	if got := a.deliverClaudeInitialPrompt(n); got != initialAcknowledged {
		t.Fatalf("delivery = %q, want acknowledged", got)
	}
	if !f.didSendEnter() {
		t.Fatal("ready Claude never received the deferred prompt")
	}
}

func TestDeliverClaudeInitialPromptFailureStates(t *testing.T) {
	t.Run("not ready sends nothing", func(t *testing.T) {
		f := &fakeTmux{}
		a := newTestApp(t, f)
		// The ready timeout IS the assertion here, so it stays short.
		a.claudeReadyTimeout = testTimeoutBudget
		a.claudeInitialPoll = testInitialPoll
		n := &Node{ID: "not-ready", Agent: "claude", SessionID: "sid", Prompt: "keep me"}
		writeClaudeTranscript(t, a.home, n.SessionID)
		if got := a.deliverClaudeInitialPrompt(n); got != initialNotSent {
			t.Fatalf("delivery = %q, want not_sent", got)
		}
		if f.didSendEnter() || containsSub(f.subcommands(), "load-buffer") {
			t.Fatal("prompt was sent before SessionStart")
		}
	})
	t.Run("pane movement is not confirmation", func(t *testing.T) {
		f := &fakeTmux{captureAfterEnter: "moving pane"}
		a := newTestApp(t, f)
		// SessionStart must succeed (generous), then the confirmation timeout is
		// the assertion (short) — nothing ever appends a matching turn.
		a.claudeReadyTimeout = testReadyBudget
		a.claudeDeliveryTimeout = testTimeoutBudget
		a.claudeInitialPoll = testInitialPoll
		n := &Node{ID: "unconfirmed", Agent: "claude", SessionID: "sid", Prompt: "keep me"}
		path := writeClaudeTranscript(t, a.home, n.SessionID)
		n.Transcript = path
		a.byID[n.ID] = n
		a.nodes = append(a.nodes, n)
		installPreparedClaudeHook(t, a, n)
		// A moved pane still confirms nothing — that is the assertion. What it
		// no longer is, is a failure: SessionStart arrived, so the missing turn
		// means the lazily written transcript has not caught up. The verdict
		// moves to the poller and, if it never arrives, to the outer bound
		// (claude_delivery_patience_test.go).
		if got := a.deliverClaudeInitialPrompt(n); got != initialUnconfirmed {
			t.Fatalf("delivery = %q, want unconfirmed after the confirmation timeout", got)
		}
		if msg := a.claudeLaunchError(n.ID); msg != "" {
			t.Fatalf("launch error = %q, want none: the pane proves nothing, but the hook did arrive", msg)
		}
		if !f.didSendEnter() {
			t.Fatal("test did not exercise submission")
		}
	})
}

func TestDeliverClaudeInitialPromptCanonicalNewlines(t *testing.T) {
	// AT-CR-01/02/04/05: only CR/LF/CRLF are canonicalized. Text differing
	// only by line endings confirms; a genuine mismatch and internal
	// whitespace do not. Non-confirmation is initialUnconfirmed rather than
	// initialNotSent — the paste happened and the launch is healthy, so the
	// wait passes to the poller; see claude_delivery_patience_test.go for the
	// outer bound that still turns it into an error.
	userTurn := func(text string) string {
		return fmt.Sprintf(`{"type":"user","timestamp":"2026-08-13T15:00:00Z","message":{"role":"user","content":%q}}`, text)
	}
	cases := []struct {
		at, name, prompt, turn string
		want                   initialDelivery
	}{
		{"AT-CR-01", "lf prompt vs cr turn", "long\ninitial prompt", "long\rinitial prompt", initialAcknowledged},
		{"AT-CR-02", "lf prompt vs crlf turn", "long\ninitial prompt", "long\r\ninitial prompt", initialAcknowledged},
		{"AT-CR-04", "different text does not confirm", "keep me", "keep me!", initialUnconfirmed},
		{"AT-CR-05", "repeated spaces are not collapsed", "a  b\n\nc", "a b\n\nc", initialUnconfirmed},
		{"AT-CR-05", "tabs are not collapsed", "a\t\tb", "a\tb", initialUnconfirmed},
		{"AT-CR-05", "single-line exact match", "hello", "hello", initialAcknowledged},
	}
	for _, tc := range cases {
		t.Run(tc.at+"/"+tc.name, func(t *testing.T) {
			f := &fakeTmux{captureAfterEnter: "pane moved but that is not delivery proof"}
			a := newTestApp(t, f)
			a.claudeReadyTimeout = testReadyBudget
			// The budget's meaning differs per case, and conflating the two is
			// what made this test flake: on an acknowledged case it is only a
			// race window (generous), on a non-confirming case it is the
			// assertion and the runtime (short). Either way the turn is on disk
			// before the first confirmation poll, so the verdict is decided by
			// the text, not by the clock.
			if tc.want == initialAcknowledged {
				a.claudeDeliveryTimeout = testDeliverBudget
			} else {
				a.claudeDeliveryTimeout = testTimeoutBudget
			}
			a.claudeInitialPoll = testInitialPoll
			n := &Node{ID: "claude-nl", Agent: "claude", SessionID: "sid-nl", Prompt: tc.prompt}
			path := writeClaudeTranscript(t, a.home, n.SessionID)
			n.Transcript = path
			a.byID[n.ID] = n
			a.nodes = append(a.nodes, n)
			installPreparedClaudeHook(t, a, n)
			f.appendOnEnter(t, path, userTurn(tc.turn))
			if got := a.deliverClaudeInitialPrompt(n); got != tc.want {
				t.Fatalf("delivery = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAgentCommandPiOpencodeMatrix(t *testing.T) {
	// Exact pi / opencode fallback commands; effort is not a supported flag on
	// either harness via agentCommand (characterize: Effort is ignored).
	// --ax-screen-reader is Claude-only and must never appear here.
	piFull := &Node{Agent: "pi", Model: "mistral/devstral-latest", Effort: "high", Prompt: "hello"}
	if got, err := agentCommand(piFull, nil); err != nil {
		t.Fatal(err)
	} else if got != `pi --model 'mistral/devstral-latest' 'hello'` {
		t.Errorf("pi+model+effort = %s (effort must not add a flag)", got)
	}
	if got, _ := agentCommand(piFull, nil); strings.Contains(got, "--effort") {
		t.Errorf("pi command must not pass --effort, got %s", got)
	}
	if got, _ := agentCommand(piFull, nil); strings.Contains(got, "--ax-screen-reader") {
		t.Errorf("pi command must not pass --ax-screen-reader, got %s", got)
	}

	piBare := &Node{Agent: "pi", Effort: "xhigh", Prompt: "p"}
	if got, _ := agentCommand(piBare, nil); got != `pi 'p'` {
		t.Errorf("bare pi = %s", got)
	}

	ocFull := &Node{Agent: "opencode", Model: "openai/gpt-5.5", Effort: "medium", Prompt: "hello"}
	if got, _ := agentCommand(ocFull, nil); got != `opencode --model 'openai/gpt-5.5' --prompt 'hello'` {
		t.Errorf("opencode+model = %s", got)
	}
	if got, _ := agentCommand(ocFull, nil); strings.Contains(got, "--effort") {
		t.Errorf("opencode command must not pass --effort, got %s", got)
	}
	if got, _ := agentCommand(ocFull, nil); strings.Contains(got, "--ax-screen-reader") {
		t.Errorf("opencode command must not pass --ax-screen-reader, got %s", got)
	}

	ocBare := &Node{Agent: "opencode", Prompt: "p"}
	if got, _ := agentCommand(ocBare, nil); got != `opencode --prompt 'p'` {
		t.Errorf("bare opencode = %s", got)
	}

	// grok legacy/forced-tmux fallback: -m and --reasoning-effort like ACP argv.
	gFull := &Node{Agent: "grok", Model: "grok-4.5", Effort: "low", Prompt: "hello"}
	if got, _ := agentCommand(gFull, nil); got != `grok -m 'grok-4.5' --reasoning-effort 'low' 'hello'` {
		t.Errorf("grok+model+effort = %s", got)
	}
	if got, _ := agentCommand(gFull, nil); strings.Contains(got, "--ax-screen-reader") {
		t.Errorf("grok command must not pass --ax-screen-reader, got %s", got)
	}
	gBare := &Node{Agent: "grok", Prompt: "p"}
	if got, _ := agentCommand(gBare, nil); got != `grok 'p'` {
		t.Errorf("bare grok = %s", got)
	}

	// Prompt quoting for the fallback path.
	tricky := &Node{Agent: "pi", Prompt: `don't run $(rm -rf /)`}
	if got, _ := agentCommand(tricky, nil); !strings.Contains(got, `'don'\''t run $(rm -rf /)'`) {
		t.Errorf("pi tricky prompt not inert: %s", got)
	}
}

func TestAgentCommandRejectsCodexAndUnknown(t *testing.T) {
	// codex uses app-server, not tmux agentCommand.
	if _, err := agentCommand(&Node{Agent: "codex", Prompt: "p"}, nil); err == nil {
		t.Error("agentCommand must reject codex")
	}
	// dsh has no tmux fallback on purpose: its ACP profile is the only launch
	// path scimux knows, and a bare `dsh <prompt>` is a different, interactive
	// program. Rejecting it here is the honest answer, not an omission.
	for _, agent := range []string{"dsh", "vibe", "copilot", "gemini", "", "Claude"} {
		if _, err := agentCommand(&Node{Agent: agent, Prompt: "p"}, nil); err == nil {
			t.Errorf("agentCommand must reject unknown agent %q", agent)
		}
	}
}

// ---------- 5. Launch-failure formatting / parsing matrix ----------

func TestLaunchFailReasonMatrix(t *testing.T) {
	const fallback = "the process exited immediately (no output); check the agent and --model options"

	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", fallback},
		{"only blanks", "  \n\t\n  ", fallback},
		{"one line", "API Error: model not found", "API Error: model not found"},
		{"one line padded", "  API Error: model not found  \n", "API Error: model not found"},
		{"two lines", "line-a\nline-b", "line-a / line-b"},
		{"three lines", "a\nb\nc", "a / b / c"},
		{"more than three keeps last three", "one\ntwo\nthree\nfour\nfive", "three / four / five"},
		{"blank lines ignored", "a\n\n  \nb\n\nc", "a / b / c"},
		{"surrounding whitespace", "\n  first  \n\n  second  \n", "first / second"},
		{"four with blanks", "keep1\n\nkeep2\n\nkeep3\n\nkeep4\n", "keep2 / keep3 / keep4"},
	}
	for _, c := range cases {
		if got := launchFailReason(c.in); got != c.want {
			t.Errorf("%s: launchFailReason(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

func TestWrapLaunchExactShape(t *testing.T) {
	cmd := `claude --session-id u --remote-control 'T' --model 'opus' 'hi'`
	w := wrapLaunch(cmd)

	// Original command verbatim first, then status capture and conditional hold.
	want := fmt.Sprintf(
		`%s; __ec=$?; if [ "$__ec" != 0 ]; then printf '\n%s (status %%d)\n' "$__ec"; sleep %d; fi`,
		cmd, launchFailSentinel, launchHoldSeconds,
	)
	if w != want {
		t.Errorf("wrapLaunch exact shape mismatch:\n got  %q\n want %q", w, want)
	}
	if !strings.HasPrefix(w, cmd+";") {
		t.Error("wrapper must run the original command first")
	}
	if !strings.Contains(w, `__ec=$?`) {
		t.Error("wrapper must capture exit status")
	}
	if !strings.Contains(w, `!= 0`) {
		t.Error("sentinel must be gated on non-zero status")
	}
	if !strings.Contains(w, launchFailSentinel) {
		t.Error("wrapper must include launchFailSentinel")
	}
	if launchHoldSeconds != 30 {
		t.Errorf("launchHoldSeconds = %d, want 30 (current hold window)", launchHoldSeconds)
	}
	if !strings.Contains(w, fmt.Sprintf("sleep %d", launchHoldSeconds)) {
		t.Errorf("wrapper must sleep launchHoldSeconds (%d)", launchHoldSeconds)
	}
	// No real shell execution — this is pure string characterization.
}

func TestShellQuote(t *testing.T) {
	cases := map[string]string{
		"plain":            "'plain'",
		"two words":        "'two words'",
		"don't":            `'don'\''t'`,
		"a'b'c":            `'a'\''b'\''c'`,
		"line1\nline2":     "'line1\nline2'",
		"ünïcode 🚗":        "'ünïcode 🚗'",
		"$HOME `id` \"x\"": "'$HOME `id` \"x\"'", // no expansion inside single quotes
	}
	for in, want := range cases {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestAgentCommand(t *testing.T) {
	claude := &Node{Agent: "claude", SessionID: "uuid-1", Title: "My Session", Model: "opus", Prompt: "hello world"}
	got, err := agentCommand(claude, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != `CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1 claude --session-id uuid-1 --ax-screen-reader --remote-control 'My Session' --model 'opus'` {
		t.Errorf("claude cmd = %s", got)
	}
	if strings.Count(got, "--ax-screen-reader") != 1 {
		t.Errorf("claude cmd must contain exactly one --ax-screen-reader, got %s", got)
	}

	claudeBare := &Node{Agent: "claude", SessionID: "uuid-2", Prompt: "p"}
	if got, _ := agentCommand(claudeBare, nil); got != `CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1 claude --session-id uuid-2 --ax-screen-reader --remote-control` {
		t.Errorf("bare claude cmd = %s", got)
	}

	// codex no longer launches over tmux — it is supervised through the codex
	// app-server bridge — so it has no tmux launch command line.
	codex := &Node{Agent: "codex", Model: "gpt-5.5", Effort: "high", Prompt: "sweep thresholds"}
	if _, err := agentCommand(codex, nil); err == nil {
		t.Error("agentCommand should reject codex (no tmux launch path)")
	}

	// A prompt containing shell metacharacters is absent from Claude's launch
	// argv entirely; it will later travel through tmux's literal paste buffer.
	tricky := &Node{Agent: "claude", SessionID: "u", Prompt: `don't run $(rm -rf /); echo "done"`}
	got, _ = agentCommand(tricky, nil)
	if strings.Contains(got, "rm -rf") || strings.Contains(got, "echo") {
		t.Errorf("deferred prompt leaked into Claude argv: %s", got)
	}
	if strings.Count(got, "--ax-screen-reader") != 1 {
		t.Errorf("tricky claude must still carry exactly one --ax-screen-reader, got %s", got)
	}

	if _, err := agentCommand(&Node{Agent: "gemini", Prompt: "p"}, nil); err == nil {
		t.Error("unknown agent must error")
	}
}

// The claude CLI accepts --effort <level> (low/medium/high/xhigh/max); scimux
// passes it when set, and omits it entirely otherwise (so a node with no effort
// launches exactly as before).
func TestAgentCommandClaudeEffort(t *testing.T) {
	n := &Node{Agent: "claude", SessionID: "u", Title: "T", Model: "claude-opus-4-8", Effort: "medium", Prompt: "hi"}
	got, _ := agentCommand(n, nil)
	if got != `CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1 claude --session-id u --ax-screen-reader --remote-control 'T' --model 'claude-opus-4-8' --effort 'medium'` {
		t.Errorf("claude+effort cmd = %s", got)
	}
	// No effort -> no --effort flag.
	n2 := &Node{Agent: "claude", SessionID: "u", Prompt: "hi"}
	if got, _ := agentCommand(n2, nil); strings.Contains(got, "--effort") {
		t.Errorf("effort-less claude cmd must omit --effort, got %s", got)
	}
	if got, _ := agentCommand(n2, nil); got != `CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1 claude --session-id u --ax-screen-reader --remote-control` {
		t.Errorf("effort-less claude cmd = %s", got)
	}
}

// A tmux launch is wrapped so that a process which exits before its interface
// is ready (a rejected --model, a bad flag) leaves its error on the pane long
// enough for awaitLaunch to read it, instead of the session vanishing into an
// unexplained dead node. The wrapper must run the original command verbatim
// first and must not touch the clean-exit path. First-prompt delivery is a
// later tmux paste and is intentionally outside this wrapper.
func TestWrapLaunchDiagnostics(t *testing.T) {
	cmd := `claude --session-id u --remote-control 'T' --model 'opus'`
	w := wrapLaunch(cmd)
	if !strings.HasPrefix(w, cmd+";") {
		t.Errorf("wrapper must run the original command first, got %q", w)
	}
	if !strings.Contains(w, launchFailSentinel) {
		t.Errorf("wrapper must emit the launch-failed sentinel, got %q", w)
	}
	// The sentinel is only printed on a non-zero exit — a clean exit must fall
	// through untouched (pane closes, session dies, exactly as before).
	if !strings.Contains(w, `!= 0`) {
		t.Errorf("wrapper must guard the sentinel behind a non-zero exit, got %q", w)
	}
}

// A fork of an old or adopted pi/opencode node whose stored Transport predates
// the field (empty → tmux) must stay on tmux, not silently flip to the ACP
// default derived from the agent name (finding 54).
func TestForkInheritsMigratedTransport(t *testing.T) {
	a := &app{byID: map[string]*Node{}, home: t.TempDir()}
	parent := &Node{ID: "root", Agent: "pi", Dir: a.home, Transport: ""}
	a.byID["root"] = parent

	child := &Node{Title: "T", Parent: "root", Prompt: "keep supervising over tmux"}
	if status, err := a.resolveNode(child); err != nil {
		t.Fatalf("resolveNode: %d %v", status, err)
	}
	if got := child.transport(); got != "tmux" {
		t.Errorf("fork of empty-Transport pi parent = %q, want tmux", got)
	}

	// A parent explicitly on ACP is inherited as ACP.
	a.byID["acproot"] = &Node{ID: "acproot", Agent: "pi", Dir: a.home, Transport: "acp"}
	acpChild := &Node{Title: "T", Parent: "acproot", Prompt: "p"}
	if status, err := a.resolveNode(acpChild); err != nil {
		t.Fatalf("resolveNode acp: %d %v", status, err)
	}
	if got := acpChild.transport(); got != "acp" {
		t.Errorf("fork of acp parent = %q, want acp", got)
	}
}

func TestUniqueID(t *testing.T) {
	a := &app{byID: map[string]*Node{}}
	cases := map[string]string{
		"Sweep thresholds for RQ2": "Sweep-thresholds-for-RQ2",
		"häßliche Umlaute":         "h-liche-Umlaute",
		"":                         "chat",
		"!!!":                      "chat",
		"--leading-dashes":         "leading-dashes",
		// A dot is tmux's window.pane target separator: a session named with one
		// is created but then unaddressable (capture/send/liveness all fail), so
		// the slug must never contain it. The title itself keeps the dot.
		"Review notes-design.md - 2": "Review-notes-design-md-2",
		"v2.0 baseline":              "v2-0-baseline",
	}
	for title, want := range cases {
		got := a.uniqueID(title, nil)
		if got != want {
			t.Errorf("uniqueID(%q) = %q, want %q", title, got, want)
		}
		if !tmuxsession.ValidName(got) {
			t.Errorf("uniqueID(%q) = %q is not a valid tmux session name", title, got)
		}
	}
	// Long titles are truncated.
	long := a.uniqueID(strings.Repeat("x", 100), nil)
	if len(long) > 40 {
		t.Errorf("long id not truncated: %d chars", len(long))
	}
	// Collisions get numeric suffixes.
	a.byID["demo"] = &Node{}
	if got := a.uniqueID("demo", nil); got != "demo-2" {
		t.Errorf("collision id = %q, want demo-2", got)
	}
	a.byID["demo-2"] = &Node{}
	if got := a.uniqueID("demo", nil); got != "demo-3" {
		t.Errorf("second collision id = %q, want demo-3", got)
	}
	// Unadopted tmux sessions reserve their names too (finding 11).
	if got := a.uniqueID("adopted", map[string]bool{"adopted": true}); got != "adopted-2" {
		t.Errorf("session-name collision id = %q, want adopted-2", got)
	}
}

func TestFirstWords(t *testing.T) {
	if got := firstWords("one two three four", 2); got != "one two" {
		t.Errorf("got %q", got)
	}
	if got := firstWords("short", 6); got != "short" {
		t.Errorf("got %q", got)
	}
	if got := firstWords("  spaced\n\tout  words ", 3); got != "spaced out words" {
		t.Errorf("got %q", got)
	}
}

func TestNewUUID(t *testing.T) {
	re := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		id, err := newUUID()
		if err != nil {
			t.Fatalf("newUUID: %v", err)
		}
		if !re.MatchString(id) {
			t.Fatalf("not a v4 uuid: %s", id)
		}
		if seen[id] {
			t.Fatalf("duplicate uuid: %s", id)
		}
		seen[id] = true
	}
}

// A failing RNG must surface as an error, not a zero/partial session id.
func TestNewUUIDRNGFailure(t *testing.T) {
	orig := randSource
	randSource = iotest.ErrReader(errors.New("rng down"))
	defer func() { randSource = orig }()
	if _, err := newUUID(); err == nil {
		t.Fatal("expected error when the RNG fails")
	}
}

func TestSessionArgFromCmdline(t *testing.T) {
	id := "12345678-1234-4234-8234-123456789abc"
	cases := [][]string{
		{"claude", "--resume", id},
		{"claude", "-r", id},
		{"claude", "--session-id", id, "hello"},
		{"sh", "-c", "claude --resume " + id},
		{"/bin/sh", "-c", "claude --model opus --session-id " + id + " 'prompt'"},
	}
	for _, args := range cases {
		if got := sessionArgFromCmdline(args); got != id {
			t.Errorf("sessionArgFromCmdline(%v) = %q, want %q", args, got, id)
		}
	}
	for _, args := range [][]string{
		{"claude", "--resume"},               // missing value
		{"claude", "--resume", "not-a-uuid"}, // bad value
		{"bash", "--norc"},                   // unrelated
		{"vim", "notes--resume plan.md"},     // substring red herring
		nil,
	} {
		if got := sessionArgFromCmdline(args); got != "" {
			t.Errorf("sessionArgFromCmdline(%v) = %q, want empty", args, got)
		}
	}
}

// resolveNode is the single validation/resolution step shared by
// handleNewNode's snapshot decision and createNode, so the two can never
// diverge; a request that fails any validation — including an unknown
// parent combined with an explicit codex agent — resolves to an error
// before any codex-history walk (findings 22, 25).
func TestResolveNode(t *testing.T) {
	dir := t.TempDir()
	a := &app{home: dir, byID: map[string]*Node{
		"cx": {ID: "cx", Agent: "codex", Model: "gpt-5.5", Effort: "high", Dir: dir},
		"cl": {ID: "cl", Agent: "claude", Dir: dir},
	}}
	os.WriteFile(filepath.Join(dir, "f"), []byte("x"), 0o644) // a file, not a dir

	ok := []struct {
		n        Node
		agent, d string
	}{
		{Node{Title: "T", Prompt: "p", Agent: "codex", Dir: dir}, "codex", dir},
		{Node{Title: "T", Prompt: "p", Parent: "cx"}, "codex", dir},                   // full inheritance
		{Node{Title: "T", Prompt: "p", Agent: "claude", Parent: "cx"}, "claude", dir}, // explicit beats inherited
		{Node{Title: "T"}, "claude", dir},                                             // defaults: claude, home, prompt from title
	}
	for _, c := range ok {
		if status, err := a.resolveNode(&c.n); err != nil {
			t.Errorf("resolveNode(%+v) failed: %d %v", c.n, status, err)
			continue
		}
		if c.n.Agent != c.agent || c.n.Dir != c.d {
			t.Errorf("resolved agent/dir = %q/%q, want %q/%q", c.n.Agent, c.n.Dir, c.agent, c.d)
		}
		if c.n.Description == "" || c.n.Prompt == "" {
			t.Errorf("resolved prompt/description must be populated, got %q/%q", c.n.Prompt, c.n.Description)
		}
	}
	// Inherited launch config, never the conversation (fresh-context fork).
	forked := Node{Title: "T", Prompt: "p", Parent: "cx"}
	a.resolveNode(&forked)
	if forked.Model != "gpt-5.5" || forked.Effort != "high" {
		t.Errorf("fork must inherit model/effort, got %q/%q", forked.Model, forked.Effort)
	}

	bad := []Node{
		{Prompt: "p"}, // empty title
		{Title: "T", Prompt: "p", Parent: "missing"},                           // unknown parent
		{Title: "T", Prompt: "p", Parent: "missing", Agent: "codex", Dir: dir}, // finding 25: must fail before any walk
		{Title: "T", Prompt: "p", Agent: "gemini"},                             // unknown agent
		{Title: "T", Prompt: "p", Dir: filepath.Join(dir, "nope")},             // missing dir
		{Title: "T", Prompt: "p", Dir: filepath.Join(dir, "f")},                // dir is a file
	}
	for _, n := range bad {
		if status, err := a.resolveNode(&n); err == nil || status != 400 {
			t.Errorf("resolveNode(%+v) = %d, %v; want 400 and error", n, status, err)
		}
	}
}

func TestResolveNodeTransport(t *testing.T) {
	dir := t.TempDir()
	a := &app{home: dir, byID: map[string]*Node{
		// A pi node adopted onto tmux (Transport pinned to "tmux"): its forks
		// must stay tmux, not flip to the agent-derived default.
		"pi-tmux": {ID: "pi-tmux", Agent: "pi", Transport: "tmux", Dir: dir},
	}}
	cases := []struct {
		n    Node
		want string
	}{
		{Node{Title: "T", Prompt: "p", Agent: "pi", Dir: dir}, "acp"},
		{Node{Title: "T", Prompt: "p", Agent: "opencode", Dir: dir}, "acp"},
		{Node{Title: "T", Prompt: "p", Agent: "grok", Dir: dir}, "acp"},
		{Node{Title: "T", Prompt: "p", Agent: "cursor", Dir: dir}, "acp"},
		{Node{Title: "T", Prompt: "p", Agent: "claude", Dir: dir}, "tmux"},
		{Node{Title: "T", Prompt: "p", Agent: "codex", Dir: dir}, "codex"},
		{Node{Title: "T", Prompt: "p", Agent: "muse", Dir: dir}, "muse"},
		{Node{Title: "T", Prompt: "p", Parent: "pi-tmux"}, "tmux"}, // fork inherits parent transport
	}
	for _, c := range cases {
		if status, err := a.resolveNode(&c.n); err != nil {
			t.Fatalf("resolveNode(%+v) failed: %d %v", c.n, status, err)
		}
		if c.n.Transport != c.want {
			t.Errorf("agent %q parent %q: transport = %q, want %q", c.n.Agent, c.n.Parent, c.n.Transport, c.want)
		}
	}
	// Migration: a stored record with no Transport field is treated as tmux.
	if got := (&Node{Agent: "pi"}).transport(); got != "tmux" {
		t.Errorf("absent transport = %q, want tmux (back-compat migration)", got)
	}
}

// Owned Claude launches always carry exactly one --ax-screen-reader, and the
// durable node marker is set only after a successful launch (before persist).
// Non-Claude agentCommand paths never receive the flag.
func TestAgentCommandClaudeAXScreenReaderOnce(t *testing.T) {
	variants := []*Node{
		{Agent: "claude", SessionID: "uuid-1", Title: "My Session", Model: "opus", Effort: "high", Prompt: "hello world"},
		{Agent: "claude", SessionID: "u", Title: "T", Prompt: "p"},
		{Agent: "claude", SessionID: "u", Model: "sonnet", Prompt: "p"},
		{Agent: "claude", SessionID: "uuid-2", Prompt: "p"},
		{Agent: "claude", SessionID: "u", Title: "T", Model: "claude-opus-4-8", Effort: "medium", Prompt: "hi"},
		{Agent: "claude", SessionID: "u", Prompt: `don't run $(rm -rf /); echo "done"`},
	}
	for _, n := range variants {
		got, err := agentCommand(n, nil)
		if err != nil {
			t.Fatalf("agentCommand(%+v): %v", n, err)
		}
		if c := strings.Count(got, "--ax-screen-reader"); c != 1 {
			t.Errorf("claude cmd must contain exactly one --ax-screen-reader (got %d): %s", c, got)
		}
		// Flag is a fixed option, not a remote-control value: it always sits
		// between --session-id and --remote-control.
		if !strings.Contains(got, "--session-id "+n.SessionID+" --ax-screen-reader --remote-control") {
			t.Errorf("flag placement wrong: %s", got)
		}
	}
	for _, n := range []*Node{
		{Agent: "pi", Prompt: "p"},
		{Agent: "opencode", Prompt: "p"},
		{Agent: "grok", Prompt: "p"},
	} {
		got, err := agentCommand(n, nil)
		if err != nil {
			t.Fatalf("agentCommand(%s): %v", n.Agent, err)
		}
		if strings.Contains(got, "--ax-screen-reader") {
			t.Errorf("%s command must not carry --ax-screen-reader: %s", n.Agent, got)
		}
	}
}

// launchNode is the authoritative seam: a successful owned Claude launch sets
// AXScreenReader before persist, and the spawned command carries the flag.
func TestLaunchNodeSetsAXScreenReaderForClaude(t *testing.T) {
	f := &fakeTmux{}
	a := newTestApp(t, f)
	n := &Node{
		ID: "ax-claude", Title: "AX", Prompt: "hi", Agent: "claude",
		Dir: a.home, SessionID: "sess-ax", CreatedAt: "2026-08-10T00:00:00Z",
	}
	if status, err := a.launchNode(n, nil); err != nil || status != 0 {
		t.Fatalf("launchNode: status=%d err=%v", status, err)
	}
	if !n.AXScreenReader {
		t.Fatal("successful Claude launch must set AXScreenReader=true before return")
	}
	// Persist recorded the marker (authoritative owned-Claude <=> ax true).
	var saw bool
	for _, r := range keyRecords(t, a.storePath) {
		if r.Type == "node" && r.Node != nil && r.Node.ID == "ax-claude" {
			saw = true
			if !r.Node.AXScreenReader {
				t.Fatal("persisted Claude node must have ax_screen_reader:true")
			}
		}
	}
	if !saw {
		t.Fatal("launchNode did not persist the node record")
	}
	// The tmux new-session command includes exactly one --ax-screen-reader.
	var launch string
	f.mu.Lock()
	for _, c := range f.calls {
		if len(c) >= 3 && c[2] == "new-session" {
			launch = strings.Join(c, " ")
		}
	}
	f.mu.Unlock()
	if c := strings.Count(launch, "--ax-screen-reader"); c != 1 {
		t.Errorf("new-session argv must contain exactly one --ax-screen-reader (got %d): %q", c, launch)
	}
}

// A launch that dies during awaitLaunch must not leave a published or persisted
// AX-marked node (marker is set only after the await gate).
func TestLaunchNodeFailureDoesNotMarkAX(t *testing.T) {
	f := &fakeTmux{capture: "API Error: bad flag\n" + launchFailSentinel + " (status 1)\n"}
	a := newTestApp(t, f)
	n := &Node{
		ID: "ax-fail", Title: "Fail", Prompt: "hi", Agent: "claude",
		Dir: a.home, SessionID: "sess-fail", CreatedAt: "2026-08-10T00:00:00Z",
	}
	if _, err := a.launchNode(n, nil); err == nil {
		t.Fatal("expected launch failure")
	}
	if n.AXScreenReader {
		t.Error("failed launch must not set AXScreenReader on the in-memory node")
	}
	for _, r := range keyRecords(t, a.storePath) {
		if r.Type == "node" {
			t.Fatalf("failed launch must not persist a node record, got %+v", r.Node)
		}
	}
}

// ---------- 6. Claude access to the node's attachment staging dir ----------
//
// Uploads stage at ~/.scimux/attachments/<node-id>/, which sits outside the
// workspace cwd. The per-launch --settings bundle grants the CLI tool access
// there (permissions.additionalDirectories) so every attached file does not
// prompt for out-of-workspace permission. It is deliberately not --add-dir:
// Claude 2.1.328+ asks a per-session trust question before the session
// starts for every untrusted --add-dir folder. n.Dir is already the process
// cwd and is never passed as an added directory. The agentCommand --add-dir
// plumbing below stays covered for callers that pass explicit dirs.

func fakeNewSessionArgv(f *fakeTmux) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.calls) - 1; i >= 0; i-- {
		c := f.calls[i]
		if len(c) >= 3 && c[2] == "new-session" {
			return strings.Join(c, " ")
		}
	}
	return ""
}

func TestClaudeLaunchAddsTheNodesAttachmentDir(t *testing.T) {
	f := &fakeTmux{}
	a := newTestApp(t, f)
	n := &Node{
		ID: "att-claude", Title: "Att", Prompt: "hi", Agent: "claude",
		Dir: a.home, SessionID: "sess-att", CreatedAt: "2026-08-10T00:00:00Z",
	}
	if status, err := a.launchNode(n, nil); err != nil || status != 0 {
		t.Fatalf("launchNode: status=%d err=%v", status, err)
	}
	wantDir := a.attachmentDir(n.ID)
	if wantDir != filepath.Join(a.attachmentsDir, n.ID) {
		t.Fatalf("attachmentDir(%q) = %q, want <attachmentsDir>/<id>", n.ID, wantDir)
	}
	launch := fakeNewSessionArgv(f)
	if strings.Contains(launch, "--add-dir") {
		t.Errorf("owned Claude launch must not pass --add-dir (it triggers a per-session trust prompt): %q", launch)
	}
	bundles, err := filepath.Glob(filepath.Join(a.claudeHooksDir(), "*", "settings.json"))
	if err != nil || len(bundles) != 1 {
		t.Fatalf("want exactly one hook settings file after one launch, got %v (err %v)", bundles, err)
	}
	if !strings.Contains(launch, "--settings "+shellQuote(bundles[0])) {
		t.Fatalf("launch does not pass the bundle settings %q: %q", bundles[0], launch)
	}
	got := grantedClaudeDirs(t, readClaudeSettingsFile(t, bundles[0]))
	if want := []string{wantDir}; !reflect.DeepEqual(got, want) {
		t.Errorf("settings grant = %v, want %v", got, want)
	}
	st, err := os.Stat(wantDir)
	if err != nil || !st.IsDir() {
		t.Fatalf("attachment dir must exist before launch: %v", err)
	}
	if st.Mode().Perm()&0o077 != 0 {
		t.Errorf("attachment dir mode = %v, want owner-only", st.Mode().Perm())
	}
}

func TestAddDirIsEmittedExactlyOnce(t *testing.T) {
	dir := "/tmp/scimux-attachments/chat"
	variants := []*Node{
		{Agent: "claude", SessionID: "uuid-1", Title: "My Session", Model: "opus", Effort: "high", Prompt: "hello world"},
		{Agent: "claude", SessionID: "u", Title: "T", Prompt: "p"},
		{Agent: "claude", SessionID: "u", Model: "sonnet", Prompt: "p"},
		{Agent: "claude", SessionID: "uuid-2", Prompt: "p"},
		{Agent: "claude", SessionID: "u", Title: "T", Model: "claude-opus-4-8", Effort: "medium", Prompt: "hi"},
		{Agent: "claude", SessionID: "u", Prompt: `don't run $(rm -rf /); echo "done"`},
	}
	for _, n := range variants {
		got, err := agentCommand(n, []string{dir})
		if err != nil {
			t.Fatalf("agentCommand(%+v): %v", n, err)
		}
		if c := strings.Count(got, "--add-dir"); c != 1 {
			t.Errorf("claude cmd must contain exactly one --add-dir (got %d): %s", c, got)
		}
		if !strings.Contains(got, "--add-dir "+shellQuote(dir)) {
			t.Errorf("claude cmd missing quoted --add-dir value: %s", got)
		}
	}
}

func TestFlagOrderKeepsAnEmptyTitleUnambiguous(t *testing.T) {
	dir := "/tmp/scimux-attachments/chat"
	quotedDir := shellQuote(dir)

	titled := &Node{Agent: "claude", SessionID: "u", Title: "My Title", Prompt: "the prompt"}
	got, err := agentCommand(titled, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	wantTitled := `CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1 claude --session-id u --ax-screen-reader --remote-control 'My Title' --add-dir ` + quotedDir
	if got != wantTitled {
		t.Errorf("titled =\n  %s\nwant\n  %s", got, wantTitled)
	}

	// Empty title: --remote-control still appears with no value. --add-dir and
	// its path sit after that flag (not before it, and not as its value).
	bare := &Node{Agent: "claude", SessionID: "u", Prompt: "the prompt"}
	got, err = agentCommand(bare, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	wantBare := `CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1 claude --session-id u --ax-screen-reader --remote-control --add-dir ` + quotedDir
	if got != wantBare {
		t.Errorf("empty title =\n  %s\nwant\n  %s", got, wantBare)
	}

	full := &Node{Agent: "claude", SessionID: "u", Title: "My Title", Model: "opus", Effort: "high", Prompt: "the prompt"}
	got, err = agentCommand(full, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	wantFull := `CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1 claude --session-id u --ax-screen-reader --remote-control 'My Title' --model 'opus' --effort 'high' --add-dir ` + quotedDir
	if got != wantFull {
		t.Errorf("title+model+effort =\n  %s\nwant\n  %s", got, wantFull)
	}

	// Empty title + model: --add-dir still follows the remote-control pair
	// (here separated by --model).
	modelOnly := &Node{Agent: "claude", SessionID: "u", Model: "sonnet", Prompt: "the prompt"}
	got, err = agentCommand(modelOnly, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	wantModel := `CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1 claude --session-id u --ax-screen-reader --remote-control --model 'sonnet' --add-dir ` + quotedDir
	if got != wantModel {
		t.Errorf("empty title+model =\n  %s\nwant\n  %s", got, wantModel)
	}

	for name, cmd := range map[string]string{"titled": wantTitled, "empty title": wantBare, "full": wantFull, "empty+model": wantModel} {
		iRC := strings.Index(cmd, "--remote-control")
		iAdd := strings.Index(cmd, "--add-dir ")
		if iRC < 0 || iAdd < 0 || iRC >= iAdd || strings.Contains(cmd, "the prompt") {
			t.Errorf("%s: want --remote-control then --add-dir and no prompt, got %s", name, cmd)
		}
	}
}

func TestClaudePromptIsDeferredOutsideLaunchArguments(t *testing.T) {
	n := &Node{Agent: "claude", SessionID: "u", Title: "T", Model: "opus", Prompt: "hello world"}
	got, err := agentCommand(n, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, n.Prompt) {
		t.Errorf("without --add-dir, prompt leaked into argv: %s", got)
	}
	if strings.Contains(got, "--add-dir") {
		t.Errorf("nil addDirs must omit --add-dir: %s", got)
	}

	dir := "/tmp/scimux-attachments/n"
	got, err = agentCommand(n, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "--add-dir "+shellQuote(dir)) {
		t.Errorf("with addDirs, missing --add-dir: %s", got)
	}
	if strings.Contains(got, n.Prompt) {
		t.Errorf("with --add-dir, prompt leaked into argv: %s", got)
	}
}

func TestNonClaudeAgentsAreUnchanged(t *testing.T) {
	cases := []struct {
		n    *Node
		want string
	}{
		{&Node{Agent: "pi", Model: "mistral/devstral-latest", Prompt: "hello"}, `pi --model 'mistral/devstral-latest' 'hello'`},
		{&Node{Agent: "opencode", Model: "openai/gpt-5.5", Prompt: "hello"}, `opencode --model 'openai/gpt-5.5' --prompt 'hello'`},
		{&Node{Agent: "grok", Model: "grok-4.5", Effort: "low", Prompt: "hello"}, `grok -m 'grok-4.5' --reasoning-effort 'low' 'hello'`},
	}
	extra := []string{"/should/not/appear"}
	for _, c := range cases {
		gotNil, err := agentCommand(c.n, nil)
		if err != nil {
			t.Fatalf("%s nil: %v", c.n.Agent, err)
		}
		if gotNil != c.want {
			t.Errorf("%s with nil =\n  %s\nwant\n  %s", c.n.Agent, gotNil, c.want)
		}
		gotExtra, err := agentCommand(c.n, extra)
		if err != nil {
			t.Fatalf("%s extra: %v", c.n.Agent, err)
		}
		if gotExtra != c.want {
			t.Errorf("%s with addDirs must be byte-identical, got %s", c.n.Agent, gotExtra)
		}
		if strings.Contains(gotExtra, "--add-dir") {
			t.Errorf("%s must not emit --add-dir, got %s", c.n.Agent, gotExtra)
		}
	}
	if _, err := agentCommand(&Node{Agent: "codex", Prompt: "p"}, nil); err == nil {
		t.Error("codex must still be rejected")
	}
	if _, err := agentCommand(&Node{Agent: "codex", Prompt: "p"}, extra); err == nil {
		t.Error("codex must still be rejected with addDirs")
	}
}

func TestANodeWithNoAttachmentsDirConfiguredOmitsTheFlag(t *testing.T) {
	f := &fakeTmux{}
	a := newTestApp(t, f)
	a.attachmentsDir = ""
	n := &Node{
		ID: "no-att", Title: "T", Prompt: "hi", Agent: "claude",
		Dir: a.home, SessionID: "sess-no", CreatedAt: "2026-08-10T00:00:00Z",
	}
	if status, err := a.launchNode(n, nil); err != nil || status != 0 {
		t.Fatalf("launchNode: status=%d err=%v", status, err)
	}
	launch := fakeNewSessionArgv(f)
	if strings.Contains(launch, "--add-dir") {
		t.Errorf("empty attachmentsDir must omit --add-dir, got %q", launch)
	}

	// Empty or blank paths must never reach the CLI, even if a caller passes them.
	n2 := &Node{Agent: "claude", SessionID: "u", Title: "T", Prompt: "p"}
	for _, dirs := range [][]string{nil, {}, {""}, {"", ""}, {"  "}} {
		got, err := agentCommand(n2, dirs)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got, "--add-dir") {
			t.Errorf("addDirs=%#v must omit --add-dir, got %s", dirs, got)
		}
	}
}

func TestTheDirectoryExistsBeforeLaunch(t *testing.T) {
	f := &fakeTmux{}
	a := newTestApp(t, f)
	n := &Node{
		ID: "mkdir-claude", Title: "T", Prompt: "hi", Agent: "claude",
		Dir: a.home, SessionID: "sess-mkdir", CreatedAt: "2026-08-10T00:00:00Z",
	}
	dir := a.attachmentDir(n.ID)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("attachment dir should not exist before launch: %v", err)
	}
	if status, err := a.launchNode(n, nil); err != nil || status != 0 {
		t.Fatalf("launchNode: status=%d err=%v", status, err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("attachment dir must exist after launch: %v", err)
	}
}

// countingProc is a procManager test double that records Launch/Send/Kill.
type countingProc struct {
	stubProc
	launches                                  int
	kills                                     int
	clears                                    int
	interrupts                                int
	lastID                                    string
	lastAgent, lastDir, lastModel, lastEffort string
	lastSend                                  string
	launchSID                                 string
	launchErr                                 error
	killErr                                   error
	peekText                                  string
}

func (c *countingProc) Peek(string) string {
	if c.peekText != "" {
		return c.peekText
	}
	return ""
}

func (c *countingProc) Launch(nodeID, agent, dir, model, effort string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.launches++
	c.lastID, c.lastAgent, c.lastDir, c.lastModel, c.lastEffort = nodeID, agent, dir, model, effort
	c.hasSession = c.launchErr == nil
	if c.launchErr != nil {
		return "", c.launchErr
	}
	if c.launchSID == "" {
		return "muse-sid", nil
	}
	return c.launchSID, nil
}

func (c *countingProc) Kill(nodeID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.kills++
	c.hasSession = false
	c.lastID = nodeID
	return c.killErr
}

func (c *countingProc) Clear(nodeID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clears++
	c.lastID = nodeID
	return nil
}

func (c *countingProc) Interrupt(nodeID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.interrupts++
	c.lastID = nodeID
	return nil
}

func (c *countingProc) Send(nodeID, text string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sendCalls++
	c.lastID = nodeID
	c.lastSend = text
	if c.sendHook != nil {
		c.sendHook(&c.stubProc)
	}
	return c.sendErr
}

func TestResolveNodeAcceptsMuse(t *testing.T) {
	dir := t.TempDir()
	a := &app{home: dir, byID: map[string]*Node{}}
	n := Node{Title: "M", Prompt: "p", Agent: "muse", Dir: dir}
	if status, err := a.resolveNode(&n); err != nil {
		t.Fatalf("resolveNode muse: %d %v", status, err)
	}
	if n.Agent != "muse" || n.Transport != "muse" {
		t.Fatalf("muse node = agent=%q transport=%q, want muse/muse", n.Agent, n.Transport)
	}
}

func TestResolveNodeForcesMuseTransport(t *testing.T) {
	dir := t.TempDir()
	a := &app{home: dir, byID: map[string]*Node{}}
	n := Node{Title: "M", Prompt: "p", Agent: "muse", Transport: "acp", Dir: dir}
	if _, err := a.resolveNode(&n); err != nil {
		t.Fatal(err)
	}
	if n.Transport != "muse" {
		t.Fatalf("agent muse kept transport %q, want muse", n.Transport)
	}
	other := Node{Title: "P", Prompt: "p", Agent: "pi", Transport: "muse", Dir: dir}
	if _, err := a.resolveNode(&other); err != nil {
		t.Fatal(err)
	}
	if other.Transport == "muse" {
		t.Fatal("non-muse agent must not keep a client-supplied muse transport")
	}
}

func TestMuseSameAgentForkInheritsModelAndTransport(t *testing.T) {
	dir := t.TempDir()
	a := &app{home: dir, byID: map[string]*Node{
		"m1": {ID: "m1", Agent: "muse", Model: "std-1", Effort: "high", Transport: "muse", Dir: dir, LaneID: "L"},
	}}
	child := Node{Title: "Fork", Prompt: "fresh", Parent: "m1"}
	if _, err := a.resolveNode(&child); err != nil {
		t.Fatal(err)
	}
	if child.Agent != "muse" || child.Transport != "muse" || child.Model != "std-1" || child.Effort != "high" {
		t.Fatalf("same-agent muse fork = %+v", child)
	}
}

func TestMuseCrossAgentForkDoesNotInherit(t *testing.T) {
	dir := t.TempDir()
	a := &app{home: dir, byID: map[string]*Node{
		"cx": {ID: "cx", Agent: "codex", Model: "gpt-5.5", Effort: "high", Transport: "codex", Dir: dir, LaneID: "L"},
		"m1": {ID: "m1", Agent: "muse", Model: "std-1", Transport: "muse", Dir: dir, LaneID: "L"},
	}}
	toMuse := Node{Title: "T", Prompt: "p", Parent: "cx", Agent: "muse"}
	if _, err := a.resolveNode(&toMuse); err != nil {
		t.Fatal(err)
	}
	if toMuse.Transport != "muse" || toMuse.Model != "" || toMuse.Effort != "" {
		t.Fatalf("switch-to-muse inherited model/transport: %+v", toMuse)
	}
	away := Node{Title: "T", Prompt: "p", Parent: "m1", Agent: "claude"}
	if _, err := a.resolveNode(&away); err != nil {
		t.Fatal(err)
	}
	if away.Model != "" || away.Transport != "tmux" {
		t.Fatalf("switch-from-muse carried muse model/transport: model=%q transport=%q", away.Model, away.Transport)
	}
}

func enableMuseConsent(t *testing.T, a *app) {
	t.Helper()
	s := a.settings()
	s.MuseApprovalJudgeConsent = true
	if err := a.saveSettings(s); err != nil {
		t.Fatal(err)
	}
}

func TestCreateMuseNodeLaunchesAndDeliversPrompt(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	installMuseTestAuthority(t, a)
	proc := &countingProc{launchSID: "sid-muse"}
	a.testProc = proc
	n := &Node{Title: "Muse chat", Prompt: "hello muse", Agent: "muse", Dir: a.home}
	status, _, err := a.createNode(n, nil)
	if err != nil || status != 0 {
		t.Fatalf("createNode: status=%d err=%v", status, err)
	}
	if n.Agent != "muse" || n.Transport != "muse" {
		t.Fatalf("stored identity = agent=%q transport=%q", n.Agent, n.Transport)
	}
	if n.SessionID != "sid-muse" {
		t.Fatalf("session id = %q", n.SessionID)
	}
	if proc.launches != 1 {
		t.Fatalf("launches = %d, want 1", proc.launches)
	}
	// Named rather than compared against n.Model: the launch model and the
	// durable model are deliberately no longer the same value, since this node
	// asked for the current default and must keep asking
	// (TestMuseLaunchDoesNotPinTheResolvedModelInTheDurableNode).
	if proc.lastAgent != "muse" || proc.lastModel != "std-1" {
		t.Fatalf("launch args agent=%q model=%q, want muse/std-1", proc.lastAgent, proc.lastModel)
	}
	if proc.sendCalls != 1 || proc.lastSend != "hello muse" {
		t.Fatalf("initial send = %d %q", proc.sendCalls, proc.lastSend)
	}
	if a.byID[n.ID] == nil {
		t.Fatal("created muse node was not published")
	}
}

func TestCreateMuseNodeRollsBackWhenPersistFails(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	installMuseTestAuthority(t, a)
	proc := &countingProc{launchSID: "sid-rb"}
	a.testProc = proc
	a.storePath = filepath.Join(t.TempDir(), "nodes.jsonl")
	if err := os.Mkdir(a.storePath, 0o700); err != nil {
		t.Fatal(err)
	}
	n := &Node{Title: "Rollback", Prompt: "p", Agent: "muse", Dir: a.home}
	status, _, err := a.createNode(n, nil)
	if err == nil || status != 500 {
		t.Fatalf("createNode persist failure: status=%d err=%v", status, err)
	}
	if proc.launches != 1 {
		t.Fatalf("launches = %d, want 1 (manager succeeded)", proc.launches)
	}
	if proc.kills != 1 {
		t.Fatalf("kills = %d, want 1 (rollback)", proc.kills)
	}
	if proc.sendCalls != 0 {
		t.Fatalf("initial prompt was delivered after persist failure: %d", proc.sendCalls)
	}
	if a.byID[n.ID] != nil {
		t.Fatal("partially launched muse node remained published")
	}
}

func TestCreateMuseNodeLaunchFailureDoesNotPublish(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	installMuseTestAuthority(t, a)
	proc := &countingProc{launchErr: errors.New("spawn refused")}
	a.testProc = proc
	n := &Node{Title: "Fail", Prompt: "p", Agent: "muse", Dir: a.home}
	status, _, err := a.createNode(n, nil)
	if err == nil || status == 0 {
		t.Fatal("launch failure succeeded")
	}
	if proc.launches != 1 {
		t.Fatalf("launches = %d", proc.launches)
	}
	if proc.sendCalls != 0 {
		t.Fatal("prompt delivered despite launch failure")
	}
	if a.byID[n.ID] != nil {
		t.Fatal("failed muse node was published")
	}
}

func installMuseTestAuthority(t *testing.T, a *app) {
	t.Helper()
	enableMuseConsent(t, a)
	a.museCatalog = func(context.Context) ([]muse.Model, error) {
		return []muse.Model{
			{ID: "std-1", Label: "Standard One", IsDefault: true},
			{ID: "disc-1", Label: "Discounted One"},
			{ID: "unk-1", Label: "Unknown One"},
		}, nil
	}
	a.museClassify = func(id string) string {
		switch id {
		case "std-1":
			return museTierStandard
		case "disc-1":
			return museTierDiscounted
		}
		return museTierUnknown
	}
}

func TestCreateMuseNodeDeniedWithoutConsent(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &countingProc{launchSID: "should-not-spawn"}
	a.testProc = proc
	n := &Node{Title: "No consent", Prompt: "p", Agent: "muse", Dir: a.home}
	status, _, err := a.createNode(n, nil)
	if err == nil || status < 400 || status > 499 {
		t.Fatalf("denied consent: status=%d err=%v, want 4xx", status, err)
	}
	if !strings.Contains(err.Error(), "consent") {
		t.Fatalf("denial message %q should name consent", err)
	}
	if proc.launches != 0 || proc.sendCalls != 0 {
		t.Fatalf("spawned or delivered without consent: launches=%d sends=%d", proc.launches, proc.sendCalls)
	}
	if a.byID[n.ID] != nil {
		t.Fatal("denied muse node was published")
	}
	if a.sessionLogExists(n.ID) {
		t.Fatal("denied muse launch created a session log")
	}
}

func TestCreateMuseLaunchPolicy(t *testing.T) {
	type setup func(*app)
	cases := []struct {
		name    string
		model   string
		parent  *Node
		setup   setup
		wantOK  bool
		wantMod string
	}{
		{
			name:   "standard default when none requested",
			setup:  func(a *app) { installMuseTestAuthority(t, a) },
			wantOK: true, wantMod: "std-1",
		},
		{
			name:   "explicit discounted",
			model:  "disc-1",
			setup:  func(a *app) { installMuseTestAuthority(t, a) },
			wantOK: true, wantMod: "disc-1",
		},
		{
			name:  "unknown tier rejected",
			model: "unk-1",
			setup: func(a *app) { installMuseTestAuthority(t, a) },
		},
		{
			name:  "forged id rejected",
			model: "forged-id",
			setup: func(a *app) { installMuseTestAuthority(t, a) },
		},
		{
			name: "empty catalog rejected",
			setup: func(a *app) {
				enableMuseConsent(t, a)
				a.museCatalog = func(context.Context) ([]muse.Model, error) { return nil, nil }
				a.museClassify = func(string) string { return museTierStandard }
			},
		},
		{
			name: "probe failure rejected",
			setup: func(a *app) {
				enableMuseConsent(t, a)
				a.museCatalog = func(context.Context) ([]muse.Model, error) { return nil, errors.New("probe") }
				a.museClassify = func(string) string { return museTierStandard }
			},
		},
		{
			name: "production empty authority rejected",
			setup: func(a *app) {
				enableMuseConsent(t, a)
				a.museCatalog = func(context.Context) ([]muse.Model, error) {
					return []muse.Model{{ID: "std-1", Label: "Looks standard", IsDefault: true}}, nil
				}
			},
		},
		{
			name: "no standard does not default to discounted",
			setup: func(a *app) {
				enableMuseConsent(t, a)
				a.museCatalog = func(context.Context) ([]muse.Model, error) {
					return []muse.Model{{ID: "disc-1", Label: "Only discounted", IsDefault: true}}, nil
				}
				a.museClassify = func(string) string { return museTierDiscounted }
			},
		},
		{
			name: "malformed ids skipped then fail closed",
			setup: func(a *app) {
				enableMuseConsent(t, a)
				a.museCatalog = func(context.Context) ([]muse.Model, error) {
					return []muse.Model{{ID: " "}, {ID: ""}, {ID: "\n"}}, nil
				}
				a.museClassify = func(string) string { return museTierStandard }
			},
		},
		{
			name:  "conflicting duplicate not launchable",
			model: "std-1",
			setup: func(a *app) {
				enableMuseConsent(t, a)
				a.museCatalog = func(context.Context) ([]muse.Model, error) {
					return []muse.Model{
						{ID: "std-1", Label: "A"},
						{ID: "std-1", Label: "B"},
					}, nil
				}
				a.museClassify = func(string) string { return museTierStandard }
			},
		},
		{
			name:   "stale inherited fork id rejected",
			parent: &Node{ID: "old", Agent: "muse", Model: "retired-1", Transport: "muse"},
			setup:  func(a *app) { installMuseTestAuthority(t, a) },
		},
		{
			name: "first authoritative standard in catalog order",
			setup: func(a *app) {
				enableMuseConsent(t, a)
				a.museCatalog = func(context.Context) ([]muse.Model, error) {
					return []muse.Model{
						{ID: "disc-1", Label: "D"},
						{ID: "std-a", Label: "A"},
						{ID: "std-b", Label: "B"},
					}, nil
				}
				a.museClassify = func(id string) string {
					if strings.HasPrefix(id, "std-") {
						return museTierStandard
					}
					return museTierDiscounted
				}
			},
			wantOK: true, wantMod: "std-a",
		},
		{
			name: "prefer catalog standard marked default",
			setup: func(a *app) {
				enableMuseConsent(t, a)
				a.museCatalog = func(context.Context) ([]muse.Model, error) {
					return []muse.Model{
						{ID: "std-a", Label: "A"},
						{ID: "std-b", Label: "B", IsDefault: true},
					}, nil
				}
				a.museClassify = func(string) string { return museTierStandard }
			},
			wantOK: true, wantMod: "std-b",
		},
		{
			name: "consent false still zero spawn",
			setup: func(a *app) {
				a.museCatalog = func(context.Context) ([]muse.Model, error) {
					return []muse.Model{{ID: "std-1", IsDefault: true}}, nil
				}
				a.museClassify = func(string) string { return museTierStandard }
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestApp(t, &fakeTmux{})
			if tc.parent != nil {
				tc.parent.Dir = a.home
				a.byID[tc.parent.ID] = tc.parent
			}
			tc.setup(a)
			proc := &countingProc{launchSID: "pol"}
			a.testProc = proc
			n := &Node{Title: "P", Prompt: "p", Agent: "muse", Model: tc.model, Dir: a.home}
			if tc.parent != nil {
				n.Parent = tc.parent.ID
				n.Agent = ""
			}
			status, _, err := a.createNode(n, nil)
			if tc.wantOK {
				if err != nil || status != 0 {
					t.Fatalf("status=%d err=%v", status, err)
				}
				if proc.launches != 1 {
					t.Fatalf("launches=%d, want 1", proc.launches)
				}
				if proc.lastModel != tc.wantMod {
					t.Fatalf("launched model=%q, want %q (must not send a tier)", proc.lastModel, tc.wantMod)
				}
				return
			}
			if err == nil || status < 400 {
				t.Fatalf("wanted rejection, status=%d err=%v launches=%d", status, err, proc.launches)
			}
			if proc.launches != 0 || proc.sendCalls != 0 {
				t.Fatalf("rejected case spawned: launches=%d sends=%d", proc.launches, proc.sendCalls)
			}
			if a.byID[n.ID] != nil {
				t.Fatal("rejected node was published")
			}
		})
	}
}

func TestCreateMuseNodeDeniedWithoutConsentHTTP(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	proc := &countingProc{}
	a.testProc = proc
	rec := newNode(a, `{"title":"No","prompt":"p","agent":"muse","dir":"`+a.home+`"}`)
	if rec.Code < 400 || rec.Code > 499 {
		t.Fatalf("HTTP without consent = %d %s, want 4xx", rec.Code, rec.Body)
	}
	if proc.launches != 0 {
		t.Fatalf("HTTP path spawned without consent: %d", proc.launches)
	}
}

func TestExplicitMuseTransportSurvivesReload(t *testing.T) {
	data := t.TempDir()
	store := filepath.Join(data, "nodes.jsonl")
	line := `{"type":"node","node":{"id":"m1","title":"M","prompt":"p","agent":"muse","dir":"/tmp","transport":"muse","created_at":"2026-07-14T00:00:00Z"}}` + "\n"
	if err := os.WriteFile(store, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := NewApp(Config{Home: t.TempDir(), DataDir: data})
	if err != nil {
		t.Fatal(err)
	}
	n := a.byID["m1"]
	if n == nil {
		t.Fatal("reload dropped the muse node")
	}
	if n.Agent != "muse" || n.Transport != "muse" || n.transport() != "muse" {
		t.Fatalf("reloaded identity = agent=%q transport=%q migrated=%q", n.Agent, n.Transport, n.transport())
	}
	if a.proc(n) == nil {
		t.Fatal("reloaded muse node did not dispatch to the Muse manager")
	}
	if _, ok := a.proc(n).(museManager); !ok {
		t.Fatalf("reloaded muse node dispatched to %T", a.proc(n))
	}
}

// durableNodeModel replays what a restart would see: the model field of the
// last node record written for id. The in-memory node is not the oracle here,
// because the pin this test is about outlives the process.
func durableNodeModel(t *testing.T, a *app, id string) string {
	t.Helper()
	b, err := os.ReadFile(a.storePath)
	if err != nil {
		t.Fatal(err)
	}
	model, seen := "", false
	for _, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec storeRecord
		if json.Unmarshal([]byte(line), &rec) != nil || rec.Type != "node" || rec.Node == nil || rec.Node.ID != id {
			continue
		}
		model, seen = rec.Node.Model, true
	}
	if !seen {
		t.Fatalf("no node record for %s in the store", id)
	}
	return model
}

// Launching resolves a concrete muse model id, and that resolution is a fact
// about this launch, not about the node. Claude already keeps the family alias
// in the durable record and hands the concrete id to a launch-only copy; muse
// wrote the resolved id back. A node that asked for "whatever is current"
// would then be pinned forever to the id that happened to be current once, and
// when that id leaves the catalog every relaunch and every fork of it fails
// with errMuseModelNotLaunchable -- where an empty Model would simply have
// resolved again.
func TestMuseLaunchDoesNotPinTheResolvedModelInTheDurableNode(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	installMuseTestAuthority(t, a)
	proc := &countingProc{launchSID: "sid-muse"}
	a.testProc = proc
	n := &Node{Title: "Current default", Prompt: "p", Agent: "muse", Dir: a.home}
	if status, _, err := a.createNode(n, nil); err != nil || status != 0 {
		t.Fatalf("createNode: status=%d err=%v", status, err)
	}
	// The launch still gets the concrete id: not pinning it must not become
	// "the tier gate never ran".
	if proc.lastModel != "std-1" {
		t.Fatalf("launched with model %q, want the resolved std-1", proc.lastModel)
	}
	if n.Model != "" {
		t.Fatalf("in-memory node pinned to %q; it asked for the current default", n.Model)
	}
	if got := durableNodeModel(t, a, n.ID); got != "" {
		t.Fatalf("store pinned the node to %q; a restart would inherit that pin", got)
	}
}

// The other half: an explicit choice is the user's, and it survives verbatim.
func TestMuseLaunchKeepsAnExplicitModelChoice(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	installMuseTestAuthority(t, a)
	proc := &countingProc{launchSID: "sid-muse"}
	a.testProc = proc
	n := &Node{Title: "Chosen", Prompt: "p", Agent: "muse", Dir: a.home, Model: "disc-1"}
	if status, _, err := a.createNode(n, nil); err != nil || status != 0 {
		t.Fatalf("createNode: status=%d err=%v", status, err)
	}
	if proc.lastModel != "disc-1" {
		t.Fatalf("launched with model %q, want disc-1", proc.lastModel)
	}
	if n.Model != "disc-1" {
		t.Fatalf("in-memory node model = %q, want disc-1", n.Model)
	}
	if got := durableNodeModel(t, a, n.ID); got != "disc-1" {
		t.Fatalf("store model = %q, want disc-1", got)
	}
}

func TestLaunchNodeRefusesPrivateHistoryOnLegacyProcessManager(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	private := false
	n := &Node{ID: "legacy-private", Agent: "claude", Title: "Private", Prompt: "synthetic", Dir: a.home}
	status, err := a.launchNodeFor(n, &stubProc{}, true, &private)
	if status != 503 || err == nil || !strings.Contains(err.Error(), "refusing disk logging") {
		t.Fatalf("legacy private launch = %d, %v", status, err)
	}
}

func TestLaunchNodeFailsClosedWhenClaudeHistoryPolicyCannotBeRead(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	a.geniesPath = filepath.Join(t.TempDir(), "malformed-genies.json")
	if err := os.WriteFile(a.geniesPath, []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	n := &Node{ID: "policy-unavailable", Agent: "claude", Title: "Synthetic", Prompt: "synthetic", Dir: a.home}
	status, err := a.launchNodeFor(n, nil, true, nil)
	if status != http.StatusInternalServerError || err == nil || !strings.Contains(err.Error(), "configure Claude history policy") {
		t.Fatalf("Claude launch with unreadable history policy = %d, %v", status, err)
	}
}
