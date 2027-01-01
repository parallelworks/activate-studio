package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

var (
	tableChoices = []string{"never chosen", "lost", "unreadable", "empty", "{}", "null", "broken", "on with no place", "off", "off, another folder", "on", "on, another folder"}
	tableMarks   = []string{"absent", "broken", "agrees", "another folder", "another tree", "not the source's"}
	tablePlaces  = []string{"agrees", "others write in it", "a link", "no tree", "no database", "not mounted"}
	tableRoots   = []string{"as chosen", "with a slash", "through a link", "another folder", "missing", "moved, the old path gone", "the same KB_ROOT leading elsewhere"}
	tableSyncs   = []string{"agrees", "newer", "missing", "damaged", "agrees, a stale one in sync-next"}
	// The second record of the setting, outside INDEX_BASE.
	tableRecords = []string{"none", "agrees", "of another Studio", "of a Studio whose INDEX_BASE cannot be read", "unreadable folder", "unreadable file", "damaged", "the config folder not a folder"}
)

// Each value of each of the things ResolveIndex rests on, in every
// combination, with the launch asking for the permissions and not: on only
// where all agree; off only where there is no choice and no record of one,
// one that says off, or one for another library, and never where the launch
// asks for it but by a choice that says off; not known otherwise.
func TestWhichIndexIsInUse(t *testing.T) {
	top := t.TempDir()
	os.Chmod(top, 0o755)
	syncWrites = false
	defer func() { syncWrites = true }()
	n := 0
	for _, required := range []bool{false, true} {
		for _, choice := range tableChoices {
			for _, mark := range tableMarks {
				for _, place := range tablePlaces {
					for _, root := range tableRoots {
						for _, sync := range tableSyncs {
							n++
							name := fmt.Sprintf("%v/%s/%s/%s/%s/%s", required, choice, mark, place, root, sync)
							dir, _ := os.MkdirTemp(top, "")
							in, tree := resolveCase(dir, required, choice, "none", mark, place, root, sync)
							cleanCase(dir)
							want, wantOther := expected(required, choice, mark, place, root, sync)
							if in.State != want || in.Other != wantOther {
								t.Errorf("%s: %v (another folder %v), want %v (%v): %s", name, in.State, in.Other, want, wantOther, in.Why)
							}
							if in.State == IndexOn && in.Tree != tree {
								t.Errorf("%s: on, with %s in use", name, in.Tree)
							}
							if in.State == IndexOn && filepath.Base(in.SyncFrom) == "sync-next" {
								// The newest state taken: an older one left by
								// a build would have the next sync read more.
								t.Errorf("%s: the state in sync-next taken over a newer one", name)
							}
							if in.State == IndexOff && (in.Tree == tree || in.Why != "") {
								t.Errorf("%s: off, with %s in use: %s", name, in.Tree, in.Why)
							}
						}
					}
				}
			}
		}
	}
	t.Logf("%d cases", n)
}

// expected is the rule, stated apart from ResolveIndex.
func expected(required bool, choice, mark, place, root, sync string) (IndexState, bool) {
	offOr := func(other bool) (IndexState, bool) {
		if required {
			return IndexNotKnown, other
		}
		return IndexOff, other
	}
	switch choice {
	case "never chosen":
		return offOr(false)
	case "lost":
		// The record is this Studio's own where the main folder is the one
		// it was made for, renamed or not; another folder at the same
		// KB_ROOT is another main folder, so the record is another's and
		// says nothing, as for none that can be read.
		if root == "another folder" || root == "missing" || root == "the same KB_ROOT leading elsewhere" {
			return offOr(false)
		}
		return IndexNotKnown, false
	case "unreadable", "empty", "{}", "null", "broken", "on with no place":
		return IndexNotKnown, false
	}
	if root == "missing" {
		return IndexNotKnown, false
	}
	chosenOther := choice == "off, another folder" || choice == "on, another folder"
	on := choice == "on" || choice == "on, another folder"
	var same bool
	switch root {
	case "as chosen", "with a slash", "through a link":
		same = !chosenOther
	case "another folder":
		same = chosenOther
	default:
		// Moved, or KB_ROOT now leading elsewhere: never the folder
		// chosen.
		same = false
	}
	if !same {
		if on && !chosenOther && (root == "moved, the old path gone" || root == "the same KB_ROOT leading elsewhere") {
			// The same library, moved: not another one.
			return IndexNotKnown, false
		}
		return offOr(true)
	}
	if !on {
		return IndexOff, false
	}
	if mark == "agrees" && place == "agrees" && (sync == "agrees" || sync == "agrees, a stale one in sync-next") {
		return IndexOn, false
	}
	return IndexNotKnown, false
}

