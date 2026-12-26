package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Whose record it is: this Studio's own only where INDEX_BASE's path with
// links followed, the disk INDEX_BASE is on, and the main folder as it was
// all agree. Each is the same, another, or cannot be named, in every
// combination, with no choice in INDEX_BASE and with one that says on: the
// state for each written out by hand. With no choice, its own record is not
// known (lost) and anything else is off; with a choice, the choice decides.
// Another main folder is tried by each of its parts in turn (its inode, its
// creation time, its disk), and another disk by its mount's top folder; the
// mount's source is TestTwoClustersWithALustreEach's and TestSameDisk's.
func TestWhoseRecordItIs(t *testing.T) {
	const (
		same, other, unknown = "same", "other", "unknown"
		off, on, notKnown    = IndexOff, IndexOn, IndexNotKnown
	)
	rows := []struct {
		path, disk, main     string
		noChoice, withChoice IndexState
	}{
		{same, same, same, notKnown, on},
		{same, same, other, off, on},
		{same, same, unknown, off, on},
		{same, other, same, off, on},
		{same, other, other, off, on},
		{same, other, unknown, off, on},
		{same, unknown, same, off, on},
		{same, unknown, other, off, on},
		{same, unknown, unknown, off, on},
		{other, same, same, off, on},
		{other, same, other, off, on},
		{other, same, unknown, off, on},
		{other, other, same, off, on},
		{other, other, other, off, on},
		{other, other, unknown, off, on},
		{other, unknown, same, off, on},
		{other, unknown, other, off, on},
		{other, unknown, unknown, off, on},
		{unknown, same, same, off, on},
		{unknown, same, other, off, on},
		{unknown, same, unknown, off, on},
		{unknown, other, same, off, on},
		{unknown, other, other, off, on},
		{unknown, other, unknown, off, on},
		{unknown, unknown, same, off, on},
		{unknown, unknown, other, off, on},
		{unknown, unknown, unknown, off, on},
	}
	syncWrites = false
	defer func() { syncWrites = true }()
	top := t.TempDir()
	os.Chmod(top, 0o755)
	for _, r := range rows {
		parts := []string{""}
		switch r.main {
		case other:
			parts = []string{"inode", "creation time", "disk"}
		case unknown:
			// Each part that cannot be named alone.
			parts = []string{"inode", "disk"}
		}
		for _, part := range parts {
			whoseRecordRow(t, top, r.path, r.disk, r.main, part, r.noChoice, r.withChoice)
		}
	}
	// The same INDEX_BASE on the same disk, and a main folder with no
	// creation time or no inode, on one side or both.
	for _, r := range []struct {
		main, part string
		noChoice   IndexState
	}{
		{"no birth time", "on either side, the same inode at the same path", notKnown},
		{"no birth time", "on either side, the same inode at another path", off},
		{"no birth time", "on either side, another inode", off},
		{"no birth time", "in the record only", off},
		{"no birth time", "here only", off},
		{"no inode", "on either side", off},
	} {
		whoseRecordRow(t, top, same, same, r.main, r.part, r.noChoice, on)
	}
}

