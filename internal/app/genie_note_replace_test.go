package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestGenieNoteSnapshotRetainsFullBodyThroughWorker(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	node := seedStructuredNode(t, a, "genie-snapshot-red", "opencode", "acp")
	before := strings.Repeat("complete surrounding note text ", 400)
	note, err := a.notes.Create()
	if err != nil {
		t.Fatal(err)
	}
	note.Sections[0].Body = before
	if err := a.notes.Save(note); err != nil {
		t.Fatal(err)
	}
	if err := a.writeGenies([]genie{{ID: "genie-test", Name: "Ada", Harness: "opencode", Model: "test", NodeID: node.ID}}); err != nil {
		t.Fatal(err)
	}
	harness := &syntheticSessionHarness{launched: true}
	attachSyntheticWorker(t, a, node.ID, harness)
	h := newTestHandler(t, a)
	patch := `{"expected_hash":"` + noteBodyHash(before) + `","snapshot_node_id":"` + node.ID + `","section":{"id":"` + note.Sections[0].ID + `","body":"replacement","commit":true}}`
	if rec := routeRequest(h, http.MethodPatch, "/api/notes/"+note.ID, patch, true); rec.Code != http.StatusOK {
		t.Fatalf("replace = %d %s", rec.Code, rec.Body)
	}
	if len(harness.events) != 1 {
		t.Fatalf("worker append count = %d, want one full-body application snapshot", len(harness.events))
	}
	ev := harness.events[0]
	if ev.T != "tool" || ev.Tool == nil || ev.Tool.Kind != "application_snapshot" ||
		ev.Tool.Title != "Genie note replacement snapshot" || ev.Tool.Status != "completed" {
		t.Fatalf("not an explicitly labeled existing-schema snapshot: %#v", ev)
	}
	if !strings.Contains(string(ev.Prov), `"source":"application"`) || !strings.Contains(string(ev.Prov), `"kind":"genie_note_snapshot"`) {
		t.Fatalf("snapshot provenance = %s", ev.Prov)
	}
	raw, err := json.Marshal(ev.Tool.RawInput)
	if err != nil {
		t.Fatal(err)
	}
	var input map[string]string
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	if input["before_body"] != before || input["note_id"] != note.ID || input["section_id"] != note.Sections[0].ID {
		t.Fatalf("snapshot payload lost body or identity: body length %d, want %d; raw=%s", len(input["before_body"]), len(before), raw)
	}
}

func TestGenieNoteSnapshotFailureAndStaleRefuseMutation(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	node := seedStructuredNode(t, a, "genie-snapshot-failure", "opencode", "acp")
	before := "original full section"
	note, err := a.notes.Create()
	if err != nil {
		t.Fatal(err)
	}
	note.Sections[0].Body = before
	if err := a.notes.Save(note); err != nil {
		t.Fatal(err)
	}
	if err := a.writeGenies([]genie{{ID: "genie-test", Name: "Ada", Harness: "opencode", Model: "test", NodeID: node.ID}}); err != nil {
		t.Fatal(err)
	}
	harness := &syntheticSessionHarness{launched: true, appendErr: errors.New("audit unavailable")}
	attachSyntheticWorker(t, a, node.ID, harness)
	h := newTestHandler(t, a)
	patch := `{"expected_hash":"` + noteBodyHash(before) + `","snapshot_node_id":"` + node.ID + `","section":{"id":"` + note.Sections[0].ID + `","body":"replacement"}}`
	if rec := routeRequest(h, http.MethodPatch, "/api/notes/"+note.ID, patch, true); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("audit failure = %d %s", rec.Code, rec.Body)
	}
	if got := createGet(t, a, note.ID).Sections[0].Body; got != before {
		t.Fatalf("audit failure mutated note to %q", got)
	}
	stale := strings.Replace(patch, noteBodyHash(before), noteBodyHash("stale"), 1)
	if rec := routeRequest(h, http.MethodPatch, "/api/notes/"+note.ID, stale, true); rec.Code != http.StatusConflict {
		t.Fatalf("stale compare = %d %s", rec.Code, rec.Body)
	}
	if len(harness.events) != 0 {
		t.Fatalf("failed or stale mutation appended %d events", len(harness.events))
	}
	if got := createGet(t, a, note.ID).Sections[0].Body; got != before {
		t.Fatalf("refusal changed note to %q", got)
	}
}

