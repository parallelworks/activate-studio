//go:build !windows

package pwstand

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Stop, as piko's /stop: the running turn ends at once and no answer of it
// comes later, the session's goal is paused so it starts no turn, and a
// session with nothing running answers as stopped.
func TestStopEndsTheTurnAndPausesTheGoal(t *testing.T) {
	d := signedIn(t)
	id := session(t, d)
	base := "/v1/sessions/" + id
	if code, _ := do(t, d, "POST", base+"/stop", ""); code != 204 {
		t.Fatalf("with nothing running: %d", code)
	}

	_, m := do(t, d, "POST", base+"/messages", `{"text":"take 30s then answer"}`)
	tid := m["turnId"]
	waitFor(t, d, id, func(e event) bool { return e["type"] == "user_message" && e["turnId"] == tid })
	stopped := time.Now()
	if code, _ := do(t, d, "POST", base+"/stop", ""); code != 204 {
		t.Fatalf("stop: %d", code)
	}
	end := waitFor(t, d, id, func(e event) bool { return e["turnId"] == tid && e["turnEnd"] != nil })
	if end["type"] != "error" || end["interrupted"] != true || time.Since(stopped) > 5*time.Second {
		t.Errorf("the turn ended %s after stop with %v", time.Since(stopped), end)
	}
	if code, _ := do(t, d, "POST", base+"/stop", ""); code != 204 {
		t.Errorf("a second stop: %d", code)
	}
	if _, o := do(t, d, "GET", base, ""); o["status"] != "idle" || o["goal"] != nil {
		t.Errorf("after stop: %v, goal %v", o["status"], o["goal"])
	}

	// A goal: set, it starts a turn; Stop ends that and pauses the goal.
	code, g := do(t, d, "POST", base+"/goal", `{"args":"take 30s toward the goal"}`)
	if st, _ := g["status"].(map[string]any); code != 200 || g["condition"] != "take 30s toward the goal" || st["active"] != true || st["paused"] != false {
		t.Fatalf("set: %d %v", code, g)
	}
	run := waitFor(t, d, id, func(e event) bool { return e["type"] == "user_message" && e["content"] == "take 30s toward the goal" })
	do(t, d, "POST", base+"/stop", "")
	waitFor(t, d, id, func(e event) bool { return e["turnId"] == run["turnId"] && e["turnEnd"] != nil })
	time.Sleep(200 * time.Millisecond)
	_, o := do(t, d, "GET", base, "")
	if st, _ := o["goal"].(map[string]any); o["status"] != "idle" || st["paused"] != true || st["active"] != false {
		t.Errorf("after stop: %v, goal %v", o["status"], o["goal"])
	}
	if _, g := do(t, d, "POST", base+"/goal", `{"args":"pause"}`); g["output"] != "The goal is already paused." {
		t.Errorf("pause again: %v", g)
	}
	if _, g := do(t, d, "POST", base+"/goal", `{"args":""}`); !strings.Contains(fmt.Sprint(g["output"]), "paused") || g["condition"] != "take 30s toward the goal" {
		t.Errorf("read: %v", g)
	}
	d.mu.Lock()
	answered := strings.Contains(fmt.Sprint(d.sessions[id].History), "kind:assistant")
	d.mu.Unlock()
	if answered {
		t.Error("a stopped turn answered")
	}

	// Resumed, it runs again; cleared, it is gone.
	if _, g := do(t, d, "POST", base+"/goal", `{"args":"resume"}`); g["status"].(map[string]any)["active"] != true {
		t.Errorf("resume: %v", g)
	}
	again := waitFor(t, d, id, func(e event) bool {
		return e["type"] == "user_message" && e["turnId"] != run["turnId"] && e["content"] == "take 30s toward the goal"
	})
	do(t, d, "POST", base+"/stop", "")
	// The stopped turn saves the session as it ends: waited for, as above.
	waitFor(t, d, id, func(e event) bool { return e["turnId"] == again["turnId"] && e["turnEnd"] != nil })
	if _, g := do(t, d, "POST", base+"/goal", `{"args":"clear"}`); g["output"] != "Goal cleared." || g["status"] != nil {
		t.Errorf("clear: %v", g)
	}
}
