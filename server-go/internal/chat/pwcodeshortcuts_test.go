//go:build !windows

package chat

import (
	"net/http"
	"testing"
	"time"

	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// Which machine a library's folder is on, as the folder picker's shortcuts
// tell: the same cluster by its full name or its bare one when it is the
// person's own, never another person's cluster of the same name, and a host
// over ssh only by its own pw code.
func TestAShortcutIsOnTheMachineThatHoldsItsLibrary(t *testing.T) {
	const home = "pw://ops/studio-box"
	at := func(site string) kbpkg.LibraryRoot { return kbpkg.LibraryRoot{Site: site, Root: "/home/me/work"} }
	own := shortcutMachine{own: true}
	mine := shortcutMachine{kind: "existing", name: "gpu-b"}
	mineNamed := shortcutMachine{kind: "existing", name: "gpu-b", owner: "me"}
	eves := shortcutMachine{kind: "existing", name: "gpu-b", owner: "eve"}
	computer := shortcutMachine{kind: "local", name: "gpu-b", daemon: "d9"}
	studioListed := shortcutMachine{kind: "existing", name: "studio-box", owner: "ops"}
	for _, c := range []struct {
		what   string
		root   kbpkg.LibraryRoot
		daemon string
		mach   shortcutMachine
		viewer string
		want   bool
	}{
		{"the main library, on the Studio's machine", at(""), "", own, "me", true},
		{"the main library, on the Studio's cluster as listed", at(""), "", studioListed, "me", true},
		{"the main library, on another cluster", at(""), "", mine, "me", false},
		{"My library on the Studio's cluster, on the Studio's machine", at(home), "", own, "me", true},
		{"a library on the Studio's cluster by its bare name", at("studio-box"), "", own, "me", true},
		{"a library on another cluster, on the Studio's machine", at("gpu-b"), "", own, "me", false},
		{"bare name, listed without an owner", at("gpu-b"), "", mine, "me", true},
		{"bare name, listed as the person's", at("gpu-b"), "", mineNamed, "me", true},
		{"full name of the person's own, listed bare", at("pw://me/gpu-b"), "", mine, "me", true},
		{"full name of the person's own, listed as theirs", at("pw://me/gpu-b"), "", mineNamed, "me", true},
		{"the person's own, on another person's cluster of that name", at("gpu-b"), "", eves, "me", false},
		{"full name of the person's own, on another person's", at("pw://me/gpu-b"), "", eves, "me", false},
		{"shared from another person, on theirs", at("pw://eve/gpu-b"), "", eves, "me", true},
		{"shared from another person, on the person's own", at("pw://eve/gpu-b"), "", mine, "me", false},
		{"shared from another person, on the person's own named", at("pw://eve/gpu-b"), "", mineNamed, "me", false},
		{"full name with the person unknown, listed bare", at("pw://me/gpu-b"), "", mine, "", false},
		{"another name", at("gpu-c"), "", mine, "me", false},
		{"a computer of the same name", at("gpu-b"), "", computer, "me", false},
		{"an ssh host whose pw code is the machine's", kbpkg.LibraryRoot{Site: "ssh://me@box", Root: "/w", SSH: true}, "d9", computer, "me", true},
		{"an ssh host whose pw code is another's", kbpkg.LibraryRoot{Site: "ssh://me@box", Root: "/w", SSH: true}, "d8", computer, "me", false},
		{"an ssh host with no pw code", kbpkg.LibraryRoot{Site: "ssh://me@box", Root: "/w", SSH: true}, "", shortcutMachine{kind: "local"}, "me", false},
	} {
		if got := shortcutOn(c.root, c.daemon, c.mach, home, c.viewer); got != c.want {
			t.Errorf("%s: %v, want %v", c.what, got, c.want)
		}
	}
}

// libsAt lists the viewer's libraries for the shortcuts: the main one, and
// the given ones on other systems with their folders there.
type libsAt struct {
	kbpkg.Resolver
	main  kbpkg.Library
	libs  []kbpkg.Library
	roots map[string]kbpkg.LibraryRoot
}

func (l *libsAt) All(*http.Request) ([]kbpkg.Library, error) {
	return append([]kbpkg.Library{l.main}, l.libs...), nil
}

func (l *libsAt) Root(_ *http.Request, lib kbpkg.Library) (kbpkg.LibraryRoot, bool) {
	at, ok := l.roots[lib.ID]
	at.Lib = lib
	return at, ok
}

func (l *libsAt) Daemon(*http.Request, kbpkg.LibraryRoot) string { return "" }

// The folder picker asks for the shortcuts on the machine chosen: the
// libraries the person sees whose folders are there, the main library and
// My library first, by the names the person sees them by. A bucket, a
// library on another person's cluster of the same name, and one the person
// does not see are not offered.
func TestTheFolderPickerHasShortcutsToTheLibrariesOnTheMachine(t *testing.T) {
	local, remotePW := &fakePW{script: helloTurn}, &fakePW{script: helloTurn}
	m, base, plat, _ := relayModule(t, local, remotePW)
	withLibraries(t, m, nil)
	canStart(plat, map[string]any{"owner": "me"})
	accounts.mu.Lock()
	accounts.m[keyID("k")] = struct {
		at time.Time
		v  *Account
	}{time.Now(), &Account{Username: "me"}}
	accounts.mu.Unlock()
	t.Cleanup(func() { accounts.mu.Lock(); delete(accounts.m, keyID("k")); accounts.mu.Unlock() })

	remoteLib := func(id, label, site string) kbpkg.Library {
		return kbpkg.Library{ID: id, Label: label, IndexRoot: "remote:me/" + id, Site: site}
	}
	l := &libsAt{
		main: kbpkg.Library{ID: "kb", Label: "Team notes", Primary: true, SourceRoot: m.A.Cfg.KBRoot},
		libs: []kbpkg.Library{
			remoteLib("u-runs", "Runs", "other-box"),
			remoteLib("u-eve", "Eve's", "pw://eve/other-box"),
			remoteLib("u-mine", "Solver", "pw://me/other-box"),
			{ID: "objects", Label: "Objects", Bucket: true, IndexRoot: "/idx/objects", SourceRoot: "/mnt/objects"},
		},
		roots: map[string]kbpkg.LibraryRoot{
			"u-runs":   {Site: "other-box", Root: "/home/me/runs/"},
			"u-eve":    {Site: "pw://eve/other-box", Root: "/home/eve/shared"},
			"u-mine":   {Site: "pw://me/other-box", Root: "/home/me/solver"},
			"u-hidden": {Site: "other-box", Root: "/home/me/hidden"},
		},
	}
	r, f := kbpkg.LibraryResolver, kbpkg.LibraryFolders
	t.Cleanup(func() { kbpkg.LibraryResolver, kbpkg.LibraryFolders = r, f })
	kbpkg.LibraryResolver, kbpkg.LibraryFolders = l, l

	ask := func(machine string) []map[string]any {
		t.Helper()
		code, out, _ := send(t, http.MethodGet, base+"/api/chat/pwcode/start/machines/"+machine+"/shortcuts", "")
		list, _ := out["shortcuts"].([]any)
		if code != 200 || list == nil {
			t.Fatalf("%s: %d %v", machine, code, out)
		}
		var got []map[string]any
		for _, s := range list {
			got = append(got, s.(map[string]any))
		}
		return got
	}
	same := func(what string, got []map[string]any, want ...[2]string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: %v", what, got)
		}
		for i, w := range want {
			if got[i]["library"] != w[0] || got[i]["path"] != w[1] || got[i]["label"] == "" {
				t.Errorf("%s %d: %v, want %v", what, i, got[i], w)
			}
		}
	}

	same("on the other cluster", ask("m2"), [2]string{"u-runs", "/home/me/runs"}, [2]string{"u-mine", "/home/me/solver"})
	same("on the Studio's machine", ask("studio"), [2]string{"kb", m.A.Cfg.KBRoot})

	// Listed as another person's, the cluster has only what they shared.
	canStart(plat, map[string]any{"owner": "eve"})
	same("on another person's cluster", ask("m2"), [2]string{"u-eve", "/home/eve/shared"})

	// A computer of the same name is not the cluster.
	canStart(plat, map[string]any{"owner": "me", "kind": "local"})
	same("on a computer of that name", ask("m2"))
}
