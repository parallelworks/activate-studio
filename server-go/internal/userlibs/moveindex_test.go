//go:build !windows

package userlibs

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// addBuilt builds a library on cluster-a, and waits for it.
func (h *harness) addBuilt(body map[string]any) string {
	h.t.Helper()
	body["cluster"], body["gufiBin"] = "cluster-a", gufiBinDir()
	b := h.post("/api/user-libraries/pw/build", body)
	if b.Status != 200 {
		h.t.Fatalf("%v", b.Body)
	}
	id := b.Body["id"].(string)
	if l := h.waitFor(id, "ready", "failed"); l["state"] != "ready" || l["error"] != nil {
		h.t.Fatalf("%v", l)
	}
	return id
}

func (h *harness) planOf(id string) map[string]any {
	h.t.Helper()
	a := h.do(http.MethodGet, "/api/user-libraries/"+id+"/move", nil)
	if a.Status != 200 {
		h.t.Fatalf("%v", a.Body)
	}
	return a.Body
}

func (h *harness) moved(id string) map[string]any {
	h.t.Helper()
	m := h.post("/api/user-libraries/"+id+"/move", map[string]any{})
	if m.Status != 200 {
		h.t.Fatalf("%v", m.Body)
	}
	eq(h.t, []any{m.Body["state"], m.Body["moving"]}, []any{"updating", true}, "moving")
	return h.waitFor(id, "ready", "failed")
}

func goneSoon(t *testing.T, p string) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Errorf("%s is left", p)
}

// A library of a folder on shared storage, whose index is under a home
// that can be lost: the index moves, at each depth, and is not built again.
func TestAnIndexMovesOffAHomeThatCanBeLost(t *testing.T) {
	for _, depth := range []string{"names", "text"} {
		t.Run(depth, func(t *testing.T) {
			h, homes := buildHarness(t)
			home, data := homes["cluster-a"], filepath.Join(h.dir, "data", "wind it's")
			write(t, filepath.Join(data, "notes.txt"), "wind tunnel campaign notes\n")
			write(t, filepath.Join(data, "runs", "a.md"), "# Run\nmach\n")
			id := h.addBuilt(map[string]any{"sourceRoot": data, "depth": depth})
			own := h.addBuilt(map[string]any{"sourceRoot": "~/work", "depth": "names", "indexRoot": "~/idx", "create": true})
			was := h.library(id)
			match(t, was["indexFolder"], `^`+regexp.QuoteMeta(home), "under home")

			eq(t, h.planOf(id)["index"], nil, "not on a cloud cluster")
			cloudAs(t, home, false)
			eq(t, h.planOf(id)["index"], nil, "no /shared")
			os.MkdirAll(sharedTop, 0o755)
			p := h.planOf(id)
			to, _ := p["index"].(string)
			match(t, to, `^`+regexp.QuoteMeta(filepath.Join(sharedTop, accountHere(t)))+`/\.activate-studio/indexes/wind_it_s-[0-9a-f]{8}$`, "offered")
			eq(t, p["folder"], nil, "its folder stays")
			eq(t, h.planOf(own)["index"], nil, "one the person placed")
			cloudAs(t, home, true)
			eq(t, h.planOf(id)["index"], nil, "home is kept")
			cloudAs(t, home, false)

			// A folder of that name there already is left alone.
			write(t, filepath.Join(to, "theirs.txt"), "x")
			eq(t, h.planOf(id)["index"], to+"-2", "a free name")
			os.RemoveAll(to)

			l := h.moved(id)
			eq(t, []any{l["state"], l["error"], l["indexFolder"], l["sourceRoot"], l["files"], l["builtAt"], l["builtDepth"], l["fullText"]},
				[]any{"ready", nil, to, data, was["files"], was["builtAt"], was["builtDepth"], was["fullText"]}, "moved")
			goneSoon(t, was["indexFolder"].(string))
			eq(t, perm(t, filepath.Join(sharedTop, accountHere(t), ownDir)), os.FileMode(0o700), "the person's alone")
			if left, _ := filepath.Glob(to + ".*"); len(left) > 0 {
				t.Errorf("left: %v", left)
			}
			eq(t, h.planOf(id)["index"], nil, "no more to offer")

			write(t, filepath.Join(data, "later.md"), "# later\n")
			if r := h.post("/api/user-libraries/"+id+"/refresh", nil); r.Status != 200 {
				t.Fatalf("%v", r.Body)
			}
			l = h.waitFor(id, "ready", "failed")
			eq(t, []any{l["error"], l["files"], l["indexFolder"]}, []any{nil, 3, to}, "rebuilt there")
			if d := h.do(http.MethodDelete, "/api/user-libraries/"+id+"?index=1", nil); d.Status != 200 {
				t.Fatalf("%v", d.Body)
			}
			goneSoon(t, to)
		})
	}
}

