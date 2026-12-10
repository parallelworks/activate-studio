package search

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"

	_ "modernc.org/sqlite"
)

// ExportTimeout bounds an export's gufi_query run, which reads the whole
// library where a query stops at gufi.MaxRows.
const ExportTimeout = 30 * time.Minute

// ExportResult is what an export wrote.
type ExportResult struct {
	Library string `json:"library"`
	Format  string `json:"format"`
	// Path is the export's file. A text export of SQL of your own is one file
	// too: gufi_query writes a file a thread, and the Studio joins them into
	// Path.
	Path  string   `json:"path"`
	Files []string `json:"files"`
	// Table holds the rows of an SQLite export.
	Table   string   `json:"table,omitempty"`
	Columns []string `json:"columns,omitempty"`
	// Rows is the rows written: the table's count, or a text export's lines.
	Rows      int64 `json:"rows"`
	Bytes     int64 `json:"bytes"`
	ElapsedMS int64 `json:"elapsedMs"`
	// Remote: the export was written on the library's own host, so its Path
	// and Files are that host's, and nothing here holds the file.
	Remote bool `json:"remote,omitempty"`
	// Warning is gufi_query's last diagnostic line, when it wrote any: a
	// folder whose database it could not read, for one. The rows are what
	// it gave either way; it skips a folder with no database in silence.
	Warning string `json:"warning,omitempty"`
	// FolderWarning says the export folder, or one above it, is writable by
	// other accounts: the export went ahead, but one of them could rename the
	// staging folder or the export folder during a run.
	FolderWarning string               `json:"folderWarning,omitempty"`
	Omitted       []libraries.Omission `json:"omitted,omitempty"`
}

