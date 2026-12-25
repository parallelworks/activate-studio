package libapi

import (
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
)

// restarted is the Studio started again on the fixture's folders, as after
// a restart: a new server over the same index and data, the old one
// stopped.
func (f *buildFixture) restarted() {
	f.t.Helper()
	f.s.builds.stop()
	f.a = app.New(f.a.Cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	f.mux = http.NewServeMux()
	index.Register(f.mux, f.a)
	Register(f.mux, f.a)
	f.s = New(f.a)
	s := f.s
	f.t.Cleanup(func() { s.builds.stop() })
}

// cutWrite runs Write now on id and cuts it once the export is done: with
// crash, the write ends there, as one a killed process ran does; else the
// server stops, as in a restart.
func (f *buildFixture) cutWrite(id string, crash bool) {
	f.t.Helper()
	b := f.s.builds
	cut := make(chan struct{})
	extWriteStep = func(step string) {
		if step != "exported" {
			return
		}
		if crash {
			close(cut)
			runtime.Goexit()
		}
		go func() { b.stop(); close(cut) }()
		<-b.ctx.Done()
	}
	defer func() { extWriteStep = func(string) {} }()
	if code, r := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		f.t.Fatalf("write now: %d %v", code, r)
	}
	select {
	case <-cut:
	case <-time.After(60 * time.Second):
		f.t.Fatal("the write was not cut")
	}
	for i := 0; b.extWriting(id); i++ {
		if i > 600 {
			f.t.Fatal("the write did not end")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if rec := b.extRecordOf(id); rec.ExtOnly || rec.Writer == nil {
		f.t.Fatalf("not a write stopped partway: %+v", rec)
	}
}

const stoppedNote = "Writing stopped partway. Press Write now to finish it."

// A first write cut short (here by a crash, before it wrote the library in
// GUFI's format) is said at the next start, in the library's row and its
// log, and Write now then finishes it.
func TestExtdbWriteStoppedPartwayIsSaid(t *testing.T) {
	f := newBuildFixture(t)
	id := f.folderLibrary("notes", map[string]string{"a/one.txt": "kestrel over the moor\n", "b/two.txt": "heron by the water\n"})
	f.setPreview(true)
	f.cutWrite(id, true)

	f.restarted()
	f.setPreview(true)
	f.startsAgain()
	st := f.extStatus(id)
	if st["stopped"] != stoppedNote || st["running"] != nil || st["writing"] != false || st["format"] != "studio" {
		t.Fatalf("row after the restart: %v", st)
	}
	if log := f.s.builds.ix().Log.Tail(50); !strings.Contains(log, "library notes: writing it in GUFI's format stopped partway; Write now finishes it") {
		t.Fatalf("log: %s", log)
	}
	if code, r := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		t.Fatalf("write now: %d %v", code, r)
	}
	st = f.writeEnded(id)
	if st["extOnly"] != true || st["stopped"] != nil || st["error"] != nil {
		t.Fatalf("row after Write now: %v", st)
	}
	if rec := f.s.builds.extRecordOf(id); rec.Writer != nil {
		t.Fatalf("the mark stayed: %+v", rec.Writer)
	}
}

// A write the server's stop cut short keeps its mark. Where it had written
// the library in GUFI's format but not dropped the Studio's tables, the
// next start says so and finishes it; otherwise its row says to press
// Write now.
func TestExtdbWriteCutByAStopIsFinishedOrSaid(t *testing.T) {
	f := newBuildFixture(t)
	id := f.folderLibrary("notes", map[string]string{"a/one.txt": "kestrel over the moor\n", "b/two.txt": "heron by the water\n"})
	f.setPreview(true)
	f.cutWrite(id, false)
	converted := f.s.builds.extRecordOf(id).Format == "ext"

	f.restarted()
	f.setPreview(true)
	f.startsAgain()
	log := f.s.builds.ix().Log.Tail(50)
	if converted {
		if !strings.Contains(log, "library notes: writing it in GUFI's format stopped partway; finishing it now") {
			t.Fatalf("log: %s", log)
		}
	} else {
		if st := f.extStatus(id); st["stopped"] != stoppedNote {
			t.Fatalf("row after the restart: %v", st)
		}
		if code, r := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
			t.Fatalf("write now: %d %v", code, r)
		}
	}
	st := f.writeEnded(id)
	if st["extOnly"] != true || st["stopped"] != nil || st["error"] != nil {
		t.Fatalf("row at the end: %v (converted at the stop: %v)", st, converted)
	}
	if rec := f.s.builds.extRecordOf(id); rec.Writer != nil {
		t.Fatalf("the mark stayed: %+v", rec.Writer)
	}
}

