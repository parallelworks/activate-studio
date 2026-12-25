package index

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// otherTrees are the trees of other Studios a case of
// TestNeverOnIsOffWhateverIsWrong leaves, which nothing here may close,
// move or remove.
var otherTrees []string

// anotherStudio leaves, over f's library, what a Studio with INDEX_BASE
// base and the setting on there leaves: its record in the config folder
// cfg, written as host, and its protected tree, closed; with choice, its
// choice in base. The tree is returned.
func anotherStudio(t *testing.T, f *fixture, cfg, base, host string, choice bool) string {
	tree := filepath.Join(filepath.Dir(f.kb), filepath.Base(base)+"-place", "kb")
	if base == f.base {
		tree = filepath.Join(f.place(), "kb")
	}
	write(t, filepath.Join(tree, "db.db"), "")
	config.WriteIndexMark(tree, tree, f.kb, 1)
	os.Chmod(tree, 0o700)
	if choice {
		os.MkdirAll(base, 0o700)
		config.SaveIndexAccess(base, config.IndexAccess{On: true, Root: f.kb, KBRoot: f.kb, Place: filepath.Dir(tree), Tree: tree})
	}
	rec := config.IndexRecord{Root: f.kb, KBRoot: f.kb, IndexBase: base, Tree: tree}
	// Written while its INDEX_BASE was there; one gone since is removed
	// after.
	if _, err := os.Lstat(base); err != nil {
		os.MkdirAll(base, 0o700)
		defer os.RemoveAll(base)
	}
	if host == "" {
		if err := config.WriteIndexRecord(config.RecordsDir(cfg), rec); err != nil {
			t.Fatal(err)
		}
	} else {
		// Another host, the same paths on its own local disks: written
		// there, as it is named there.
		elsewhere := t.TempDir()
		if err := config.WriteIndexRecord(elsewhere, rec); err != nil {
			t.Fatal(err)
		}
		files, _ := filepath.Glob(filepath.Join(elsewhere, "*.json"))
		b, _ := os.ReadFile(files[0])
		var r config.IndexRecord
		json.Unmarshal(b, &r)
		r.Host = host
		r.IndexBaseDisk.TopIno += 7
		r.RootDisk.TopIno += 7
		b, _ = json.Marshal(r)
		os.MkdirAll(config.RecordsDir(cfg), 0o700)
		os.WriteFile(filepath.Join(config.RecordsDir(cfg), host+".json"), b, 0o600)
	}
	otherTrees = append(otherTrees, tree)
	return tree
}

