package search

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/staging"
)

// A library's files on another system (userLibraries.ts): its folders
// listed from its index there, a file previewed or fetched whole over the
// host's runner. Nothing here is read by a shell on either side: a path is
// an argument of a fixed script, joined to the folder after CleanRel.

// PreviewBytes is how much of a text file on another system is shown.
const PreviewBytes = 512 * 1024

// DownloadMax is the largest file fetched from another system for download.
const DownloadMax = 50 * 1024 * 1024

// stat's format option differs: GNU and busybox take -c, macOS and BSD -f.
// Defines `st <gnu format> <bsd format> <file>` in a bash script.
const statFn = `st() { if stat -c %s / >/dev/null 2>&1; then stat -c "$1" -- "$3"; else stat -f "$2" -- "$3"; fi; }; st`

func lastStderrLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}

// RemoteTree is remoteTree: one folder of a library on another system,
// from its index there, subfolders first, then files, each by name.
func (e *Engine) RemoteTree(ctx context.Context, root, rel string) ([]kb.Entry, error) {
	t, err := e.Target(root)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, apierr.New(404, "no such library")
	}
	sub, err := CleanRel(rel)
	if err != nil {
		return nil, err
	}
	target := t.IndexRoot
	if sub != "" {
		target = path.Join(t.IndexRoot, sub)
	}
	if t.AsPerson {
		ctx = remote.AsPersonReading(ctx)
	}
	q := libraries.GufiTool(t.GufiBin, "")
	// The folder's files and its subfolders: two gufi_query calls, side by
	// side, and nothing but gufi_query, so a host whose login runs only
	// gufi_query lists too.
	type res struct {
		r   remote.Result
		err error
	}
	// In a rolled-up index (gufi_rollup) a folder's database also holds
	// everything under it: its vrpentries has the files of its subfolders
	// too, and its children's vrsummary the folders below them, named by
	// their path from the folder ("AI/aix"). atroot marks the folder's own
	// files; folders are kept to direct children by name. A GUFI too old
	// to know atroot answers "no such column" (with exit 0), and the
	// listing is asked again without it, as before rollups were known.
	files, dirs := make(chan res, 1), make(chan res, 1)
	go func() {
		ask := func(sql string) (remote.Result, error) {
			return e.RemoteGufi(ctx, t.Site, t.Key, []string{q, "-d", "\x1e", "-n", "1", "--min-level", "0", "--max-level", "0", "-E", sql, target}, GufiOpts{Source: "library"})
		}
		r, err := ask("SELECT name, type, size, mtime, atroot FROM vrpentries;")
		if err == nil && r.Stdout == "" && strings.Contains(r.Stderr, "no such column") {
			r, err = ask("SELECT name, type, size, mtime FROM vrpentries;")
		}
		files <- res{r, err}
	}()
	go func() {
		r, err := e.RemoteGufi(ctx, t.Site, t.Key, []string{q, "-d", "\x1e", "-n", "1", "--min-level", "1", "--max-level", "1", "-S", "SELECT name, mtime FROM vrsummary;", target}, GufiOpts{Source: "library"})
		dirs <- res{r, err}
	}()
	fr, dr := <-files, <-dirs
	if fr.err != nil {
		return nil, fr.err
	}
	if dr.err != nil {
		return nil, dr.err
	}
	if t.AsPerson {
		// Read as the person: a listing that did not run to its end is
		// not shown as the folder, and one with no files only once they
		// may open the folder's own database, where its files are (a
		// folder whose subfolders list but whose own files cannot be
		// read is not shown as one with none).
		if err := e.asPersonRead(ctx, t, target, dr.r, false); err != nil {
			return nil, err
		}
		if err := e.asPersonRead(ctx, t, target, fr.r, fr.r.Stdout == ""); err != nil {
			return nil, err
		}
	}
	if err := treeNotThere(t, sub, target, fr.r, dr.r); err != nil {
		return nil, err
	}
	return treeEntries(sub, fr.r.Stdout, dr.r.Stdout), nil
}