// A mark this computer's process no longer runs, another server's, is a
// write stopped partway too.
func TestExtdbWriteOfAGoneProcessIsStopped(t *testing.T) {
	f := newBuildFixture(t)
	id := f.folderLibrary("notes", map[string]string{"a/one.txt": "kestrel over the moor\n"})
	f.setPreview(true)
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Skip(err)
	}
	host, _ := os.Hostname()
	f.mark(id, gone.Process.Pid, host)
	if st := f.extStatus(id); st["stopped"] != stoppedNote || st["running"] != nil {
		t.Fatalf("row: %v", st)
	}
}

// mark leaves id's record as a write by pid on host left it.
func (f *buildFixture) mark(id string, pid int, host string) string {
	f.t.Helper()
	b := f.s.builds
	rec := b.extRecordOf(id)
	rec.Writer = &extWriter{Pid: pid, Host: host, Since: "2026-12-24T05:00:00.000Z"}
	if err := b.saveExtRecord(id, rec); err != nil {
		f.t.Fatal(err)
	}
	return "process " + strconv.Itoa(pid) + " on " + host + " since 2026-12-24T05:00:00.000Z"
}

// A write marked by another computer may still be running there: the row
// says so and by whom, neither Write now nor a change starts a second
// write, and Write anyway does.
func TestExtdbWriteThatMayStillRunElsewhere(t *testing.T) {
	f := newBuildFixture(t)
	id := f.folderLibrary("notes", map[string]string{"a/one.txt": "kestrel over the moor\n"})
	f.setPreview(true)
	who := f.mark(id, 4242, "other-host.example")
	st := f.extStatus(id)
	if st["running"] != who || st["stopped"] != nil {
		t.Fatalf("row: %v", st)
	}
	code, r := f.call("POST", "/api/extdb/"+id+"/write", nil)
	if code != 409 || !strings.Contains(r["error"].(string), "Writing may still be running: "+who) {
		t.Fatalf("plain write now: %d %v", code, r)
	}
	// A change to its index waits too.
	b := f.s.builds
	b.extSchedule(id, 0)
	time.Sleep(100 * time.Millisecond)
	for i := 0; b.extWriting(id); i++ {
		if i > 600 {
			t.Fatal("the held write did not end")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if rec := b.extRecordOf(id); rec.Format == "ext" || rec.Writer == nil || rec.Writer.Pid != 4242 {
		t.Fatalf("a write ran: %+v", rec)
	}
	if log := b.ix().Log.Tail(50); !strings.Contains(log, "library notes: not written in GUFI's format: a write may still be running ("+who+")") {
		t.Fatalf("log: %s", log)
	}
	if code, r := f.call("POST", "/api/extdb/"+id+"/write", map[string]any{"anyway": true}); code != 200 {
		t.Fatalf("write anyway: %d %v", code, r)
	}
	st = f.writeEnded(id)
	if st["extOnly"] != true || st["running"] != nil || st["stopped"] != nil {
		t.Fatalf("row after Write anyway: %v", st)
	}
}

// A write that fails is said by its error, not as stopped partway.
func TestExtdbFailedWriteLeavesNoMark(t *testing.T) {
	f := newBuildFixture(t)
	id := f.folderLibrary("notes", map[string]string{"a/one.txt": "kestrel over the moor\n"})
	f.setPreview(true)
	f.a.Cfg.GufiBin = f.blindGufi()
	if code, r := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		t.Fatalf("write now: %d %v", code, r)
	}
	st := f.writeEnded(id)
	if st["error"] == nil || st["stopped"] != nil || st["running"] != nil {
		t.Fatalf("row: %v", st)
	}
	if rec := f.s.builds.extRecordOf(id); rec.Writer != nil {
		t.Fatalf("the mark stayed: %+v", rec.Writer)
	}
}

// The start's pass, coming while this process writes the library, does not
// take that write's mark for one stopped partway.
func TestExtdbStartLeavesARunningWriteAlone(t *testing.T) {
	f := newBuildFixture(t)
	id := f.folderLibrary("notes", map[string]string{"a/one.txt": "kestrel over the moor\n"})
	f.setPreview(true)
	var during map[string]any
	extWriteStep = func(step string) {
		if step == "exported" {
			f.startsAgain()
			during = f.extStatus(id)
		}
	}
	t.Cleanup(func() { extWriteStep = func(string) {} })
	if code, r := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		t.Fatalf("write now: %d %v", code, r)
	}
	f.writeEnded(id)
	if log := f.s.builds.ix().Log.Tail(50); strings.Contains(log, "stopped partway") || strings.Contains(log, "may still be running") {
		t.Fatalf("log: %s", log)
	}
	if during["writing"] != true || during["stopped"] != nil || during["running"] != nil {
		t.Fatalf("row during the write: %v", during)
	}
}