func TestGenieNoteSnapshotRefusesMissingOrDamagedIdentity(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	if err := a.appendGenieNoteSnapshot("", "n", "s", "body"); err == nil {
		t.Fatal("empty node identity was accepted")
	}
	if err := a.appendGenieNoteSnapshot("node", "n", "s", "body"); err == nil {
		t.Fatal("missing worker was accepted")
	}
	a.workers = &workerManager{entries: map[string]*workerEntry{}}
	if err := a.appendGenieNoteSnapshot("node", "n", "s", "body"); err == nil {
		t.Fatal("unbound Genie node was accepted")
	}
	if err := os.WriteFile(a.geniesPath, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.appendGenieNoteSnapshot("node", "n", "s", "body"); err == nil {
		t.Fatal("damaged Genie identity file was accepted")
	}
	if err := os.WriteFile(a.geniesPath, []byte(`{"genies":[{"id":"g","name":"Ada","harness":"opencode","model":"test","node_id":"node"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.appendGenieNoteSnapshot("node", "n", "s", "body"); err == nil {
		t.Fatal("Genie node without a current app node was accepted")
	}
}

func TestGenieNoteSnapshotRefusesPopulatedGenieBoundToDifferentNode(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	a.workers = &workerManager{entries: map[string]*workerEntry{}}
	if err := a.writeGenies([]genie{{ID: "genie-test", Name: "Ada", Harness: "opencode", Model: "test", NodeID: "bound-node"}}); err != nil {
		t.Fatal(err)
	}
	err := a.appendGenieNoteSnapshot("requested-node", "note", "section", "prior body")
	if err == nil || err.Error() != "Genie identity changed" {
		t.Fatalf("snapshot for a different node = %v, want identity-change refusal", err)
	}
}

func TestGenieNoteSnapshotNodeRequiresCompareHash(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	note, err := a.notes.Create()
	if err != nil {
		t.Fatal(err)
	}
	before := note.Sections[0].Body
	patch := `{"snapshot_node_id":"missing-hash-node","section":{"id":"` + note.Sections[0].ID + `","body":"bypass"}}`
	rec := routeRequest(newTestHandler(t, a), http.MethodPatch, "/api/notes/"+note.ID, patch, true)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("snapshot without expected_hash = %d %s, want 400", rec.Code, rec.Body)
	}
	if got := createGet(t, a, note.ID).Sections[0].Body; got != before {
		t.Fatalf("missing-hash request mutated note to %q", got)
	}
}

func TestNotePatchExpectedHashRejectsStaleReplaceAndAcceptsCurrent(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	note, err := a.notes.Create()
	if err != nil {
		t.Fatal(err)
	}
	sec := note.AddSection("Plan")
	sec.Body = "Original section"
	if err := a.notes.Save(note); err != nil {
		t.Fatal(err)
	}
	h := newTestHandler(t, a)
	stale := `{"expected_hash":"` + noteBodyHash("older section") + `","section":{"id":"` + sec.ID + `","body":"bad replacement","commit":true}}`
	if rec := routeRequest(h, http.MethodPatch, "/api/notes/"+note.ID, stale, true); rec.Code != http.StatusConflict {
		t.Fatalf("stale replacement = %d %s, want 409", rec.Code, rec.Body)
	}
	current := `{"expected_hash":"` + noteBodyHash("Original section") + `","section":{"id":"` + sec.ID + `","body":"Replaced section","commit":true}}`
	if rec := routeRequest(h, http.MethodPatch, "/api/notes/"+note.ID, current, true); rec.Code != http.StatusOK {
		t.Fatalf("current replacement = %d %s, want 200", rec.Code, rec.Body)
	}
	got, err := a.notes.Get(note.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, section := range got.Sections {
		if section.ID == sec.ID && section.Body == "Replaced section" {
			return
		}
	}
	t.Fatalf("replacement missing from sections: %#v", got.Sections)
}

func TestNotePatchExpectedHashRequiresAnExistingSectionBody(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	note, err := a.notes.Create()
	if err != nil {
		t.Fatal(err)
	}
	h := newTestHandler(t, a)
	missingSection := "20261204T000000-00000000"
	for _, patch := range []string{
		`{"expected_hash":"hash"}`,
		`{"expected_hash":"hash","section":{"id":"` + missingSection + `"}}`,
		`{"expected_hash":"hash","section":{"id":"` + missingSection + `","body":"replacement"}}`,
	} {
		rec := routeRequest(h, http.MethodPatch, "/api/notes/"+note.ID, patch, true)
		want := http.StatusBadRequest
		if strings.Contains(patch, `"body"`) {
			want = http.StatusNotFound
		}
		if rec.Code != want {
			t.Errorf("patch %s = %d %s, want %d", patch, rec.Code, rec.Body, want)
		}
	}
}