// whoseRecordRow is one row of TestWhoseRecordItIs; part, for another main
// folder, is which of its parts is another.
func whoseRecordRow(t *testing.T, top, path, disk, main, part string, noChoice, withChoice IndexState) {
	t.Helper()
	const other, unknown, notKnown, off = "other", "unknown", IndexNotKnown, IndexOff
	r := struct {
		path, disk, main     string
		noChoice, withChoice IndexState
	}{path, disk, main, noChoice, withChoice}
	{
		name := fmt.Sprintf("path %s, disk %s, main folder %s %s", r.path, r.disk, r.main, part)
		dir, _ := os.MkdirTemp(top, "")
		in, _ := resolveCase(dir, false, "on", "agrees", "agrees", "agrees", "as chosen", "agrees")
		if in.State != IndexOn {
			t.Fatalf("%s: the case is not on to begin with: %s", name, in.Why)
		}
		records := filepath.Join(dir, "config", "index-access")
		files, _ := filepath.Glob(filepath.Join(records, "*.json"))
		if len(files) != 1 {
			t.Fatalf("%s: %d records", name, len(files))
		}
		b, _ := os.ReadFile(files[0])
		var rec IndexRecord
		json.Unmarshal(b, &rec)
		switch r.path {
		case other:
			rec.IndexBaseReal = filepath.Join(dir, "another-base")
		case unknown:
			rec.IndexBaseReal = ""
		}
		switch r.disk {
		case other:
			rec.IndexBaseDisk.TopIno++
		case unknown:
			rec.IndexBaseDisk = DiskID{}
		}
		switch {
		case r.main == other && part == "inode":
			rec.Ino++
		case r.main == other && part == "creation time":
			rec.Born++
		case r.main == other && part == "disk":
			rec.RootDisk.TopIno++
		case r.main == unknown && part == "inode":
			rec.Ino = 0
		case r.main == unknown && part == "disk":
			rec.RootDisk = DiskID{}
		case r.main == "no birth time" && part != "here only":
			rec.Born = 0
			if strings.HasSuffix(part, "another path") {
				rec.Root = filepath.Join(dir, "another-kb")
				os.MkdirAll(rec.Root, 0o755)
			}
			if strings.HasSuffix(part, "another inode") {
				rec.Ino++
			}
		case r.main == "no inode":
			rec.Ino = 0
		}
		// How the main folder is named here.
		switch {
		case r.main == "no birth time" && part != "in the record only":
			mainID = func(p string) (uint64, int64, bool) { ino, _, ok := folderID(p); return ino, 0, ok }
		case r.main == "no inode":
			mainID = func(p string) (uint64, int64, bool) { _, born, ok := folderID(p); return 0, born, ok }
		}
		defer func() { mainID = folderID }()
		b, _ = json.Marshal(rec)
		os.WriteFile(files[0], b, 0o600)
		base := filepath.Join(dir, "base")
		p := IndexPlaces{IndexBase: base, DefaultTree: filepath.Join(base, "gufi", "kb"), Root: filepath.Join(dir, "kb"), Stash: filepath.Join(base, "folders"), Records: records}
		if got := ResolveIndex(p); got.State != r.withChoice {
			t.Errorf("%s, with a choice: %v, want %v: %s", name, got.State, r.withChoice, got.Why)
		}
		RemoveIndexAccess(base)
		got := ResolveIndex(p)
		if got.State != r.noChoice {
			t.Errorf("%s, no choice: %v, want %v: %s", name, got.State, r.noChoice, got.Why)
		}
		if mine := r.noChoice == notKnown; got.Lost != mine || len(got.Elsewhere) != map[bool]int{true: 0, false: 1}[mine] {
			t.Errorf("%s: lost %v, elsewhere %d", name, got.Lost, len(got.Elsewhere))
		}
		// Another's is never removed.
		if r.noChoice == off {
			RemoveIndexRecord(records, p.Root, base)
			if files, _ := filepath.Glob(filepath.Join(records, "*.json")); len(files) != 1 {
				t.Errorf("%s: another's record removed", name)
			}
		}
		cleanCase(dir)
	}
}

// Where the disk INDEX_BASE is on cannot be named here, a record could not
// be told from another Studio's: none is written, and turning it on, which
// needs one, is refused; one found is another's.
func TestADiskThatCannotBeNamed(t *testing.T) {
	dir := t.TempDir()
	kb, base, records := filepath.Join(dir, "kb"), filepath.Join(dir, "base"), filepath.Join(dir, "config")
	os.MkdirAll(kb, 0o755)
	os.MkdirAll(base, 0o700)
	if err := WriteIndexRecord(records, IndexRecord{Root: kb, KBRoot: kb, IndexBase: base}); err != nil {
		t.Fatal(err)
	}
	was := DiskOf
	defer func() { DiskOf = was }()
	DiskOf = func(string) DiskID { return DiskID{} }
	p := IndexPlaces{IndexBase: base, DefaultTree: filepath.Join(base, "gufi", "kb"), Root: kb, Records: records}
	if in := ResolveIndex(p); in.State != IndexOff || in.Lost || len(in.Elsewhere) != 1 {
		t.Errorf("found while the disk cannot be named: %+v", in)
	}
	if err := WriteIndexRecord(records, IndexRecord{Root: kb, KBRoot: kb, IndexBase: base}); err == nil || !strings.Contains(err.Error(), "could not be told from another Studio's") {
		t.Errorf("written while the disk cannot be named: %v", err)
	}
	// Named over the network on one side and not the other: another disk.
	if same, known := SameDisk(DiskID{Source: "nfs:server:/export", TopIno: 2, TopBorn: 9}, DiskID{TopIno: 2, TopBorn: 9}); same || !known {
		t.Errorf("a network disk and a local one: %v %v", same, known)
	}
	if same, known := SameDisk(DiskID{Source: "lustre:a@tcp:/scratch"}, DiskID{Source: "lustre:b@tcp:/scratch"}); same || !known {
		t.Errorf("two clusters' Lustre at one path: %v %v", same, known)
	}
	if same, _ := SameDisk(DiskID{TopIno: 2, TopBorn: 9}, DiskID{TopIno: 2, TopBorn: 9}); !same {
		t.Error("one volume under a container's new name")
	}
}

