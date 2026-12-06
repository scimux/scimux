package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/scimux/scimux/internal/privatefs"
)

// genie_store.go — the Genie list in genies.json: read, validate and publish
// under one lock (genieMu). Only the muxer reads and writes it, and it is
// written only by these three operations. A damaged file is never overwritten.

// genieFile is the on-disk document.
type genieFile struct {
	Genies []genie `json:"genies"`
	// Retired lists the warm node ids of deleted Genies. Their logs stay
	// searchable, but Activities keeps them hidden (GN-3, GN-15).
	Retired []string `json:"retired_nodes,omitempty"`
	// PrivateNodes retains the creation-time no-history ownership policy after
	// a Genie is evicted or deleted, so transcript recovery cannot replay it.
	PrivateNodes []string `json:"private_history_nodes,omitempty"`
}

// listGenies returns every saved Genie. A missing file is an empty list and is
// not created by reading.
func (a *app) listGenies() ([]genie, error) {
	a.genieMu.Lock()
	defer a.genieMu.Unlock()
	return a.readGenies()
}

// createGenie validates in, makes the Genie's private scratch folder, and
// publishes the list with it. A failed write removes the folder it made.
func (a *app) createGenie(in genieInput) (genie, error) {
	a.genieMu.Lock()
	defer a.genieMu.Unlock()
	list, err := a.readGenies()
	if err != nil {
		return genie{}, err
	}
	saveHistory := true
	g := genie{ID: "genie-" + mustToken()[:16], SaveHistory: &saveHistory}
	if err := applyGenieInput(&g, in, list); err != nil {
		return genie{}, err
	}
	g.ScratchDir = filepath.Join(a.genieDir, g.ID, "scratch")
	if err := privatefs.EnsureDir(g.ScratchDir, 0o700); err != nil {
		return genie{}, err
	}
	next := append(append([]genie(nil), list...), g)
	if g.Default {
		claimGenieDefault(next, g.ID)
	}
	if err := a.writeGenies(next); err != nil {
		_ = os.RemoveAll(filepath.Join(a.genieDir, g.ID))
		return genie{}, err
	}
	return g, nil
}

// updateGenie edits the Genie with id. Its ID and scratch folder never change.
func (a *app) updateGenie(id string, in genieInput) (genie, error) {
	a.genieMu.Lock()
	defer a.genieMu.Unlock()
	list, err := a.readGenies()
	if err != nil {
		return genie{}, err
	}
	at := indexGenie(list, id)
	if at < 0 {
		return genie{}, errGenieNotFound
	}
	g := list[at]
	if in.SaveHistory != nil && *in.SaveHistory != g.savesHistory() {
		return genie{}, genieRefusal{Reason: genieReasonImmutable, Field: "save_history"}
	}
	if err := applyGenieInput(&g, in, list); err != nil {
		return genie{}, err
	}
	if err := privatefs.EnsureDir(g.ScratchDir, 0o700); err != nil {
		return genie{}, err
	}
	next := append([]genie(nil), list...)
	next[at] = g
	if g.Default {
		claimGenieDefault(next, g.ID)
	}
	if err := a.writeGenies(next); err != nil {
		return genie{}, err
	}
	return g, nil
}

// genieNodeIDs is the set of warm node ids bound to a Genie. Activities hides
// them; the muxer and Find still know them (GN-3).
func (a *app) genieNodeIDs() map[string]bool {
	ids := map[string]bool{}
	a.genieMu.Lock()
	f, err := a.readGenieFile()
	a.genieMu.Unlock()
	if err != nil {
		return ids
	}
	for _, g := range f.Genies {
		for _, node := range g.Nodes {
			ids[node] = true
		}
		if g.NodeID != "" {
			ids[g.NodeID] = true
		}
	}
	for _, node := range f.Retired {
		ids[node] = true
	}
	return ids
}

// setGenieNodeID records the warm node a Genie is bound to (GN-3).
func (a *app) setGenieNodeID(id, nodeID string) error {
	a.genieMu.Lock()
	defer a.genieMu.Unlock()
	f, err := a.readGenieFile()
	if err != nil {
		return err
	}
	at := indexGenie(f.Genies, id)
	if at < 0 {
		return errGenieNotFound
	}
	next := append([]genie(nil), f.Genies...)
	next[at].NodeID = nodeID
	if nodeID != "" && !containsString(next[at].Nodes, nodeID) {
		next[at].Nodes = append(next[at].Nodes, nodeID)
	}
	if nodeID != "" && !next[at].savesHistory() && !containsString(f.PrivateNodes, nodeID) {
		f.PrivateNodes = append(f.PrivateNodes, nodeID)
	}
	f.Genies = next
	return a.writeGenieFile(f)
}