// ExportDir is the folder exports are written in: STUDIO_EXPORT_DIR (a
// mount, for one), else exports beside the logs, in STUDIO_DATA_DIR or
// INDEX_BASE.
func (e *Engine) ExportDir() string {
	dir := e.env("STUDIO_EXPORT_DIR")
	if dir == "" {
		base := e.env("STUDIO_DATA_DIR")
		if base == "" {
			base = e.IndexBase
		}
		dir = filepath.Join(base, "exports")
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

var exportName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

var threadSuffix = regexp.MustCompile(`\.[0-9]+$`)

// ExportPath is the path of the export named name in dir. A name is a file
// name, never a path, so nothing is written outside dir.
func ExportPath(dir, name string) (string, error) {
	if !exportName.MatchString(name) {
		return "", apierr.New(400, `name is a file name of up to 128 letters, digits, ".", "-" and "_", starting with a letter or digit, not "%s"`, name)
	}
	return filepath.Join(dir, name), nil
}

// ExportFiles are the files an export at path wrote, or would write: path,
// or for raw SQL as text its files a thread (path.0, path.1, ...), in order.
// A folder is never one; on a volume that ignores case, a file of another
// spelling is.
func ExportFiles(path string, raw bool) []string {
	if !raw {
		if st, err := os.Lstat(path); err != nil || st.IsDir() {
			return nil
		}
		return []string{path}
	}
	dir := filepath.Dir(path)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	base := filepath.Base(path) + "."
	type piece struct {
		n    int
		path string
	}
	var pieces []piece
	for _, ent := range ents {
		name := ent.Name()
		if ent.IsDir() || len(name) <= len(base) || !strings.EqualFold(name[:len(base)], base) {
			continue
		}
		suffix := name[len(base):]
		n, err := strconv.Atoi(suffix)
		if err != nil || n < 0 || strconv.Itoa(n) != suffix {
			continue
		}
		if name[:len(base)] != base && !sameEntry(filepath.Join(dir, name), filepath.Join(dir, base+suffix)) {
			continue
		}
		pieces = append(pieces, piece{n, filepath.Join(dir, name)})
	}
	sort.Slice(pieces, func(a, b int) bool { return pieces[a].n < pieces[b].n })
	out := make([]string, len(pieces))
	for i, p := range pieces {
		out[i] = p.path
	}
	return out
}

// sameEntry says whether a and b name one file, as two spellings of a name
// do on a volume that ignores case.
func sameEntry(a, b string) bool {
	sa, err := os.Lstat(a)
	if err != nil {
		return false
	}
	sb, err := os.Lstat(b)
	return err == nil && os.SameFile(sa, sb)
}

func removeAll(files []string) {
	for _, f := range files {
		os.Remove(f)
	}
}

// stagingDir is the folder in the export folder that exports are written in
// before they take their names, one folder each. No export name starts with
// ".", so nothing in it is served.
const stagingDir = ".studio-staging"

// makeStaging makes an export's staging folder, in dir's stagingDir, after
// removing the ones there a server that stopped mid-export left: older than
// a day, when no export can still be running. One holding an old export's
// files (replacedDir), or whose replacedDir cannot be listed, is left for a
// person: they may be its only copy. Only what is in stagingDir is ever
// removed, and stagingDir must be a folder of its own, not a link. A folder
// dir or one above it that other accounts can write in is reported as a
// warning; one another account owns is refused (exportDirSafe). dir itself
// may be a link to a safe folder.
func makeStaging(dir string) (string, string, error) {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "", "", fmt.Errorf("%s is not a folder", dir)
	}
	warning, err := exportDirSafe(dir)
	if err != nil {
		return "", "", err
	}
	root := filepath.Join(dir, stagingDir)
	if err := os.Mkdir(root, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", "", err
	}
	if st, err := os.Lstat(root); err != nil || !st.IsDir() {
		return "", "", fmt.Errorf("%s is not a folder", root)
	} else if !stagingOwnerOnly(st) {
		return "", "", fmt.Errorf("%s is not a folder only this account can enter, so a folder of its own there cannot be kept to this account", root)
	}
	if ents, err := readDir(root); err == nil {
		for _, ent := range ents {
			p := filepath.Join(root, ent.Name())
			if ent.IsDir() {
				old, err := readDir(filepath.Join(p, replacedDir))
				if len(old) > 0 || (err != nil && !errors.Is(err, fs.ErrNotExist)) {
					continue
				}
			}
			if st, err := ent.Info(); err == nil && time.Since(st.ModTime()) > 24*time.Hour {
				os.RemoveAll(p)
			}
		}
	}
	staging, err := os.MkdirTemp(root, "export-")
	return staging, warning, err
}

func exportExists(name, dir string) error {
	return apierr.New(409, "an export named %s is in %s already: give another name, or overwrite it with overwrite: true", name, dir)
}

var (
	rename  = os.Rename
	readDir = os.ReadDir
)

// replacedDir holds, in an export's staging folder, the files of the export
// it replaces until the new files have their names.
const replacedDir = ".replaced"

// publish gives an export's files, written in staging, their names beside
// file. Without overwrite each takes its name by a hard link, which a file
// of that name (on a volume that ignores case, of any spelling) refuses,
// so nothing is ever replaced; a volume without hard links is refused
// rather than risked. With overwrite, the files of the export it replaces
// move into staging first and come back if a file fails to take its name;
// a folder in the way is refused before anything moves. keep says staging
// holds old files that could not be put back, so it must stay.
func publish(written []string, staging, file string, pieces, overwrite bool) (files []string, keep bool, err error) {
	dir, name := filepath.Dir(file), filepath.Base(file)
	out := make([]string, len(written))
	for i, w := range written {
		out[i] = filepath.Join(dir, filepath.Base(w))
	}
	if !overwrite {
		for i, w := range written {
			if err := os.Link(w, out[i]); err != nil {
				removeAll(out[:i])
				if errors.Is(err, fs.ErrExist) {
					return nil, false, exportExists(name, dir)
				}
				return nil, false, apierr.New(500, "the export folder takes no hard links (%v), so an export there cannot be kept without the risk of replacing a file of its name: export with overwrite: true", err)
			}
		}
		return out, false, nil
	}
	for _, f := range out {
		if st, err := os.Lstat(f); err == nil && st.IsDir() {
			return nil, false, apierr.New(409, "a folder named %s is in %s, where the export goes", filepath.Base(f), dir)
		}
	}
	aside := filepath.Join(staging, replacedDir)
	if err := os.Mkdir(aside, 0o700); err != nil {
		return nil, false, err
	}
	var moved []string
	// undo puts the moved files back, or says where those it could not are.
	undo := func(why string, cause error) ([]string, bool, error) {
		var stuck error
		for _, f := range moved {
			if err := rename(filepath.Join(aside, filepath.Base(f)), f); err != nil && stuck == nil {
				stuck = err
			}
		}
		if stuck != nil {
			return nil, true, apierr.New(500, "the export %s in %s could not be replaced (%v), and its old files could not all be put back (%v): those left are in %s", name, dir, cause, stuck, aside)
		}
		return nil, false, apierr.New(500, "%s, so the export %s in %s stays as it was: %v", why, name, dir, cause)
	}
	// An export is replaced in both the forms a name can take: the file itself,
	// and the files a thread of SQL of your own (name.0, name.1 and on), so
	// overwriting one never leaves the other under the same name.
	old := append(ExportFiles(file, pieces), ExportFiles(file, !pieces)...)
	for _, f := range old {
		if err := rename(f, filepath.Join(aside, filepath.Base(f))); err != nil {
			return undo("the old files could not be set aside", err)
		}
		moved = append(moved, f)
	}
	for i, w := range written {
		if err := rename(w, out[i]); err != nil {
			removeAll(out[:i])
			return undo("the new files could not take their names", err)
		}
	}
	return out, false, nil
}

var freeBytes = kb.FreeBytes

// cutShort refuses an export a full volume cut short, as far as it can
// tell: gufi_query does not check its writes to text files, so what tells
// is no space left after it, or a text file whose last line lacks its
// newline. SQLite's own errors come back as the export's warning.
func cutShort(dir string, files []string, format string) error {
	full := apierr.New(507, "the volume the export folder is on ran out of space as gufi_query wrote, so the export was cut short: free some space there, or narrow the query, and export again")
	if free, ok := freeBytes(dir); ok && free <= 0 {
		return full
	}
	if format != gufi.ExportText {
		return nil
	}
	for _, f := range files {
		end, err := lastByte(f)
		if err != nil {
			return err
		}
		if end != 0 && end != '\n' {
			return full
		}
	}
	return nil
}

// lastByte is f's last byte, 0 for an empty file.
func lastByte(f string) (byte, error) {
	h, err := os.Open(f)
	if err != nil {
		return 0, err
	}
	defer h.Close()
	st, err := h.Stat()
	if err != nil || st.Size() == 0 {
		return 0, err
	}
	b := make([]byte, 1)
	if _, err := h.ReadAt(b, st.Size()-1); err != nil {
		return 0, err
	}
	return b[0], nil
}

// exporting holds the files of the exports running, so two of one name do
// not write it at once.
var exporting sync.Map

// Export destinations: server keeps the file where the query runs (on the
// library's host for one there), download sends it to the person.
const (
	ExportServer   = "server"
	ExportDownload = "download"
)

// ExportAccess is who runs a full export: an administrator (the one person
// of a Studio of one too), or everyone where the Studio's setting says so.
type ExportAccess struct {
	Admin    bool
	Everyone bool
}

type exportOptions struct {
	Name        string `json:"name"`
	Format      string `json:"format"`
	Overwrite   bool   `json:"overwrite"`
	Destination string `json:"destination"`
}

// ExportRefused is a full export's refusal where people sign in: it writes
// every row where the query runs, or sends them, so its administrators and
// each library's owner run one, or everyone where the Studio's setting says.
const ExportRefused = "On a Studio with sign-in, only its administrators and a library's owner export every row; a Studio setting can let everyone."

// libraryOwnedBy says l is the viewer's own library: their bucket library,
// which carries its owner, or one they added on a system of theirs, whose
// index root names its owner. The viewer's own id is the owner id a library
// made under sign-in carries; on a Studio of one it is "single", as the
// libraries there are made.
func (e *Engine) libraryOwnedBy(l libraries.Library, viewer libraries.Viewer) bool {
	if viewer == nil {
		return false
	}
	owner := e.Reg.Users().OwnerOf(*viewer)
	if owner == "" {
		return false
	}
	if l.Owner != "" {
		return owner == l.Owner
	}
	root := strings.TrimPrefix(l.IndexRoot, libraries.RemotePrefix)
	if root == l.IndexRoot {
		return false
	}
	hash, _, ok := strings.Cut(root, ":")
	return ok && hash == libraries.OwnerHash(owner)
}

// MayExportFull says the viewer may run a full export of l: they are its
// owner. Administrators and a Studio's "everyone" setting are the caller's
// to know, as ExportAccess carries them.
func (e *Engine) MayExportFull(l libraries.Library, viewer libraries.Viewer) bool {
	return e.libraryOwnedBy(l, viewer)
}

// ExportPermit is the error an export is refused with for this person: nil
// for an administrator, for everyone where the Studio's setting says so, and
// for the owner of the one library body names. It is checked before the
// body's name or a saved query it names, so a refusal tells a person who may
// not export nothing about either.
func (e *Engine) ExportPermit(body []byte, viewer libraries.Viewer, label string, access ExportAccess) error {
	if access.Admin || access.Everyone {
		return nil
	}
	libs, _, err := e.Reg.Scope(libraryParam(body), viewer, label)
	if err != nil {
		return err
	}
	if len(libs) == 1 && e.libraryOwnedBy(libs[0], viewer) {
		return nil
	}
	return apierr.New(403, ExportRefused)
}

// exportSetup reads body's export options and resolves the one library and
// plan it exports, with the result it starts. want is the destination the
// caller writes for: a body that names the other one is refused here, before
// the library is read, so a download and a kept export each say their own.
func (e *Engine) exportSetup(ctx context.Context, body []byte, viewer libraries.Viewer, label, want string) (*exportOptions, libraries.Library, gufi.Plan, *ExportResult, error) {
	var o exportOptions
	if err := json.Unmarshal(body, &o); err != nil {
		return nil, libraries.Library{}, gufi.Plan{}, nil, &apierr.Validation{Message: "name, format and destination are strings, and overwrite is true or false"}
	}
	switch o.Destination {
	case "", ExportServer:
		if want == ExportDownload {
			return nil, libraries.Library{}, gufi.Plan{}, nil, apierr.New(400, `destination is "download" here`)
		}
		o.Destination = ExportServer
	case ExportDownload:
		if want == ExportServer {
			return nil, libraries.Library{}, gufi.Plan{}, nil, apierr.New(400, `destination is "server" here: a download is its own request`)
		}
	default:
		return nil, libraries.Library{}, gufi.Plan{}, nil, apierr.New(400, `destination is "%s" or "%s", not "%s"`, ExportServer, ExportDownload, o.Destination)
	}
	if o.Format == "" {
		o.Format = gufi.ExportText
	}
	switch o.Format {
	case gufi.ExportText, gufi.ExportSQLite:
	default:
		return nil, libraries.Library{}, gufi.Plan{}, nil, apierr.New(400, `format is "%s" or "%s", not "%s"`, gufi.ExportText, gufi.ExportSQLite, o.Format)
	}
	if o.Name == "" {
		ext := ".tsv"
		if o.Format == gufi.ExportSQLite {
			ext = ".db"
		}
		o.Name = "query-" + time.Now().Format("20060102-150405") + ext
	}
	// Raw SQL's files a thread are name.0, name.1 and on: a name shaped so
	// would be taken for one of another export's.
	if threadSuffix.MatchString(o.Name) {
		return nil, libraries.Library{}, gufi.Plan{}, nil, apierr.New(400, `name ends in "." and a number, as the files a thread of an export of SQL of your own do: "%s"`, o.Name)
	}
	if !exportName.MatchString(o.Name) {
		return nil, libraries.Library{}, gufi.Plan{}, nil, apierr.New(400, `name is a file name of up to 128 letters, digits, ".", "-" and "_", starting with a letter or digit, not "%s"`, o.Name)
	}
	libs, _, err := e.Reg.Scope(libraryParam(body), viewer, label)
	if err != nil {
		return nil, libraries.Library{}, gufi.Plan{}, nil, err
	}
	if len(libs) != 1 {
		return nil, libraries.Library{}, gufi.Plan{}, nil, apierr.New(400, "an export reads one library: name it with library")
	}
	l := libs[0]
	if !l.Remote() && !e.GufiInstalled() {
		return nil, libraries.Library{}, gufi.Plan{}, nil, apierr.New(503, "GUFI is not installed here")
	}
	p, err := e.planner(ctx, l, labelFilter(body))
	if err != nil {
		return nil, libraries.Library{}, gufi.Plan{}, nil, err
	}
	p.Export = true
	plan, err := p.PlanFor(body)
	if err != nil {
		return nil, libraries.Library{}, gufi.Plan{}, nil, err
	}
	res := &ExportResult{Library: l.ID, Format: o.Format, Columns: plan.Columns}
	if plan.Raw {
		res.Columns = gufi.SelectColumnNames(plan.Stages.E)
	}
	if gap := e.queryGap(l, plan); gap != nil {
		if !gap.Partial {
			return nil, libraries.Library{}, gufi.Plan{}, nil, apierr.New(409, "%s cannot be queried: %s", gap.Label, gap.Reason)
		}
		res.Omitted = []libraries.Omission{*gap}
	}
	return &o, l, plan, res, nil
}

// Export is POST /api/query/export with destination server: the query of
// body (as POST /api/query takes it) on one library, every row it matches
// written by gufi_query where the query runs — in ExportDir on this
// computer, or in an exports folder beside the index on the library's own
// host — in body's format (tsv, the default, or sqlite) under body's name
// (query-<time>.tsv or .db by default). A file of that name is refused
// unless body says overwrite.
func (e *Engine) Export(ctx context.Context, body []byte, viewer libraries.Viewer, label string, access ExportAccess) (*ExportResult, error) {
	if err := e.ExportPermit(body, viewer, label, access); err != nil {
		return nil, err
	}
	o, l, plan, res, err := e.exportSetup(ctx, body, viewer, label, ExportServer)
	if err != nil {
		return nil, err
	}
	if l.Remote() {
		return e.exportRemoteHost(ctx, o, l, plan, res)
	}
	dir := e.ExportDir()
	file, err := ExportPath(dir, o.Name)
	if err != nil {
		return nil, err
	}
	scope, err := gufi.ScopePath(l.IndexRoot, plan.Subtree)
	if err != nil {
		return nil, err
	}
	if _, err := plan.ExportArgs(o.Format, file); err != nil {
		return nil, err
	}
	// Case apart, so two spellings of a name on a volume that ignores case
	// do not write one file at once.
	lock := strings.ToLower(file)
	if _, busy := exporting.LoadOrStore(lock, true); busy {
		return nil, apierr.New(409, "an export named %s is being written", o.Name)
	}
	defer exporting.Delete(lock)
	// SQL of your own writes a file a thread, joined below into one.
	pieces := plan.Raw && o.Format == gufi.ExportText
	// A name is taken when either form is there: the file itself, or the files
	// a thread of SQL of your own. This look and the links publish makes are
	// not one step: an export of the name started in between could take it,
	// and the link then refuses it (a 409) rather than replace it.
	if !o.Overwrite && len(ExportFiles(file, pieces))+len(ExportFiles(file, !pieces)) > 0 {
		return nil, exportExists(o.Name, dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, apierr.New(500, "the export folder cannot be made: %v", err)
	}
	// gufi_query writes in a folder only this account can enter, and its
	// files take their names in dir once whole: no link put in dir is
	// followed, and an export being replaced is set aside until then.
	staging, folderWarning, err := makeStaging(dir)
	if err != nil {
		return nil, apierr.New(500, "the export folder cannot be written: %v", err)
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(staging)
		}
	}()
	t0 := time.Now()
	run, err := e.exportRun(ctx, plan, o.Format, filepath.Join(staging, o.Name), scope)
	written := ExportFiles(filepath.Join(staging, o.Name), pieces)
	if err == nil && len(written) == 0 {
		err = apierr.New(500, "gufi_query wrote no export: %s", orExit(run))
	}
	if err == nil {
		// A host killed mid-line leaves rows to keep, its exit the warning;
		// the newline heuristic is for gufi_query's own unchecked writes.
		err = cutShort(staging, written, o.Format)
	}
	if err == nil && pieces {
		// One Export is one file: SQL of your own wrote a file a thread, and
		// they are joined here in thread order, as gufi_query would print them
		// one stream.
		written, err = mergeText(staging, o.Name, written)
		if err == nil {
			pieces = false
		}
	}
	if err == nil {
		err = res.count(written, o.Format)
	}
	if err == nil && plan.Raw && res.Rows == 0 {
		err = gufi.RawError(string(run.Stdout), run.Stderr)
	}
	if err == nil {
		res.Files, keep, err = publish(written, staging, file, pieces, o.Overwrite)
	}
	if err != nil {
		if errors.Is(err, gufi.ErrTimeout) {
			return nil, apierr.New(504, "the export was stopped after %s: narrow it with conditions or a folder", ExportTimeout)
		}
		return nil, err
	}
	res.Path, res.ElapsedMS, res.FolderWarning = file, time.Since(t0).Milliseconds(), folderWarning
	if o.Format == gufi.ExportSQLite {
		res.Table = gufi.ExportTable
	}
	// gufi_query exits 0 after a folder it could not read, with only its
	// error line to say the export lacks that folder's rows; some lines on
	// stderr are warnings about SQL it ran as written.
	if run.ExitCode != 0 || run.Signal != "" || strings.TrimSpace(run.Stderr) != "" {
		res.Warning = "gufi_query " + orExit(run)
	}
	return res, nil
}

// exportRemote runs plan's export on the library's host, since the file
// gufi_query would write there is not this computer's. It returns what
// gufi_query printed, which is the text -o would have written, and its
// diagnostics for the export's warning. An older GUFI that lacks an option is
// asked again without its --internal-copy stages, as exportRun does.
func (e *Engine) exportRemote(ctx context.Context, l libraries.Library, plan gufi.Plan) (gufi.Result, error) {
	t, err := e.Target(l.IndexRoot)
	if err != nil {
		return gufi.Result{}, err
	}
	sub, err := gufi.CleanSubtree(plan.Subtree)
	if err != nil {
		return gufi.Result{}, err
	}
	target := t.IndexRoot
	if sub != "" {
		target = path.Join(t.IndexRoot, sub)
	}
	for {
		args := withThreads(plan.ExportPrintArgs(), e.Pool.Threads(ctx, t.Site, t.Key))
		cmd := append(append([]string{libraries.GufiTool(t.GufiBin, "")}, args...), target)
		r, err := e.RemoteGufi(ctx, t.Site, t.Key, cmd, GufiOpts{Timeout: ExportTimeout})
		if err != nil {
			return gufi.Result{}, err
		}
		if len(plan.Stages.C) > 0 && unknownOptionRe.MatchString(r.Stderr) {
			plan.Stages.C = nil
			continue
		}
		// A GUFI that fails after printing some rows is kept, as a local
		// export's file is, and its exit is the export's warning; with no rows
		// there is nothing to keep.
		if r.Code != 0 && len(r.Raw) == 0 {
			why := lastLine(r.Stderr)
			if why == "" {
				why = strconv.Itoa(r.Code)
			}
			return gufi.Result{}, apierr.New(502, "gufi_query on %s failed: %s", remote.SiteName(t.Site), why)
		}
		return gufi.Result{Stdout: r.Raw, Stderr: r.Stderr, ExitCode: r.Code}, nil
	}
}

// exportRun runs plan's export, again without its --internal-copy stages on
// a GUFI that lacks the option, as RunPlan does.
func (e *Engine) exportRun(ctx context.Context, plan gufi.Plan, format, file, scope string) (gufi.Result, error) {
	for {
		args, err := plan.ExportArgs(format, file)
		if err != nil {
			return gufi.Result{}, err
		}
		res, err := e.runTraced(ctx, append(args, scope), ExportTimeout)
		if len(plan.Stages.C) > 0 && (unknownOptionRe.MatchString(res.Stderr) || (err != nil && unknownOptionRe.MatchString(err.Error()))) {
			removeAll(ExportFiles(file, plan.Raw && format == gufi.ExportText))
			plan.Stages.C = nil
			continue
		}
		return res, err
	}
}

func orExit(r gufi.Result) string {
	why := lastLine(r.Stderr)
	switch {
	case why != "":
	case r.Signal != "":
		why = r.Signal
	default:
		why = "exit " + strconv.Itoa(r.ExitCode)
	}
	return why
}

// mergeText joins the text files srcs (gufi_query's rows: one file a thread
// for SQL of your own) into one file named name in dir, in order, and
// removes the files it read. The rows are gufi_query's own tab-separated
// lines, so nothing is rewritten but the file they sit in.
func mergeText(dir, name string, srcs []string) ([]string, error) {
	dst := filepath.Join(dir, name)
	tmp, err := os.CreateTemp(dir, ".merge-")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	done := false
	defer func() {
		if !done {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()
	// The text files gufi_query writes are 0644; the one it becomes is too.
	if err := tmp.Chmod(0o644); err != nil {
		return nil, err
	}
	w := bufio.NewWriterSize(tmp, 1<<20)
	for _, src := range srcs {
		f, err := os.Open(src)
		if err != nil {
			return nil, err
		}
		if _, err := io.Copy(w, bufio.NewReaderSize(f, 1<<20)); err != nil {
			f.Close()
			return nil, err
		}
		f.Close()
	}
	if err := w.Flush(); err != nil {
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return nil, err
	}
	done = true
	for _, src := range srcs {
		if src != dst {
			os.Remove(src)
		}
	}
	return []string{dst}, nil
}

// count sets the export's size and its rows: the table's count, or a text
// export's lines.
func (r *ExportResult) count(files []string, format string) error {
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			return err
		}
		r.Bytes += st.Size()
	}
	if format == gufi.ExportSQLite {
		db, err := sql.Open("sqlite", sqliteuri.File(files[0], "mode=ro"))
		if err != nil {
			return err
		}
		defer db.Close()
		if err := db.QueryRow("SELECT count(*) FROM " + gufi.ExportTable).Scan(&r.Rows); err != nil {
			return apierr.New(500, "the export has no %s table: %v", gufi.ExportTable, err)
		}
		return nil
	}
	for _, f := range files {
		n, err := lines(f)
		if err != nil {
			return err
		}
		r.Rows += n
	}
	return nil
}

func lines(file string) (int64, error) {
	f, err := os.Open(file)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var n int64
	buf := make([]byte, 1<<20)
	for {
		k, err := f.Read(buf)
		n += int64(bytes.Count(buf[:k], []byte{'\n'}))
		if err == io.EOF {
			return n, nil
		}
		if err != nil {
			return n, err
		}
	}
}