// The seal's model: random syncs of the sync state, each perhaps stopped
// at any step, trees put back from older copies (between starts, and with
// none in between, where the Studio running stops as TreeBehind says),
// states put back with their seals, and writes of the same bytes as the
// version before: a state taken never stands for more than the tree has.
// What a file stands for is the version of the write that last put it in
// place under its seal (the same bytes put again count as put), and goes
// with the state where a state is put back. Seeded, and bounded to a few
// seconds.
func TestTheSealsModel(t *testing.T) {
	syncWrites = false
	defer func() { syncWrites = true; sealStep = func(string) error { return nil } }()
	type tcopy struct {
		mark []byte
		ver  int
	}
	for _, running := range []bool{false, true} {
		// Each case has two seconds of its own, and goes on past them
		// until it has had a state taken and one refused, up to 400 runs:
		// a slow runner neither leaves the second case no time nor stops
		// a case before it has tried both.
		end := time.Now().Add(2 * time.Second)
		bad, taken, refused, stopped, runs := 0, 0, 0, 0, 0
		for run := 0; run < 400 && (time.Now().Before(end) || taken == 0 || refused == 0); run++ {
			runs++
			r := rand.New(rand.NewSource(int64(run)))
			top := t.TempDir()
			tree, base := filepath.Join(top, "tree"), filepath.Join(top, "ix")
			os.MkdirAll(tree, 0o755)
			os.MkdirAll(base, 0o755)
			ver, tick := 0, 0
			var copies []tcopy
			type tstate struct {
				files map[string][]byte
				meant map[string]int
			}
			var states []tstate
			// meant[name] is the version the file in place stands for.
			meant := map[string]int{}
			last := map[string][]byte{}
			grab := func() tstate {
				st := tstate{map[string][]byte{}, map[string]int{}}
				for _, n := range append([]string{IndexSealName}, SyncStateFiles...) {
					st.files[n], _ = os.ReadFile(filepath.Join(base, n))
				}
				for n, v := range meant {
					st.meant[n] = v
				}
				return st
			}
			write := func(stop int) {
				tick++
				ver = tick
				m, _ := ReadIndexMark(tree)
				was := m.Gen
				if s, err := ReadIndexSeal(base); err == nil {
					was = max(was, s.Gen)
				}
				gen := NextGen(was)
				if stop == 0 {
					return
				}
				WriteIndexMark(tree, tree, top, gen)
				if stop == 1 {
					return
				}
				n := 1
				sealStep = func(string) error {
					n++
					if n == stop {
						return errors.New("stop")
					}
					return nil
				}
				fs := map[string][]byte{}
				same := r.Intn(4) == 0 && len(last) > 0
				for i, name := range SyncStateFiles {
					switch {
					case same:
						// The same bytes as the version before.
						if b, ok := last[name]; ok {
							fs[name] = b
						}
					case i == 0 || ver == 1 || r.Intn(3) > 0:
						fs[name] = []byte(fmt.Sprintf("%s %d", name, ver))
					}
				}
				if WriteSealedSyncState(base, tree, gen, fs, 0o600) != nil {
					stopped++
				}
				if s, err := ReadIndexSeal(base); err == nil && s.Gen == gen {
					for name, b := range fs {
						if now, _ := os.ReadFile(filepath.Join(base, name)); string(now) == string(b) {
							meant[name] = ver
							last[name] = b
						}
					}
				}
			}
			write(99)
			for range 25 {
				if r.Intn(4) == 0 {
					b, _ := os.ReadFile(filepath.Join(tree, IndexMarkName))
					copies = append(copies, tcopy{b, ver})
				}
				if r.Intn(4) == 0 {
					states = append(states, grab())
				}
				write(r.Intn(14))
				back := false
				if r.Intn(3) == 0 && len(copies) > 0 {
					c := copies[r.Intn(len(copies))]
					os.WriteFile(filepath.Join(tree, IndexMarkName), c.mark, 0o600)
					ver, back = c.ver, true
				}
				if r.Intn(6) == 0 && len(states) > 0 {
					st := states[r.Intn(len(states))]
					for n, b := range st.files {
						os.WriteFile(filepath.Join(base, n), b, 0o600)
						last[n] = b
					}
					meant = map[string]int{}
					for n, v := range st.meant {
						meant[n] = v
					}
				}
				if running && back {
					// No start in between: the Studio running writes the
					// next state only where the tree is not behind.
					if TreeBehind(base, tree) != "" {
						refused++
						write(99) // not known, built whole
						continue
					}
					// A state no newer than the tree: the sync reads all
					// that changed since, and the tree is as new as it.
					write(99)
				}
				m, _ := ReadIndexMark(tree)
				if why := sealWhy(base, tree, m.Gen); why != "" {
					refused++
					write(99) // built whole
					continue
				}
				taken++
				for _, n := range SyncStateFiles {
					b, _ := os.ReadFile(filepath.Join(base, n))
					_, v, _ := strings.Cut(string(b), " ")
					if k, _ := strconv.Atoi(v); k > ver || meant[n] > ver {
						bad++
						t.Errorf("run %d (running %v): %s stands for version %d (its text %d), the tree is at %d", run, running, n, meant[n], k, ver)
					}
				}
			}
		}
		t.Logf("tree put back with no start between: %v; %d runs; taken %d, refused %d, writes stopped %d, newer than the tree %d", running, runs, taken, refused, stopped, bad)
		if taken == 0 || refused == 0 {
			t.Errorf("the model tried nothing: taken %d, refused %d", taken, refused)
		}
	}
}