// treeNotThere is why a folder of an index on another system listed
// nothing, where GUFI said why (with exit 0): the folder, or the index
// itself, is not there, or its account may not open it. A folder that is
// there and empty is none of those.
func treeNotThere(t *libraries.Target, sub, target string, files, dirs remote.Result) error {
	if t.AsPerson || files.Stdout != "" || dirs.Stdout != "" {
		return nil
	}
	said := files.Stderr + "\n" + dirs.Stderr
	host := remote.ShortName(t.Site)
	for _, p := range index.MissingPaths(said) {
		if p == strings.TrimRight(target, "/") {
			if sub == "" {
				return apierr.New(404, "its index is not there on %s (deleted or moved)", host)
			}
			return apierr.New(404, "%s is not in its index on %s", sub, host)
		}
	}
	if p := index.DeniedPaths(said); len(p) > 0 {
		// Named as the card does: its index, or a folder of it.
		root := strings.TrimSuffix(strings.TrimRight(target, "/"), "/"+sub)
		what := "its index"
		if rel, ok := strings.CutPrefix(strings.TrimRight(p[0], "/"), root+"/"); ok {
			what = rel + " in its index"
		}
		return apierr.New(403, "the account on %s may not open %s", host, what)
	}
	return nil
}

// LocalTree is one folder of a library whose index is on this host and
// whose files are not (a bucket library), from its index, as RemoteTree
// lists one on another system.
func (e *Engine) LocalTree(ctx context.Context, indexRoot, rel string) ([]kb.Entry, error) {
	sub, err := CleanRel(rel)
	if err != nil {
		return nil, err
	}
	target := indexRoot
	if sub != "" {
		target = filepath.Join(indexRoot, filepath.FromSlash(sub))
	}
	if st, err := os.Stat(filepath.Join(target, "db.db")); err != nil || st.IsDir() {
		return nil, apierr.New(404, "no such folder: %s", sub)
	}
	type res struct {
		out string
		err error
	}
	files, dirs := make(chan res, 1), make(chan res, 1)
	go func() {
		out, err := e.runLocal(ctx, []string{"-d", "\x1e", "-n", "1", "--min-level", "0", "--max-level", "0", "-E", "SELECT name, type, size, mtime FROM vrpentries;", target}, 60*time.Second)
		files <- res{out, err}
	}()
	go func() {
		out, err := e.runLocal(ctx, []string{"-d", "\x1e", "-n", "1", "--min-level", "1", "--max-level", "1", "-S", "SELECT name, mtime FROM vrsummary;", target}, 60*time.Second)
		dirs <- res{out, err}
	}()
	fr, dr := <-files, <-dirs
	if fr.err != nil {
		return nil, fr.err
	}
	if dr.err != nil {
		return nil, dr.err
	}
	return treeEntries(sub, fr.out, dr.out), nil
}

// treeEntries is a folder's listing from its two gufi_query answers: its
// subfolders (name, mtime) and its files (name, type, size, mtime[,
// atroot]), subfolders first, then files, each by name.
func treeEntries(sub, filesOut, dirsOut string) []kb.Entry {
	rows := func(s string) [][]string {
		var out [][]string
		for _, l := range strings.Split(s, "\n") {
			if l != "" {
				out = append(out, strings.Split(l, "\x1e"))
			}
		}
		return out
	}
	at := func(name string) string {
		if sub != "" {
			return sub + "/" + name
		}
		return name
	}
	num := func(x []string, i int) int64 {
		if i >= len(x) {
			return 0
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(x[i]), 64)
		if err != nil {
			return 0
		}
		return int64(f)
	}
	var ds, fs []kb.Entry
	seen := map[string]int{}
	for _, x := range rows(dirsOut) {
		// A rolled-up child's descendants come as "child/sub": each stands
		// for its first part, which is listed once.
		name, deeper := x[0], false
		if i := strings.IndexByte(name, '/'); i >= 0 {
			name, deeper = name[:i], true
		}
		if name == "" || staging.Name(name) {
			continue
		}
		if j, ok := seen[name]; ok {
			if !deeper {
				ds[j].Mtime = num(x, 1)
			}
			continue
		}
		var mtime int64
		if !deeper {
			mtime = num(x, 1)
		}
		seen[name] = len(ds)
		ds = append(ds, kb.Entry{Name: name, Path: at(name), Type: "dir", Mtime: mtime, Kind: kb.KindDir})
	}
	for _, x := range rows(filesOut) {
		if len(x) >= 5 && strings.TrimSpace(x[4]) == "0" {
			continue // a file of a subfolder, in a rolled-up folder's database
		}
		if x[0] != "" && !staging.Name(x[0]) && (len(x) < 2 || x[1] != "d") {
			fs = append(fs, kb.Entry{Name: x[0], Path: at(x[0]), Type: "file", Size: num(x, 2), Mtime: num(x, 3), Kind: kb.Classify(x[0], false)})
		}
	}
	byName := func(es []kb.Entry) {
		sort.SliceStable(es, func(i, j int) bool { return kb.LocaleCompare(es[i].Name, es[j].Name) < 0 })
	}
	byName(ds)
	byName(fs)
	return append(append([]kb.Entry{}, ds...), fs...)
}

