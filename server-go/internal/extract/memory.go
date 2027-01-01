package extract

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
)

// ReasonMemory is why a file the pass left out for the Studio's memory
// limit was not read.
const ReasonMemory = "reading it needs more memory than the Studio's memory limit (STUDIO_MEMORY_LIMIT) leaves"

// lightNeed is what a file read in pieces holds: not worth waiting for.
const lightNeed = 16 << 20

// need is about what reading the file at abs may hold: a document holds
// its pages' text and layout at once, up to 80 times the file's size for a
// long PDF; a text file is read in pieces.
func (x *Extractor) need(abs string) uint64 {
	st, err := os.Stat(abs)
	if err != nil {
		return lightNeed
	}
	switch x.KindOf(filepath.Base(abs)) {
	case KindDownmark, KindNative, KindImage, KindExternal:
		return min(max(uint64(st.Size())*80, 64<<20), memlimit.PerExtractJob*3/2)
	}
	return lightNeed
}

// current reports whether the file rel, at abs, has its text in the cache
// as it is now: read under a higher limit since it was left out, it keeps
// that text.
func (x *Extractor) current(abs, rel, cacheRoot string) bool {
	_, cur := x.stated(abs, rel, cacheRoot)
	return cur
}

// LeftOut are the files a pass leaves unread for the memory limit, each as
// it was (its size and time) when reading it took the pass over the limit.
// A file changed since is read again, and so is every file once the limit
// is raised above the one it was left out under.
type LeftOut map[string]string

func leftOutStamp(abs string) string {
	st, err := os.Stat(abs)
	if err != nil {
		return ""
	}
	return strconv.FormatInt(st.Size(), 10) + "\t" + strconv.FormatInt(st.ModTime().UnixNano(), 10)
}

// Has reports whether the file rel, at abs, is left out as it is now.
func (l LeftOut) Has(rel, abs string) bool {
	s, ok := l[rel]
	return ok && s == leftOutStamp(abs)
}

// ReadLeftOut reads the list at f, keeping the files left out under a
// limit of at least limit bytes: a missing file is an empty list.
func ReadLeftOut(f string, limit uint64) (LeftOut, error) {
	all, err := readLeftOut(f)
	if err != nil {
		return nil, err
	}
	l := LeftOut{}
	for rel, e := range all {
		if e.limit >= limit {
			l[rel] = e.stamp
		}
	}
	return l, nil
}

type leftOutEntry struct {
	stamp string
	limit uint64
}

// readLeftOut reads "rel, size, time, limit" lines, tab separated.
func readLeftOut(f string) (map[string]leftOutEntry, error) {
	l := map[string]leftOutEntry{}
	file, err := os.Open(f)
	if os.IsNotExist(err) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	sc := bufio.NewScanner(file)
	for sc.Scan() {
		parts := strings.Split(sc.Text(), "\t")
		if len(parts) != 4 || parts[0] == "" {
			continue
		}
		n, _ := strconv.ParseUint(parts[3], 10, 64)
		l[parts[0]] = leftOutEntry{parts[1] + "\t" + parts[2], n}
	}
	return l, sc.Err()
}

// AddLeftOut adds the files rels, under root as they are now, to the list
// at f, as left out under a limit of limit bytes.
func AddLeftOut(f, root string, rels []string, limit uint64) error {
	l, err := readLeftOut(f)
	if err != nil {
		return err
	}
	for _, rel := range rels {
		if s := leftOutStamp(filepath.Join(root, filepath.FromSlash(rel))); s != "" {
			l[rel] = leftOutEntry{s, limit}
		}
	}
	keys := make([]string, 0, len(l))
	for k := range l {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s\t%s\t%d\n", k, l[k].stamp, l[k].limit)
	}
	tmp := f + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f)
}

// CleanStages removes the staged copies (local) a pass stopped for the
// memory limit, or killed otherwise, left in the temporary folder: those
// six hours old, far longer than any document takes to read, so a pass
// running beside this one keeps its own.
func CleanStages() {
	dirs, _ := filepath.Glob(filepath.Join(os.TempDir(), "studio-stage-*"))
	for _, d := range dirs {
		if st, err := os.Stat(d); err == nil && st.IsDir() && time.Since(st.ModTime()) > 6*time.Hour {
			os.RemoveAll(d)
		}
	}
}

// inFlight keeps the files being read in a file of their own, one a line,
// so a server that stops the pass for the memory limit knows which.
type inFlight struct {
	file string
	mu   sync.Mutex
	now  map[string]bool
}

func (f *inFlight) set(rel string, on bool) {
	if f == nil || f.file == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.now == nil {
		f.now = map[string]bool{}
	}
	if on {
		f.now[rel] = true
	} else {
		delete(f.now, rel)
	}
	rels := make([]string, 0, len(f.now))
	for r := range f.now {
		rels = append(rels, r)
	}
	sort.Strings(rels)
	tmp := f.file + ".tmp"
	if os.WriteFile(tmp, []byte(strings.Join(rels, "\n")), 0o600) == nil {
		os.Rename(tmp, f.file)
	}
}

// ReadInFlight is the files a pass was reading when it stopped.
func ReadInFlight(f string) []string {
	b, err := os.ReadFile(f)
	if err != nil {
		return nil
	}
	var rels []string
	for _, r := range strings.Split(string(b), "\n") {
		if r = strings.TrimSpace(r); r != "" {
			rels = append(rels, r)
		}
	}
	return rels
}
