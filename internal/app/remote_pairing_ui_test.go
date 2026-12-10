package app

// P4 — the pairing UI's presence in the shipped page.
//
// The browser half of pairing is specified by the Node suites; what those
// cannot see is whether the page the binary actually serves contains the
// elements the feature reaches for, and whether the sole browser entry
// imports it at all. A feature that is perfectly tested and never
// constructed is exactly the hole web/test/reachability.test.js exists to
// close, and this is its computer-side mirror for the markup.

import (
	"io/fs"
	"strings"
	"testing"
)

// pairSlots are the ids web/js/pairing-ui.js queries. It degrades quietly on
// a missing slot (every write is guarded), which is right for a browser and
// wrong for a build: a typo'd id would ship as a blank sheet with no error.
var pairSlots = []string{
	"m_remote",
	"pairsheet",
	"pair_title",
	"pair_body",
	"pair_qr",
	"pair_sas",
	"pair_actions",
	"pair_live",
	"pair_x",
	// F1: the unlink control, which is guarded the same way and would
	// therefore ship as a Remote access section with no way out.
	"m_unlink",
	"m_unlink_note",
	// The note that stands in for a hidden "Pair a device": a missing slot
	// would ship as a button that silently is not there.
	"m_pair_note",
}

func readWebFile(t *testing.T, path string) string {
	t.Helper()
	b, err := fs.ReadFile(webFS, path)
	if err != nil {
		t.Fatalf("read embedded %s: %v", path, err)
	}
	return string(b)
}

// TestPairingSheetSlotsExist pins every element the adapter owns.
func TestPairingSheetSlotsExist(t *testing.T) {
	html := readWebFile(t, "web/index.html")
	for _, id := range pairSlots {
		if !strings.Contains(html, `id="`+id+`"`) {
			t.Errorf("index.html has no id=%q; pairing-ui.js writes into it and "+
				"degrades silently when it is absent, so this ships as a blank sheet", id)
		}
	}
}

// TestMenuSectionOrderAndInitialStates pins the agreed native disclosure
// order. Remote remains hidden until the server reports availability.
func TestMenuSectionOrderAndInitialStates(t *testing.T) {
	html := readWebFile(t, "web/index.html")
	menu := html[indexAfter(t, html, `<div class="sheet" id="menu">`):]
	menu = menu[:indexAfter(t, menu, `<div class="assetpreview"`)]
	want := []struct {
		id      string
		summary string
		open    bool
		hidden  bool
	}{
		{"m_about", "ABOUT", true, false},
		{"m_remote", "REMOTE", false, true},
		{"m_sharing", "SHARING", false, true},
		{"m_harness_section", "HARNESSES", false, false},
		{"m_genies", "GENIES", false, false},
		{"m_themes", "THEMES", false, false},
		{"m_attachment_settings", "PREFERENCES", false, false},
	}
	if got := strings.Count(menu, `class="sect menu-section"`); got != len(want) {
		t.Fatalf("menu sections = %d, want %d", got, len(want))
	}
	previous := -1
	for _, section := range want {
		i := strings.Index(menu, `id="`+section.id+`"`)
		if i <= previous {
			t.Fatalf("section %s missing or out of order", section.summary)
		}
		previous = i
		start := strings.LastIndex(menu[:i], "<")
		end := i + strings.Index(menu[i:], ">") + 1
		tag := menu[start:end]
		if !strings.HasPrefix(tag, "<details ") {
			t.Errorf("%s must be a native details section: %s", section.summary, tag)
		}
		fields := strings.Fields(strings.TrimSuffix(tag, ">"))
		has := func(attribute string) bool {
			for _, field := range fields {
				if field == attribute {
					return true
				}
			}
			return false
		}
		if has("open") != section.open || has("hidden") != section.hidden {
			t.Errorf("%s initial attributes = %s, want open=%t hidden=%t", section.summary, tag, section.open, section.hidden)
		}
		if !strings.HasPrefix(strings.TrimSpace(menu[end:]), "<summary>"+section.summary+"</summary>") {
			t.Errorf("%s must begin with its native summary", section.summary)
		}
	}
	remote := strings.Index(menu, `id="m_remote"`)
	harnesses := strings.Index(menu, `id="m_harness_section"`)
	for _, id := range []string{"m_pair", "m_devices"} {
		i := strings.Index(menu, `id="`+id+`"`)
		if i < remote || i > harnesses {
			t.Errorf("%s must remain inside REMOTE", id)
		}
	}
}

