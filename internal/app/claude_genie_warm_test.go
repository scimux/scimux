package app

import (
	"testing"

	"github.com/scimux/scimux/internal/sessionworker"
)

// A Genie warm launch is the only Claude launch that may carry no first prompt
// (DECISIONS GN-1). It pastes nothing, takes no submit latch and starts no
// initial delivery; an ordinary launch with an empty prompt stays refused.
func TestClaudeGenieWarmLaunchNeedsNoFirstPrompt(t *testing.T) {
	warm := sessionworker.LaunchRequest{NodeID: "genie-ada", Agent: "claude", Title: "ada", Dir: "/work/demo/ada", Warm: true}
	ordinary := warm
	ordinary.Warm = false

	if !claudeLaunchEmptyPromptAllowed(warm) {
		t.Fatalf("warm launch with no prompt is refused; a Genie warm launch must be accepted")
	}
	if claudeLaunchEmptyPromptAllowed(ordinary) {
		t.Fatalf("ordinary launch with no prompt is accepted; only a Genie warm launch may omit the prompt")
	}
	if claudeLaunchDeliversFirstPrompt(warm) {
		t.Fatalf("warm launch delivers a first prompt; it must not paste, latch or start initial delivery")
	}
	withPrompt := ordinary
	withPrompt.Prompt = "hello"
	if !claudeLaunchDeliversFirstPrompt(withPrompt) {
		t.Fatalf("ordinary launch with a prompt does not deliver it")
	}
}