// A library whose folder is under that home moves with it; the old folder
// is left, and the Library writes in the new one.
func TestAFolderMovesWithItsIndex(t *testing.T) {
	h, homes := buildHarness(t)
	t.Setenv("STUDIO_HOME_CLUSTER", "cluster-a")
	home := homes["cluster-a"]
	work, shared := filepath.Join(home, "work"), filepath.Join(sharedTop, accountHere(t))
	write(t, filepath.Join(work, "in", "run.sh"), "#!/bin/sh\n")
	os.Chmod(filepath.Join(work, "in", "run.sh"), 0o750)
	os.Symlink("notes.txt", filepath.Join(work, "link"))
	write(t, filepath.Join(shared, "work", "other.txt"), "someone's own\n")
	id := h.addBuilt(map[string]any{"sourceRoot": "~/work", "depth": "text"})
	was := h.library(id)
	cloudAs(t, home, false)

	to := filepath.Join(shared, "work-2")
	p := h.planOf(id)
	eq(t, p["folder"], to, "a free name")
	match(t, p["index"], `/indexes/work-2-[0-9a-f]{8}$`, "its index")

	// Shared with someone, it waits.
	h.m.modifyShares(func([]Share) ([]Share, error) {
		return []Share{{ID: "s1", Owner: single, Space: id, Root: work, Folder: work, Kind: "everyone", Access: "read"}}, nil
	})
	match(t, h.planOf(id)["why"], `Stop sharing it`, "shared")
	eq(t, h.post("/api/user-libraries/"+id+"/move", map[string]any{}).Status, 409, "shared")
	h.m.modifyShares(func([]Share) ([]Share, error) { return nil, nil })

	l := h.moved(id)
	eq(t, []any{l["state"], l["error"], l["sourceRoot"], l["indexFolder"], l["files"], l["oldFolder"]},
		[]any{"ready", nil, to, p["index"], was["files"], work}, "moved")
	match(t, l["indexRoot"], `/work-2$`, "index root")
	goneSoon(t, was["indexFolder"].(string))
	for _, dir := range []string{work, to} {
		b, _ := os.ReadFile(filepath.Join(dir, "notes.txt"))
		eq(t, string(b), "cluster notes\n", dir)
		eq(t, perm(t, filepath.Join(dir, "in", "run.sh")), os.FileMode(0o750), dir)
		if at, _ := os.Readlink(filepath.Join(dir, "link")); at != "notes.txt" {
			t.Errorf("%s: link %q", dir, at)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(shared, "work", "other.txt")); string(b) != "someone's own\n" {
		t.Error("a folder that was there was changed")
	}

	// The Library writes in the new one, and the old is left as it is.
	lib := kb.Library{ID: id, Label: "work", IndexRoot: libraries.RemoteRootOf(single, id), Mine: true, Site: "cluster-a"}
	req, _ := http.NewRequest(http.MethodPost, "/api/kb/upload", nil)
	if err := h.m.SpaceFiles().Put(req, lib, "saved.txt", strings.NewReader("x"), 10); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(to, "saved.txt")); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(work, "saved.txt")); err == nil {
		t.Error("written in the old folder")
	}
	if r := h.post("/api/user-libraries/"+id+"/refresh", nil); r.Status != 200 {
		t.Fatalf("%v", r.Body)
	}
	l = h.waitFor(id, "ready", "failed")
	eq(t, []any{l["error"], l["sourceRoot"], l["files"]}, []any{nil, to, was["files"].(float64) + 1}, "rebuilt from the new folder")
	eq(t, h.post("/api/user-libraries/"+id+"/old-folder", map[string]any{}).Body["oldFolder"], nil, "the old folder, seen")
}

// Where a move fails, nothing changes but what is said.
func TestAMoveThatFailsLeavesTheLibraryAsItWas(t *testing.T) {
	h, homes := buildHarness(t)
	home := homes["cluster-a"]
	id := h.addBuilt(map[string]any{"sourceRoot": "~/work", "depth": "text"})
	os.MkdirAll(sharedTop, 0o755)
	cloudAs(t, home, false)
	was, plan := h.library(id), h.planOf(id)
	// A cp that loses a file, each time.
	for what, c := range map[string]string{
		"the index":  `case "$*" in *indexes*) find "$last" -name db.db -path '*/work/*' -delete ;; esac`,
		"the folder": `case "$*" in *indexes*) ;; *) rm -f "$last/notes.txt" ;; esac`,
		"a search":   `case "$*" in *indexes*) for f in $(find "$last" -path '*/work/db.db'); do touch -r "$f" "$f.t"; n=$(stat -c %s "$f"); head -c "$n" /dev/zero > "$f"; touch -r "$f.t" "$f"; rm -f "$f.t"; done ;; esac`,
	} {
		bin := filepath.Join(h.dir, "bad", strings.ReplaceAll(what, " ", "-"))
		exe(t, filepath.Join(bin, "cp"), "#!/bin/bash\n/bin/cp \"$@\"\nlast=${!#}\n"+c+"\n")
		h.path["cluster-a"] = bin
		h.m.Pool.Close()
		l := h.moved(id)
		match(t, l["error"], `^Not moved: (The copy of|A search of)`, what)
		eq(t, []any{l["state"], l["indexFolder"], l["indexRoot"], l["sourceRoot"], l["oldFolder"], l["moving"]},
			[]any{"ready", was["indexFolder"], was["indexRoot"], was["sourceRoot"], nil, nil}, what+": as it was")
		if _, err := os.Stat(filepath.Join(was["indexRoot"].(string), "db.db")); err != nil {
			t.Error(err)
		}
		var left []string
		filepath.Walk(sharedTop, func(p string, i os.FileInfo, err error) error {
			if err == nil && !i.IsDir() {
				left = append(left, p)
			}
			return nil
		})
		if len(left) > 0 {
			t.Errorf("%s: left %v", what, left)
		}
		eq(t, fmt.Sprint(h.planOf(id)), fmt.Sprint(plan), what+": offered again")
	}
	delete(h.path, "cluster-a")
	h.m.Pool.Close()
	l := h.moved(id)
	eq(t, []any{l["error"], l["indexFolder"]}, []any{nil, plan["index"]}, "then moved")
}