// TestSharingSectionSlotsAndConstruction pins the Sharing section the
// browser module writes into, and that the composition root constructs it.
func TestSharingSectionSlotsAndConstruction(t *testing.T) {
	html := readWebFile(t, "web/index.html")
	start := strings.Index(html, `id="m_sharing"`)
	endRel := -1
	if start < 0 {
		t.Error(`index.html has no id="m_sharing"`)
	} else {
		endRel = strings.Index(html[start:], `id="m_harness_section"`)
		if endRel < 0 {
			t.Error("SHARING is not before HARNESSES")
		}
	}
	if start >= 0 && endRel >= 0 {
		section := html[start : start+endRel]
		for _, id := range []string{
			"m_team_servers",
			"m_team_add",
			"m_team_form",
			"m_team_link",
			"m_team_name",
			"m_team_join",
			"m_team_cancel",
			"m_team_note",
			"m_team_live",
		} {
			if !strings.Contains(section, `id="`+id+`"`) {
				t.Errorf("SHARING section has no id=%q", id)
			}
		}
	}
	app := readWebFile(t, "web/js/app.js")
	if !strings.Contains(app, "createSharingSection") {
		t.Error("web/js/app.js does not name createSharingSection")
	}
}

func TestRemoteAccessSectionShipsHidden(t *testing.T) {
	html := readWebFile(t, "web/index.html")
	i := strings.Index(html, `id="m_remote"`)
	if i < 0 {
		t.Fatal(`index.html has no id="m_remote"`)
	}
	tag := html[strings.LastIndex(html[:i], "<"):]
	tag = tag[:strings.Index(tag, ">")+1]
	if !strings.Contains(tag, "hidden") {
		t.Errorf("the experimental Remote access section ships visible (%s)", tag)
	}
}

// TestPairingFeatureIsConstructedByTheBrowserEntry is the reachability
// assertion for the computer side. web/test/reachability.test.js can prove a
// test imports served code; only the entry module can prove the served code
// ever runs.
func TestPairingFeatureIsConstructedByTheBrowserEntry(t *testing.T) {
	app := readWebFile(t, "web/js/app.js")
	for _, want := range []string{
		`from "./pairing-ui.js"`,
		"createPairingFeature",
		"createDeviceList",
		"createPairControl",
	} {
		if !strings.Contains(app, want) {
			t.Errorf("web/js/app.js does not mention %q: the pairing feature is "+
				"served, locked and fully tested, and never constructed", want)
		}
	}
}

// TestPairButtonShipsHidden pins the fail-closed half of the gate.
//
// Minting is entirely local — a code, a locally minted RID, a link off the
// configured origin — so an unenrolled computer produces a code and a QR for
// a meeting that can never happen, and the human reads the expiry as a
// timing problem. The button is therefore markup that starts hidden and is
// revealed only by a status read that says pairing could complete
// (createPairControl). Shipping it visible puts the hole back, and the
// browser suite cannot see it: its DOM stub starts every element visible.
func TestPairButtonShipsHidden(t *testing.T) {
	html := readWebFile(t, "web/index.html")
	i := strings.Index(html, `id="m_pair"`)
	if i < 0 {
		t.Fatal(`index.html has no id="m_pair"`)
	}
	tag := html[strings.LastIndex(html[:i], "<"):]
	tag = tag[:strings.Index(tag, ">")+1]
	if !strings.Contains(tag, "hidden") {
		t.Errorf("the pair button ships visible (%s): a computer with no enrollment "+
			"would offer a pairing code that nothing can ever meet", tag)
	}
}

func indexAfter(t *testing.T, s, sub string) int {
	t.Helper()
	i := strings.Index(s, sub)
	if i < 0 {
		t.Fatalf("index.html does not contain %q", sub)
	}
	return i + len(sub)
}

