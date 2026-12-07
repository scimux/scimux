package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// genieHandler is the full local boundary over a real app, so the routes, the
// CSRF guard and the data-directory paths are the production ones.
func genieHandler(t *testing.T) (http.Handler, *app) {
	t.Helper()
	a := newTestApp(t, &fakeTmux{})
	return newTestHandler(t, a), a
}

func decodeGenie(t *testing.T, body []byte) genie {
	t.Helper()
	var g genie
	if err := json.Unmarshal(body, &g); err != nil {
		t.Fatalf("decode genie %s: %v", body, err)
	}
	return g
}

func TestGenieRoutesCreateListEditAndDelete(t *testing.T) {
	h, _ := genieHandler(t)

	rec := routeRequest(h, http.MethodPost, "/api/genies",
		`{"name":"Ada","harness":"claude","model":"haiku","effort":"low","auto_approve":true,"default":true}`, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s, want 201", rec.Code, rec.Body)
	}
	ada := decodeGenie(t, rec.Body.Bytes())
	if ada.ID == "" || ada.Name != "Ada" || !ada.Default || !ada.AutoApprove || ada.NodeID != "" {
		t.Fatalf("created = %+v", ada)
	}

	rec = routeRequest(h, http.MethodGet, "/api/genies", "", false)
	var list struct {
		Genies []genie `json:"genies"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list.Genies) != 1 || list.Genies[0].ID != ada.ID {
		t.Fatalf("GET = %d %s, want Ada", rec.Code, rec.Body)
	}

	rec = routeRequest(h, http.MethodPut, "/api/genies/"+ada.ID, `{"name":"Ben","harness":"codex","default":false}`, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s, want 200", rec.Code, rec.Body)
	}
	if ben := decodeGenie(t, rec.Body.Bytes()); ben.ID != ada.ID || ben.Name != "Ben" || ben.Default {
		t.Fatalf("edited = %+v, want Ada's ID renamed Ben, not default", ben)
	}
	if rec := routeRequest(h, http.MethodPut, "/api/genies/genie-missing", `{"name":"Cleo","harness":"claude"}`, true); rec.Code != http.StatusNotFound {
		t.Fatalf("PUT of a missing Genie = %d, want 404", rec.Code)
	}

	if rec := routeRequest(h, http.MethodDelete, "/api/genies/"+ada.ID, "", true); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d, want 204", rec.Code)
	}
	if rec := routeRequest(h, http.MethodDelete, "/api/genies/"+ada.ID, "", true); rec.Code != http.StatusNotFound {
		t.Fatalf("second DELETE = %d, want 404", rec.Code)
	}
}

func TestGenieRoutesReturnOneReasonPerRefusal(t *testing.T) {
	h, _ := genieHandler(t)
	routeRequest(h, http.MethodPost, "/api/genies", `{"name":"Ada","harness":"claude"}`, true)
	cases := []struct {
		name   string
		method string
		path   string
		body   string
		reason string
		field  string
	}{
		{"reserved", http.MethodPost, "/api/genies", `{"name":"web","harness":"claude"}`, "reserved", "name"},
		{"not one word", http.MethodPost, "/api/genies", `{"name":"Ada Lovelace","harness":"claude"}`, "not_one_word", "name"},
		{"too short", http.MethodPost, "/api/genies", `{"name":"A","harness":"claude"}`, "too_short", "name"},
		{"too long", http.MethodPost, "/api/genies", `{"name":"abcdefghijklmnopq","harness":"claude"}`, "too_long", "name"},
		{"duplicate", http.MethodPost, "/api/genies", `{"name":"ada","harness":"codex"}`, "duplicate", "name"},
		{"unknown harness", http.MethodPost, "/api/genies", `{"name":"Ben","harness":"muse"}`, "unknown_harness", "harness"},
	}
	for _, c := range cases {
		rec := routeRequest(h, c.method, c.path, c.body, true)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d %s, want 400", c.name, rec.Code, rec.Body)
		}
		var got genieRefusal
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Reason != c.reason || got.Field != c.field {
			t.Fatalf("%s: body %s, want reason %q field %q", c.name, rec.Body, c.reason, c.field)
		}
	}
}

func TestGenieRoutesNeedTheCSRFTokenAndAJSONBody(t *testing.T) {
	h, a := genieHandler(t)
	if rec := routeRequest(h, http.MethodPost, "/api/genies", `{"name":"Ada","harness":"claude"}`, false); rec.Code != http.StatusForbidden {
		t.Fatalf("POST without the CSRF token = %d, want 403", rec.Code)
	}
	if _, err := os.Stat(a.geniesPath); !os.IsNotExist(err) {
		t.Fatalf("a refused request wrote genies.json: %v", err)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies", `{not json`, true); rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed body = %d, want 400", rec.Code)
	}
}

func TestGenieListIsAnArrayWhenEmpty(t *testing.T) {
	h, _ := genieHandler(t)
	rec := routeRequest(h, http.MethodGet, "/api/genies", "", false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"genies":[]`) {
		t.Fatalf("empty GET = %d %s, want an empty array", rec.Code, rec.Body)
	}
}

// A damaged list is a server error on every route, and nothing overwrites it.
func TestGenieRoutesReportADamagedListAndLeaveItAlone(t *testing.T) {
	h, a := genieHandler(t)
	if err := os.WriteFile(a.geniesPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := routeRequest(h, http.MethodGet, "/api/genies", "", false); rec.Code != http.StatusInternalServerError {
		t.Fatalf("GET on damage = %d, want 500", rec.Code)
	}
	if rec := routeRequest(h, http.MethodPost, "/api/genies", `{"name":"Ada","harness":"claude"}`, true); rec.Code != http.StatusInternalServerError {
		t.Fatalf("POST on damage = %d, want 500", rec.Code)
	}
	if got, _ := os.ReadFile(a.geniesPath); string(got) != "{not json" {
		t.Fatalf("damaged genies.json was overwritten: %q", got)
	}
}

// The generic settings PUT refuses the genies key: Genie records are saved only
// through their own endpoints (DECISIONS GN-11).
func TestSettingsPutRefusesTheGeniesKey(t *testing.T) {
	h, a := genieHandler(t)
	rec := routeRequest(h, http.MethodPut, "/api/settings", `{"genies":[{"name":"Ada"}]}`, true)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("settings PUT with genies = %d %s, want 400", rec.Code, rec.Body)
	}
	if b, err := os.ReadFile(filepath.Clean(a.settingsPath)); err == nil && strings.Contains(string(b), "genies") {
		t.Fatalf("settings.json holds a genies key: %s", b)
	}
	// Ordinary settings still save.
	if rec := routeRequest(h, http.MethodPut, "/api/settings", `{"use_accent_harness_logos":true}`, true); rec.Code != http.StatusOK {
		t.Fatalf("ordinary settings PUT = %d, want 200", rec.Code)
	}
}

// A PUT with a body that is not a JSON object is 400, as a POST is.
func TestGenieUpdateRejectsAMalformedBody(t *testing.T) {
	h, _ := genieHandler(t)
	ada := routeRequest(h, http.MethodPost, "/api/genies", `{"name":"Ada","harness":"claude"}`, true)
	id := decodeGenie(t, ada.Body.Bytes()).ID
	if rec := routeRequest(h, http.MethodPut, "/api/genies/"+id, `{not json`, true); rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT with a malformed body = %d, want 400", rec.Code)
	}
}