// noFilesThere is why a file cannot be opened from a host whose login
// runs only gufi_query.
func noFilesThere(site string) string {
	return remote.SiteName(site) + " runs only gufi_query for this login, so its files cannot be opened from the Studio; open them on that host."
}

// RemoteFile is remoteFile: a file of a library on another system.
func (e *Engine) RemoteFile(ctx context.Context, root, rel string) (*kb.Obj, error) {
	t, err := e.Target(root)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, apierr.New(404, "no such library")
	}
	o, err := e.readRemoteFile(ctx, t.Site, t.Key, t.SourceRoot, rel, 120*time.Second, t.AsPerson)
	if err != nil {
		return o, err
	}
	return e.withIndexedText(ctx, t, root, rel, o), nil
}

// WithIndexedText is a file of a library read with no text of its own (a
// PDF, an Office file or an image) with the text the library's index at
// root holds for it, as the file view shows a local file's extracted
// text: for a file read through the host named for reading originals,
// whose index is elsewhere. Any other file is returned as it is.
func (e *Engine) WithIndexedText(ctx context.Context, root, rel string, o *kb.Obj) *kb.Obj {
	var t *libraries.Target
	if strings.HasPrefix(root, libraries.RemotePrefix) {
		t, _ = e.Target(root)
	}
	return e.withIndexedText(ctx, t, root, rel, o)
}

// withIndexedText is WithIndexedText; t, the library on another system,
// says why the text is missing or older than the file, and is nil for an
// index here.
func (e *Engine) withIndexedText(ctx context.Context, t *libraries.Target, root, rel string, o *kb.Obj) *kb.Obj {
	if src, _ := o.Get("source"); src != "none" {
		return o
	}
	sub, _ := CleanRel(rel)
	dir, name := path.Split(sub)
	if it := e.IndexedTextState(ctx, root, strings.TrimSuffix(dir, "/"), name); it.State == "text" {
		o = o.Set("truncated", kb.UTF16Len(it.Text) > PreviewBytes).Set("content", kb.SliceUTF16(it.Text, PreviewBytes)).Set("format", "text").Set("source", "extracted").Set("textFrom", "index")
		if t == nil {
			return o
		}
		if note := staleNote(t, root, o); note != nil {
			o = o.Set("index", note)
		}
		return o
	}
	if t == nil {
		return o
	}
	if note := indexNote(t, root, o); note != nil {
		o = o.Set("index", note)
	}
	return o
}

// IndexQueued says whether a build of the library at indexRoot is waiting
// to start (a space waits for its changes to settle). Set by the
// libraries track; nil says none is.
var IndexQueued func(indexRoot string) bool

// indexNote is why a file of a library on another system has no text in
// its index when that is the index and not the file: the library is
// indexing now, or the file changed after its last pass. nil when the
// file was indexed and has no text.
func indexNote(t *libraries.Target, root string, o *kb.Obj) *kb.Obj {
	if t.Def.State == "building" || t.Def.State == "updating" || (IndexQueued != nil && IndexQueued(root)) {
		return kb.O("state", "indexing")
	}
	built, err := time.Parse(time.RFC3339, t.BuiltAt)
	if err != nil {
		return nil
	}
	mtime, _ := o.Get("mtime")
	if m, ok := mtime.(int64); ok && m > built.Unix() {
		return kb.O("state", "newer", "indexedAt", t.BuiltAt)
	}
	return nil
}