// From main's side: a Studio where the setting was never turned on, with
// no choice, STUDIO_FOLDER_PERMISSIONS not set and no record of its own
// INDEX_BASE, starts off with the default tree, builds, syncs and finds,
// and writes nothing outside INDEX_BASE, whatever is wrong with the config
// folder, the place, HOME, or the disk, and whatever any other Studio,
// account, host or home has done: nothing that names another INDEX_BASE
// changes it, and nothing such a Studio left is closed, moved or removed.
func TestNeverOnIsOffWhateverIsWrong(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads anywhere")
	}
	cases := map[string]func(t *testing.T, f *fixture, cfg string){
		"nothing wrong": func(t *testing.T, f *fixture, cfg string) {},
		"the config folder at mode 0": func(t *testing.T, f *fixture, cfg string) {
			os.MkdirAll(cfg, 0o755)
			os.Chmod(cfg, 0)
			t.Cleanup(func() { os.Chmod(cfg, 0o755) })
		},
		"the records folder at mode 0": func(t *testing.T, f *fixture, cfg string) {
			os.MkdirAll(filepath.Join(cfg, "activate-studio", "index-access"), 0o755)
			os.Chmod(filepath.Join(cfg, "activate-studio", "index-access"), 0)
			t.Cleanup(func() { os.Chmod(filepath.Join(cfg, "activate-studio", "index-access"), 0o755) })
		},
		"a file where the folder would be": func(t *testing.T, f *fixture, cfg string) {
			os.MkdirAll(cfg, 0o755)
			os.WriteFile(filepath.Join(cfg, "activate-studio"), []byte("x"), 0o644)
		},
		"the config folder a file": func(t *testing.T, f *fixture, cfg string) {
			os.WriteFile(cfg, []byte("x"), 0o644)
		},
		"an unreadable record, damaged ones, another library's": func(t *testing.T, f *fixture, cfg string) {
			d := filepath.Join(cfg, "activate-studio", "index-access")
			os.MkdirAll(d, 0o700)
			os.WriteFile(filepath.Join(d, "a.json"), []byte(`{"root":"/elsewhere","indexBase":"/gone"}`), 0o600)
			os.WriteFile(filepath.Join(d, "b.json"), []byte("{"), 0o600)
			os.WriteFile(filepath.Join(d, "c.json"), nil, 0o600)
			os.WriteFile(filepath.Join(d, "d.json"), []byte(`{}`), 0o600)
			os.Chmod(filepath.Join(d, "d.json"), 0)
			t.Cleanup(func() { os.Chmod(filepath.Join(d, "d.json"), 0o600) })
		},
		"the config folder read only": func(t *testing.T, f *fixture, cfg string) {
			os.MkdirAll(cfg, 0o755)
			os.Chmod(cfg, 0o500)
			t.Cleanup(func() { os.Chmod(cfg, 0o755) })
		},
		"HOME and XDG_CONFIG_HOME unset": func(t *testing.T, f *fixture, cfg string) {
			t.Setenv("HOME", "")
			t.Setenv("XDG_CONFIG_HOME", "")
			delete(testEnv, "XDG_CONFIG_HOME")
		},
		"HOME gone": func(t *testing.T, f *fixture, cfg string) {
			delete(testEnv, "XDG_CONFIG_HOME")
			testEnv["HOME"] = filepath.Join(t.TempDir(), "gone")
			t.Setenv("XDG_CONFIG_HOME", "")
		},
		"XDG_CONFIG_HOME relative": func(t *testing.T, f *fixture, cfg string) {
			testEnv["XDG_CONFIG_HOME"] = "relative/config"
		},
		"a place beside the library others write in, with a marked tree": func(t *testing.T, f *fixture, cfg string) {
			tree := filepath.Join(f.place(), "kb")
			write(t, filepath.Join(tree, "db.db"), "")
			write(t, filepath.Join(tree, ".studio-index.json"), `{"root":"`+f.kb+`","tree":"`+tree+`","permissions":"source","gen":3}`)
			os.Chmod(f.place(), 0o777)
		},
		"a stale sync-next and seal in INDEX_BASE": func(t *testing.T, f *fixture, cfg string) {
			write(t, filepath.Join(f.base, "sync-next", "sweep-state.json"), "{")
			write(t, filepath.Join(f.base, "sync-next", "sync-seal.json"), "{")
			write(t, filepath.Join(f.base, "sync-seal.json"), "{")
		},
		"INDEX_BASE at mode 0": func(t *testing.T, f *fixture, cfg string) {
			os.Chmod(f.base, 0)
			t.Cleanup(func() { os.Chmod(f.base, 0o700) })
		},
		// Owned by another account, as after a sudo: changing the owner
		// needs root, so the stand-in is a folder whose own account's bits
		// deny it and others' let them in, which the kernel answers the
		// same way for this account.
		"INDEX_BASE owned by another account": func(t *testing.T, f *fixture, cfg string) {
			os.Chmod(f.base, 0o077)
			t.Cleanup(func() { os.Chmod(f.base, 0o700) })
		},
		"another Studio on over this library": func(t *testing.T, f *fixture, cfg string) {
			anotherStudio(t, f, cfg, filepath.Join(filepath.Dir(f.kb), "other"), "", true)
		},
		"another Studio's INDEX_BASE gone, its record left": func(t *testing.T, f *fixture, cfg string) {
			anotherStudio(t, f, cfg, filepath.Join(filepath.Dir(f.kb), "gone"), "", false)
		},
		"another Studio's disk away": func(t *testing.T, f *fixture, cfg string) {
			anotherStudio(t, f, cfg, filepath.Join(filepath.Dir(f.kb), "away", "ix"), "", false)
		},
		"another host's record of these very paths, on its local disk": func(t *testing.T, f *fixture, cfg string) {
			anotherStudio(t, f, cfg, f.base, "another-host.example", false)
		},
		"several Studios and hosts at once, a home restored from a backup": func(t *testing.T, f *fixture, cfg string) {
			anotherStudio(t, f, cfg, filepath.Join(filepath.Dir(f.kb), "one"), "", true)
			anotherStudio(t, f, cfg, filepath.Join(filepath.Dir(f.kb), "two"), "", false)
			anotherStudio(t, f, cfg, f.base, "third-host.example", false)
		},
		"a read-only disk": func(t *testing.T, f *fixture, cfg string) {
			// Nothing can be written: INDEX_BASE, the config folder, the
			// library.
			os.MkdirAll(cfg, 0o755)
			for _, d := range []string{f.base, cfg, f.kb} {
				readOnlyAll(t, d)
			}
		},
	}
	for name, wrong := range cases {
		t.Run(name, func(t *testing.T) {
			saved := map[string]string{}
			for k, v := range testEnv {
				saved[k] = v
			}
			t.Cleanup(func() {
				for k := range testEnv {
					delete(testEnv, k)
				}
				for k, v := range saved {
					testEnv[k] = v
				}
			})
			f := newFixture(t)
			f.build()
			cfg := filepath.Join(t.TempDir(), "config")
			testEnv["XDG_CONFIG_HOME"] = cfg
			otherTrees = nil
			wrong(t, f, cfg)
			stays := map[string]string{}
			for _, p := range otherTrees {
				stays[p] = treeState(p)
			}
			had, _ := os.ReadDir(filepath.Join(cfg, "activate-studio", "index-access"))
			wd, _ := os.Getwd()
			g := f.boot(f.kb)
			if g.a.FolderState() != app.FoldersOff || g.ix.unknown != "" || g.ix.P.GufiIndex != g.ix.defaultTree() {
				t.Fatalf("not off with the default tree: %v %q %s", g.a.FolderState(), g.ix.unknown, g.ix.P.GufiIndex)
			}
			if v := g.accessView(); v.State != "off" {
				t.Errorf("the page says %q", v.State)
			}
			baseUnread := strings.HasPrefix(name, "INDEX_BASE")
			if baseUnread && !strings.Contains(g.ix.inUse.RecordWhy, "it is off") {
				t.Errorf("no line: %q", g.ix.inUse.RecordWhy)
			}
			if name != "a read-only disk" {
				write(t, filepath.Join(f.kb, "alpha", "new.md"), "a quillotter\n")
			}
			g.sync()
			if name != "a read-only disk" && !baseUnread && !hasText(t, g.ix.P.GufiIndex, "quillotter") {
				t.Error("a sync did not bring in a new file")
			}
			g.accessView()
			for p, was := range stays {
				if now := treeState(p); now != was {
					t.Errorf("another Studio's tree %s is %s, was %s", p, now, was)
				}
			}
			if len(otherTrees) > 0 && len(g.accessView().Elsewhere) == 0 {
				t.Error("the page does not say a record of another index is there")
			}
			if exists(filepath.Join(wd, "activate-studio")) || exists(filepath.Join(wd, "relative")) {
				t.Error("written beside the working folder")
			}
			unreadable := map[string]bool{"the config folder at mode 0": true, "the records folder at mode 0": true, "a file where the folder would be": true, "the config folder a file": true, "an unreadable record, damaged ones, another library's": true}
			if why := "the record of the setting"; unreadable[name] && strings.Count(g.ix.Log.Tail(400), why) != 1 {
				t.Errorf("not one line in the log: %q", g.ix.Log.Tail(400))
			}
			if entries, _ := os.ReadDir(filepath.Join(cfg, "activate-studio", "index-access")); len(entries) != len(had) {
				t.Errorf("a record written: %v", entries)
			}
			for _, p := range []string{"sync-seal.json"} {
				if name == "nothing wrong" && exists(filepath.Join(f.base, p)) {
					t.Errorf("%s written", p)
				}
			}
		})
	}
}

