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

	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
)

// ReasonMemory is why a file the pass left out for the Studio's memory
// limit was not read.
const ReasonMemory = "reading it needs more memory than the Studio's memory limit (STUDIO_MEMORY_LIMIT) leaves"

// need is about what reading the file at abs may hold: a document holds
// its pages' text and layout at once, up to 80 times the file's size for a
// long PDF; a text file is read in pieces.
func (x *Extractor) need(abs string) uint64 {
	st, err := os.Stat(abs)
	if err != nil {
		return 16 << 20
	}
	switch x.KindOf(filepath.Base(abs)) {
	case KindDownmark, KindNative, KindImage, KindExternal:
		return min(max(uint64(st.Size())*80, 64<<20), memlimit.PerExtractJob*3/2)
	}
	return 16 << 20
}

// LeftOut are the files a pass leaves unread for the memory limit, each as
// it was (its size and time) when reading it took the pass over the limit.
// A file changed since is read again.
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

// ReadLeftOut reads the list at f: a missing file is an empty list.
func ReadLeftOut(f string) (LeftOut, error) {
	l := LeftOut{}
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
		rel, stamp, ok := strings.Cut(sc.Text(), "\t")
		if ok && rel != "" {
			l[rel] = stamp
		}
	}
	return l, sc.Err()
}

// AddLeftOut adds the files rels, under root as they are now, to the list
// at f.
func AddLeftOut(f, root string, rels []string) error {
	l, err := ReadLeftOut(f)
	if err != nil {
		return err
	}
	for _, rel := range rels {
		if s := leftOutStamp(filepath.Join(root, filepath.FromSlash(rel))); s != "" {
			l[rel] = s
		}
	}
	keys := make([]string, 0, len(l))
	for k := range l {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s\t%s\n", k, l[k])
	}
	tmp := f + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f)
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
