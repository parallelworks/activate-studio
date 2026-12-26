package search

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// personScript runs gufi_query for a reading of the shared library as the
// person, on its system, with the values of its SQL (gufi.HideValues) in
// a file only the person's account can read: the words and paths they
// read by are in no command's arguments there, which every account can
// read. The session's loop writes the file in its own folder and removes
// it (STUDIO_HF1, remote.Pool.RunHidden); gufi_query runs in the
// background so a stop reaches it. $1 is gufi_query, the rest its
// arguments, in which gufi.HiddenPlace stands for the file.
const personScript = `f=$STUDIO_HF1
[ -n "$f" ] && [ -f "$f" ] || { echo "the search's values did not reach it" >&2; exit 70; }
unset STUDIO_HF1
c=
trap '[ -z "$c" ] || kill "$c" 2>/dev/null; exit 143' TERM HUP INT
q=${f//\'/\'\'}
g=$1; shift
a=(); for x in "$@"; do a+=("${x//@STUDIO_Q@/$q}"); done
if [ "$(uname -s 2>/dev/null)" = Darwin ]; then case "$g" in /*/*/*) export DYLD_FALLBACK_LIBRARY_PATH="${g%/*/*}/lib:/usr/local/lib:/usr/lib" ;; esac; fi
"$g" "${a[@]}" & c=$!
wait "$c"; rc=$?
exit $rc`

