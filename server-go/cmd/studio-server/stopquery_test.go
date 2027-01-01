//go:build linux

package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// marked is the processes whose arguments hold mark.
func marked(mark string) (out []string) {
	all, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, f := range all {
		b, _ := os.ReadFile(f)
		if a := strings.Split(string(b), "\x00"); strings.Contains(string(b), mark) {
			out = append(out, filepath.Base(f[:len(f)-len("/cmdline")])+" "+filepath.Base(a[0]))
		}
	}
	return out
}

// The real server stopped while a slow query across two libraries runs, as
// the desktop shell stops it (TERM to its group, then KILL to the group) and
// as a service does (TERM to the server alone): it ends at once, and so do
// the queries, with what they started. STOP_MEASURE=1 tries a KILL too, and
// only says how long each takes and what it leaves.
func TestAStopEndsTheQueriesUnderWay(t *testing.T) {
	bin := "/opt/gufi/bin"
	if _, err := os.Stat(filepath.Join(bin, "gufi_sqlite3")); err != nil {
		t.Skip("needs GUFI")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, way := range []string{"group", "alone", "kill"} {
		if way == "kill" && os.Getenv("STOP_MEASURE") == "" {
			continue
		}
		t.Run(way, func(t *testing.T) {
			dir := t.TempDir()
			for _, d := range []string{"kb/notes", "other/notes", "web", "home", "data"} {
				os.MkdirAll(filepath.Join(dir, d), 0o755)
			}
			os.WriteFile(filepath.Join(dir, "web", "index.html"), []byte("<html></html>"), 0o644)
			for _, d := range []string{"kb", "other"} {
				os.WriteFile(filepath.Join(dir, d, "notes", "a.txt"), []byte("a note\n"), 0o644)
			}
			port := freeTCPPort(t)
			var said bytes.Buffer
			cmd := exec.Command(self, "-test.run=^TestHelperStopReplyServer$")
			cmd.Env = []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "HOME=" + filepath.Join(dir, "home"), "STUDIO_TEST_STOP_REPLY=1",
				"KB_ROOT=" + filepath.Join(dir, "kb"), "INDEX_BASE=" + filepath.Join(dir, "data"), "GUFI_BIN=" + bin, "STUDIO_GUFI_BIN=" + bin,
				"STUDIO_NODE=off", "HOST=127.0.0.1", "PORT=" + strconv.Itoa(port), "STUDIO_WEB_DIST=" + filepath.Join(dir, "web"),
				"STUDIO_UPDATE_URL=http://127.0.0.1:1"}
			out, _ := os.Create(filepath.Join(dir, "log"))
			cmd.Stdout, cmd.Stderr = out, out
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			ended := make(chan struct{})
			go func() { cmd.Wait(); close(ended) }()
			mark := fmt.Sprintf("stop-mark-%s-%d", way, os.Getpid())
			defer func() {
				syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				<-ended
				for _, p := range marked(mark) {
					pid, _ := strconv.Atoi(strings.Fields(p)[0])
					syscall.Kill(pid, syscall.SIGKILL)
				}
			}()
			base := "http://127.0.0.1:" + strconv.Itoa(port)
			ask := func(path, body string) (int, string) {
				r, err := http.Post(base+path, "application/json", strings.NewReader(body))
				if err != nil {
					return 0, err.Error()
				}
				defer r.Body.Close()
				b, _ := io.ReadAll(r.Body)
				return r.StatusCode, string(b)
			}
			until := func(what string, ok func() bool) {
				t.Helper()
				for end := time.Now().Add(90 * time.Second); !ok(); time.Sleep(200 * time.Millisecond) {
					if time.Now().After(end) {
						b, _ := os.ReadFile(out.Name())
						t.Fatalf("no %s\n%s", what, b)
					}
				}
			}
			until("server", func() bool {
				r, err := http.Get(base + "/healthz")
				if err == nil {
					r.Body.Close()
				}
				return err == nil
			})
			if s, b := ask("/api/index/build", "{}"); s >= 300 {
				t.Fatalf("build %d %s", s, b)
			}
			if s, b := ask("/api/libraries/build", `{"sourceRoot":"`+filepath.Join(dir, "other")+`","label":"Other","depth":"names"}`); s >= 300 {
				t.Fatalf("library %d %s", s, b)
			}
			var last string
			defer func() {
				if t.Failed() {
					t.Log(last)
				}
			}()
			until("two libraries", func() bool {
				s, b := ask("/api/query", `{"library":"all","sql":"SELECT name FROM vrpentries"}`)
				last = b
				return s == 200 && strings.Count(b, `"a.txt"`) == 2 && strings.Contains(b, `"engine":"gufi_vt"`)
			})
			// One across both, and one of a single library.
			for _, lib := range []string{"all", "kb"} {
				go ask("/api/query", `{"library":"`+lib+`","sql":"SELECT '`+mark+`', count(*) FROM (WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 300000000) SELECT i FROM n)"}`)
			}
			until("queries", func() bool {
				n := 0
				for _, p := range marked(mark) {
					if strings.HasSuffix(p, " gufi_query") {
						n++
					}
				}
				return n >= 2
			})
			time.Sleep(time.Second)
			before := marked(mark)
			mine, _ := os.ReadFile(out.Name())

			t0 := time.Now()
			switch way {
			case "group":
				syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
			case "alone":
				syscall.Kill(cmd.Process.Pid, syscall.SIGTERM)
			case "kill":
				syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
			select {
			case <-ended:
			case <-time.After(40 * time.Second):
				t.Fatal("still running after 40 s")
			}
			took := time.Since(t0)
			if way == "group" {
				syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
			time.Sleep(200 * time.Millisecond)
			left := marked(mark)
			b, _ := os.ReadFile(out.Name())
			said.Write(b[len(mine):])
			t.Logf("%s: server ended after %v; before %v; left %v\n%s", way, took.Round(time.Millisecond), before, left, said.String())
			if os.Getenv("STOP_MEASURE") != "" {
				for len(marked(mark)) > 0 && time.Since(t0) < 3*time.Minute {
					time.Sleep(200 * time.Millisecond)
				}
				t.Logf("%s: nothing left after %v", way, time.Since(t0).Round(time.Millisecond))
				return
			}
			if took > 2*time.Second {
				t.Errorf("took %v: it waited for the queries", took)
			}
			if len(left) > 0 {
				t.Errorf("left running: %v", left)
			}
			for _, w := range []string{`"level":"WARN"`, `"level":"ERROR"`, "fell back"} {
				if strings.Contains(said.String(), w) {
					t.Errorf("the log has %s", w)
				}
			}
		})
	}
}