// cleanCase makes a case's folder removable again.
func cleanCase(dir string) {
	os.Chmod(filepath.Join(dir, "base", "index-access.json"), 0o600)
	os.Chmod(filepath.Join(dir, "theirs"), 0o700)
	records := filepath.Join(dir, "config", "index-access")
	os.Chmod(records, 0o755)
	if entries, err := os.ReadDir(records); err == nil {
		for _, e := range entries {
			os.Chmod(filepath.Join(records, e.Name()), 0o600)
		}
	}
	os.RemoveAll(dir)
}

// The second record, crossed with the choice, with the launch asking for
// the permissions and not, the tree, its place and its sync state agreeing:
// with no choice, only a record of this library that can be read makes it
// not known, and nothing wrong with the config folder does; with a choice,
// the choice decides and the record is a line for the administrator.
func TestTheRecordWithTheChoice(t *testing.T) {
	top := t.TempDir()
	os.Chmod(top, 0o755)
	syncWrites = false
	defer func() { syncWrites = true }()
	n := 0
	for _, required := range []bool{false, true} {
		for _, choice := range tableChoices {
			if choice == "lost" {
				continue // never chosen, with the record agreeing
			}
			for _, record := range tableRecords {
				for _, root := range []string{"as chosen", "another folder", "moved, the old path gone"} {
					n++
					name := fmt.Sprintf("%v/%s/%s/%s", required, choice, record, root)
					dir, _ := os.MkdirTemp(top, "")
					in, _ := resolveCase(dir, required, choice, record, "agrees", "agrees", root, "agrees")
					cleanCase(dir)
					want, wantOther := expectedWithRecord(required, choice, record, root)
					if in.State != want || in.Other != wantOther {
						t.Errorf("%s: %v (another folder %v), want %v (%v): %s", name, in.State, in.Other, want, wantOther, in.Why)
					}
					unread := record == "unreadable folder" || record == "unreadable file" || record == "damaged" || record == "the config folder not a folder"
					if strings.HasPrefix(record, "of a") {
						// Another INDEX_BASE's: never read further, and
						// said as such (Elsewhere), not as unreadable.
						unread = false
					}
					if unread != (in.RecordWhy != "") {
						t.Errorf("%s: the record's why %q", name, in.RecordWhy)
					}
				}
			}
		}
	}
	t.Logf("%d cases", n)
}

// expectedWithRecord is the rule for the record, stated apart.
func expectedWithRecord(required bool, choice, record, root string) (IndexState, bool) {
	if choice == "never chosen" {
		if record == "agrees" {
			return expected(required, "lost", "agrees", "agrees", root, "agrees")
		}
		// None, another Studio's, or one that cannot be read: as main.
		return expected(required, "never chosen", "agrees", "agrees", root, "agrees")
	}
	return expected(required, choice, "agrees", "agrees", root, "agrees")
}