func (a *app) privateHistoryNode(nodeID string) (bool, error) {
	if nodeID == "" {
		return false, nil
	}
	a.genieMu.Lock()
	f, err := a.readGenieFile()
	a.genieMu.Unlock()
	if err != nil {
		return false, err
	}
	return containsString(f.PrivateNodes, nodeID), nil
}

// deleteGenie removes the record and the Genie's scratch folder, which scimux
// owns (GN-15). Its warm node id is retired, so Activities keeps hiding it.
// The session log is not touched.
func (a *app) deleteGenie(id string) error {
	a.genieMu.Lock()
	defer a.genieMu.Unlock()
	f, err := a.readGenieFile()
	if err != nil {
		return err
	}
	at := indexGenie(f.Genies, id)
	if at < 0 {
		return errGenieNotFound
	}
	for _, node := range f.Genies[at].Nodes {
		f.Retired = append(f.Retired, node)
	}
	f.Genies = append(append([]genie(nil), f.Genies[:at]...), f.Genies[at+1:]...)
	if err := a.writeGenieFile(f); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Join(a.genieDir, id))
}

// applyGenieInput checks in against the rules and, when it passes, copies the
// editable fields onto g. The first failing rule is the refusal.
func applyGenieInput(g *genie, in genieInput, list []genie) error {
	if reason := genieNameReason(in.Name, list, g.ID); reason != "" {
		return genieRefusal{Reason: reason, Field: "name"}
	}
	if !genieHarnessKnown(in.Harness) {
		return genieRefusal{Reason: genieReasonUnknownHarness, Field: "harness"}
	}
	if reason := genieFieldReason(in.Model); reason != "" {
		return genieRefusal{Reason: reason, Field: "model"}
	}
	if reason := genieFieldReason(in.Effort); reason != "" {
		return genieRefusal{Reason: reason, Field: "effort"}
	}
	g.Name = in.Name
	g.Harness = in.Harness
	g.Model = in.Model
	g.Effort = in.Effort
	g.AutoApprove = in.AutoApprove
	if in.SaveHistory != nil {
		value := *in.SaveHistory
		g.SaveHistory = &value
	}
	g.Default = in.Default
	return nil
}

// claimGenieDefault makes id the only default: every other Genie is cleared.
func claimGenieDefault(list []genie, id string) {
	for i := range list {
		if list[i].ID != id {
			list[i].Default = false
		}
	}
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func indexGenie(list []genie, id string) int {
	for i, g := range list {
		if g.ID == id {
			return i
		}
	}
	return -1
}

// readGenies parses genies.json. A missing file is empty; anything that cannot
// be read as a list is errGeniesDamaged, and it is left as it is on disk.
func (a *app) readGenies() ([]genie, error) {
	f, err := a.readGenieFile()
	return f.Genies, err
}

// readGenieFile parses the whole document, retired ids included.
func (a *app) readGenieFile() (genieFile, error) {
	var f genieFile
	b, err := os.ReadFile(a.geniesPath)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, fmt.Errorf("%w: %v", errGeniesDamaged, err)
	}
	if len(b) > genieFileMax {
		return f, errGeniesDamaged
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return genieFile{}, errGeniesDamaged
	}
	return f, nil
}

// marshalGenies encodes the list. A plain struct cannot fail to marshal; the seam
// lets a test exercise the error return all the same.
var marshalGenies = json.MarshalIndent

// writeGenies publishes the whole list through the owner-only atomic writer.
func (a *app) writeGenies(list []genie) error {
	f, err := a.readGenieFile()
	if err != nil {
		return err
	}
	f.Genies = list
	return a.writeGenieFile(f)
}

// writeGenieFile publishes the whole document through the owner-only writer.
func (a *app) writeGenieFile(f genieFile) error {
	b, err := marshalGenies(f, "", "  ")
	if err != nil {
		return err
	}
	return writeOwnerFileAtomic(a.geniesPath, ".genies-*.tmp", b)
}
