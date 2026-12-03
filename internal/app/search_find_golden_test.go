package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"testing"
)

// findGoldenPath is the golden new-shape answer that the browser test renders
// through the current search.js (the base renderer until G7).
const (
	findGoldenPath     = "../../web/test/testdata/find-answer-golden.json"
	findGoldenWriteEnv = "SCIMUX_FIND_GOLDEN_WRITE"
)

// TestFindAnswerGoldenFixture keeps the committed golden answer in step with the
// server. Chat uids are random per run, so the default check compares shape: the
// status, the groups with their hits, the sections and the rows. Setting
// SCIMUX_FIND_GOLDEN_WRITE=1 rewrites the file from the current answer.
func TestFindAnswerGoldenFixture(t *testing.T) {
	a := findFixture(t, true)
	rec := httptest.NewRecorder()
	a.handleSearch(rec, httptest.NewRequest("GET", "/api/search?q=widget&origin="+alphaOrigin(t, a), nil))
	if rec.Code != 200 {
		t.Fatalf("code = %d", rec.Code)
	}
	if os.Getenv(findGoldenWriteEnv) == "1" {
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, rec.Body.Bytes(), "", "  "); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(findGoldenPath, append(pretty.Bytes(), '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(findGoldenPath)
	if err != nil {
		t.Fatalf("golden fixture: %v (write it with %s=1)", err, findGoldenWriteEnv)
	}
	var want, got findAnswer
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatalf("golden fixture is not an answer: %v", err)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if shape(got) != shape(want) {
		t.Errorf("golden fixture shape %s, the server answers %s (rewrite with %s=1)",
			shape(want), shape(got), findGoldenWriteEnv)
	}
}

// shape summarises an answer's counts, which the golden fixture must keep.
func shape(a findAnswer) string {
	hits := 0
	for _, g := range a.Groups {
		hits += len(g.Hits)
	}
	sectionRows := 0
	for _, s := range a.Find.Sections {
		sectionRows += len(s.Rows)
	}
	return fmt.Sprintf("%s groups=%d hits=%d sections=%d section_rows=%d rows=%d",
		a.Find.Status, len(a.Groups), hits, len(a.Find.Sections), sectionRows, len(a.Find.Rows))
}