func resolveCase(dir string, required bool, choice, record, mark, place, root, sync string) (IndexInUse, string) {
	os.Chmod(dir, 0o755)
	kb, other := filepath.Join(dir, "kb"), filepath.Join(dir, "other")
	os.MkdirAll(kb, 0o755)
	os.MkdirAll(other, 0o755)
	// "by" leads to dir now: by/kb is kb.
	os.Symlink(dir, filepath.Join(dir, "by"))
	base := filepath.Join(dir, "base")
	os.MkdirAll(base, 0o700)
	records := filepath.Join(dir, "config", "index-access")
	defaultTree := filepath.Join(base, "gufi", "kb")
	pl := filepath.Join(dir, "place")
	tree := filepath.Join(pl, "kb")
	os.MkdirAll(tree, 0o755)
	os.WriteFile(filepath.Join(tree, "db.db"), nil, 0o644)

	chosenRoot := kb
	if choice == "off, another folder" || choice == "on, another folder" {
		chosenRoot = other
	}
	// KB_ROOT as it was written when it was chosen.
	written := chosenRoot
	if root == "the same KB_ROOT leading elsewhere" && chosenRoot == kb {
		written = filepath.Join(dir, "by", "kb")
	}
	file := filepath.Join(base, "index-access.json")
	put := func(v any) {
		b, _ := json.Marshal(v)
		os.WriteFile(file, b, 0o600)
	}
	if choice == "lost" {
		record = "agrees"
	}
	switch record {
	case "agrees":
		WriteIndexRecord(records, IndexRecord{Root: RootOf(kb), KBRoot: written, IndexBase: base, Tree: tree})
	case "of another Studio":
		theirs := filepath.Join(dir, "theirs")
		os.MkdirAll(theirs, 0o700)
		SaveIndexAccess(theirs, IndexAccess{On: true, Root: kb, KBRoot: kb, Place: pl, Tree: tree})
		WriteIndexRecord(records, IndexRecord{Root: RootOf(kb), KBRoot: kb, IndexBase: theirs, Tree: tree})
	case "of a Studio whose INDEX_BASE cannot be read":
		theirs := filepath.Join(dir, "theirs")
		os.MkdirAll(theirs, 0o700)
		SaveIndexAccess(theirs, IndexAccess{On: true, Root: kb, KBRoot: kb, Place: pl, Tree: tree})
		os.Chmod(theirs, 0)
		WriteIndexRecord(records, IndexRecord{Root: RootOf(kb), KBRoot: kb, IndexBase: theirs, Tree: tree})
	case "unreadable folder":
		WriteIndexRecord(records, IndexRecord{Root: RootOf(kb), KBRoot: written, IndexBase: base, Tree: tree})
		os.Chmod(records, 0)
	case "unreadable file":
		WriteIndexRecord(records, IndexRecord{Root: RootOf(kb), KBRoot: written, IndexBase: base, Tree: tree})
		os.Chmod(recordFile(records, recordHere(written, base)), 0)
	case "damaged":
		os.MkdirAll(records, 0o700)
		os.WriteFile(recordFile(records, recordHere(written, base)), []byte("{"), 0o600)
	case "the config folder not a folder":
		os.WriteFile(filepath.Dir(records), []byte("x"), 0o644)
	}
	switch choice {
	case "unreadable":
		put(IndexAccess{On: true, Root: kb, Place: pl, Tree: tree})
		os.Chmod(file, 0)
	case "empty":
		os.WriteFile(file, nil, 0o600)
	case "{}", "null":
		os.WriteFile(file, []byte(choice), 0o600)
	case "broken":
		os.WriteFile(file, []byte(`{"on": true, "root": `), 0o600)
	case "on with no place":
		put(IndexAccess{On: true, Root: kb, KBRoot: kb})
	case "off", "off, another folder":
		put(IndexAccess{Root: chosenRoot, KBRoot: written})
	case "on", "on, another folder":
		put(IndexAccess{On: true, Root: chosenRoot, KBRoot: written, Place: pl, Tree: tree})
	}

	const gen = 41
	switch mark {
	case "broken":
		os.WriteFile(filepath.Join(tree, IndexMarkName), []byte("{"), 0o600)
	case "agrees":
		WriteIndexMark(tree, tree, chosenRoot, gen)
	case "another folder":
		WriteIndexMark(tree, tree, filepath.Join(dir, "elsewhere"), gen)
	case "another tree":
		WriteIndexMark(tree, filepath.Join(pl, "older"), chosenRoot, gen)
	case "not the source's":
		b, _ := json.Marshal(IndexMark{Root: chosenRoot, Tree: tree, Permissions: "plain", Gen: gen})
		os.WriteFile(filepath.Join(tree, IndexMarkName), b, 0o600)
	}

	if sync != "missing" {
		for _, f := range SyncStateFiles {
			os.WriteFile(filepath.Join(base, f), []byte(`{"a":1}`), 0o644)
		}
		switch sync {
		case "agrees", "damaged", "agrees, a stale one in sync-next":
			SealSyncState(base, tree, gen)
		case "newer":
			// Synced since, by a sync the tree never had.
			SealSyncState(base, tree, gen+1)
		}
		if sync == "damaged" {
			os.WriteFile(filepath.Join(base, "sweep-state-ctime.json"), nil, 0o644)
		}
		if sync == "agrees, a stale one in sync-next" {
			// Left by a build that a start never put in use.
			next := filepath.Join(base, "sync-next")
			os.MkdirAll(next, 0o755)
			for _, f := range SyncStateFiles {
				os.WriteFile(filepath.Join(next, f), []byte(`{"b":2}`), 0o644)
			}
			SealSyncState(next, tree, gen-1)
		}
	}

	switch place {
	case "others write in it":
		os.Chmod(pl, 0o777)
	case "a link":
		os.Rename(pl, pl+"-real")
		os.Symlink(pl+"-real", pl)
	case "no tree":
		os.RemoveAll(tree)
	case "no database":
		os.Remove(filepath.Join(tree, "db.db"))
	case "not mounted":
		// Its disk is not there: nor is the place.
		os.Rename(pl, pl+"-away")
	}

	asked := kb
	switch root {
	case "with a slash":
		asked = kb + "/"
	case "through a link":
		asked = filepath.Join(dir, "link")
		os.Symlink(kb, asked)
	case "another folder":
		asked = other
	case "missing":
		asked = filepath.Join(dir, "gone")
	case "moved, the old path gone":
		os.Rename(kb, kb+"-moved")
		asked = kb + "-moved"
	case "the same KB_ROOT leading elsewhere":
		// by now leads to a folder with another kb in it.
		os.MkdirAll(filepath.Join(dir, "elsewhere", "kb"), 0o755)
		os.Remove(filepath.Join(dir, "by"))
		os.Symlink(filepath.Join(dir, "elsewhere"), filepath.Join(dir, "by"))
		asked = filepath.Join(dir, "by", "kb")
	}
	in := ResolveIndex(IndexPlaces{IndexBase: base, DefaultTree: defaultTree, Root: asked, Stash: filepath.Join(base, "folders"), Records: records, Required: required})
	return in, tree
}

