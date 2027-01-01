package server

import (
	"context"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// The Studio's own label maps take 8 s to read (a large library: they are
// read again after a change). A person's search, whose limit is 3 s, still
// answers within it: the look at whether the library has labels at all is
// part of the walk the search waits for at most its limit, with tags= or
// without.
func TestASearchDoesNotWaitForTheStudiosOwnMaps(t *testing.T) {
	t.Setenv("STUDIO_SEARCH_DEADLINE_MS", "3000")
	b := labelledBed(t, "")
	if _, out, _ := b.search("nob", openWord, nil); len(out.Hits) == 0 {
		t.Fatalf("warm: %+v", out)
	}
	kb.Default.Tags.ZTReadHook(func() { time.Sleep(8 * time.Second) })
	t.Cleanup(func() { kb.Default.Tags.ZTReadHook(nil) })
	b.a.Providers.SignInKey = func(o string) string {
		if o == "boss" {
			return "boss-key"
		}
		return "nob-key"
	}
	for _, c := range []struct {
		who string
		q   url.Values
	}{{"nobx", nil}, {"noby", url.Values{"tags": {"red"}}}, {"boss", nil}} {
		kb.Default.Tags.Invalidate(t.Context())
		t0 := time.Now()
		_, out, body := b.search(c.who, openWord, c.q)
		if d := time.Since(t0); d > 3500*time.Millisecond {
			t.Errorf("%s, %v: answered after %s, past the limit of 3 s: %.300s", c.who, c.q, d.Round(100*time.Millisecond), body)
		} else {
			t.Logf("%s, %v: answered after %s, %d hits, omitted %+v", c.who, c.q, d.Round(100*time.Millisecond), len(out.Hits), out.Omitted)
		}
	}
}

// Three accounts whose label walk never ends keep asking for their labels.
// Each walk runs out of time and that person has no other for a while, so
// the three places for label walks are free again and everyone else's
// search by label answers most of the time; the three are told why they
// have no labels.
func TestWalksThatNeverEndLeaveOthersTheirLabels(t *testing.T) {
	t.Setenv("STUDIO_SEARCH_DEADLINE_MS", "5000")
	savedLimit, savedRest := search.LabelWalkLimit, search.LabelWalkRest
	search.LabelWalkLimit, search.LabelWalkRest = 3*time.Second, 2*time.Minute
	t.Cleanup(func() { search.LabelWalkLimit, search.LabelWalkRest = savedLimit, savedRest })
	b := labelledBed(t, "#!/bin/bash\ncase \"$*\" in *'hex(path())'*) exec sleep 1000 ;; esac\nexec /bin/bash \"$@\"\n")
	os.WriteFile(filepath.Join(filepath.Dir(b.kbRoot), "spawn"), []byte(`#!/bin/sh
case "$PW_API_KEY" in
nob-key*) exec sudo -n setpriv --reuid=nobody --regid=nogroup --clear-groups env -i HOME="$PERSON_HOME" PATH=/usr/bin:/bin LANG=C.UTF-8 /usr/bin/bash -c '[ -f ~/.bashrc ] && . ~/.bashrc; eval "$0"' "$2" ;;
boss-key) exec bash -c "$2" ;;
*) exit 255 ;;
esac
`), 0o755)
	b.a.Providers.SignInKey = func(o string) string {
		if strings.HasPrefix(o, "boss") {
			return "boss-key"
		}
		return "nob-key-" + o
	}
	ctx, stop := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for _, who := range []string{"nob1", "nob2", "nob3"} {
		wg.Go(func() {
			for ctx.Err() == nil {
				c, cancel := context.WithTimeout(ctx, time.Second)
				r := auth.WithUser(httptest.NewRequest("GET", "/api/tags", nil).WithContext(c), &auth.User{ID: who, Username: who})
				b.s.ServeHTTP(httptest.NewRecorder(), r)
				cancel()
				time.Sleep(100 * time.Millisecond)
			}
		})
	}
	time.Sleep(time.Second)
	t1 := time.Now()
	good, bad := 0, 0
	for i := 0; time.Since(t1) < 30*time.Second; i++ {
		who := "boss" + strconv.Itoa(i)
		_, out, _ := b.search(who, openWord, url.Values{"tags": {"red"}})
		if len(out.Hits) > 0 {
			good++
		} else {
			bad++
		}
		time.Sleep(300 * time.Millisecond)
	}
	stop()
	wg.Wait()
	t.Logf("searches by label of others over 30 s: %d answered, %d without the shared library", good, bad)
	if good < 3*(good+bad)/4 {
		t.Errorf("others had their labels in %d of %d searches", good, good+bad)
	}
	_, out, body := b.search("nob1", openWord, url.Values{"tags": {"red"}})
	said := false
	for _, o := range out.Omitted {
		said = said || strings.Contains(o.Reason, "took longer than 3 s to read as you, so they are not read again for 2 minutes")
	}
	if !said {
		t.Errorf("one whose walk ran out of time is not told why: %.400s", body)
	}
}

// A label walk that fails is said in a note on any search, with the
// library's name in it, not only on a search narrowed to a label.
func TestAFailedLabelWalkIsNotedOnEverySearch(t *testing.T) {
	b := labelledBed(t, "")
	stand := filepath.Join(filepath.Dir(b.kbRoot), "gufi-bin", "gufi_query")
	real, _ := os.ReadFile(stand)
	os.WriteFile(stand, []byte("#!/bin/sh\ncase \"$*\" in *'hex(path())'*) echo no; exit 1 ;; esac\n"+strings.TrimPrefix(string(real), "#!/bin/sh\n")), 0o755)
	for _, q := range []url.Values{nil, {"tags": {"red"}}} {
		_, out, body := b.search("nob", openWord, q)
		said := false
		for _, o := range out.Omitted {
			said = said || o.ID == "kb" && strings.Contains(o.Reason, "Shared library could not be read as you just now")
		}
		if !said {
			t.Errorf("%v: %.400s", q, body)
		}
	}
}
