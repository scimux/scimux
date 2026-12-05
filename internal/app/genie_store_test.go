package app

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// genieApp is an app whose Genie list and folders live in a fresh temporary
// directory. It is never the user's data directory.
func genieApp(t *testing.T) *app {
	t.Helper()
	root := t.TempDir()
	return &app{geniesPath: filepath.Join(root, "genies.json"), genieDir: filepath.Join(root, "genies")}
}

// reopen returns a second app over the same files, which is a restart.
func reopen(a *app) *app {
	return &app{geniesPath: a.geniesPath, genieDir: a.genieDir}
}

func mustCreate(t *testing.T, a *app, in genieInput) genie {
	t.Helper()
	g, err := a.createGenie(in)
	if err != nil {
		t.Fatalf("createGenie(%q): %v", in.Name, err)
	}
	return g
}

func TestGenieCreatePersistsARecordWithAPrivateScratchFolder(t *testing.T) {
	a := genieApp(t)
	g := mustCreate(t, a, genieInput{Name: "Ada", Harness: "claude", Model: "haiku", Effort: "low", AutoApprove: true})
	if g.ID == "" || g.Name != "Ada" || g.Harness != "claude" || g.Model != "haiku" || g.Effort != "low" || !g.AutoApprove {
		t.Fatalf("created record = %+v", g)
	}
	if g.NodeID != "" {
		t.Fatalf("node id = %q before the runtime binds one, want empty", g.NodeID)
	}
	if want := filepath.Join(a.genieDir, g.ID, "scratch"); g.ScratchDir != want {
		t.Fatalf("scratch = %q, want %q", g.ScratchDir, want)
	}
	info, err := os.Stat(g.ScratchDir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("scratch folder = %v, %v; want a private directory", info, err)
	}
	fileInfo, err := os.Stat(a.geniesPath)
	if err != nil || fileInfo.Mode().Perm() != 0o600 {
		t.Fatalf("genies.json = %v, %v; want owner-only", fileInfo, err)
	}
	// A restart reads the same record back.
	got, err := reopen(a).listGenies()
	if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], g) {
		t.Fatalf("after restart listGenies() = %+v, %v; want the created record", got, err)
	}
}

func TestGenieMissingListIsEmptyAndIsNotCreatedByReading(t *testing.T) {
	a := genieApp(t)
	got, err := a.listGenies()
	if err != nil || len(got) != 0 {
		t.Fatalf("listGenies() on a fresh computer = %+v, %v; want none", got, err)
	}
	if _, err := os.Stat(a.geniesPath); !os.IsNotExist(err) {
		t.Fatalf("reading created genies.json: %v", err)
	}
}

// Each refusal names one reason and the field it concerns, and writes nothing.
func TestGenieRefusalsWriteNothing(t *testing.T) {
	long := strings.Repeat("m", 65)
	cases := []struct {
		name   string
		in     genieInput
		reason string
		field  string
	}{
		{"reserved name", genieInput{Name: "ask", Harness: "claude"}, "reserved", "name"},
		{"too short", genieInput{Name: "A", Harness: "claude"}, "too_short", "name"},
		{"not one word", genieInput{Name: "Ada Lovelace", Harness: "claude"}, "not_one_word", "name"},
		{"unknown harness", genieInput{Name: "Ada", Harness: "nonesuch"}, "unknown_harness", "harness"},
		{"muse excluded", genieInput{Name: "Ada", Harness: "muse"}, "unknown_harness", "harness"},
		{"model too long", genieInput{Name: "Ada", Harness: "claude", Model: long}, "too_long", "model"},
		{"effort too long", genieInput{Name: "Ada", Harness: "claude", Effort: long}, "too_long", "effort"},
	}
	for _, c := range cases {
		a := genieApp(t)
		_, err := a.createGenie(c.in)
		var refusal genieRefusal
		if !errors.As(err, &refusal) {
			t.Fatalf("%s: createGenie error = %v, want a genieRefusal", c.name, err)
		}
		if refusal.Reason != c.reason || refusal.Field != c.field {
			t.Fatalf("%s: refusal = %+v, want reason %q field %q", c.name, refusal, c.reason, c.field)
		}
		if _, err := os.Stat(a.geniesPath); !os.IsNotExist(err) {
			t.Fatalf("%s: a refusal wrote genies.json: %v", c.name, err)
		}
	}
}