// Never on: no choice and no record, off, and nothing written.
func TestNeverOnIsOff(t *testing.T) {
	dir := t.TempDir()
	base, records := filepath.Join(dir, "base"), filepath.Join(dir, "config", "index-access")
	os.MkdirAll(base, 0o700)
	in := ResolveIndex(IndexPlaces{IndexBase: base, DefaultTree: filepath.Join(base, "gufi", "kb"), Root: filepath.Join(dir, "kb"), Records: records})
	if in.State != IndexOff || in.Chosen || in.Other || in.Tree != filepath.Join(base, "gufi", "kb") {
		t.Errorf("%+v", in)
	}
	if entries, _ := os.ReadDir(base); len(entries) != 0 {
		t.Errorf("written in INDEX_BASE: %v", entries)
	}
	if _, err := os.Stat(filepath.Join(dir, "config")); err == nil {
		t.Error("written in the config folder")
	}
}

// A record whose INDEX_BASE still holds its choice is another Studio's on
// the same folder: this one is off. Its INDEX_BASE without it: lost.
func TestAnotherStudiosRecord(t *testing.T) {
	dir := t.TempDir()
	kb := filepath.Join(dir, "kb")
	os.MkdirAll(kb, 0o755)
	theirs, mine := filepath.Join(dir, "theirs"), filepath.Join(dir, "mine")
	os.MkdirAll(theirs, 0o700)
	os.MkdirAll(mine, 0o700)
	records := filepath.Join(dir, "config")
	WriteIndexRecord(records, IndexRecord{Root: kb, KBRoot: kb, IndexBase: theirs, Tree: filepath.Join(dir, "place", "kb")})
	SaveIndexAccess(theirs, IndexAccess{On: true, Root: kb, Place: filepath.Join(dir, "place"), Tree: filepath.Join(dir, "place", "kb")})
	p := IndexPlaces{IndexBase: mine, DefaultTree: filepath.Join(mine, "gufi", "kb"), Root: kb, Records: records}
	if in := ResolveIndex(p); in.State != IndexOff {
		t.Errorf("another Studio's: %+v", in)
	}
	// Gone from its own INDEX_BASE, it is still another INDEX_BASE's:
	// it decides nothing here, and is said.
	RemoveIndexAccess(theirs)
	if in := ResolveIndex(p); in.State != IndexOff || len(in.Elsewhere) != 1 || in.Elsewhere[0].IndexBase != theirs {
		t.Errorf("lost from its INDEX_BASE: %+v", in)
	}
	os.RemoveAll(theirs)
	if in := ResolveIndex(p); in.State != IndexOff || len(in.Elsewhere) != 1 {
		t.Errorf("its INDEX_BASE removed: %+v", in)
	}
	// This INDEX_BASE's own record, its choice gone: lost.
	WriteIndexRecord(records, IndexRecord{Root: kb, KBRoot: kb, IndexBase: mine, Tree: filepath.Join(dir, "place", "kb")})
	if in := ResolveIndex(p); in.State != IndexNotKnown || !in.Lost {
		t.Errorf("its own: %+v", in)
	}
}

