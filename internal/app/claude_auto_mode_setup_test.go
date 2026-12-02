package app

import (
	"reflect"
	"testing"
)

// Claude Code offers "Teach auto mode about your environment?" as a numbered
// end-of-turn dialog once a user has enough startups and auto-mode denials.
// In a supervised pane that dialog would swallow the next delivered prompt as
// a menu answer, so every owned launch turns the offer (and the
// /auto-mode-setup command behind it) off through the documented
// skillOverrides setting. Claude deep-merges the --settings object with the
// user's own skillOverrides, so this one entry does not mask theirs.

var wantAutoModeSetupOverride = map[string]any{"auto-mode-setup": "off"}

func TestClaudeHookSettingsTurnOffAutoModeSetupOffer(t *testing.T) {
	const execPath = "/fixture/bin/scimux"
	const hookDir = "/fixture/hooks/h1"
	for _, tc := range []struct {
		name    string
		addDirs []string
	}{
		{"no granted dirs", nil},
		{"granted dir", []string{"/fixture/attachments/n1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := claudeHookSettingsJSON(execPath, hookDir, tc.addDirs...)
			if err != nil {
				t.Fatalf("settings JSON: %v", err)
			}
			doc := decodeClaudeSettingsDoc(t, raw)
			if got := doc["skillOverrides"]; !reflect.DeepEqual(got, wantAutoModeSetupOverride) {
				t.Fatalf("skillOverrides = %#v, want %#v\n%s", got, wantAutoModeSetupOverride, raw)
			}
		})
	}
}

func TestPrepareClaudeHookBundleTurnsOffAutoModeSetupOffer(t *testing.T) {
	a := newTestApp(t, &fakeTmux{})
	_, settingsPath, err := a.prepareClaudeHookBundle("n1")
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	doc := readClaudeSettingsFile(t, settingsPath)
	if got := doc["skillOverrides"]; !reflect.DeepEqual(got, wantAutoModeSetupOverride) {
		t.Fatalf("bundle skillOverrides = %#v, want %#v", got, wantAutoModeSetupOverride)
	}
}