// TestPairingDigitsAreTypedNotShown pins FR-38's direction. The six digits
// are read on the device and typed on the computer; a computer that
// displays them reduces the confirmation to a button, and a button is what
// an attacker taps when the real device is not in the room to disagree with
// it. The browser suite proves the state machine never discloses the
// digits. What it cannot see is whether the shipped page carries a field to
// type them into -- without one the flow has no way forward at all.
func TestPairingDigitsAreTypedNotShown(t *testing.T) {
	html := readWebFile(t, "web/index.html")
	i := strings.Index(html, `id="pair_sas"`)
	if i < 0 {
		t.Fatal(`index.html has no id="pair_sas"`)
	}
	tag := html[strings.LastIndex(html[:i], "<"):]
	if !strings.HasPrefix(tag, "<input") {
		t.Errorf("pair_sas is not an <input> but %.24q; the digits are typed here, never shown", tag)
	}
}

func TestPairingFeatureIsGivenTheClipboard(t *testing.T) {
	app := readWebFile(t, "web/js/app.js")
	if !strings.Contains(app, `createPairingFeature({ api, doc: document, copy: copyText })`) {
		t.Error("web/js/app.js does not give the pairing feature copyText: the Copy link action would ship permanently failing, because the adapter treats a missing copy as a refused clipboard")
	}
}

// TestShareSheetSlotsAndConstruction pins the header's share status line (plain
// text, no button), the details slot for the people, the share sheet, and that
// the composition root constructs the feature.
func TestShareSheetSlotsAndConstruction(t *testing.T) {
	html := readWebFile(t, "web/index.html")
	if strings.Contains(html, `id="sharebtn"`) {
		t.Error("the header has no share button: share lives on the activity card")
	}
	if strings.Contains(html, `id="guestremove"`) {
		t.Error("the header has no leave button: leave lives on the activity card")
	}
	info := strings.Index(html, `id="infobtn"`)
	rename := strings.Index(html, `id="roomrename"`)
	if info < 0 || rename < info {
		t.Error("the rename group button must follow the details button in the chat header")
	}
	toprow := strings.Index(html, `class="toprow"`)
	status := strings.Index(html, `id="sharestatus"`)
	mission := strings.Index(html, `id="chatmission"`)
	if toprow < 0 || status < toprow || mission < 0 || status > mission {
		t.Error("share status must sit between the header row and the mission")
	}
	if !strings.Contains(html, `<div id="sharestatus" hidden></div>`) {
		t.Error("share status must be plain text, not a button")
	}
	details := strings.Index(html, `id="chatdetails"`)
	people := strings.Index(html, `id="sharepeople"`)
	desc := strings.Index(html, `id="chatdesc"`)
	if details < 0 || people < details || desc < people {
		t.Error("#sharepeople must sit inside #chatdetails, before the description")
	}
	sendto := strings.Index(html, `id="sendto"`)
	sheet := strings.Index(html, `id="sharesheet"`)
	fare := strings.Index(html, `id="faresheet"`)
	if sendto < 0 || sheet < sendto || fare < 0 || fare < sheet {
		t.Error("share sheet must follow send-to and precede the fare sheet")
	}
	for _, id := range []string{"sh_body", "sh_note", "sh_apply", "sh_stop", "sh_live"} {
		if !strings.Contains(html, `id="`+id+`"`) {
			t.Errorf("share sheet has no id=%q", id)
		}
	}
	app := readWebFile(t, "web/js/app.js")
	if !strings.Contains(app, "createShareFeature") {
		t.Error("web/js/app.js does not name createShareFeature")
	}
}

func TestSharedChatUsesUnifiedPanel(t *testing.T) {
	html := readWebFile(t, "web/index.html")
	for _, id := range []string{"chat", "msgs", "prompt", "sendbtn"} {
		if strings.Count(html, `id="`+id+`"`) != 1 {
			t.Errorf("expected one unified %q", id)
		}
	}
	for _, id := range []string{"sharedview", "sv_scrim", "sv_panel", "sv_compose", "sv_text", "sv_send"} {
		if strings.Contains(html, `id="`+id+`"`) {
			t.Errorf("obsolete shared overlay %q remains", id)
		}
	}
	app := readWebFile(t, "web/js/app.js")
	if !strings.Contains(app, "createGuestFeature") {
		t.Error("web/js/app.js does not name createGuestFeature")
	}
	if !strings.Contains(app, "randomBytes: n => crypto.getRandomValues(new Uint8Array(n))") {
		t.Error("web/js/app.js does not wire guest random bytes")
	}
}