// A sealed write of the sync state, the mark raised first, stopped at any
// step: what is left is taken, as old as the tree or older, so no whole
// build; and never a state newer than the tree.
func TestASealedWriteStoppedAnywhere(t *testing.T) {
	dir := t.TempDir()
	base, tree := filepath.Join(dir, "base"), filepath.Join(dir, "place", "kb")
	os.MkdirAll(base, 0o700)
	os.MkdirAll(tree, 0o755)
	content := func(v int) map[string][]byte {
		out := map[string][]byte{}
		for _, f := range SyncStateFiles {
			out[f] = []byte(fmt.Sprintf("%s %d", f, v))
		}
		return out
	}
	var gen int64 = 1
	WriteIndexMark(tree, tree, dir, gen)
	if err := WriteSealedSyncState(base, tree, gen, content(1), 0o644); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("stopped")
	steps := []string{"mark"}
	for _, f := range SyncStateFiles {
		steps = append(steps, "apart "+f)
	}
	steps = append(steps, "seal", "seal", "seal", "seal", "done")
	defer func() { sealStep = func(string) error { return nil } }()
	for v := 2; v < 40; v++ {
		at := (v - 2) % len(steps)
		// A sync: the mark at a raised number, then the sealed write,
		// stopped at step at: after the mark, after a file written apart,
		// or before a file is put in place; "done" not stopped.
		gen++
		WriteIndexMark(tree, tree, dir, gen)
		k := 0
		sealStep = func(step string) error {
			k++
			if k == at {
				return stop
			}
			return nil
		}
		if at > 0 {
			WriteSealedSyncState(base, tree, gen, content(v), 0o644)
		}
		if why := sealWhy(base, tree, gen); why != "" {
			t.Fatalf("stopped at %s (%d): %s", steps[at], at, why)
		}
		// The same state with the tree's mark as it was before this sync
		// (an older copy of the tree): taken only where none of this
		// write's files is in place.
		s, _ := ReadIndexSeal(base)
		sums, _ := syncStateSums(base)
		need, _ := s.accepts(sums)
		if why := sealWhy(base, tree, gen-1); (why == "") != (need <= gen-1) {
			t.Fatalf("stopped at %s, an older tree: %q, the state needs %d", steps[at], why, need)
		}
	}
	// Anything else: a file emptied, removed, or written by another
	// version.
	for _, f := range SyncStateFiles {
		was, _ := os.ReadFile(filepath.Join(base, f))
		for _, change := range []func(){
			func() { os.WriteFile(filepath.Join(base, f), nil, 0o644) },
			func() { os.Remove(filepath.Join(base, f)) },
			func() { os.WriteFile(filepath.Join(base, f), []byte("written by another version"), 0o644) },
		} {
			change()
			if sealWhy(base, tree, gen) == "" {
				t.Errorf("%s changed, and taken", f)
			}
			os.WriteFile(filepath.Join(base, f), was, 0o644)
		}
	}
	// A sealed write of some of the files where the others are not there:
	// never taken, since a sync takes a state not there as all read.
	other := filepath.Join(dir, "other")
	os.MkdirAll(other, 0o700)
	WriteSealedSyncState(other, tree, gen, map[string][]byte{"index-depth.json": []byte("{}")}, 0o644)
	if why := sealWhy(other, tree, gen); why == "" {
		t.Error("a state with files not there taken")
	}
}

