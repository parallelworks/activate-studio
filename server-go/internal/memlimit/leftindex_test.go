package memlimit

import (
	"slices"
	"testing"
)

// A process table for leftIndexWriters: this server is pid 100 in group
// 100, run by 50 (a terminal); account 501.
type leftWorld struct {
	procs []procEntry
	env   map[int]map[string]string
	up    map[string]bool
}

func (w *leftWorld) add(p procEntry, env map[string]string) {
	if p.uid == 0 {
		p.uid = 501
	}
	w.procs = append(w.procs, p)
	w.env[p.pid] = env
}

func (w *leftWorld) pick(me, mark string, own bool) []string {
	got := leftIndexWriters(w.procs, func(pid int) map[string]string { return w.env[pid] },
		func(id string) bool {
			up, known := w.up[id]
			return up || !known
		}, me, mark, own, 501, 100, 100)
	var out []string
	for _, t := range got {
		s := t.name
		if t.group {
			s += " (group)"
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

func marked(server, folder string) map[string]string {
	return map[string]string{ServerEnv: server, IndexWriterEnv: folder}
}

const (
	meID    = "100.7000"
	deadID  = "90.5000"
	liveID  = "80.6000"
	here    = "/Users/a/ACTIVATE Studio data"
	another = "/Users/a/Studio Preview data"
)

func newLeftWorld() *leftWorld {
	w := &leftWorld{env: map[int]map[string]string{}, up: map[string]bool{deadID: false, liveID: true, meID: true}}
	w.add(procEntry{pid: 50, ppid: 1, pgid: 50, name: "zsh"}, nil)
	w.add(procEntry{pid: 100, ppid: 50, pgid: 100, name: "studio-server"}, map[string]string{ServerEnv: meID})
	return w
}

// What a server no longer running left of this data folder is ended, with
// its group where it leads one; nothing of a running server's, of another
// data folder's, of another account's, a process with no mark, or a zombie.
func TestOnlyWhatAServerNoLongerRunningLeftOfThisDataFolderIsEnded(t *testing.T) {
	w := newLeftWorld()
	w.add(procEntry{pid: 200, ppid: 1, pgid: 200, name: "gufi_dir2index"}, marked(deadID, here))
	w.add(procEntry{pid: 201, ppid: 1, pgid: 201, name: "index-extract"}, marked(deadID, here))
	// A helper in the pass's group goes with the group.
	w.add(procEntry{pid: 202, ppid: 201, pgid: 201, name: "pdftotext"}, marked(deadID, here))
	// A helper in a group of its own, its pass gone: ended with its group.
	w.add(procEntry{pid: 203, ppid: 1, pgid: 203, name: "soffice"}, marked(deadID, here))
	// A marked process in a group whose leader carries no mark: alone.
	w.add(procEntry{pid: 210, ppid: 1, pgid: 211, name: "tesseract"}, marked(deadID, here))
	w.add(procEntry{pid: 211, ppid: 1, pgid: 211, name: "launcher"}, nil)

	w.add(procEntry{pid: 300, ppid: 1, pgid: 300, name: "of a running server"}, marked(liveID, here))
	w.add(procEntry{pid: 301, ppid: 1, pgid: 301, name: "of another data folder"}, marked(deadID, another))
	w.add(procEntry{pid: 302, ppid: 1, pgid: 302, name: "of another account", uid: 502}, marked(deadID, here))
	w.add(procEntry{pid: 303, ppid: 1, pgid: 303, name: "with no mark"}, map[string]string{ServerEnv: deadID})
	w.add(procEntry{pid: 304, ppid: 1, pgid: 304, name: "a zombie", zombie: true}, marked(deadID, here))
	w.add(procEntry{pid: 305, ppid: 1, pgid: 305, name: "of a server that cannot be read"}, marked("80.6001", here))
	w.add(procEntry{pid: 306, ppid: 1, pgid: 306, name: "with an id that cannot be read"}, marked("nonsense", here))
	w.add(procEntry{pid: 307, ppid: 1, pgid: 307, name: "with no server"}, map[string]string{IndexWriterEnv: here})

	got := w.pick(meID, here, false)
	want := []string{"gufi_dir2index (group)", "index-extract (group)", "soffice (group)", "tesseract"}
	if !slices.Equal(got, want) {
		t.Fatalf("ended %q, want %q", got, want)
	}
}

// Once a pass that led its group has ended on TERM, a helper of the group
// still there is a target of its own, chosen again after the TERM: its
// parent and its group's leader gone.
func TestAHelperThatOutlivesItsGroupsLeaderIsChosenAlone(t *testing.T) {
	for _, own := range []bool{false, true} {
		w := newLeftWorld()
		id := deadID
		if own {
			id = meID
		}
		w.add(procEntry{pid: 201, ppid: 1, pgid: 201, name: "index-extract"}, marked(id, here))
		w.add(procEntry{pid: 202, ppid: 201, pgid: 201, name: "soffice"}, marked(id, here))
		before := w.pick(meID, here, own)
		if own {
			// The pass has its parent here: neither is chosen until it is gone.
			w.procs[2].ppid = 1
			before = w.pick(meID, here, own)
		}
		if want := []string{"index-extract (group)"}; !slices.Equal(before, want) {
			t.Fatalf("own %v, before the TERM: %q, want %q", own, before, want)
		}
		// The pass ended on TERM; its helper, now below 1, did not.
		w.procs = slices.DeleteFunc(w.procs, func(p procEntry) bool { return p.pid == 201 })
		w.procs[len(w.procs)-1].ppid = 1
		if got, want := w.pick(meID, here, own), []string{"soffice"}; !slices.Equal(got, want) {
			t.Fatalf("own %v, after the TERM: %q, want %q", own, got, want)
		}
	}
}

// This server's own index writers are ended only at its stop (own), and
// only those that lost their parent; never the server or what it runs
// under, though they carry its id.
func TestThisServersOwnAreEndedOnlyAtItsStopAndOnlyWithoutTheirParent(t *testing.T) {
	w := newLeftWorld()
	w.env[100] = marked(meID, here)
	w.env[50] = marked(meID, here)
	w.add(procEntry{pid: 400, ppid: 100, pgid: 400, name: "index-extract"}, marked(meID, here))
	w.add(procEntry{pid: 401, ppid: 1, pgid: 401, name: "soffice"}, marked(meID, here))
	if got := w.pick(meID, here, false); len(got) != 0 {
		t.Fatalf("at a start: %q", got)
	}
	if got, want := w.pick(meID, here, true), []string{"soffice (group)"}; !slices.Equal(got, want) {
		t.Fatalf("at the stop: %q, want %q", got, want)
	}
}

// With no data folder nothing is looked at.
func TestNoDataFolderEndsNothing(t *testing.T) {
	w := newLeftWorld()
	w.add(procEntry{pid: 200, ppid: 1, pgid: 200, name: "gufi_dir2index"}, marked(deadID, ""))
	if got := w.pick(meID, "", false); len(got) != 0 {
		t.Fatalf("%q", got)
	}
}

// The log line names the programs and how many, no arguments or paths.
func TestTheLogLineIsNamesAndCounts(t *testing.T) {
	got := leftSummary([]leftTarget{
		{procEntry: procEntry{name: "soffice"}}, {procEntry: procEntry{name: "gufi_dir2index"}},
		{procEntry: procEntry{name: "soffice"}}, {procEntry: procEntry{}},
	})
	if want := "?, gufi_dir2index, soffice ×2"; got != want {
		t.Fatalf("%q, want %q", got, want)
	}
}

// kern.procargs2 is read for the environment alone.
func TestProcArgsGiveTheEnvironment(t *testing.T) {
	b := []byte{2, 0, 0, 0}
	b = append(b, "/usr/bin/sleep\x00\x00\x00\x00sleep\x0030\x00A=1\x00"+IndexWriterEnv+"="+here+"\x00\x00\x00"...)
	env := parseProcArgs(b)
	if env["A"] != "1" || env[IndexWriterEnv] != here || len(env) != 2 {
		t.Fatalf("%v", env)
	}
	if parseProcArgs([]byte{9, 0, 0, 0, 'x', 0}) != nil || parseProcArgs(nil) != nil {
		t.Error("a short or broken record gave an environment")
	}
}

// The mark is the data folder's path made whole and clean, so a data
// folder named two ways marks the same.
func TestTheMarkIsTheCleanDataFolder(t *testing.T) {
	if IndexWriterMark("/a/data/") != "/a/data" || IndexWriterMark("/a/x/../data") != "/a/data" {
		t.Fatal(IndexWriterMark("/a/data/"))
	}
}