// staleNote is why the indexed text shown for a file of a library on
// another system is not the file's: the file changed after the library's
// last pass, so its text is from before; the library may be indexing now.
// nil when the file is no newer than that pass, or its time is unknown.
func staleNote(t *libraries.Target, root string, o *kb.Obj) *kb.Obj {
	built, err := time.Parse(time.RFC3339, t.BuiltAt)
	if err != nil {
		return nil
	}
	mtime, _ := o.Get("mtime")
	if m, ok := mtime.(int64); !ok || m <= built.Unix() {
		return nil
	}
	if t.Def.State == "building" || t.Def.State == "updating" || (IndexQueued != nil && IndexQueued(root)) {
		return kb.O("state", "indexing")
	}
	return kb.O("state", "newer", "indexedAt", t.BuiltAt)
}

// noSourceRoot is why a library on another system opens no file: it was
// connected without the folder its index was built from. What the reader
// can do about it depends on who they are, so libapi adds that
// (folderUnknown) where it answers a person.
const noSourceRoot = "the library's folder on that host is not known, so its files cannot be opened here. Search still finds them, from its index."

// NoSourceRoot tells the error noSourceRoot.
func NoSourceRoot(err error) bool {
	var ae *apierr.Error
	return errors.As(err, &ae) && ae.Message == noSourceRoot
}

// ReadRemoteFile is readRemoteFile: one file under sourceRoot on a host,
// its size and time from the file itself, and its text when it is a text
// file, in one round trip.
func (e *Engine) ReadRemoteFile(ctx context.Context, site, key, sourceRoot, rel string, timeout time.Duration) (*kb.Obj, error) {
	return e.readRemoteFile(ctx, site, key, sourceRoot, rel, timeout, false)
}

// readRemoteFile is ReadRemoteFile; asPerson, for the shared library read
// as the person (Target of remote:<hash>:kb), refuses a file they may not
// read, which is otherwise shown with no content.
func (e *Engine) readRemoteFile(ctx context.Context, site, key, sourceRoot, rel string, timeout time.Duration, asPerson bool) (*kb.Obj, error) {
	if asPerson {
		ctx = remote.AsPersonReading(ctx)
	} else if e.Pool.IsDirect(site, key) {
		return nil, apierr.New(409, "%s", noFilesThere(site))
	}
	if sourceRoot == "" {
		return nil, apierr.New(409, "%s", noSourceRoot)
	}
	sub, err := CleanRel(rel)
	if err != nil {
		return nil, err
	}
	abs := path.Join(sourceRoot, sub)
	kind := kb.Classify(path.Base(sub), false)
	text := kb.TextSuffixes[strings.ToLower(path.Ext(sub))]
	flag := "0"
	if text {
		flag = "1"
	}
	script := statFn + ` "%s %Y" "%z %m" "$1" || exit 3; [ "$2" = 1 ] && head -c "$3" -- "$1"; exit 0`
	if asPerson {
		script = personMissing + statFn + ` "%s %Y" "%z %m" "$1" || exit 4; [ -r "$1" ] || exit 4; if [ "$2" = 1 ]; then head -c "$3" -- "$1" || exit 4; fi; exit 0`
	}
	r, err := e.Pool.Run(ctx, site, key, []string{"bash", "-c", script, "_", abs, flag, strconv.Itoa(PreviewBytes + 1)}, timeout)
	if err != nil {
		return nil, err
	}
	if asPerson && r.Code == 4 {
		return nil, apierr.New(403, "Your account on %s may not open %s.", remote.ShortName(site), path.Base(sub))
	}
	if asPerson && r.Code == 3 {
		return nil, apierr.New(404, "%s: no such file", remote.SiteName(site))
	}
	if r.Code != 0 {
		return nil, apierr.New(404, "%s: %s", remote.SiteName(site), lastStderrLine(r.Stderr))
	}
	out := kb.DecodeUTF8(r.Raw)
	head, body, _ := strings.Cut(out, "\n")
	parts := strings.Split(head, " ")
	num := func(i int) int64 {
		if i >= len(parts) {
			return 0
		}
		f, err := strconv.ParseFloat(parts[i], 64)
		if err != nil {
			return 0
		}
		return int64(f)
	}
	o := kb.O("path", sub, "kind", kind, "size", num(0), "mtime", num(1))
	if !text {
		return o.Set("truncated", false).Set("content", nil).Set("source", "none"), nil
	}
	return o.Set("truncated", kb.UTF16Len(body) > PreviewBytes).Set("content", kb.SliceUTF16(body, PreviewBytes)).Set("source", "raw"), nil
}