// How two disks are told apart, written out by hand: by the mount's source
// where it comes over the network, by its top folder's inode and creation
// time, by both where both sides have both; one over the network and one
// not are two; either not named is not known.
func TestSameDisk(t *testing.T) {
	const a, b = "nfs:server:/export", "nfs:other:/export"
	top := func(ino, born int64) DiskID { return DiskID{TopIno: uint64(ino), TopBorn: born} }
	net := func(src string, ino, born int64) DiskID {
		return DiskID{Source: src, TopIno: uint64(ino), TopBorn: born}
	}
	mach := func(d DiskID, id string) DiskID { d.Machine = id; return d }
	fsid := func(d DiskID, id string) DiskID { d.NetFS = id; return d }
	rows := []struct {
		name        string
		x, y        DiskID
		same, known bool
	}{
		{"the same source", net(a, 0, 0), net(a, 0, 0), true, true},
		{"another source", net(a, 0, 0), net(b, 0, 0), false, true},
		{"another source, the same top folder", net(a, 2, 9), net(b, 2, 9), false, true},
		{"the same source, another top folder", net(a, 2, 9), net(a, 3, 9), false, true},
		{"the same source, the same top folder", net(a, 2, 9), net(a, 2, 9), true, true},
		{"the same source, one top folder not named", net(a, 2, 9), net(a, 0, 0), true, true},
		{"over the network and not", net(a, 2, 9), top(2, 9), false, true},
		{"the same top folder", top(2, 9), top(2, 9), true, true},
		{"another top folder's inode", top(2, 9), top(3, 9), false, true},
		{"another top folder's creation time", top(2, 9), top(2, 8), false, true},
		{"a top folder with no creation time", top(2, 0), top(2, 0), false, false},
		{"one not named", top(2, 9), DiskID{}, false, false},
		{"neither named", DiskID{}, DiskID{}, false, false},
		// The machine's id and the NFS file system id only tell apart.
		{"the same top folder, another machine", mach(top(2, 9), "m1"), mach(top(2, 9), "m2"), false, true},
		{"the same top folder, the same machine", mach(top(2, 9), "m1"), mach(top(2, 9), "m1"), true, true},
		{"the same top folder, a machine on one side", mach(top(2, 9), "m1"), top(2, 9), true, true},
		{"another top folder, the same machine", mach(top(2, 9), "m1"), mach(top(3, 9), "m1"), false, true},
		{"a machine alone names no disk", mach(DiskID{}, "m1"), mach(DiskID{}, "m1"), false, false},
		{"the same source, another file system id", fsid(net(a, 0, 0), "f1"), fsid(net(a, 0, 0), "f2"), false, true},
		{"the same source, the same file system id", fsid(net(a, 0, 0), "f1"), fsid(net(a, 0, 0), "f1"), true, true},
		{"the same source, a file system id on one side", fsid(net(a, 0, 0), "f1"), net(a, 0, 0), true, true},
	}
	for _, r := range rows {
		for _, pair := range [][2]DiskID{{r.x, r.y}, {r.y, r.x}} {
			if same, known := SameDisk(pair[0], pair[1]); same != r.same || known != r.known {
				t.Errorf("%s: same %v known %v, want %v %v", r.name, same, known, r.same, r.known)
			}
		}
	}
}

