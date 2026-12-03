package sessionlog

import (
	"reflect"
	"testing"
)

// TestOwnerRuleStateRoundTripsAndResumesIdentically: a rule exported mid-log and
// restored resolves the same records as the rule that was never exported.
func TestOwnerRuleStateRoundTripsAndResumesIdentically(t *testing.T) {
	var live OwnerRule
	live.Step(Event{T: "source"}, nil)
	live.Step(Event{T: "tool"}, []int{1}) // waits for the next visible turn
	live.Step(Event{T: "user", Text: "first"}, nil)
	live.Step(Event{T: "tool"}, []int{2}) // owned by the newest turn of the segment
	live.Step(Event{T: "tool"}, []int{4}) // still waiting

	restored := RuleFrom(live.State())
	if !reflect.DeepEqual(restored.State(), live.State()) {
		t.Fatalf("restored state %+v, want %+v", restored.State(), live.State())
	}
	for _, ev := range []Event{{T: "assistant", Text: "second"}, {T: "source"}, {T: "tool"}} {
		gotLive, dropLive := live.Step(ev, []int{9})
		gotRest, dropRest := restored.Step(ev, []int{9})
		if !reflect.DeepEqual(gotLive, gotRest) || !reflect.DeepEqual(dropLive, dropRest) {
			t.Fatalf("after %s: live resolved %v dropped %v, restored resolved %v dropped %v",
				ev.T, gotLive, dropLive, gotRest, dropRest)
		}
	}
}