func TestGenieStoreBusyErrorUsesConflictStatus(t *testing.T) {
	rec := httptest.NewRecorder()
	genieStoreError(rec, errGenieBusy)
	if rec.Code != http.StatusConflict {
		t.Fatalf("busy Genie store error = %d, want 409", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Genie is answering") {
		t.Fatalf("busy Genie store response = %q, want refusal message", rec.Body.String())
	}
}

func TestGenieStoreErrorSwitchCases(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
	}{
		{name: "refusal", err: genieRefusal{Reason: "reserved", Field: "name"}, status: http.StatusBadRequest},
		{name: "not found", err: errGenieNotFound, status: http.StatusNotFound},
		{name: "busy", err: errGenieBusy, status: http.StatusConflict},
		{name: "other store error", err: errors.New("synthetic store failure"), status: http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			genieStoreError(rec, tc.err)
			if rec.Code != tc.status {
				t.Fatalf("genieStoreError(%v) status = %d, want %d", tc.err, rec.Code, tc.status)
			}
		})
	}
}

func TestGenieConfigurationEditDefersBusyTurnAndRewarmsWithSavedConfig(t *testing.T) {
	h, a := genieHandler(t)
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex", Model: "small", Effort: "low"})
	if err != nil {
		t.Fatal(err)
	}
	old, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatal(err)
	}
	if !a.genieBeginTurn(g.ID) {
		t.Fatal("could not mark the synthetic question in flight")
	}
	body := `{"name":"Ada","harness":"pi","model":"local/new","effort":"high","auto_approve":true}`
	if rec := routeRequest(h, http.MethodPut, "/api/genies/"+g.ID, body, true); rec.Code != http.StatusConflict {
		t.Fatalf("configuration edit during an answer = %d %s, want 409", rec.Code, rec.Body)
	}
	stillSaved, err := a.listGenies()
	if err != nil || len(stillSaved) != 1 || stillSaved[0].Harness != "codex" || stillSaved[0].Model != "small" {
		t.Fatalf("deferred edit changed the saved configuration: %+v, %v", stillSaved, err)
	}
	if got := proc.killedIDs(); len(got) != 0 {
		t.Fatalf("deferred edit stopped the live session: %v", got)
	}
	a.genieEndTurn(g.ID)

	if rec := routeRequest(h, http.MethodPut, "/api/genies/"+g.ID, body, true); rec.Code != http.StatusOK {
		t.Fatalf("configuration edit = %d %s, want 200", rec.Code, rec.Body)
	}
	updated, ok := a.genieNamed("ada")
	if !ok || updated.Harness != "pi" || updated.Model != "local/new" || updated.Effort != "high" || !updated.AutoApprove {
		t.Fatalf("saved configuration = %+v, want edited fields", updated)
	}
	if updated.ScratchDir != g.ScratchDir {
		t.Fatalf("edit changed stable scratch directory %q to %q", g.ScratchDir, updated.ScratchDir)
	}
	next, err := a.genieWarmStart(updated)
	if err != nil {
		t.Fatal(err)
	}
	if next.ID == old.ID || next.Agent != "pi" || next.Model != "local/new" || next.Effort != "high" {
		t.Fatalf("next warm node = %+v; want a fresh node using the saved configuration", next)
	}
	afterWarm, err := a.listGenies()
	if err != nil || len(afterWarm) != 1 || !containsString(afterWarm[0].Nodes, old.ID) || !containsString(afterWarm[0].Nodes, next.ID) {
		t.Fatalf("configuration edit lost connected history: saved=%+v old=%q new=%q err=%v", afterWarm, old.ID, next.ID, err)
	}
	launches, prompts := proc.counts()
	if launches != 2 || len(prompts) != 0 {
		t.Fatalf("launches/prompts = %d/%q, want two prompt-free warm launches", launches, prompts)
	}
}

