// genie_runtime.go — the warm Genie session runtime (Genie plan §3; DECISIONS
// GN-1, GN-5). G2 red stubs: behaviour is added in the green commit.
package app

import (
	"errors"

	"github.com/scimux/scimux/internal/sessionworker"
)

// genieWarmStart returns the Genie's warm node, launching it when needed.
func (a *app) genieWarmStart(g genie) (*Node, error) {
	return nil, errors.New("genie warm start: not implemented")
}

// claudeLaunchEmptyPromptAllowed reports whether a Claude launch may carry no
// first prompt: only a Genie warm launch.
func claudeLaunchEmptyPromptAllowed(req sessionworker.LaunchRequest) bool {
	return false
}

// claudeLaunchDeliversFirstPrompt reports whether the launch pastes its first
// prompt, latches the send gate and starts initial delivery.
func claudeLaunchDeliversFirstPrompt(req sessionworker.LaunchRequest) bool {
	return true
}