// A duplicate is case-insensitive, and editing a Genie keeps its own name.
func TestGenieNamesAreUniqueIgnoringCase(t *testing.T) {
	a := genieApp(t)
	ada := mustCreate(t, a, genieInput{Name: "Ada", Harness: "claude"})
	_, err := a.createGenie(genieInput{Name: "ada", Harness: "codex"})
	var refusal genieRefusal
	if !errors.As(err, &refusal) || refusal.Reason != "duplicate" {
		t.Fatalf("duplicate create = %v, want reason duplicate", err)
	}
	if _, err := a.updateGenie(ada.ID, genieInput{Name: "Ada", Harness: "codex"}); err != nil {
		t.Fatalf("editing Ada keeping her name: %v", err)
	}
}

// At most one Genie is the default. Setting one clears the others.
func TestGenieDefaultIsAtMostOne(t *testing.T) {
	a := genieApp(t)
	mustCreate(t, a, genieInput{Name: "Ada", Harness: "claude", Default: true})
	ben := mustCreate(t, a, genieInput{Name: "Ben", Harness: "codex", Default: true})
	mustCreate(t, a, genieInput{Name: "Chen", Harness: "pi"})
	list, err := a.listGenies()
	if err != nil {
		t.Fatal(err)
	}
	defaults := map[string]bool{}
	for _, g := range list {
		if g.Default {
			defaults[g.Name] = true
		}
	}
	if len(defaults) != 1 || !defaults["Ben"] {
		t.Fatalf("defaults after Ben took it = %v, want only Ben", defaults)
	}
	if _, err := a.updateGenie(ben.ID, genieInput{Name: "Ben", Harness: "codex", Default: false}); err != nil {
		t.Fatal(err)
	}
	list, _ = a.listGenies()
	for _, g := range list {
		if g.Default {
			t.Fatalf("%s is default after the default was unchecked", g.Name)
		}
	}
}

