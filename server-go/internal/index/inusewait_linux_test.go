package index

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// doAs is do as u, signed in.
func (f *fixture) doAs(u *auth.User, method, url string, body any) (int, string) {
	f.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, url, rd)
	r = auth.WithUser(r.WithContext(foldergate.Open(r.Context())), u)
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// keyReads is a SharedReadCheck whose answers are said by key: no own key
// until key is set, and then fail's answer; it counts its calls.
type keyReads struct {
	mu     sync.Mutex
	keyed  map[string]bool
	calls  []string
	fail   error
	listen []func(string)
	// hold, where set, holds a read with the key until it is closed.
	hold chan struct{}
}

func (k *keyReads) check(_ context.Context, owner, _, _, _ string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.calls = append(k.calls, owner)
	if !k.keyed[owner] {
		return &app.NoOwnKey{Err: apierr.New(409, "Notes is read as you, with your own ACTIVATE sign-in.")}
	}
	if h := k.hold; h != nil {
		k.mu.Unlock()
		<-h
		k.mu.Lock()
	}
	return k.fail
}

func (k *keyReads) onKey(fn func(string)) {
	k.mu.Lock()
	k.listen = append(k.listen, fn)
	k.mu.Unlock()
}

// set is the owner's own key set in memory, as a request after a restart
// brings it back from their browser.
func (k *keyReads) set(owner string) {
	k.mu.Lock()
	if k.keyed == nil {
		k.keyed = map[string]bool{}
	}
	k.keyed[owner] = true
	fns := append([]func(string){}, k.listen...)
	k.mu.Unlock()
	for _, fn := range fns {
		fn(owner)
	}
}

func (k *keyReads) count() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.calls)
}