// The folder of second records is never found from wherever the server
// started: a relative XDG_CONFIG_HOME, HOME or STUDIO_CONFIG_DIR is passed
// over, and with none there is no such folder, which reads as no record.
func TestNoRelativeConfigFolder(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	for _, env := range []map[string]string{
		{},
		{"XDG_CONFIG_HOME": "rel"},
		{"HOME": "rel"},
		{"STUDIO_CONFIG_DIR": "rel"},
		{"STUDIO_CONFIG_DIR": "rel", "XDG_CONFIG_HOME": "also/rel", "HOME": "."},
	} {
		dir := t.TempDir()
		env["INDEX_BASE"], env["KB_ROOT"] = filepath.Join(dir, "ix"), dir
		c, err := Load(func(k string) string { return env[k] })
		if err != nil {
			t.Fatal(err)
		}
		if c.IndexRecords != "" {
			t.Errorf("%v: %q", env, c.IndexRecords)
		}
		if c.IndexInUse.State != IndexOff {
			t.Errorf("%v: %v", env, c.IndexInUse)
		}
	}
	env := map[string]string{"XDG_CONFIG_HOME": "rel", "HOME": "/home/x"}
	if got := configHome(func(k string) string { return env[k] }); got != "/home/x/.config" {
		t.Errorf("%q", got)
	}
	if RecordsDir("") != "" || RecordsDir("rel") != "" {
		t.Error("a relative records folder")
	}
}

// One record that cannot be read, another library's, does not hide this
// library's: its choice lost is still not known, never off.
func TestAnUnreadableRecordBesideThisOne(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads anywhere")
	}
	dir := t.TempDir()
	os.Chmod(dir, 0o755)
	base, kb, records := filepath.Join(dir, "base"), filepath.Join(dir, "kb"), filepath.Join(dir, "config", "index-access")
	os.MkdirAll(base, 0o700)
	os.MkdirAll(kb, 0o755)
	if err := WriteIndexRecord(records, IndexRecord{Root: RootOf(kb), KBRoot: kb, IndexBase: base, Tree: filepath.Join(dir, "place", "kb")}); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(records, "0000000000000000.json")
	os.WriteFile(other, []byte(`{"root":"/elsewhere"}`), 0o600)
	os.Chmod(other, 0)
	defer os.Chmod(other, 0o600)
	in := ResolveIndex(IndexPlaces{IndexBase: base, DefaultTree: filepath.Join(base, "gufi"), Root: kb, Records: records})
	if in.State != IndexNotKnown || !in.Lost || in.RecordWhy == "" {
		t.Fatalf("%v lost %v %q: %s", in.State, in.Lost, in.RecordWhy, in.Why)
	}
}

