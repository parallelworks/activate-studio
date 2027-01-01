package index

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
)

// turnOnFixture is a Studio people sign in to, built, ready to turn it on.
func turnOnFixture(t *testing.T) *fixture {
	f := newSignedIn(t)
	passed(filepath.Dir(f.kb))
	os.MkdirAll(filepath.Join(f.kb, "alpha"), 0o755)
	passed(filepath.Dir(f.ix.P.GufiIndex))
	f.build()
	return f
}

// Two confirmed turn-ons sent together: one starts a job, the other is
// refused outright, before it writes anything. Were both to run, the
// second, failing partway, would remove the tree the first saved while
// the choice still named it, and the next start would not be known.
func TestTwoTurnOnsAtOnceOneIsRefused(t *testing.T) {
	for round := range 3 {
		f := turnOnFixture(t)
		var mu sync.Mutex
		builts := 0
		f.ix.accessStep = func(s string) error {
			if s != "built" {
				return nil
			}
			mu.Lock()
			defer mu.Unlock()
			builts++
			if builts == 2 {
				return errors.New("the second stopped halfway")
			}
			return nil
		}
		type res struct {
			code int
			body map[string]any
			raw  string
		}
		out := make([]res, 2)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range out {
			wg.Go(func() {
				<-start
				c, b, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": f.place(), "confirm": true})
				out[i] = res{c, b, raw}
			})
		}
		close(start)
		wg.Wait()
		jobs, refused := 0, 0
		for _, r := range out {
			if job, _ := r.body["job"].(map[string]any); r.code == 200 && job != nil {
				jobs++
				if j := f.finished(int(job["id"].(float64))); j.State != "done" {
					t.Errorf("round %d: the job that started: %s", round, j.State)
				}
				continue
			}
			if r.code == 409 && strings.Contains(r.raw, changingNow) {
				refused++
				continue
			}
			t.Errorf("round %d: %d %.300s", round, r.code, r.raw)
		}
		if jobs != 1 || refused != 1 {
			t.Fatalf("round %d: %d jobs, %d refused", round, jobs, refused)
		}
		if builts != 1 {
			t.Errorf("round %d: built %d times", round, builts)
		}
		a := f.ix.savedAccess()
		if !a.On || !exists(filepath.Join(a.Tree, "db.db")) {
			t.Fatalf("round %d: the choice saved is not whole: %+v", round, a)
		}
		f.ix.accessStep = nil
		g := f.started()
		if g.a.FolderState() != app.FoldersOn {
			t.Fatalf("round %d: not on at the next start: %v %s", round, g.a.FolderState(), g.ix.unknown)
		}
	}
}

// While a turn-on's job runs, another turn-on, a turn-off and removing
// another folder's setting are each refused, and nothing they would write
// is written; once it ends the setting is as the first left it.
func TestAChangeOfTheSettingWhileOneRunsIsRefused(t *testing.T) {
	f := turnOnFixture(t)
	at, hold := make(chan struct{}), make(chan struct{})
	f.ix.accessStep = func(s string) error {
		if s == "built" {
			close(at)
			<-hold
		}
		return nil
	}
	code, body, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": f.place(), "confirm": true})
	job, _ := body["job"].(map[string]any)
	if code != 200 || job == nil {
		t.Fatalf("%d %s", code, raw)
	}
	<-at
	record, _, _ := readRecordFile(t, f)
	for name, b := range map[string]map[string]any{
		"on again":     {"on": true, "place": filepath.Join(filepath.Dir(f.kb), "elsewhere"), "confirm": true},
		"off":          {"on": false, "confirm": true},
		"remove other": {"removeOther": true},
	} {
		if c, _, raw := f.do("POST", "/api/index/access", b); c != 409 {
			t.Errorf("%s: %d %s", name, c, raw)
		}
	}
	if now, _, _ := readRecordFile(t, f); now != record {
		t.Errorf("the record was written meanwhile:\n%s\n%s", record, now)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(f.kb), "elsewhere")); err == nil {
		t.Error("the second place was made")
	}
	close(hold)
	if j := f.finished(int(job["id"].(float64))); j.State != "done" {
		t.Fatalf("the first: %s", j.State)
	}
	f.ix.accessStep = nil
	if g := f.started(); g.a.FolderState() != app.FoldersOn {
		t.Fatalf("not on at the next start: %v %s", g.a.FolderState(), g.ix.unknown)
	}
}

// readRecordFile is the second record's files under the config folder,
// joined, to tell whether anything wrote them.
func readRecordFile(t *testing.T, f *fixture) (string, int, error) {
	t.Helper()
	var all []string
	err := filepath.WalkDir(f.ix.records(), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, _ := os.ReadFile(p)
		all = append(all, p+"\n"+string(b))
		return nil
	})
	return strings.Join(all, "\n"), len(all), err
}