// The read as the administrator once the tree is in use, at the start
// after the restart that put it in use, finds their own key not back yet
// (it comes back from their browser with their first request): it waits
// for it, the card says so and nothing else, and it runs once the key is
// set, once. Check again reads as the administrator asking, now.
func TestTheReadOnceInUseWaitsForTheAdministratorsKey(t *testing.T) {
	f := newSignedIn(t)
	sys := shutGufi(t)
	passed(filepath.Dir(f.kb))
	os.Chmod(f.kb, 0o755)
	f.ix.P.GufiBin = sys
	f.build()
	f.switchAccess(true, "")
	a := f.ix.savedAccess()
	a.ByID, a.By = "ada-id", "ada"
	if err := f.ix.saveAccess(a); err != nil {
		t.Fatal(err)
	}
	k := &keyReads{fail: errors.New("Your account cannot read the top of Notes's index with GUFI.")}
	g := f.again()
	g.ix.P.GufiBin = sys
	g.a.Providers.SharedReadCheck = k.check
	g.a.Providers.OnOwnKey = k.onKey
	g.ix.beginLooking()
	// The start's context ends with it, as syncing's does, long before the
	// key comes back.
	start, ended := context.WithCancel(context.Background())
	g.ix.openAtStart(start)
	ended()
	if k.count() != 1 {
		t.Fatalf("read %d times at the start", k.count())
	}
	v := g.accessView()
	if v.State != "on" || v.InUseWaits != "ada" || v.InUseCheck != "" {
		t.Fatalf("while it waits: %s %q %q", v.State, v.InUseWaits, v.InUseCheck)
	}
	if strings.Contains(g.logged(), "Read as ada") {
		t.Error("the wait was logged as the read's answer")
	}

	// Another person's key is not the one it waits for.
	k.set("bob-id")
	time.Sleep(50 * time.Millisecond)
	if k.count() != 1 {
		t.Fatalf("read for another person's key: %d", k.count())
	}
	// Ada looking, with no key in her request: the card tells her it is
	// she it waits for; bob is not told so.
	asView := func(u *auth.User, cookie string) accessView {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/index/access", nil)
		if cookie != "" {
			r.Header.Set("Cookie", cookie)
		}
		r = auth.WithUser(r.WithContext(foldergate.Open(r.Context())), u)
		w := httptest.NewRecorder()
		g.mux.ServeHTTP(w, r)
		var v accessView
		json.Unmarshal(w.Body.Bytes(), &v)
		return v
	}
	if v := asView(&auth.User{ID: "ada-id", Username: "ada"}, ""); v.InUseWaits != "ada" || !v.InUseWaitsYou || v.InUseReading != "" {
		t.Fatalf("ada, no key: %+v", v)
	}
	if v := asView(&auth.User{ID: "bob-id", Username: "bob"}, ""); v.InUseWaits != "ada" || v.InUseWaitsYou {
		t.Fatalf("bob: %+v", v)
	}
	// Ada's next look at the card brings her key back from her browser:
	// the read runs, and the card says so while it does.
	hold := make(chan struct{})
	k.mu.Lock()
	k.hold = hold
	k.mu.Unlock()
	g.a.Providers.PersonalCred = func(owner, cookie string) (string, string, bool) {
		if cookie == "ade_mk=sealed" {
			k.set(owner)
		}
		return "", "", false
	}
	if v := asView(&auth.User{ID: "ada-id", Username: "ada"}, "ade_mk=sealed"); v.InUseWaits != "" || v.InUseWaitsYou || v.InUseReading != "ada" {
		t.Fatalf("while it reads: %+v", v)
	}
	k.mu.Lock()
	k.hold = nil
	k.mu.Unlock()
	close(hold)
	end := time.Now().Add(10 * time.Second)
	for time.Now().Before(end) && g.accessView().InUseCheck == "" {
		time.Sleep(10 * time.Millisecond)
	}
	v = g.accessView()
	if v.InUseWaits != "" || v.InUseReading != "" || !strings.Contains(v.InUseCheck, "Read as ada once this index was in use: Your account cannot read the top") {
		t.Fatalf("once the key is back: %q %q", v.InUseWaits, v.InUseCheck)
	}
	k.set("ada-id")
	time.Sleep(50 * time.Millisecond)
	if k.count() != 2 {
		t.Fatalf("read %d times, want 2", k.count())
	}

	// Check again: as the administrator asking, now, and the card says
	// what it found; a read that passes leaves no line.
	k.mu.Lock()
	k.fail = nil
	k.keyed["eve-id"] = true
	k.mu.Unlock()
	code, raw := g.doAs(&auth.User{ID: "eve-id", Username: "eve"}, "POST", "/api/index/access", map[string]any{"readAgain": true})
	if code != 200 {
		t.Fatalf("read again: %d %s", code, raw)
	}
	var after accessView
	json.Unmarshal([]byte(raw), &after)
	if after.InUseCheck != "" || after.InUseWaits != "" || k.calls[len(k.calls)-1] != "eve-id" {
		t.Fatalf("read again: %q %q %v", after.InUseCheck, after.InUseWaits, k.calls)
	}
	if code, _, raw := g.do("POST", "/api/index/access", map[string]any{"readAgain": true}); code != 401 {
		t.Errorf("read again with no one signed in: %d %s", code, raw)
	}
}

// A read once the tree is in use that gets no answer in its time, as where
// the person's login on the cluster hangs, says so on the card, which then
// has its warning and Check again, and stops saying it reads; so does Check
// again. One ended by the Studio stopping says nothing.
func TestTheReadOnceInUseSaysWhenItGetsNoAnswer(t *testing.T) {
	f := newSignedIn(t)
	sys := shutGufi(t)
	passed(filepath.Dir(f.kb))
	os.Chmod(f.kb, 0o755)
	f.ix.P.GufiBin = sys
	f.build()
	f.switchAccess(true, "")
	g := f.again()
	g.ix.P.GufiBin = sys
	was := inUseReadTime
	inUseReadTime = 100 * time.Millisecond
	t.Cleanup(func() { inUseReadTime = was })
	// The cluster never answers: the read ends with its time.
	g.a.Providers.SharedReadCheck = func(ctx context.Context, _, _, _, _ string) error {
		<-ctx.Done()
		return ctx.Err()
	}
	g.ix.mu.Lock()
	g.ix.inUseDue = &dueRead{owner: "ada-id", name: "ada"}
	g.ix.mu.Unlock()
	g.ix.ownKeyBack("ada-id")
	if v := g.accessView(); v.InUseReading != "ada" {
		t.Fatalf("while it reads: %+v", v)
	}
	end := time.Now().Add(10 * time.Second)
	for time.Now().Before(end) && g.accessView().InUseReading != "" {
		time.Sleep(10 * time.Millisecond)
	}
	v := g.accessView()
	if v.InUseReading != "" || !strings.Contains(v.InUseCheck, "Read as ada once this index was in use:") || !strings.Contains(v.InUseCheck, "did not answer in two minutes") {
		t.Fatalf("after its time: reading %q, line %q", v.InUseReading, v.InUseCheck)
	}
	code, raw := g.doAs(&auth.User{ID: "eve-id", Username: "eve"}, "POST", "/api/index/access", map[string]any{"readAgain": true})
	var after accessView
	json.Unmarshal([]byte(raw), &after)
	if code != 200 || !strings.Contains(after.InUseCheck, "Read as eve once this index was in use:") || !strings.Contains(after.InUseCheck, "did not answer in two minutes") {
		t.Fatalf("read again: %d %q", code, after.InUseCheck)
	}
	// The Studio stops while it reads: nothing is said of it.
	stopping, stop := context.WithCancel(context.Background())
	stop()
	g.ix.readInUse(stopping, "ada-id", "ada", false)
	if v := g.accessView(); v.InUseCheck != after.InUseCheck {
		t.Fatalf("a read ended by the Studio stopping said %q", v.InUseCheck)
	}
}