// hiddenValuesDB is a SQLite file's bytes with vals as table p (k, v),
// k from 1, for gufi.HiddenLookup.
func hiddenValuesDB(vals []gufi.HiddenValue) ([]byte, error) {
	dir, err := os.MkdirTemp("", "studio-q-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	f := filepath.Join(dir, "q.db")
	db, err := sql.Open("sqlite", f)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA journal_mode=OFF; CREATE TABLE p (k INTEGER PRIMARY KEY, v)"); err != nil {
		return nil, err
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	for i, v := range vals {
		var x any = v.Text
		if v.IsBlob {
			x = v.Blob
		}
		if _, err := tx.Exec("INSERT INTO p VALUES (?, ?)", i+1, x); err != nil {
			tx.Rollback()
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	db.Close()
	return os.ReadFile(f)
}

// personThreads is the threads a person's walk runs with on a host of
// host threads, where busy other walks run or wait: half the host's,
// shared among them all, never under 2 nor over half (1 on a host of one
// or two). STUDIO_PERSON_GUFI_THREADS fixes it, never past the host's.
func (e *Engine) personThreads(host, busy int) int {
	if v, err := strconv.Atoi(e.env("STUDIO_PERSON_GUFI_THREADS")); err == nil && v > 0 {
		return max(1, min(v, host))
	}
	half := max(1, host/2)
	return max(min(2, half), min(half/(busy+1), half))
}

// maxArg is the longest argument Linux passes to a command (its
// MAX_ARG_STRLEN, 128 KiB with the closing NUL).
const maxArg = 128*1024 - 1

// oneFolder is whether args read one folder alone (--max-level 0 with no
// list of folders): opening a folder's details or a file's text.
func oneFolder(args []string) bool {
	one := false
	for i, a := range args {
		switch {
		case a == "--path-list":
			return false
		case a == "--max-level" && i+1 < len(args) && args[i+1] == "0":
			one = true
		}
	}
	return one
}

// personGufi runs gufi_query with args over roots on t's system as the
// person t is for, its SQL's values hidden (personScript). A walk takes
// one of the places people's walks share there (personPlaces), with its
// share of the host's threads (personThreads); a reading of one folder
// takes no place, so it never waits behind walks, the person's own
// included.
func (e *Engine) personGufi(ctx context.Context, t *libraries.Target, args, roots []string) (remote.Result, error) {
	ctx = remote.AsPersonReading(ctx)
	one := oneFolder(args)
	if !one {
		args = withThreads(args, e.personThreads(e.Pool.Threads(ctx, t.Site, t.Key), e.places().busy(t.Site, t.Owner)))
	}
	hidden, vals := gufi.HideValues(args)
	for _, a := range hidden {
		if len(a) > maxArg {
			return remote.Result{}, apierr.New(400, "This search is too long to run as you on %s: narrow it, with fewer words or a folder.", remote.SiteName(t.Site))
		}
	}
	db, err := hiddenValuesDB(vals)
	if err != nil {
		return remote.Result{}, apierr.New(500, "the search could not be prepared: %v", err)
	}
	tool := libraries.GufiTool(t.GufiBin, "")
	argv := append(append([]string{"bash", "-c", personScript, "_", tool}, hidden...), roots...)
	shown := append(append([]string{tool}, hidden...), roots...)
	timeout := budget(ctx, 120*time.Second)
	if !one {
		// The walk for a person's labels holds a place of its own kind
		// beside their search's, so neither waits for the other's.
		who := t.Owner
		if labelWalk(ctx) {
			who += labelKind
		}
		release, err := e.places().take(ctx, t.Site, who)
		if err != nil {
			return remote.Result{}, placeWaitErr{err}
		}
		defer release()
	}
	t0 := time.Now()
	// Not in the answer: the command names where the shared library is on
	// its system, and GUFI's messages name folders the person may not
	// open. The Studio's command log keeps it, its values hidden.
	note := gufitrace.Run{Start: t0, SiteName: remote.SiteName(t.Site), Hide: true}
	r, err := e.Pool.RunHidden(ctx, t.Site, t.Key, argv, []string{string(db)}, timeout)
	if err != nil {
		note.Error = err.Error()
		gufitrace.Note(ctx, shown, note)
		return remote.Result{}, err
	}
	c := r.Code
	note.Code = &c
	se := r.Stderr
	note.Stderr, note.Cut = &se, r.StderrCut
	gufitrace.Note(ctx, shown, note)
	if r.Code == 70 && strings.Contains(r.Stderr, "values did not reach it") {
		return remote.Result{}, apierr.New(502, "%s could not be read as you just now. Try again in a moment.", "The shared library")
	}
	return r, nil
}

// placeWaitErr is a walk that ended while it waited for a place, before
// it ran.
type placeWaitErr struct{ error }

func (e placeWaitErr) Unwrap() error { return e.error }

// personPlaces holds how many of people's gufi_query run at once on each
// system, over the whole Studio: STUDIO_PERSON_GUFI_AT_ONCE, else 6. The
// rest wait in turn, first come first served, and a person holds one place
// at a time, so no one holds them all. Walks for people's labels have
// labelPlaces of their own on each system and take none of those.
type personPlaces struct {
	mu      sync.Mutex
	cap     int
	running map[string]int // by system, and by system and labelKind
	holding map[string]int // by system and person
	queue   []*placeWait
}

type placeWait struct {
	site, who string
	ready     chan struct{}
	gone      bool
}

// places are the Engine's (the Studio's) places for people's walks.
func (e *Engine) places() *personPlaces {
	e.placesOnce.Do(func() {
		n := 6
		if v, err := strconv.Atoi(e.env("STUDIO_PERSON_GUFI_AT_ONCE")); err == nil && v > 0 {
			n = v
		}
		e.places0 = newPersonPlaces(n)
	})
	return e.places0
}

// labelPlaces is how many walks for people's labels run at once on a
// system.
const labelPlaces = 3

// placeKind is the key in running of the places who takes on site, and
// how many there are.
func (p *personPlaces) placeKind(site, who string) (string, int) {
	if strings.HasSuffix(who, labelKind) {
		return site + labelKind, labelPlaces
	}
	return site, p.cap
}

func newPersonPlaces(n int) *personPlaces {
	return &personPlaces{cap: n, running: map[string]int{}, holding: map[string]int{}}
}

// take waits for a place on site for who, or for ctx to end.
func (p *personPlaces) take(ctx context.Context, site, who string) (func(), error) {
	w := &placeWait{site: site, who: who, ready: make(chan struct{})}
	kind, _ := p.placeKind(site, who)
	p.mu.Lock()
	p.queue = append(p.queue, w)
	p.grant()
	p.mu.Unlock()
	select {
	case <-w.ready:
		var once sync.Once
		return func() {
			once.Do(func() {
				p.mu.Lock()
				p.running[kind]--
				p.holding[site+"\x00"+who]--
				p.grant()
				p.mu.Unlock()
			})
		}, nil
	case <-ctx.Done():
		p.mu.Lock()
		select {
		case <-w.ready:
			// Granted as it was given up on: give the place back.
			p.running[kind]--
			p.holding[site+"\x00"+who]--
		default:
			w.gone = true
		}
		p.grant()
		p.mu.Unlock()
		return nil, ctx.Err()
	}
}

// grant hands free places to the first waiters in turn whose person holds
// none there; p.mu is held.
func (p *personPlaces) grant() {
	keep := p.queue[:0]
	for _, w := range p.queue {
		if w.gone {
			continue
		}
		k := w.site + "\x00" + w.who
		kind, n := p.placeKind(w.site, w.who)
		if p.running[kind] < n && p.holding[k] == 0 {
			p.running[kind]++
			p.holding[k]++
			close(w.ready)
			continue
		}
		keep = append(keep, w)
	}
	p.queue = keep
}

// busy is how many people other than who run or wait for walks on site:
// one person asking many times takes no more of the host's threads from
// the others.
func (p *personPlaces) busy(site, who string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	others := map[string]bool{}
	for k, n := range p.holding {
		s, w, _ := strings.Cut(k, "\x00")
		if w = strings.TrimSuffix(w, labelKind); s == site && w != who && n > 0 {
			others[w] = true
		}
	}
	for _, x := range p.queue {
		if w := strings.TrimSuffix(x.who, labelKind); x.site == site && !x.gone && w != who {
			others[w] = true
		}
	}
	return len(others)
}

// inUse is how many hold places on site, for tests.
func (p *personPlaces) inUse(site string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.running[site]
}

// personRoot is whether root is the shared library read as a person.
func (e *Engine) personRoot(root string) bool {
	return strings.HasPrefix(root, libraries.RemotePrefix) && e.readsAsPersonRoot(root)
}

// personReasonKey carries, for a search on a request, how a failure of the
// shared library read as the person is said to them.
type personReasonKey struct{}

// WithPersonReason is ctx with say, which makes the sentence a person is
// given where their reading of the shared library failed: never what the
// system said, which may name where the library is or what was asked.
func WithPersonReason(ctx context.Context, say func(libraries.Library, error) string) context.Context {
	return context.WithValue(ctx, personReasonKey{}, say)
}

// notReadAsYou is the sentence for a failed reading as the person where
// the request gave none.
const notReadAsYou = "it could not be read as you"

// failureReason is why l is left out of a search after err: for the
// shared library read as the person (known from its root, as its system
// may not be reachable to look up), the request's sentence
// (WithPersonReason), else a sentence that says nothing of the system;
// for any other library, libraries.FailureReason.
func (e *Engine) failureReason(ctx context.Context, l libraries.Library, err error) string {
	if !e.readsAsPersonRoot(l.IndexRoot) {
		return libraries.FailureReason(l, err)
	}
	if say, ok := ctx.Value(personReasonKey{}).(func(libraries.Library, error) string); ok && say != nil {
		if s := say(l, err); s != "" {
			return s
		}
	}
	return notReadAsYou
}