// personMissing starts a reading of the file $1 as the person: where it is
// not there, exit 3 (no such file) when the nearest folder above it that
// is there may be entered, else exit 4 (may not open), so a missing file
// is told from a closed one only where the person may look.
const personMissing = `if [ ! -e "$1" ] && [ ! -L "$1" ]; then d=$(dirname -- "$1"); while [ "$d" != / ] && [ "$d" != . ] && [ ! -e "$d" ]; do d=$(dirname -- "$d"); done; [ -x "$d" ] && exit 3; exit 4; fi; `

// RemoteStat is a file's size and modification time on a host.
type RemoteStat struct{ Size, Mtime int64 }

// StatRemoteFile is the size and time of one file under sourceRoot on a
// host, in one round trip. Read as the person (asPerson), it is also
// refused where their account may not read the file or pass into its
// folder: stat needs neither.
func (e *Engine) StatRemoteFile(ctx context.Context, site, key, sourceRoot, rel string, timeout time.Duration, asPerson bool) (RemoteStat, error) {
	if asPerson {
		ctx = remote.AsPersonReading(ctx)
	} else if e.Pool.IsDirect(site, key) {
		return RemoteStat{}, apierr.New(409, "%s", noFilesThere(site))
	}
	if sourceRoot == "" {
		return RemoteStat{}, apierr.New(409, "%s", noSourceRoot)
	}
	sub, err := CleanRel(rel)
	if err != nil {
		return RemoteStat{}, err
	}
	script := statFn + ` "%s %Y" "%z %m" "$1"`
	if asPerson {
		script = personMissing + `[ -x "$(dirname -- "$1")" ] && [ -r "$1" ] || exit 4; [ ! -d "$1" ] || [ -x "$1" ] || exit 4; ` + script
	}
	r, err := e.Pool.Run(ctx, site, key, []string{"bash", "-c", script, "_", path.Join(sourceRoot, sub)}, timeout)
	if err != nil {
		return RemoteStat{}, err
	}
	if asPerson && r.Code == 4 {
		return RemoteStat{}, apierr.New(403, "Your account on %s may not open %s.", remote.ShortName(site), path.Base(sub))
	}
	if asPerson && r.Code == 3 {
		return RemoteStat{}, apierr.New(404, "%s: no such file", remote.SiteName(site))
	}
	if r.Code != 0 {
		return RemoteStat{}, apierr.New(404, "%s: %s", remote.SiteName(site), lastStderrLine(r.Stderr))
	}
	var st RemoteStat
	if _, err := fmt.Sscanf(strings.TrimSpace(r.Stdout), "%d %d", &st.Size, &st.Mtime); err != nil {
		return RemoteStat{}, apierr.New(502, "%s did not say the file's size", remote.SiteName(site))
	}
	return st, nil
}

// RemoteDownload is remoteDownload: a file of a library on another
// system, whole.
func (e *Engine) RemoteDownload(ctx context.Context, root, rel string) (string, []byte, error) {
	t, err := e.Target(root)
	if err != nil {
		return "", nil, err
	}
	if t == nil {
		return "", nil, apierr.New(404, "no such library")
	}
	if t.AsPerson {
		ctx = remote.AsPersonReading(ctx)
	}
	return e.DownloadRemoteFile(ctx, t.Site, t.Key, t.SourceRoot, rel)
}

// Verdicts of FilesAs, one for each path asked.
const (
	FileReadable = 'r' // a regular file the reader may read
	FolderOpen   = 'o' // a folder the reader may list and enter
	FileClosed   = 'd' // there, or in a folder the reader may not enter, and closed to them
	FileMissing  = 'm' // not there, or not a regular file
)