// Two clusters, each with its own Lustre mounted at one path, one home: a
// record made on one is another's on the other (off, the line, kept), and
// its own where the source is the same (lost).
func TestTwoClustersWithALustreEach(t *testing.T) {
	dir := t.TempDir()
	kb, base, records := filepath.Join(dir, "kb"), filepath.Join(dir, "base"), filepath.Join(dir, "config")
	os.MkdirAll(kb, 0o755)
	os.MkdirAll(base, 0o700)
	was := DiskOf
	defer func() { DiskOf = was }()
	on := func(src string) { DiskOf = func(string) DiskID { return DiskID{Source: "lustre:" + src} } }
	on("a@tcp:/scratch")
	if err := WriteIndexRecord(records, IndexRecord{Root: kb, KBRoot: kb, IndexBase: base}); err != nil {
		t.Fatal(err)
	}
	p := IndexPlaces{IndexBase: base, DefaultTree: filepath.Join(base, "gufi", "kb"), Root: kb, Records: records}
	on("b@tcp:/scratch")
	if in := ResolveIndex(p); in.State != IndexOff || in.Lost || len(in.Elsewhere) != 1 {
		t.Errorf("cluster B: %v lost %v elsewhere %v", in.State, in.Lost, in.Elsewhere)
	}
	RemoveIndexRecord(records, kb, base)
	if files, _ := filepath.Glob(filepath.Join(records, "*.json")); len(files) != 1 {
		t.Errorf("cluster B removed cluster A's record")
	}
	on("a@tcp:/scratch")
	if in := ResolveIndex(p); in.State != IndexNotKnown || !in.Lost {
		t.Errorf("cluster A: %v lost %v: %s", in.State, in.Lost, in.Why)
	}
}

// A record put through a tool that reads JSON numbers as doubles (jq, a
// script's map) is as it was: the numbers that tell it apart are strings.
func TestARecordThroughATool(t *testing.T) {
	dir := t.TempDir()
	kb, base, records := filepath.Join(dir, "kb"), filepath.Join(dir, "base"), filepath.Join(dir, "config")
	os.MkdirAll(kb, 0o755)
	os.MkdirAll(base, 0o700)
	if err := WriteIndexRecord(records, IndexRecord{Root: kb, KBRoot: kb, IndexBase: base}); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(records, "*.json"))
	b, _ := os.ReadFile(files[0])
	var m map[string]any
	json.Unmarshal(b, &m)
	m["host"] = "container-1"
	b, _ = json.Marshal(m)
	os.WriteFile(files[0], b, 0o600)
	p := IndexPlaces{IndexBase: base, DefaultTree: filepath.Join(base, "gufi", "kb"), Root: kb, Records: records}
	if in := ResolveIndex(p); in.State != IndexNotKnown || !in.Lost {
		t.Errorf("its own record, through a tool: %v lost %v elsewhere %v", in.State, in.Lost, in.Elsewhere)
	}
}