// A library made from a share moves its index alone; and one whose index
// was lost with home is built again where a new one goes.
func TestASharedLibraryMovesItsIndexAndALostOneIsBuiltThere(t *testing.T) {
	h, homes := buildHarness(t)
	home := homes["cluster-a"]
	id := h.addBuilt(map[string]any{"sourceRoot": "~/work", "depth": "names"})
	h.m.update(single, id, func(x *libraries.UserDef) {
		x.Shared = &libraries.SharedInfo{ShareID: "s", From: "bob", Access: "read", Account: accountHere(t), UID: os.Getuid()}
	})
	os.MkdirAll(sharedTop, 0o755)
	cloudAs(t, home, false)
	p := h.planOf(id)
	eq(t, p["folder"], nil, "the folder is bob's")
	l := h.moved(id)
	eq(t, []any{l["error"], l["indexFolder"], l["sourceRoot"]}, []any{nil, p["index"], filepath.Join(home, "work")}, "moved")

	lost := h.addBuiltAtHome(home)
	os.RemoveAll(filepath.Join(home, ownDir))
	eq(t, h.planOf(lost)["index"], nil, "nothing to move")
	if r := h.post("/api/user-libraries/"+lost+"/refresh", nil); r.Status != 200 {
		t.Fatalf("%v", r.Body)
	}
	l = h.waitFor(lost, "ready", "failed")
	eq(t, l["error"], nil, "built again")
	match(t, l["indexFolder"], `^`+regexp.QuoteMeta(sharedTop), "where a new one goes")
}

// addBuiltAtHome builds a library whose index is under home, as before
// /shared was there.
func (h *harness) addBuiltAtHome(home string) string {
	was := sharedTop
	sharedTop = filepath.Join(h.dir, "nothing")
	defer func() { sharedTop = was }()
	write(h.t, filepath.Join(home, "papers", "x.txt"), "x")
	return h.addBuilt(map[string]any{"sourceRoot": "~/papers", "depth": "names"})
}

// While a folder is moved, it is read and not written.
func TestAFolderBeingMovedIsNotWritten(t *testing.T) {
	h, _ := buildHarness(t)
	id := h.addBuilt(map[string]any{"sourceRoot": "~/work", "depth": "names"})
	h.m.update(single, id, func(x *libraries.UserDef) {
		x.State, x.Build.Move, x.Build.FolderFrom, x.Build.SourceRoot = "updating", true, *x.SourceRoot, "/elsewhere/work"
	})
	lib := kb.Library{ID: id, Label: "work", IndexRoot: libraries.RemoteRootOf(single, id), Mine: true, Site: "cluster-a"}
	req, _ := http.NewRequest(http.MethodPost, "/api/kb/upload", nil)
	l := h.m.public(single, find(h.m.load(single), id), 0)
	eq(t, []any{get(l, "moving"), get(l, "movingTo")}, []any{true, "/elsewhere/work"}, "where it goes")
	if list, err := h.m.SpaceFiles().List(req, lib, ""); err != nil || len(list) == 0 {
		t.Errorf("listed: %v %v", list, err)
	}
	for what, err := range map[string]error{
		"put":    h.m.SpaceFiles().Put(req, lib, "new.txt", strings.NewReader("x"), 10),
		"mkdir":  h.m.SpaceFiles().Mkdir(req, lib, "new"),
		"create": spaceFiles{h.m}.CreateText(req, lib, "new.md", []byte("x")),
	} {
		if err == nil || !strings.Contains(err.Error(), "is being moved to /elsewhere/work") {
			t.Errorf("%s: %v", what, err)
		}
	}
	eq(t, h.post("/api/user-libraries/"+id+"/move", map[string]any{}).Status, 409, "moved already")
}

// What move_run.sh writes as its phase, read.
func TestAMovesProgress(t *testing.T) {
	for phase, want := range map[string][]any{
		"copyindex 0":   {"Copying the index", 0, true},
		"copyfolder 99": {"Copying the folder", 99, true},
		"copyindex x":   {"Copying the index", -1, true},
		"check":         {"Checking the copy", -1, true},
		"index":         {"Indexing folders", -1, true},
		"":              {"", -1, false},
	} {
		text, percent, ok := phaseText(phase)
		eq(t, []any{text, percent, ok}, want, phase)
	}
}