// TestRoomSheetMarkup pins the room sheet's order and labels (G6b, review-G6 B4):
// Cancel leads as the secondary button, the primary button trails, and the field
// has a visible label.
func TestRoomSheetMarkup(t *testing.T) {
	html := readWebFile(t, "web/index.html")
	start := strings.Index(html, `id="roomsheet"`)
	end := strings.Index(html, `id="sharesheet"`)
	if start < 0 || end < start {
		t.Fatal("the room sheet is missing from the page")
	}
	sheet := html[start:end]
	cancel := strings.Index(sheet, `id="roomsheetcancel"`)
	primary := strings.Index(sheet, `id="roomsheetprimary"`)
	if cancel < 0 || primary < cancel {
		t.Error("Cancel must lead, and the primary button must trail it")
	}
	if !strings.Contains(sheet, `class="cta secondary" id="roomsheetcancel"`) {
		t.Error("Cancel must be the secondary button")
	}
	if !strings.Contains(sheet, `class="cta" id="roomsheetprimary"`) {
		t.Error("the primary button must keep the cta class")
	}
	if !strings.Contains(sheet, `<label for="roomsheettitle">Group name</label>`) {
		t.Error("the field needs a visible label")
	}
	if strings.Contains(sheet, `class="sr-only" for="roomsheettitle"`) {
		t.Error("the field label must not be hidden")
	}
	if !strings.Contains(sheet, `placeholder="`) {
		t.Error("the field needs a placeholder")
	}
}

// cssRule returns the declarations of the first rule whose selector starts with
// head (for example "#cardlist .hub-new {"), or fails the test.
func cssRule(t *testing.T, css, head string) string {
	t.Helper()
	start := strings.Index(css, head)
	if start < 0 {
		t.Fatalf("the stylesheet has no rule %q", head)
	}
	body := css[start+len(head):]
	end := strings.Index(body, "}")
	if end < 0 {
		t.Fatalf("the rule %q is not closed", head)
	}
	return body[:end]
}

// The server header's (+) is the Activities (+) look at 44 px: it takes the
// .plus fill and hairline border and only restates its size and round shape.
func TestHubNewUsesTheActivitiesPlusLook(t *testing.T) {
	layout := readWebFile(t, "web/css/layout.css")
	cards := readWebFile(t, "web/css/cards.css")
	plus := cssRule(t, layout, ".plus {")
	if !strings.Contains(plus, "background: var(--surface)") || !strings.Contains(plus, "border: 1px solid var(--hairline)") {
		t.Errorf(".plus no longer has the surface fill and hairline border the server (+) takes: %q", plus)
	}
	hubNew := cssRule(t, cards, "#cardlist .hub-new {")
	for _, decl := range []string{"background:", "border:", "color:"} {
		if strings.Contains(hubNew, decl) {
			t.Errorf("#cardlist .hub-new restates %q; it must take the look of .plus", decl)
		}
	}
	for _, decl := range []string{"width: 44px", "height: 44px", "border-radius: 22px"} {
		if !strings.Contains(hubNew, decl) {
			t.Errorf("#cardlist .hub-new must keep %q (44×44, round)", decl)
		}
	}
}

// The room rename button is a 44 px header target (plan §9 row 19; G8 rooms
// scenario). Share and leave moved to the activity card with #68.
func TestRoomRenameIsA44PxHeaderButton(t *testing.T) {
	chat := readWebFile(t, "web/css/chat.css")
	rule := cssRule(t, chat, "#roomrename.headtoggle {")
	if !strings.Contains(rule, "width: 44px") || !strings.Contains(rule, "height: 44px") {
		t.Errorf("#roomrename must be a 44×44 header target: %q", rule)
	}
}