// filesAsSh says, for each path on its standard input (NUL-separated, under
// $1), whether the account it runs as may read it as a regular file, or
// list and enter it as a folder: one letter for each, in order. A path that cannot be seen because a folder
// on its way is closed is closed. The paths never go on a command line,
// which every account on the system may read.
const filesAsSh = `# files as the reader
while IFS= read -r -d '' p; do
	f=$1/$p
	if [ -f "$f" ]; then
		if [ -r "$f" ]; then printf r; else printf d; fi
	elif [ -d "$f" ]; then
		if [ -r "$f" ] && [ -x "$f" ]; then printf o; else printf d; fi
	elif [ -e "$f" ] || [ -L "$f" ]; then
		printf m
	else
		d=${f%/*}
		while [ ! -e "$d" ] && [ "${d#"$1"}" != "$d" ] && [ "$d" != "$1" ]; do d=${d%/*}; done
		if [ -d "$d" ] && [ -x "$d" ]; then printf m; else printf d; fi
	fi
done`

// FilesAs is, for each of rels in the folder of root's library, a verdict
// (FileReadable, FolderOpen, FileClosed, FileMissing) as its reader sees it: one call
// on its system whatever the number of paths, which go by standard input.
// A path that is not a clean relative one is missing.
func (e *Engine) FilesAs(ctx context.Context, root string, rels []string, timeout time.Duration) (string, error) {
	t, err := e.Target(root)
	if err != nil {
		return "", err
	}
	if t == nil {
		return "", apierr.New(404, "no such library")
	}
	if t.AsPerson {
		ctx = remote.AsPersonReading(ctx)
	}
	if !remote.ReadsAsPerson(ctx) && e.Pool.IsDirect(t.Site, t.Key) {
		return "", apierr.New(409, "%s", noFilesThere(t.Site))
	}
	if t.SourceRoot == "" {
		return "", apierr.New(409, "%s", noSourceRoot)
	}
	out := []byte(strings.Repeat(string(FileMissing), len(rels)))
	var in bytes.Buffer
	var asked []int
	for i, rel := range rels {
		sub, err := CleanRel(rel)
		if err != nil || sub == "" || sub == "." || strings.ContainsRune(sub, 0) {
			continue
		}
		in.WriteString(sub)
		in.WriteByte(0)
		asked = append(asked, i)
	}
	if len(asked) == 0 {
		return string(out), nil
	}
	r, err := e.Pool.RunOnce(ctx, t.Site, t.Key, []string{"bash", "-c", filesAsSh, "_", path.Clean(t.SourceRoot)}, timeout, &in)
	if err != nil {
		return "", err
	}
	if r.Code != 0 || len(r.Stdout) != len(asked) {
		return "", apierr.New(502, "%s: the files could not be checked (exit %d): %s", remote.SiteName(t.Site), r.Code, lastStderrLine(r.Stderr))
	}
	for j, i := range asked {
		out[i] = r.Stdout[j]
	}
	return string(out), nil
}

// DownloadRemoteFile is downloadRemoteFile: a file under sourceRoot on a
// host, whole, up to DownloadMax.
func (e *Engine) DownloadRemoteFile(ctx context.Context, site, key, sourceRoot, rel string) (string, []byte, error) {
	if !remote.ReadsAsPerson(ctx) && e.Pool.IsDirect(site, key) {
		return "", nil, apierr.New(409, "%s", noFilesThere(site))
	}
	if sourceRoot == "" {
		return "", nil, apierr.New(409, "%s", noSourceRoot)
	}
	sub, err := CleanRel(rel)
	if err != nil {
		return "", nil, err
	}
	abs := path.Join(sourceRoot, sub)
	r, err := e.Pool.Run(ctx, site, key, []string{"bash", "-c", `s=$(` + statFn + ` %s %z "$1") || exit 3; [ "$s" -le "$2" ] || exit 4; cat -- "$1"`, "_", abs, strconv.Itoa(DownloadMax)}, 300*time.Second)
	if err != nil {
		return "", nil, err
	}
	if r.Code == 4 {
		return "", nil, apierr.New(413, "This file is over %d MB; copy it from %s directly.", DownloadMax/1024/1024, remote.SiteName(site))
	}
	if r.Code != 0 {
		return "", nil, apierr.New(404, "%s: %s", remote.SiteName(site), lastStderrLine(r.Stderr))
	}
	return path.Base(sub), r.Raw, nil
}