// Editing keeps the identity and the scratch folder; only the settings change.
func TestGenieUpdateKeepsIdentityAndScratchFolder(t *testing.T) {
	a := genieApp(t)
	ada := mustCreate(t, a, genieInput{Name: "Ada", Harness: "claude", Model: "haiku"})
	chen, err := a.updateGenie(ada.ID, genieInput{Name: "Chen", Harness: "codex", Model: "gpt", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if chen.ID != ada.ID || chen.ScratchDir != ada.ScratchDir || chen.Name != "Chen" || chen.Harness != "codex" || chen.Effort != "high" {
		t.Fatalf("updated record = %+v, want Ada's identity and folder under the new settings", chen)
	}
	if _, err := os.Stat(chen.ScratchDir); err != nil {
		t.Fatalf("scratch folder after an edit: %v", err)
	}
}

func TestGenieUpdateRefusesAndMissingIDs(t *testing.T) {
	a := genieApp(t)
	ada := mustCreate(t, a, genieInput{Name: "Ada", Harness: "claude"})
	mustCreate(t, a, genieInput{Name: "Ben", Harness: "claude"})
	_, err := a.updateGenie(ada.ID, genieInput{Name: "Ben", Harness: "claude"})
	var refusal genieRefusal
	if !errors.As(err, &refusal) || refusal.Reason != "duplicate" {
		t.Fatalf("renaming to a taken name = %v, want duplicate", err)
	}
	if _, err := a.updateGenie("genie-missing", genieInput{Name: "Cleo", Harness: "claude"}); !errors.Is(err, errGenieNotFound) {
		t.Fatalf("update of a missing Genie = %v, want errGenieNotFound", err)
	}
}

// Delete removes the record and the Genie's scratch folder, which scimux owns
// (DECISIONS GN-15). The session log is not touched here.
func TestGenieDeleteRemovesTheRecordAndTheFolder(t *testing.T) {
	a := genieApp(t)
	ada := mustCreate(t, a, genieInput{Name: "Ada", Harness: "claude"})
	ben := mustCreate(t, a, genieInput{Name: "Ben", Harness: "codex"})
	if err := a.deleteGenie(ada.ID); err != nil {
		t.Fatal(err)
	}
	list, err := a.listGenies()
	if err != nil || len(list) != 1 || list[0].ID != ben.ID {
		t.Fatalf("after delete listGenies() = %+v, %v; want only Ben", list, err)
	}
	if _, err := os.Stat(ada.ScratchDir); !os.IsNotExist(err) {
		t.Fatalf("delete left Ada's scratch folder (stat err %v); GN-15 removes it", err)
	}
	if err := a.deleteGenie(ada.ID); !errors.Is(err, errGenieNotFound) {
		t.Fatalf("second delete = %v, want errGenieNotFound", err)
	}
}

// A damaged list is reported and never overwritten, so a write cannot lose the
// Genies that are still on disk.
func TestGenieDamagedListIsNeverOverwritten(t *testing.T) {
	a := genieApp(t)
	if err := os.MkdirAll(filepath.Dir(a.geniesPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.geniesPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.listGenies(); !errors.Is(err, errGeniesDamaged) {
		t.Fatalf("listGenies() on damage = %v, want errGeniesDamaged", err)
	}
	if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "claude"}); !errors.Is(err, errGeniesDamaged) {
		t.Fatalf("createGenie() on damage = %v, want errGeniesDamaged", err)
	}
	if got, _ := os.ReadFile(a.geniesPath); string(got) != "{not json" {
		t.Fatalf("damaged genies.json was overwritten: %q", got)
	}
}

func TestGenieOversizedListIsDamaged(t *testing.T) {
	a := genieApp(t)
	if err := os.MkdirAll(filepath.Dir(a.geniesPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.geniesPath, []byte(strings.Repeat(" ", genieFileMax+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.listGenies(); !errors.Is(err, errGeniesDamaged) {
		t.Fatalf("listGenies() on an oversized file = %v, want errGeniesDamaged", err)
	}
}

// A failed write keeps the previous list and leaves no folder for the Genie
// that did not get saved.
func TestGenieFailedWriteKeepsTheListAndLeavesNoFolder(t *testing.T) {
	a := genieApp(t)
	ada := mustCreate(t, a, genieInput{Name: "Ada", Harness: "claude"})
	withTempSeam(t, func(dir, pattern string) (*os.File, error) {
		return nil, errors.New("disk full")
	})
	if _, err := a.createGenie(genieInput{Name: "Ben", Harness: "codex"}); err == nil {
		t.Fatal("create succeeded through a failed write")
	}
	list, err := a.listGenies()
	if err != nil || len(list) != 1 || list[0].ID != ada.ID {
		t.Fatalf("after a failed write listGenies() = %+v, %v; want Ada only", list, err)
	}
	entries, err := os.ReadDir(a.genieDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("genie folders after a failed write = %d, want Ada's only", len(entries))
	}
}

// A scratch folder that cannot be made refuses the save: no record is written
// without the private folder it names.
func TestGenieScratchFolderFailureRefusesTheSave(t *testing.T) {
	a := genieApp(t)
	if err := os.WriteFile(a.genieDir, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.createGenie(genieInput{Name: "Ada", Harness: "claude"}); err == nil {
		t.Fatal("create succeeded without a scratch folder")
	}
	if _, err := os.Stat(a.geniesPath); !os.IsNotExist(err) {
		t.Fatalf("a refused save wrote genies.json: %v", err)
	}
}

// A genies.json that exists but cannot be read is damaged, not empty: reading it
// as empty would let the next save replace the Genies that are still there.
func TestGenieUnreadableListIsDamaged(t *testing.T) {
	a := genieApp(t)
	if err := os.MkdirAll(a.geniesPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := a.listGenies(); !errors.Is(err, errGeniesDamaged) {
		t.Fatalf("listGenies() on an unreadable list = %v, want errGeniesDamaged", err)
	}
}

// Update and delete read the same list as create, so a damaged list refuses
// them too, and nothing is written.
func TestGenieUpdateAndDeleteRefuseADamagedList(t *testing.T) {
	a := genieApp(t)
	if err := os.MkdirAll(filepath.Dir(a.geniesPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.geniesPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.updateGenie("genie-x", genieInput{Name: "Ada", Harness: "claude"}); !errors.Is(err, errGeniesDamaged) {
		t.Fatalf("updateGenie() on damage = %v, want errGeniesDamaged", err)
	}
	if err := a.deleteGenie("genie-x"); !errors.Is(err, errGeniesDamaged) {
		t.Fatalf("deleteGenie() on damage = %v, want errGeniesDamaged", err)
	}
}

// An edit that makes the Genie the default clears the other default in the same
// write, and a failed write leaves the record it would have changed as it was.
func TestGenieUpdateSetsTheDefaultAndKeepsItOnAFailedWrite(t *testing.T) {
	a := genieApp(t)
	ada := mustCreate(t, a, genieInput{Name: "Ada", Harness: "claude", Default: true})
	ben := mustCreate(t, a, genieInput{Name: "Ben", Harness: "codex"})
	moved, err := a.updateGenie(ben.ID, genieInput{Name: "Ben", Harness: "codex", Default: true})
	if err != nil || !moved.Default {
		t.Fatalf("updateGenie(make default) = %+v, %v", moved, err)
	}
	list, _ := a.listGenies()
	for _, g := range list {
		if g.Default != (g.ID == ben.ID) {
			t.Fatalf("%s default = %v after Ben took it", g.Name, g.Default)
		}
	}
	withTempSeam(t, func(dir, pattern string) (*os.File, error) {
		return nil, errors.New("disk full")
	})
	if _, err := a.updateGenie(ada.ID, genieInput{Name: "Cleo", Harness: "claude", Default: true}); err == nil {
		t.Fatal("update succeeded through a failed write")
	}
	after, _ := a.listGenies()
	for _, g := range after {
		if g.ID == ada.ID && (g.Name != "Ada" || g.Default) {
			t.Fatalf("a failed write changed Ada to %+v", g)
		}
	}
}

// An edit cannot save over a scratch folder that is not a folder: the record
// keeps its settings and the refusal is reported.
func TestGenieUpdateRefusesAScratchFolderThatIsNotADirectory(t *testing.T) {
	a := genieApp(t)
	ada := mustCreate(t, a, genieInput{Name: "Ada", Harness: "claude"})
	if err := os.RemoveAll(ada.ScratchDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ada.ScratchDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.updateGenie(ada.ID, genieInput{Name: "Cleo", Harness: "claude"}); err == nil {
		t.Fatal("update saved over a scratch path that is a file")
	}
}

// A list that cannot be encoded is not published, and the folder made for the
// Genie that was refused is removed.
func TestGenieEncodeFailureKeepsTheListAndRemovesTheFolder(t *testing.T) {
	a := genieApp(t)
	ada := mustCreate(t, a, genieInput{Name: "Ada", Harness: "claude"})
	old := marshalGenies
	marshalGenies = func(v any, prefix, indent string) ([]byte, error) {
		return nil, errors.New("encode failed")
	}
	t.Cleanup(func() { marshalGenies = old })
	if _, err := a.createGenie(genieInput{Name: "Ben", Harness: "codex"}); err == nil {
		t.Fatal("create succeeded through an encode failure")
	}
	list, err := a.listGenies()
	if err != nil || len(list) != 1 || list[0].ID != ada.ID {
		t.Fatalf("after an encode failure listGenies() = %+v, %v; want Ada only", list, err)
	}
	entries, _ := os.ReadDir(a.genieDir)
	if len(entries) != 1 {
		t.Fatalf("genie folders after an encode failure = %d, want Ada's only", len(entries))
	}
}