// The main folder with no creation time on one side or both, written out
// by hand: with none on either, the same inode at the same path is the
// same folder; one side with one and the other without is not; an inode
// not known is never the same, whatever else agrees.
func TestNoBirthTime(t *testing.T) {
	dir := t.TempDir()
	kb, other := filepath.Join(dir, "kb"), filepath.Join(dir, "other")
	os.MkdirAll(kb, 0o755)
	os.MkdirAll(other, 0o755)
	disk := DiskID{TopIno: 2, TopBorn: 5}
	rec := func(root string, ino uint64, born int64) IndexRecord {
		return IndexRecord{Root: root, KBRoot: root, IndexBase: "/ix", IndexBaseReal: "/ix", IndexBaseDisk: disk, Ino: ino, Born: born, RootDisk: disk}
	}
	rows := []struct {
		name    string
		r, here IndexRecord
		own     bool
	}{
		{"no birth time on either, the same inode, the same path", rec(kb, 9, 0), rec(kb, 9, 0), true},
		{"no birth time on either, the same inode, another path", rec(other, 9, 0), rec(kb, 9, 0), false},
		{"no birth time on either, another inode", rec(kb, 8, 0), rec(kb, 9, 0), false},
		{"a birth time in the record only, the same inode", rec(kb, 9, 7), rec(kb, 9, 0), false},
		{"a birth time here only, the same inode", rec(kb, 9, 0), rec(kb, 9, 7), false},
		{"the same birth time, the same inode", rec(kb, 9, 7), rec(kb, 9, 7), true},
		{"the same birth time, another inode", rec(kb, 8, 7), rec(kb, 9, 7), false},
		{"another birth time, the same inode", rec(kb, 9, 6), rec(kb, 9, 7), false},
		{"no inode on either, the same birth time", rec(kb, 0, 7), rec(kb, 0, 7), false},
		{"no inode on either, no birth time, the same path", rec(kb, 0, 0), rec(kb, 0, 0), false},
		{"no inode in the record, the same birth time", rec(kb, 0, 7), rec(kb, 9, 7), false},
	}
	for _, r := range rows {
		if got := r.r.isOwn(r.here); got != r.own {
			t.Errorf("%s: own %v, want %v", r.name, got, r.own)
		}
	}
}

// The NFS client's list of volumes gives the server's file system id of a
// mount, by its device, without asking the server.
func TestNFSFileSystemID(t *testing.T) {
	p := filepath.Join(t.TempDir(), "volumes")
	os.WriteFile(p, []byte("NV SERVER   PORT DEV          FSID                              FSC\n"+
		"v4 0a000002  801 0:53         a3c9e1f2d4b5a6c7:0                no\n"+
		"v4 0a000003  801 0:54         1b2c3d4e5f607182:0                no\n"), 0o644)
	for dev, want := range map[string]string{"0:53": "a3c9e1f2d4b5a6c7:0", "0:54": "1b2c3d4e5f607182:0", "0:55": "", "": ""} {
		if got := nfsFsid(p, dev); got != want {
			t.Errorf("%q: %q, want %q", dev, got, want)
		}
	}
	if got := nfsFsid(filepath.Join(t.TempDir(), "none"), "0:53"); got != "" {
		t.Errorf("no list: %q", got)
	}
}

// A disk not over the network keeps the host's machine id; none where the
// file cannot be read.
func TestDiskOfKeepsTheMachineID(t *testing.T) {
	was := machineID
	t.Cleanup(func() { machineID = was })
	machineID = filepath.Join(t.TempDir(), "machine-id")
	os.WriteFile(machineID, []byte("3f2a9c\n"), 0o444)
	dir := t.TempDir()
	if got := DiskOf(dir).Machine; got != "3f2a9c" {
		t.Errorf("the machine id kept: %q", got)
	}
	os.Remove(machineID)
	if got := DiskOf(dir).Machine; got != "" {
		t.Errorf("none to read: %q", got)
	}
}