// readOnlyAll makes everything below d read only, as on a disk mounted so,
// until the test ends.
func readOnlyAll(t *testing.T, d string) {
	var dirs []string
	filepath.WalkDir(d, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if e.IsDir() {
			dirs = append(dirs, p)
		} else if e.Type().IsRegular() {
			os.Chmod(p, 0o444)
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		os.Chmod(dirs[i], 0o555)
	}
	t.Cleanup(func() {
		for _, p := range dirs {
			os.Chmod(p, 0o755)
		}
	})
}

// With a choice, the choice decides: on stays on where the second record
// cannot be read or written again, and the card says so to the
// administrator. With none, the same folder is off, and said only in the
// log.
func TestTheRecordUnreadableWithAChoice(t *testing.T) {
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	f := stepsFixture(t, true)
	os.Chmod(recordsDir(), 0)
	defer os.Chmod(recordsDir(), 0o700)
	g := f.boot(f.kb).settled()
	if g.a.FolderState() != app.FoldersOn {
		t.Fatalf("not on: %v %q", g.a.FolderState(), g.ix.unknown)
	}
	v := g.accessView()
	if !v.On || v.RecordWhy == "" {
		t.Fatalf("no line for the administrator: %+v", v)
	}
	safe(t, g, "on, the record unreadable")
	if !strings.Contains(v.RecordWhy, "could not be written again") {
		t.Errorf("the card says %q", v.RecordWhy)
	}
	if log := g.ix.Log.Tail(400); !strings.Contains(log, "cannot be read") || !strings.Contains(log, "could not be written") {
		t.Errorf("not in the log: %s", log)
	}
}
