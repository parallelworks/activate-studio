package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
)

// link is who's new link to rel.
func (b *twoAccountBed) link(who, rel string) string {
	b.t.Helper()
	body, _ := json.Marshal(map[string]string{"path": rel})
	r := httptest.NewRequest("POST", "/api/links", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	r = auth.WithUser(r, &auth.User{ID: who, Username: who})
	w := httptest.NewRecorder()
	b.s.ServeHTTP(w, r)
	var v struct{ ID string }
	json.Unmarshal(w.Body.Bytes(), &v)
	if v.ID == "" {
		b.t.Fatalf("%s makes a link to %q: %d %s", who, rel, w.Code, w.Body)
	}
	return v.ID
}

// Read as the person, a link opens by inode numbers: the Studio sends the
// numbers of the folders on the way and of the item, never a name, and
// opens it only where the names the person's account finds by itself are
// the record's. A file or folder they may not open, a folder they may
// enter but not list, and a link on the way open nothing, in the words of
// a link that opens nothing; replaced and deleted are said only where the
// names come back. With the setting off it is as before.
func TestALinkOpensWhereThePersonsAccountNamesIt(t *testing.T) {
	b := labelledBed(t, "#!/bin/bash\nprintf '%s\\n' \"$@\" >>~/args\nexec /bin/bash \"$@\"\n")
	w := func(rel string) string {
		p := filepath.Join(b.kbRoot, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x "+rel+"\n"), 0o644)
		return p
	}
	h1 := w("open/h1.md")
	os.Link(h1, filepath.Join(b.kbRoot, "open/h2.md"))
	w("open/new\nline.md")
	w("open/rep.md")
	w("open/gone.md")
	w("enter/inside.md")
	w("via/v.md")
	w("elsewhere/v.md")
	ids := map[string]string{}
	for _, rel := range []string{"open/alpha.md", "open/" + closedName + ".md", "nolist/secret.md", "nolist/" + secretName + ".md", "enter/inside.md",
		"open/h1.md", "open/h2.md", "open/new\nline.md", "open/rep.md", "open/gone.md", "via/v.md", "open"} {
		ids[rel] = b.link("boss", rel)
	}
	os.Chmod(filepath.Join(b.kbRoot, "enter"), 0o711)
	os.Remove(filepath.Join(b.kbRoot, "open/rep.md"))
	w("open/rep.md")
	os.Remove(filepath.Join(b.kbRoot, "open/gone.md"))
	os.Remove(filepath.Join(b.kbRoot, "nolist/secret.md"))
	os.RemoveAll(filepath.Join(b.kbRoot, "via"))
	os.Symlink("elsewhere", filepath.Join(b.kbRoot, "via"))
	none := "does not open anything for you"
	var bodies []string
	for _, c := range []struct {
		who, rel string
		code     int
		want     string
	}{
		{"nob", "open/alpha.md", 200, `"replaced":false`},
		{"nob", "open", 200, `"type":"dir"`},
		{"nob", "open/" + closedName + ".md", 404, none},
		{"nob", "nolist/" + secretName + ".md", 404, none},
		{"nob", "enter/inside.md", 404, none},
		{"nob", "open/h1.md", 200, `"path":"open/h1.md"`},
		{"nob", "open/h2.md", 200, `"path":"open/h2.md"`},
		{"nob", "open/new\nline.md", 200, `"path":"open/new\nline.md"`},
		{"nob", "open/rep.md", 200, `"replaced":true`},
		{"nob", "open/gone.md", 410, ""},
		{"nob", "nolist/secret.md", 404, none},
		{"nob", "via/v.md", 404, none},
		{"boss", "nolist/" + secretName + ".md", 200, `"path":"nolist/` + secretName + `.md"`},
		{"boss", "nolist/secret.md", 410, ""},
	} {
		t0 := time.Now()
		code, out := b.get(c.who, "/api/links/"+ids[c.rel])
		t.Logf("%s, %q: %d after %s", c.who, c.rel, code, time.Since(t0).Round(time.Millisecond))
		if code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%s opens the link to %q: %d %.300s, want %d %q", c.who, c.rel, code, out, c.code, c.want)
		}
		if c.code == 404 {
			bodies = append(bodies, out)
		}
	}
	for _, x := range bodies {
		if x != bodies[0] {
			t.Errorf("links that open nothing answer differently: %q and %q", bodies[0], x)
		}
	}
	args, _ := exec.Command("sudo", "-n", "cat", b.personHome+"/args").Output()
	if !strings.Contains(string(args), `cd -- "$1"`) || strings.Contains(string(args), secretName) || strings.Contains(string(args), "nolist") || strings.Contains(string(args), "alpha") {
		t.Errorf("what the person's account was told: %.600s", args)
	}
	b.a.SetFolderState(app.FoldersOff)
	if code, out := b.get("nob", "/api/links/"+ids["nolist/"+secretName+".md"]); code != 200 {
		t.Errorf("with the setting off: %d %.300s", code, out)
	}
}

// Every link sends the person's account the top folder and numbers alone,
// in one form whatever the Studio found on its own look; the account says
// what the last entry is and whether it may open it, and the Studio
// judges. A link to the library's top folder opens. Where the account
// cannot be reached, every link answers alike, one whose item is now a
// link on the system included.
func TestEveryLinkAsksTheAccountAlike(t *testing.T) {
	b := labelledBed(t, "#!/bin/bash\n[ \"$3\" = _ ] && printf '%s ' \"${@:5}\" >>~/args && echo >>~/args\nexec /bin/bash \"$@\"\n")
	w := func(rel string) {
		p := filepath.Join(b.kbRoot, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x "+rel+"\n"), 0o644)
	}
	for _, r := range []string{"nolist/there.md", "nolist/deleted.md", "nolist/tosym.md", "nolist/sub/f.md", "open/file.md"} {
		w(r)
	}
	rels := []string{"", "open/file.md", "open", "nolist/there.md", "nolist/deleted.md", "nolist/tosym.md", "nolist/sub/f.md", "nolist/sub"}
	ids := map[string]string{}
	for _, r := range rels {
		ids[r] = b.link("boss", r)
	}
	os.Remove(filepath.Join(b.kbRoot, "nolist/deleted.md"))
	os.Remove(filepath.Join(b.kbRoot, "nolist/tosym.md"))
	os.Symlink("there.md", filepath.Join(b.kbRoot, "nolist/tosym.md"))
	// A folder that took a file's place opens as replaced.
	os.Rename(filepath.Join(b.kbRoot, "open/file.md"), filepath.Join(b.kbRoot, "open/was.md"))
	os.Mkdir(filepath.Join(b.kbRoot, "open/file.md"), 0o755)
	for _, c := range []struct {
		rel  string
		code int
		want string
	}{
		{"", 200, `"type":"dir"`},
		{"open", 200, `"type":"dir"`},
		{"open/file.md", 200, `"replaced":true`},
		{"nolist/there.md", 404, ""},
		{"nolist/deleted.md", 404, ""},
		{"nolist/tosym.md", 404, ""},
		{"nolist/sub/f.md", 404, ""},
		{"nolist/sub", 404, ""},
	} {
		exec.Command("sudo", "-n", "setpriv", "--reuid=nobody", "--regid=nogroup", "--clear-groups", "sh", "-c", ": > "+b.personHome+"/args").Run()
		code, out := b.get("nob", "/api/links/"+ids[c.rel])
		if code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%q: %d %.200s, want %d %s", c.rel, code, out, c.code, c.want)
		}
		args, _ := exec.Command("sudo", "-n", "cat", b.personHome+"/args").Output()
		for _, line := range strings.Split(strings.TrimSpace(string(args)), "\n") {
			for _, f := range strings.Fields(line) {
				if strings.Trim(f, "0123456789") != "" {
					t.Errorf("%q: the account was sent %q", c.rel, line)
				}
			}
		}
	}
	b.a.Providers.SignInKey = func(o string) string {
		if o == "boss" {
			return "boss-key"
		}
		if o == "nobdead" {
			return "dead-key"
		}
		return "nob-key"
	}
	// From the second refused login the account rests, and the answer adds
	// when the Studio logs in again: that sentence, which holds only the
	// seconds, goes by time and not by link, and is left out of the
	// comparison.
	again := regexp.MustCompile(` The Studio logs in again in [0-9]+ seconds?\.`)
	var first string
	for _, r := range []string{"nolist/there.md", "nolist/tosym.md", "nolist/deleted.md"} {
		code, out := b.get("nobdead", "/api/links/"+ids[r])
		if code != 502 {
			t.Errorf("unreached, %q: %d %.200s", r, code, out)
		}
		out = again.ReplaceAllString(out, "")
		if first == "" {
			first = out
		} else if out != first {
			t.Errorf("unreached links answer differently: %q and %q", first, out)
		}
	}
}
