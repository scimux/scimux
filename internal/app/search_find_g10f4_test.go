package app

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/scimux/scimux/internal/sessionlog"
)

// g10f4Addr is a row's address as the find answer writes it.
type g10f4Addr struct {
	Segment int `json:"segment"`
	Record  int `json:"record"`
}

// g10f4Row is the part of a find row these tests read.
type g10f4Row struct {
	Kind    string     `json:"kind"`
	Address g10f4Addr  `json:"address"`
	Owner   *g10f4Addr `json:"owner"`
}

// g10f4Rows decodes the find rows of one /api/search answer.
func g10f4Rows(t *testing.T, a *app, url string) []g10f4Row {
	t.Helper()
	rec := httptest.NewRecorder()
	a.handleSearch(rec, httptest.NewRequest("GET", url, nil))
	if rec.Code != 200 {
		t.Fatalf("GET %s code = %d, body %s", url, rec.Code, rec.Body.String())
	}
	var out struct {
		Find struct {
			Rows []g10f4Row `json:"rows"`
		} `json:"find"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", url, err)
	}
	return out.Find.Rows
}

// G10F4 F9: a file row names the turn that owns the file, the owner rule's turn
// (the nearest visible turn before the file in its segment). The jump lands on
// that turn by its address, as a message row does; the file keeps its own record.
func TestFindFileRowNamesItsOwningTurn(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	liveNode(a, &Node{ID: "alpha", Title: "Alpha", Agent: "claude", Dir: a.home, CreatedAt: "2026-07-14T00:00:00Z"})
	appendLog(t, a, "alpha.jsonl",
		sessionlog.NewMeta("alpha", "claude", "", "", a.home),
		sessionlog.Event{T: "user", Text: "attach the poller notes", Time: "2026-07-14T01:00:00Z"},
		sessionlog.Event{T: "asset", Time: "2026-07-14T01:00:01Z", Asset: &sessionlog.AssetEvent{
			ID: "cccccccccccccccc", Name: "poller notes.md", Mime: "text/markdown", Storage: "inline"}},
		sessionlog.Event{T: "assistant", Text: "the notes are attached", Time: "2026-07-14T02:00:00Z"},
	)
	publishFindIndex(t, a)

	rows := g10f4Rows(t, a, "/api/search?q=poller")
	var turn, file *g10f4Row
	for i := range rows {
		switch rows[i].Kind {
		case "message":
			turn = &rows[i]
		case "file":
			file = &rows[i]
		}
	}
	if turn == nil || file == nil {
		t.Fatalf("rows = %+v, want one message and one file", rows)
	}
	if file.Owner == nil {
		t.Fatalf("file row carries no owner: %+v", *file)
	}
	if *file.Owner != turn.Address {
		t.Errorf("file owner = %+v, want the owning turn's address %+v", *file.Owner, turn.Address)
	}
	if file.Address == turn.Address {
		t.Errorf("the file's own address %+v was replaced by the turn's; it must stay the file's record", file.Address)
	}
}