// Check again is for a library that follows its folders' permissions.
func TestNothingToReadAgainWithTheSettingOff(t *testing.T) {
	f := newSignedIn(t)
	f.a.Providers.SharedReadCheck = func(context.Context, string, string, string, string) error { return nil }
	code, raw := f.doAs(&auth.User{ID: "ada-id", Username: "ada"}, "POST", "/api/index/access", map[string]any{"readAgain": true})
	if code != 409 || !strings.Contains(raw, "nothing to read again") {
		t.Fatalf("%d %s", code, raw)
	}
}

// While a change of the setting builds the index, the card is told what
// was chosen, on or off, and nothing once it is done.
func TestTheCardIsToldWhatIsBeingBuilt(t *testing.T) {
	f := newSignedIn(t)
	passed(filepath.Dir(f.kb))
	f.build()
	hold := filepath.Join(filepath.Dir(f.kb), "hold")
	building := func(g *fixture, on bool, want string) {
		t.Helper()
		write(t, hold, "")
		g.ix.holdFile = hold
		body := map[string]any{"on": on, "confirm": true}
		if on {
			body["place"] = g.place()
		}
		code, m, raw := g.do("POST", "/api/index/access", body)
		if code != 200 || m["job"] == nil {
			t.Fatalf("%v: %d %s", on, code, raw)
		}
		if v := g.accessView(); v.Changing != want {
			t.Errorf("while it builds: %q, want %q", v.Changing, want)
		}
		os.Remove(hold)
		g.ix.holdFile = ""
		id := int(m["job"].(map[string]any)["id"].(float64))
		if j := g.finished(id); j.State != "done" {
			t.Fatal(fmt.Sprint(j.Error))
		}
		if v := g.accessView(); v.Changing != "" {
			t.Errorf("once built: %q", v.Changing)
		}
	}
	building(f, true, "on")
	building(f.again(), false, "off")
}

// A folder for the index on a disk that goes with the container or the
// machine is warned of in the check, as INDEX_BASE there is: once that
// disk goes, the index goes, and only administrators open the library
// until it is turned on again or off. It is not refused.
func TestTheCheckWarnsOfAnIndexFolderThatGoesWithTheContainer(t *testing.T) {
	f := newSignedIn(t)
	passed(filepath.Dir(f.kb))
	f.build()
	was := mountOf
	t.Cleanup(func() { mountOf = was })
	kind := "overlay"
	mountOf = func(dir string) (posixaccess.Mount, bool) {
		if strings.HasPrefix(dir, f.place()) || dir == filepath.Dir(f.place()) {
			return posixaccess.Mount{Kind: kind, Source: "overlay", Point: "/"}, true
		}
		return posixaccess.Mount{Kind: "ext4", Source: "/dev/sda1", Point: "/"}, true
	}
	for _, c := range []struct{ kind, want string }{{"overlay", "goes with the container or the machine"}, {"ext4", ""}} {
		kind = c.kind
		code, body, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": f.place()})
		check, _ := body["check"].(map[string]any)
		goes, _ := check["goes"].(string)
		if code != 200 || (c.want == "") != (goes == "") || !strings.Contains(goes, c.want) {
			t.Errorf("%s: %d %s", c.kind, code, raw)
		}
	}
}
