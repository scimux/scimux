package app

import (
	"errors"

	"github.com/scimux/scimux/internal/sessionlog"
)

var errGenieHistoryUnavailable = errors.New("private history owner is unavailable")

// genieSessionEvents selects one history source from the creation-time policy.
// A private Genie never falls back to the session-log file if its capable
// worker cannot answer.
func (a *app) genieSessionEvents(g genie, nodeID string) ([]sessionlog.Event, error) {
	if g.savesHistory() {
		return sessionlog.ReadEvents(a.sessionLogPath(nodeID)), nil
	}
	if a.workers == nil || !a.workers.manages(nodeID) || !a.workers.supports(nodeID, "private-history-v1") {
		return nil, errGenieHistoryUnavailable
	}
	return a.workers.PrivateEvents(nodeID)
}
