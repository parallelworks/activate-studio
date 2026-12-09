package settings

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type goldenCase struct {
	Name  string            `json:"name"`
	Auth  bool              `json:"auth"`
	Env   map[string]string `json:"env"`
	Saved json.RawMessage   `json:"saved"`
}

// TestEffectiveMatchesNode compares Effective with what effectiveSettings()
// of the Node server gave on the same cases, recorded in
// testdata/effective.golden.json.
func TestEffectiveMatchesNode(t *testing.T) {
	var cases []goldenCase
	readJSON(t, "testdata/cases.json", &cases)
	var golden []struct {
		Name      string          `json:"name"`
		Effective json.RawMessage `json:"effective"`
	}
	readJSON(t, "testdata/effective.golden.json", &golden)
	if len(golden) != len(cases) {
		t.Fatalf("%d golden values for %d cases: a case needs its recorded value", len(golden), len(cases))
	}
	for i, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			dir := t.TempDir()
			if string(c.Saved) != "null" {
				os.WriteFile(filepath.Join(dir, "settings.json"), c.Saved, 0o644)
			}
			s := Open(dir, "/somewhere/kb", c.Auth, func(k string) (string, bool) { v, ok := c.Env[k]; return v, ok })
			got, _ := json.Marshal(s.Effective())
			if !jsonEqual(t, got, golden[i].Effective) {
				t.Errorf("Go:   %s\nNode: %s", got, golden[i].Effective)
			}
		})
	}
}

func jsonEqual(t *testing.T, a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		t.Fatal("not JSON")
	}
	ax, _ := json.Marshal(x)
	by, _ := json.Marshal(y)
	return bytes.Equal(ax, by)
}

func readJSON(t *testing.T, file string, v any) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

func TestRereadOnChangeAndKeepLastGoodRead(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	s := Open(dir, "/kb", false, func(string) (string, bool) { return "", false })
	if s.Effective().AppName != "Studio" {
		t.Fatal("default name")
	}
	os.WriteFile(file, []byte(`{"appName":"One"}`), 0o644)
	if s.Effective().AppName != "One" {
		t.Fatal("not reread after a write")
	}
	tmp := file + ".x"
	os.WriteFile(tmp, []byte(`{"appName":"Two"}`), 0o644)
	os.Rename(tmp, file)
	if s.Effective().AppName != "Two" {
		t.Fatal("not reread after a rename of the same size")
	}
	os.WriteFile(file, []byte(`{"appName": "Thr`), 0o644)
	if s.Effective().AppName != "Two" {
		t.Fatal("a half-written file replaced the last good read")
	}
	os.Remove(file)
	if s.Effective().AppName != "Studio" {
		t.Fatal("a removed file still counts")
	}
}

func TestUpdateKeepsOtherKeysAndRenames(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	os.WriteFile(file, []byte(`{"appName":"Kept","futureKey":{"a":1}}`), 0o644)
	s := Open(dir, "/kb", false, func(string) (string, bool) { return "", false })
	if err := s.Update(map[string]any{"kbLabel": "Docs", "appName": nil}); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	b, _ := os.ReadFile(file)
	json.Unmarshal(b, &m)
	if m["kbLabel"] != "Docs" || m["appName"] != nil || m["futureKey"] == nil {
		t.Fatalf("saved %s", b)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Fatalf("left %d files", len(ents))
	}
	if s.Effective().KbLabel != "Docs" {
		t.Fatal("own write not seen")
	}
}

// The defaults a fresh install starts with, and the environment switches a
// deployment turns them with.
func TestDefaultsAndEnvironmentSwitches(t *testing.T) {
	open := func(env map[string]string) Effective {
		return Open(t.TempDir(), "/Users/dana/Documents", false, func(k string) (string, bool) { v, ok := env[k]; return v, ok }).Effective()
	}

	personal := open(nil)
	if len(personal.SuggestedPrompts) < 4 || !slices.Equal(personal.SuggestedPrompts, PersonalPrompts) {
		t.Errorf("personal prompts: %q", personal.SuggestedPrompts)
	}
	if personal.KbMission != PersonalMission || !strings.Contains(personal.KbMission, "one person's own files") {
		t.Errorf("personal mission: %q", personal.KbMission)
	}
	deployed := open(map[string]string{"PW_PLATFORM_HOST": "platform.example.com"})
	if deployed.KbMission != "" || !slices.Contains(deployed.SuggestedPrompts, "What is in this knowledge base?") {
		t.Errorf("a deployed Studio: mission %q, prompts %q", deployed.KbMission, deployed.SuggestedPrompts)
	}
	own := open(map[string]string{"KB_MISSION": "A lab notebook.", "SUGGESTED_PROMPTS": `["One question"]`})
	if own.KbMission != "A lab notebook." || !slices.Equal(own.SuggestedPrompts, []string{"One question"}) {
		t.Errorf("the environment's own: mission %q, prompts %q", own.KbMission, own.SuggestedPrompts)
	}

	if !personal.DelegationEnabled || open(map[string]string{"DELEGATION_ENABLED": "0"}).DelegationEnabled {
		t.Error("delegation is on by default and DELEGATION_ENABLED=0 turns it off")
	}
	if personal.MaxToolRounds != 50 || open(map[string]string{"STUDIO_MAX_TOOL_ROUNDS": "80"}).MaxToolRounds != 80 {
		t.Errorf("tool rounds: %v by default", personal.MaxToolRounds)
	}
	if personal.VoicePreview || personal.VoiceService != DefaultVoiceService {
		t.Errorf("voice on by default, or not at the default service: %v %q", personal.VoicePreview, personal.VoiceService)
	}
	if v := open(map[string]string{"VOICE_PREVIEW": "1", "VOICE_SERVICE_URL": "http://127.0.0.1:8770"}); !v.VoicePreview || v.VoiceService != "http://127.0.0.1:8770" {
		t.Errorf("VOICE_PREVIEW=1: %v %q", v.VoicePreview, v.VoiceService)
	}
	// The Unmute voice the preview replaced is not read.
	if v := open(map[string]string{"VOICE_ENABLED": "1", "VOICE_URL": "https://unmute.example"}); v.VoicePreview || v.VoiceService != DefaultVoiceService {
		t.Errorf("VOICE_ENABLED=1 turned the voice preview on: %v %q", v.VoicePreview, v.VoiceService)
	}
}