func TestGenieAskAfterConfigurationEditWarmsTheSavedConfig(t *testing.T) {
	h, a := genieHandler(t)
	proc := &genieCountingProc{stubProc: &stubProc{}}
	a.testProc = proc
	g, err := a.createGenie(genieInput{Name: "Ada", Harness: "codex", Model: "small", Effort: "low"})
	if err != nil {
		t.Fatal(err)
	}
	old, err := a.genieWarmStart(g)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := a.updateGenie(g.ID, genieInput{Name: "Ada", Harness: "pi", Model: "local/new", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	rec := routeRequest(h, http.MethodPost, "/api/genies/ada/ask", `{"text":"question after edit"}`, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("ask after edit = %d %s, want 200", rec.Code, rec.Body)
	}
	saved, err := a.listGenies()
	if err != nil || len(saved) != 1 || saved[0].NodeID == old.ID {
		t.Fatalf("post-edit warm node = %+v, %v; want a fresh node", saved, err)
	}
	next := a.genieNode(saved[0])
	if next == nil || next.Agent != updated.Harness || next.Model != updated.Model || next.Effort != updated.Effort {
		t.Fatalf("post-edit node = %+v, want saved config %+v", next, updated)
	}
	launches, prompts := proc.counts()
	if launches != 2 || !reflect.DeepEqual(prompts, []string{"question after edit"}) {
		t.Fatalf("launches/prompts = %d/%q, want two launches and only the explicit ask", launches, prompts)
	}
}

func TestGenieSaveHistoryPreferenceIsReturnedAndPersisted(t *testing.T) {
	h, a := genieHandler(t)
	rec := routeRequest(h, http.MethodPost, "/api/genies",
		`{"name":"Private","harness":"codex","save_history":false}`, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s, want 201", rec.Code, rec.Body)
	}
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if got, ok := created["save_history"].(bool); !ok || got {
		t.Fatalf("created save_history = %#v, want explicit false", created["save_history"])
	}
	var disk struct {
		Genies []map[string]any `json:"genies"`
	}
	b, err := os.ReadFile(a.geniesPath)
	if err != nil || json.Unmarshal(b, &disk) != nil || len(disk.Genies) != 1 {
		t.Fatalf("stored Genie = %s, read error %v", b, err)
	}
	if got, ok := disk.Genies[0]["save_history"].(bool); !ok || got {
		t.Fatalf("stored save_history = %#v, want explicit false", disk.Genies[0]["save_history"])
	}
}

func TestGenieHistoryChoiceIsImmutableAndLegacyOmissionPreservesIt(t *testing.T) {
	h, _ := genieHandler(t)
	created := routeRequest(h, http.MethodPost, "/api/genies",
		`{"name":"Ada","harness":"codex","save_history":true}`, true)
	if created.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s, want 201", created.Code, created.Body)
	}
	g := decodeGenie(t, created.Body.Bytes())
	unchanged := routeRequest(h, http.MethodPut, "/api/genies/"+g.ID,
		`{"name":"Ada","harness":"codex","save_history":true}`, true)
	if unchanged.Code != http.StatusOK || !decodeGenie(t, unchanged.Body.Bytes()).savesHistory() {
		t.Fatalf("same-value immutable update = %d %s", unchanged.Code, unchanged.Body)
	}
	tampered := routeRequest(h, http.MethodPut, "/api/genies/"+g.ID,
		`{"name":"Ada","harness":"codex","save_history":false}`, true)
	if tampered.Code != http.StatusBadRequest {
		t.Fatalf("tampered PUT = %d %s, want immutable-choice refusal 400", tampered.Code, tampered.Body)
	}
	legacy := routeRequest(h, http.MethodPut, "/api/genies/"+g.ID,
		`{"name":"Renamed","harness":"codex"}`, true)
	if legacy.Code != http.StatusOK {
		t.Fatalf("legacy PUT without save_history = %d %s, want 200", legacy.Code, legacy.Body)
	}
	if got := decodeGenie(t, legacy.Body.Bytes()); got.Name != "Renamed" {
		t.Fatalf("legacy update = %+v, want renamed", got)
	}
	var updated map[string]any
	if err := json.Unmarshal(legacy.Body.Bytes(), &updated); err != nil || updated["save_history"] != true {
		t.Fatalf("legacy update save_history = %#v, want preserved true", updated["save_history"])
	}
}