// INDEX_BASE that cannot be listed: whether there is a choice is not
// known. With records that can be read and none for this INDEX_BASE, it
// was never on: off. With one, not known. With the records unreadable too,
// or one of them (a file that cannot be read, is not a record, or does not
// answer in RecordWait), not known: only records read and found absent
// say it was never on. A launch that requires it: not known. A choice file
// that is there but cannot be read stays not known (the table's
// "unreadable").
func TestAnINDEX_BASEThatCannotBeListed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads anywhere")
	}
	saved := RecordWait
	RecordWait = 200 * time.Millisecond
	defer func() { RecordWait = saved }()
	for _, required := range []bool{false, true} {
		for _, record := range []string{"none", "this INDEX_BASE's", "of another Studio", "unreadable folder", "unreadable file", "not a record", "no answer"} {
			for _, mode := range []os.FileMode{0, 0o077, 0o600} {
				dir := t.TempDir()
				os.Chmod(dir, 0o755)
				base, kb, records := filepath.Join(dir, "base"), filepath.Join(dir, "kb"), filepath.Join(dir, "config", "index-access")
				os.MkdirAll(base, 0o700)
				os.MkdirAll(kb, 0o755)
				switch record {
				case "this INDEX_BASE's":
					SaveIndexAccess(base, IndexAccess{On: true, Root: kb, KBRoot: kb})
					WriteIndexRecord(records, IndexRecord{Root: RootOf(kb), KBRoot: kb, IndexBase: base})
				case "of another Studio":
					theirs := filepath.Join(dir, "theirs")
					os.MkdirAll(theirs, 0o700)
					SaveIndexAccess(theirs, IndexAccess{On: true, Root: kb, KBRoot: kb})
					WriteIndexRecord(records, IndexRecord{Root: RootOf(kb), KBRoot: kb, IndexBase: theirs})
				case "unreadable folder":
					SaveIndexAccess(base, IndexAccess{On: true, Root: kb, KBRoot: kb})
					WriteIndexRecord(records, IndexRecord{Root: RootOf(kb), KBRoot: kb, IndexBase: base})
					os.Chmod(records, 0)
				case "unreadable file":
					os.MkdirAll(records, 0o700)
					os.WriteFile(filepath.Join(records, "r.json"), []byte("{}"), 0)
				case "not a record":
					os.MkdirAll(records, 0o700)
					os.WriteFile(filepath.Join(records, "r.json"), []byte("{\"root\": "), 0o600)
				case "no answer":
					// A read that never ends, as a file server that does
					// not answer: a fifo nobody writes.
					os.MkdirAll(records, 0o700)
					syscall.Mkfifo(filepath.Join(records, "r.json"), 0o600)
				}
				os.Chmod(base, mode)
				in := ResolveIndex(IndexPlaces{IndexBase: base, DefaultTree: filepath.Join(base, "gufi"), Root: kb, Records: records, Required: required})
				os.Chmod(base, 0o700)
				os.Chmod(records, 0o700)
				if record == "no answer" {
					// The read given up on ends.
					if w, err := os.OpenFile(filepath.Join(records, "r.json"), os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
						w.Close()
					}
				}
				want := IndexOff
				if required || record != "none" && record != "of another Studio" {
					want = IndexNotKnown
				}
				name := fmt.Sprintf("required %v, record %s, INDEX_BASE at %o", required, record, mode)
				if in.State != want {
					t.Errorf("%s: %v, want %v: %s", name, in.State, want, in.Why)
				}
				if record == "this INDEX_BASE's" && (in.Lost || !strings.Contains(in.Why, "cannot be read")) {
					// Not lost: it is there, and INDEX_BASE is what to put right.
					t.Errorf("%s: lost %v: %s", name, in.Lost, in.Why)
				}
				if in.State == IndexOff && in.Tree != filepath.Join(base, "gufi") {
					t.Errorf("%s: %s in use", name, in.Tree)
				}
				if in.State == IndexOff && !strings.Contains(in.RecordWhy, "cannot be read") {
					t.Errorf("%s: no line: %q", name, in.RecordWhy)
				}
			}
		}
	}
}
