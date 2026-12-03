package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/scimux/scimux/internal/team"
)

// serveEdits accepts People edit writes only. Edits are read through the
// comments read response, so the route has no GET.
func (h *teamHandler) serveEdits(w http.ResponseWriter, r *http.Request, id team.CopyID) {
	if r.Method != http.MethodPost {
		writeTeamError(w, http.StatusNotFound, "not_found")
		return
	}
	h.postEdit(w, r, id)
}

// postEdit appends one edit of an earlier People comment that this viewer
// wrote. team.ParseEditEvent is the only validator of edit records, so the
// text bound and the blank-text rule are decided there.
func (h *teamHandler) postEdit(w http.ResponseWriter, r *http.Request, id team.CopyID) {
	if !h.bindPeopleCopyFromQuery(w, r, id) {
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil || !utf8.Valid(raw) {
		writeTeamError(w, http.StatusBadRequest, "bad_request")
		return
	}
	var req struct {
		Target *uint64 `json:"target"`
		Text   *string `json:"text"`
		Key    *string `json:"key"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || req.Target == nil || req.Text == nil || req.Key == nil || !subHex(*req.Key, 16) || *req.Target == 0 {
		writeTeamError(w, http.StatusBadRequest, "bad_request")
		return
	}
	var extra json.RawMessage
	if dec.Decode(&extra) != io.EOF {
		writeTeamError(w, http.StatusBadRequest, "bad_request")
		return
	}
	h.appendPeopleAnnotation(w, r, id, peopleAnnotation{
		target:    *req.Target,
		keyPrefix: "e/",
		key:       *req.Key,
		check: func(target team.MirrorRecord, inst string) (int, string) {
			if target.Author != inst {
				return http.StatusForbidden, "not_author"
			}
			return 0, ""
		},
		body: func(target team.MirrorRecord, inst string, last uint64) ([]byte, bool) {
			var body bytes.Buffer
			enc := json.NewEncoder(&body)
			enc.SetEscapeHTML(false)
			_ = enc.Encode(struct {
				Version int    `json:"v"`
				Type    string `json:"t"`
				Target  uint64 `json:"target"`
				Text    string `json:"text"`
			}{1, "edit", target.Seq, *req.Text})
			encoded := bytes.TrimSpace(body.Bytes())
			// The sequence only has to follow the target; the relay assigns the real one.
			_, ok := team.ParseEditEvent(team.MirrorRecord{Seq: last + 1, Key: "e/" + *req.Key, Author: inst, Body: encoded}, target)
			return encoded, ok
		},
	})
}
