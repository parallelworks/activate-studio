//go:build !windows

package pwstand

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const standKey = "key-o-1"

// standConfig is a platform of one account, o, and a signing key.
func standConfig(t *testing.T, dir string) (cfgPath, priv string) {
	t.Helper()
	cfgPath, priv = filepath.Join(dir, "platform.json"), filepath.Join(dir, "jwt.key")
	if err := (&Config{Accounts: []Account{{Name: "o", Key: standKey}}}).Save(cfgPath); err != nil {
		t.Fatal(err)
	}
	if err := Keygen(priv, filepath.Join(dir, "jwt.pub")); err != nil {
		t.Fatal(err)
	}
	return cfgPath, priv
}

// With a wait in its file, the session proxy gives up on a Studio slow to
// answer: a 503 with nothing of the Studio's in it, as the platform's does.
func TestSessionProxyGivesUpOnASlowStudio(t *testing.T) {
	studio := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			time.Sleep(800 * time.Millisecond)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true}`)
	}))
	defer studio.Close()
	dir := t.TempDir()
	cfgPath, priv := standConfig(t, dir)
	wait := filepath.Join(dir, "proxy-wait")
	os.WriteFile(wait, []byte("0.3\n"), 0o644)
	px := httptest.NewServer(&SessionProxy{Upstream: studio.URL, Config: cfgPath, Priv: priv, Prefix: "/me/session/o/studio", WaitFile: wait})
	defer px.Close()
	get := func(p string) (int, string) {
		req, _ := http.NewRequest("GET", px.URL+"/me/session/o/studio"+p, nil)
		req.Header.Set("Authorization", "Bearer "+standKey)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if st, b := get("/fast"); st != 200 || b != `{"ok":true}` {
		t.Fatalf("fast: %d %q", st, b)
	}
	if st, b := get("/slow"); st != 503 || b != "" {
		t.Fatalf("slow: %d %q", st, b)
	}
	os.Remove(wait)
	if st, _ := get("/slow"); st != 200 {
		t.Fatalf("no wait: %d", st)
	}
}
