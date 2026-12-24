//go:build linux

package pikoinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestRealPikoSaysAKeyRefusedOrLost: what the real piko writes where the
// endpoint refuses the key of the entry the Studio handed it, and where its
// key file is gone, is what the Studio knows to say in its own words
// (KeyRefused, KeyUnread; web pwcode/turnFailure.ts and its test's
// piko-key-history.json), and piko writes a refusal twice, as a line and
// as the turn's error, which the session view draws once. PIKO_REAL_PW
// names the pw, or "fetch" with PIKO_REAL_PLATFORM (CI); Linux, in a
// network of its own.
func TestRealPikoSaysAKeyRefusedOrLost(t *testing.T) {
	pw := os.Getenv("PIKO_REAL_PW")
	if pw == "" {
		t.Skip("PIKO_REAL_PW names no pw")
	}
	if pw == "fetch" {
		// CI: pw as the Studio installs it from PIKO_REAL_PLATFORM, then
		// the test again in a network of its own, loopback only.
		cmd := exec.Command("unshare", "-rmnpf", "--mount-proc", "--", "sh", "-c", `ip link set lo up && exec "$0" -test.run='^TestRealPikoSaysAKeyRefusedOrLost$' -test.v -test.count=1`, os.Args[0])
		cmd.Env = append(os.Environ(), "PIKO_REAL_PW="+fetchPW(t))
		out, err := cmd.CombinedOutput()
		for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
			t.Log(line)
		}
		if err != nil {
			t.Fatalf("in its own network: %v", err)
		}
		return
	}
	home := t.TempDir()
	m := &Module{Home: home, Base: t.TempDir(), Getenv: func(k string) string {
		return map[string]string{"HOME": home, "PATH": "/usr/bin:/bin", "STUDIO_PIKO_TOKEN": "file"}[k]
	}, FindPW: func() string { return pw }}
	stand := &endpointStand{token: "tok-right"}
	srv := httptest.NewServer(stand)
	defer srv.Close()
	name, err := m.Hand(context.Background(), StudioEndpoint{URL: srv.URL + "/v1", Token: "tok-right", Models: []string{"coder"}}, "trial")
	if err != nil {
		t.Fatal(err)
	}
	env := append(m.commandEnv(), "XDG_CONFIG_HOME="+m.configHome())

	// 8: the endpoint refuses the key piko sends.
	stand.reset("tok-other")
	refused := daemonDisplay(t, env, pw, name, "refused")
	t.Logf("refused: %q", refused)
	var errs, notices []string
	for _, d := range refused {
		switch d.Kind {
		case "error":
			errs = append(errs, d.Text)
		case "notice":
			notices = append(notices, d.Text)
		}
	}
	if len(errs) != 1 || !KeyRefused(errs[0]) {
		t.Errorf("the refusal's error is not one the Studio knows: %q", errs)
	} else if !slices.Contains(notices, errs[0]) {
		t.Logf("piko wrote no line with the error's words (the session view has nothing to draw once): %q", notices)
	}

	// 9: the key file is gone.
	if f := m.readHanded()[name].File; f == "" || os.Remove(f) != nil {
		t.Fatalf("no key file to remove: %+v", m.readHanded()[name])
	}
	stand.reset("tok-right")
	lost := daemonDisplay(t, env, pw, name, "lost")
	t.Logf("lost: %q", lost)
	if i := slices.IndexFunc(lost, func(d displayed) bool { return d.Kind == "error" }); i < 0 || !KeyUnread(lost[i].Text) {
		t.Errorf("the lost key's error is not one the Studio knows: %q", lost)
	}

}

// displayed is one entry of a session's history as its view draws it:
// piko's kind (user, notice, error, ...) and its words.
type displayed struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// daemonDisplay starts a session on endpoint name in a daemon as the
// Studio's endpoint daemon starts, waits for its first turn to end, and
// reads its transcript's display entries.
func daemonDisplay(t *testing.T, env []string, pw, name, step string) []displayed {
	t.Helper()
	c, stop, err := endpointDaemon(env, pw)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	body, _ := json.Marshal(map[string]any{"workspace": t.TempDir(), "model": "inference-server/" + name + "/coder", "prompt": "Say read.", "remoteControl": false})
	r, err := c.Post("http://d/v1/sessions", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode/100 != 2 {
		t.Fatalf("session: %d %.600s", r.StatusCode, b)
	}
	var made struct{ ID string }
	json.Unmarshal(b, &made)
	for i := 0; i < 300; i++ {
		time.Sleep(200 * time.Millisecond)
		r, err := c.Get("http://d/v1/sessions")
		if err != nil {
			continue
		}
		var list []struct{ ID, Status string }
		json.NewDecoder(r.Body).Decode(&list)
		r.Body.Close()
		if i > 5 && !slices.ContainsFunc(list, func(x struct{ ID, Status string }) bool { return x.ID == made.ID && x.Status == "running" }) {
			break
		}
	}
	r, err = c.Get("http://d/v1/sessions/" + made.ID + "/transcript")
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(r.Body)
	r.Body.Close()
	os.WriteFile(fmt.Sprintf("%s/transcript-%s.json", os.Getenv("REAL_KEY_OUT"), step), b, 0o600)
	var tr struct {
		Tail struct {
			History []displayed `json:"history"`
		} `json:"tail"`
	}
	json.Unmarshal(b, &tr)
	return tr.Tail.History
}
