package search

import (
	"context"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// remoteExportDir is where a server-kept export lands on a library's host:
// an "exports" folder beside the index root, so it is on the filesystem the
// index is on, which can be a mount. It is never inside the indexed tree.
func remoteExportDir(indexRoot string) string {
	root := strings.TrimSuffix(indexRoot, "/")
	if root == "" {
		root = "/"
	}
	return path.Join(path.Dir(root), "exports")
}

// shQuote is s as one POSIX shell word.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// remoteSh runs script on the library's host and returns what it printed.
func (e *Engine) remoteSh(ctx context.Context, t *libraries.Target, script string, timeout time.Duration) (remote.Result, error) {
	if timeout <= 0 {
		timeout = ExportTimeout
	}
	return e.RemoteGufi(ctx, t.Site, t.Key, []string{"sh", "-c", script}, GufiOpts{Timeout: timeout})
}

// remoteExportTarget is the index root gufi_query reads on the host.
func remoteExportTarget(t *libraries.Target, plan gufi.Plan) (string, error) {
	sub, err := gufi.CleanSubtree(plan.Subtree)
	if err != nil {
		return "", err
	}
	if sub == "" {
		return t.IndexRoot, nil
	}
	return path.Join(t.IndexRoot, sub), nil
}

// remoteFolderCheck makes dir on the host and checks it and every folder
// above it to the mount point, as exportDirSafe does here: a folder another
// account owns is refused (exit 4), and one others can write in is printed
// as a warning. It prints the resolved folder on success.
func remoteFolderCheck(dir string) string {
	return `set -u
d=` + shQuote(dir) + `
mkdir -p -- "$d" 2>/dev/null || { echo "cannot make the export folder" >&2; exit 3; }
r=$(cd "$d" 2>/dev/null && pwd -P) || exit 3
# The host may be Linux (GNU stat) or macOS/BSD, whose stat takes -f.
gnu=0
stat -c %s / >/dev/null 2>&1 && gnu=1
field() { if [ "$gnu" = 1 ]; then stat -c "$1" -- "$2"; else stat -f "$1" -- "$2"; fi; }
stdev() { field %d "$1"; }
stuid() { field %u "$1"; }
stmode() { if [ "$gnu" = 1 ]; then field %a "$1"; else field %Lp "$1"; fi; }
me=$(id -u)
dev=$(stdev "$r") || exit 3
cur=$r
child=
while :; do
  u=$(stuid "$cur") || exit 3
  m=$(stmode "$cur") || exit 3
  if [ -z "$child" ]; then
    # The export folder itself is this account's, as here.
    [ "$u" = "$me" ] || { echo "other:$cur"; exit 4; }
    if [ $(( 0$m & 022 )) -ne 0 ] && [ $(( 0$m & 01000 )) -eq 0 ]; then
      echo "open:$cur"
    fi
  else
    # A folder's owner can make it writable and rename what is in it: root
    # is trusted, and a sticky folder refuses another account the rename.
    if [ "$u" != "$me" ] && [ "$u" != 0 ]; then
      echo "other:$cur"
      exit 4
    fi
    if [ $(( 0$m & 022 )) -ne 0 ]; then
      if [ $(( 0$m & 01000 )) -eq 0 ]; then
        echo "open:$cur"
      else
        cu=$(stuid "$child") || exit 3
        if [ "$cu" != "$me" ] && [ "$cu" != 0 ]; then
          echo "other:$child"
          exit 4
        fi
      fi
    fi
  fi
  p=$(dirname -- "$cur")
  [ "$p" = "$cur" ] && break
  pdev=$(stdev "$p") || exit 3
  [ "$pdev" = "$dev" ] || break
  child=$cur
  cur=$p
done
printf 'dir:%s\n' "$r"
`
}

// remoteFolderWarning turns the folder check's output into the warning the
// local export makes, or "".
func remoteFolderWarning(out string) string {
	var warns []string
	for _, line := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(line, "open:"); ok && p != "" {
			warns = append(warns, p+" is writable by other accounts, so one could rename the staging folder away during an export")
		}
	}
	return strings.Join(uniqueStrings(warns), "; ")
}

// uniqueStrings keeps each string once, in order.
func uniqueStrings(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// exportRemoteHost writes a server-kept export on the library's own host,
// where gufi_query runs: gufi_query -o (or -O for SQLite) writes it into a
// staging folder there, the files a thread of SQL of your own are joined
// there, and it takes its name in the exports folder beside the index.
// NoFullExportThere is why a library on a host whose login runs only
// gufi_query has no full export: the host cannot write or keep a file, and
// the rows it prints would be held whole on this server.
func NoFullExportThere(site string) string {
	return remote.SiteName(site) + " runs only gufi_query for this login, so full exports are off for its libraries; export the rows shown."
}

// FullExportThere is whether a full export of l can be made where l is: not
// on a host known to run only gufi_query for its login.
func (e *Engine) FullExportThere(l libraries.Library) bool { return e.noFullExport(l) == nil }

// noFullExport is the refusal of a full export of l on such a host, or nil.
func (e *Engine) noFullExport(l libraries.Library) error {
	if !l.Remote() {
		return nil
	}
	t, err := e.Target(l.IndexRoot)
	if err != nil || !e.Pool.IsDirect(t.Site, t.Key) {
		return nil
	}
	return apierr.New(409, "%s", NoFullExportThere(t.Site))
}

func (e *Engine) exportRemoteHost(ctx context.Context, o *exportOptions, l libraries.Library, p *gufi.Planner, plan gufi.Plan, res *ExportResult) (*ExportResult, error) {
	t, err := e.Target(l.IndexRoot)
	if err != nil {
		return nil, err
	}
	target, err := remoteExportTarget(t, plan)
	if err != nil {
		return nil, err
	}
	dir := remoteExportDir(t.IndexRoot)
	file := path.Join(dir, o.Name)
	pieces := plan.Raw && o.Format == gufi.ExportText
	host := remote.SiteName(t.Site)
	// Case apart, so two spellings of a name on a volume that ignores case
	// do not write one file at once.
	lock := strings.ToLower(host + ":" + file)
	if _, busy := exporting.LoadOrStore(lock, true); busy {
		return nil, apierr.New(409, "an export named %s is being written", o.Name)
	}
	defer exporting.Delete(lock)
	t0 := time.Now()
	r, err := e.remoteSh(ctx, t, remoteFolderCheck(dir), 2*time.Minute)
	if err != nil {
		return nil, err
	}
	if r.Code == 4 {
		where := strings.TrimPrefix(strings.TrimSpace(r.Stdout), "other:")
		return nil, apierr.New(500, "%s on %s belongs to another account, which can make it writable and rename what is in it, so an export there cannot be kept", where, host)
	}
	if r.Code != 0 {
		return nil, apierr.New(502, "the export folder on %s cannot be written: %s", host, lastLine(r.Stderr))
	}
	folderWarning := remoteFolderWarning(r.Stdout)
	// A name is taken when either form is there: the file itself, or the
	// files a thread of SQL of your own (its number's suffix, as here: a
	// file named otherwise is not one of them).
	if !o.Overwrite {
		check := `if [ -e ` + shQuote(file) + ` ]; then exit 1; fi
for f in ` + shQuote(file) + `.*; do
  [ -e "$f" ] || continue
  s=${f##*.}
  case $s in ''|*[!0-9]*) continue;; 0?*) continue;; esac
  exit 1
done
exit 0
`
		r, err := e.remoteSh(ctx, t, check, time.Minute)
		if err != nil {
			return nil, err
		}
		if r.Code == 1 {
			return nil, apierr.New(409, "%s is already there: choose another name, or overwrite it", o.Name)
		}
		if r.Code != 0 {
			return nil, apierr.New(502, "the export folder on %s cannot be read: %s", host, lastLine(r.Stderr))
		}
	}
	st, err := e.remoteSh(ctx, t, `set -u
s=$(mktemp -d -- `+shQuote(dir)+`/.staging.XXXXXX) || exit 3
chmod 700 "$s" || exit 3
printf '%s\n' "$s"
`, time.Minute)
	if err != nil {
		return nil, err
	}
	staging := strings.TrimSpace(st.Stdout)
	if st.Code != 0 || staging == "" {
		return nil, apierr.New(502, "the export folder on %s cannot be written: %s", host, lastLine(st.Stderr))
	}
	defer func() {
		// The export is published or not by now; the staging folder goes.
		_, _ = e.remoteSh(context.WithoutCancel(ctx), t, `rm -rf -- `+shQuote(staging), time.Minute)
	}()
	staged := path.Join(staging, o.Name)
	run, err := e.remoteGufiExport(ctx, t, p, plan, o.Format, staged, target)
	if err != nil {
		return nil, err
	}
	// gufi_query writes its rows to the file, not its output: one that
	// fails after writing some keeps them, its exit the warning, as a local
	// export does. Only one that wrote nothing fails the export.
	if run.Code != 0 && !e.remoteWroteRows(ctx, t, staged) {
		why := lastLine(run.Stderr)
		if why == "" {
			why = strconv.Itoa(run.Code)
		}
		return nil, apierr.New(502, "gufi_query on %s failed: %s", host, why)
	}
	if err := e.exportUnread(l, res, ranThere(run)); err != nil {
		return nil, err
	}
	if pieces {
		r, err := e.remoteSh(ctx, t, joinPieces(staging, o.Name), ExportTimeout)
		if err != nil {
			return nil, err
		}
		if r.Code != 0 {
			return nil, apierr.New(502, "the export on %s could not be joined into one file: %s", host, lastLine(r.Stderr))
		}
	}
	if o.Format == gufi.ExportText {
		r, err := e.remoteSh(ctx, t, textExportScript(p, plan, staging, o.Name), ExportTimeout)
		if err != nil {
			return nil, err
		}
		if r.Code != 0 {
			return nil, apierr.New(502, "the export on %s could not be written: %s", host, lastLine(r.Stderr))
		}
		if head := strings.TrimSuffix(r.Stdout, "\n"); head != "" {
			res.Columns = strings.Split(head, "\t")
		}
	}
	// The name is taken in dir once whole: a link refuses one already there,
	// a replace moves the new file over the old one. A replace removes the
	// old threads only after the new file has taken the name, so a move that
	// fails leaves the old export as it was.
	pub := `set -u
if ` + strconv.FormatBool(o.Overwrite) + `; then
  mv -f -- ` + shQuote(staged) + ` ` + shQuote(file) + ` || exit 3
  for f in ` + shQuote(file) + `.*; do
    [ -e "$f" ] || continue
    s=${f##*.}
    case $s in ''|*[!0-9]*) continue;; 0?*) continue;; esac
    rm -f -- "$f" || exit 3
  done
else
  ln -- ` + shQuote(staged) + ` ` + shQuote(file) + ` || exit 4
  rm -f -- ` + shQuote(staged) + ` || exit 3
fi
`
	r, err = e.remoteSh(ctx, t, pub, time.Minute)
	if err != nil {
		return nil, err
	}
	if r.Code == 4 {
		return nil, apierr.New(409, "%s is already there: choose another name, or overwrite it", o.Name)
	}
	if r.Code != 0 {
		return nil, apierr.New(502, "the export on %s could not take its name: %s", host, lastLine(r.Stderr))
	}
	res.Rows, res.Bytes, err = e.remoteExportCount(ctx, t, file, o.Format)
	if err != nil {
		res.Warning = "the export's rows were not counted on " + host + ": " + err.Error()
	}
	res.Path, res.Files, res.ElapsedMS, res.FolderWarning = file, []string{file}, time.Since(t0).Milliseconds(), folderWarning
	res.Remote = true
	if o.Format == gufi.ExportSQLite {
		res.Table = gufi.ExportTable
	}
	if why := exportWarning(ranThere(run)); why != "" {
		res.Warning = strings.Join(nonEmpty(res.Warning, why), "; ")
	}
	return res, nil
}

// ranThere is a run on another computer as one here.
func ranThere(r remote.Result) gufi.Result {
	return gufi.Result{Stderr: r.Stderr, StderrCut: r.StderrCut, ExitCode: r.Code}
}

// joinPieces is the script that makes one file, name, in the host's folder
// dir of the files a thread SQL of your own wrote there, in thread order.
func joinPieces(dir, name string) string {
	return `set -u
cd ` + shQuote(dir) + ` || exit 3
files=$(ls -1 ` + shQuote(name) + `.* 2>/dev/null | grep -E '\.(0|[1-9][0-9]*)$' | sort -V)
[ -n "$files" ] || exit 4
: > ` + shQuote(name+".tmp") + ` || exit 5
for f in $files; do cat -- "$f" >> ` + shQuote(name+".tmp") + ` || exit 5; done
mv -f -- ` + shQuote(name+".tmp") + ` ` + shQuote(name) + ` || exit 5
rm -f -- $files
`
}

// textExportScript makes the text export name in the host's folder dir of
// the rows gufi_query wrote there, as gufi.TextExport makes one here (the
// header, the library's paths, cells with no tab or line break), and prints
// its header. Every row stays on the host. ROOT, TOP, WIDTH and HEAD go through
// the environment, since awk reads escapes in a -v value; in the C locale
// its strings are bytes, whatever encoding the names are in. SQL of your own
// is read twice: first for its widest row, which names its columns.
func textExportScript(p *gufi.Planner, plan gufi.Plan, dir, name string) string {
	const awk = `
function clean(c) {
  if (root != "" && index(c, root) == 1) c = substr(c, length(root) + 1)
  gsub(/[\t\r\n]+/, " ", c)
  return c
}
function put(n,  i, l) {
  l = cell[1]
  if (top != "" && (l == substr(root, 1, length(root) - 1) || l == root)) l = top
  l = clean(l)
  for (i = 2; i <= n; i++) l = l "\t" clean(cell[i])
  print l
}
function heading(  i, l) {
  if (headed) return
  headed = 1
  if (raw && widest > 0 && widest != width) {
    l = "col1"
    for (i = 2; i <= widest; i++) l = l "\tcol" i
    print l
  } else print head
}
BEGIN {
  root = ENVIRON["ROOT"]; top = ENVIRON["TOP"]; head = ENVIRON["HEAD"]
  width = ENVIRON["WIDTH"] + 0; raw = ENVIRON["RAW"] + 0
}
$0 == "" { next }
raw && pass == 1 { n = split($0, cell, "\036"); if (n > widest) widest = n; next }
{
  heading()
  line = part == "" ? $0 : part "\n" $0
  n = split(line, cell, "\036")
  if (!raw && n < width) { part = line; next }
  part = ""
  put(n)
}
END {
  heading()
  if (part != "") put(split(part, cell, "\036"))
}
`
	cols, raw, passes := plan.Columns, "0", `pass=2 "$f"`
	if plan.Raw {
		// The names SQL of your own gives its columns, or one column where
		// they cannot be told and there are no rows; awk names them after the
		// widest row where these do not fit it.
		raw, passes = "1", `pass=1 "$f" pass=2 "$f"`
		cols = gufi.SelectColumnNames(plan.Stages.E)
	}
	top := ""
	if plan.NamesFolders() {
		top = p.Top
	}
	width := len(cols)
	if cols == nil {
		cols = gufi.RawColumns(plan.Stages.E, 1, false)
	}
	return `set -u
cd ` + shQuote(dir) + ` || exit 3
f=./` + shQuote(name) + `
LC_ALL=C ROOT=` + shQuote(p.RootPath()+"/") + ` TOP=` + shQuote(top) + ` HEAD=` + shQuote(gufi.TextLine(cols)) + ` WIDTH=` + strconv.Itoa(width) + ` RAW=` + raw + ` \
  awk ` + shQuote(awk) + ` ` + passes + ` > "$f.tmp" || exit 5
mv -f -- "$f.tmp" "$f" || exit 5
head -n 1 "$f"
`
}

// remoteWroteRows is whether gufi_query left rows at file on the host: the
// file, or one a thread of SQL of your own.
func (e *Engine) remoteWroteRows(ctx context.Context, t *libraries.Target, file string) bool {
	r, err := e.remoteSh(ctx, t, `for f in `+shQuote(file)+` `+shQuote(file)+`.*; do [ -s "$f" ] && exit 0; done; exit 1`, time.Minute)
	return err == nil && r.Code == 0
}

func nonEmpty(a, b string) []string {
	if a == "" {
		return []string{b}
	}
	return []string{a, b}
}

// remoteGufiExport runs gufi_query on the host with the plan's export
// arguments, again without its --internal-copy stages on a GUFI that lacks
// the option, as exportRun does.
func (e *Engine) remoteGufiExport(ctx context.Context, t *libraries.Target, p *gufi.Planner, plan gufi.Plan, format, file, target string) (remote.Result, error) {
	for {
		args, err := p.ExportArgs(plan, format, file)
		if err != nil {
			return remote.Result{}, err
		}
		if err := tooLongThere(t.Site, plan); err != nil {
			return remote.Result{}, err
		}
		cmd := append(append([]string{libraries.GufiTool(t.GufiBin, "")}, args...), target)
		r, err := e.RemoteGufi(ctx, t.Site, t.Key, cmd, GufiOpts{Timeout: ExportTimeout})
		if err != nil {
			return remote.Result{}, err
		}
		if len(plan.Stages.C) > 0 && unknownOptionRe.MatchString(r.Stderr) {
			plan.Stages.C = nil
			continue
		}
		return r, nil
	}
}

// remoteExportCount is the export's rows and bytes on the host: its lines
// after the header and size as text, its export table's count and size as
// SQLite.
func (e *Engine) remoteExportCount(ctx context.Context, t *libraries.Target, file, format string) (int64, int64, error) {
	var script string
	if format == gufi.ExportSQLite {
		script = `set -u
f=` + shQuote(file) + `
wc -c < "$f" || exit 3
printf 'select count(*) from %s;\n' ` + shQuote(gufi.ExportTable) + ` | ` + shQuote(libraries.GufiTool(t.GufiBin, gufi.ToolSQLite3)) + ` -- "$f" || exit 4
`
	} else {
		script = `set -u
f=` + shQuote(file) + `
wc -c < "$f" || exit 3
wc -l < "$f" || exit 3
`
	}
	r, err := e.remoteSh(ctx, t, script, time.Minute)
	if err != nil {
		return 0, 0, err
	}
	if r.Code != 0 {
		return 0, 0, apierr.New(502, "%s", lastLine(r.Stderr))
	}
	lines := strings.Fields(r.Stdout)
	if len(lines) < 2 {
		return 0, 0, apierr.New(502, "the export's size could not be read")
	}
	bytes, err := strconv.ParseInt(lines[0], 10, 64)
	if err != nil {
		return 0, 0, apierr.New(502, "the export's size could not be read")
	}
	if format == gufi.ExportSQLite {
		rows, err := strconv.ParseInt(lines[len(lines)-1], 10, 64)
		if err != nil {
			return 0, bytes, apierr.New(502, "the export's rows could not be counted")
		}
		return rows, bytes, nil
	}
	rows, err := strconv.ParseInt(lines[1], 10, 64)
	if err != nil {
		return 0, bytes, apierr.New(502, "the export's rows could not be counted")
	}
	return rows - 1, bytes, nil
}

// ExportDownloadResult is a full export on its way to the person: the file
// to send, and what it holds.
type ExportDownloadResult struct {
	*ExportResult
	// File is the file to send; Cleanup removes it and any folder it made.
	File    string `json:"-"`
	Cleanup func()
}

// ExportDownload is POST /api/query/export with destination download: every
// row the query matches, brought to this computer to be sent to the person,
// as body's format. Nothing is kept in the export folder.
func (e *Engine) ExportDownload(ctx context.Context, body []byte, viewer libraries.Viewer, label string, access ExportAccess) (*ExportDownloadResult, error) {
	if err := e.ExportPermit(ctx, body, viewer, label, access); err != nil {
		return nil, err
	}
	o, l, p, plan, res, err := e.exportSetup(ctx, body, viewer, label, ExportDownload)
	if err != nil {
		return nil, err
	}
	if l.Remote() {
		if err := e.noFullExport(l); err != nil {
			return nil, err
		}
		return e.downloadRemote(ctx, o, l, p, plan, res)
	}
	return e.downloadLocal(ctx, o, l, p, plan, res)
}

// downloadLocal runs a local export into a folder of its own to send, with
// no name to take in the export folder and no overwrite to mind.
func (e *Engine) downloadLocal(ctx context.Context, o *exportOptions, l libraries.Library, p *gufi.Planner, plan gufi.Plan, res *ExportResult) (*ExportDownloadResult, error) {
	dir, err := os.MkdirTemp("", "studio-export-")
	if err != nil {
		return nil, apierr.New(500, "the export cannot be made: %v", err)
	}
	cleanup := func() { os.RemoveAll(dir) }
	file, err := ExportPath(dir, o.Name)
	if err != nil {
		cleanup()
		return nil, err
	}
	scope, err := gufi.ScopePath(l.IndexRoot, plan.Subtree)
	if err != nil {
		cleanup()
		return nil, err
	}
	pieces := plan.Raw && o.Format == gufi.ExportText
	t0 := time.Now()
	run, err := e.exportRun(ctx, p, plan, o.Format, file, scope)
	written := ExportFiles(file, pieces)
	if err == nil {
		err = e.exportUnread(l, res, run)
	}
	if err == nil && len(written) == 0 {
		err = apierr.New(500, "gufi_query wrote no export: %s", orExit(run))
	}
	if err == nil {
		err = cutShort(dir, written, o.Format)
	}
	if err == nil {
		written, err = res.finish(p, plan, dir, o.Name, written)
	}
	if err != nil {
		cleanup()
		return nil, err
	}
	res.Path, res.Files, res.ElapsedMS = file, written, time.Since(t0).Milliseconds()
	if o.Format == gufi.ExportSQLite {
		res.Table = gufi.ExportTable
	}
	res.Warning = exportWarning(run)
	return &ExportDownloadResult{ExportResult: res, File: file, Cleanup: cleanup}, nil
}

// downloadRemote runs the export on the library's host into a folder there,
// then brings the file here to send it; the host keeps nothing. A host that
// runs only gufi_query sends its text as it prints it, as before.
func (e *Engine) downloadRemote(ctx context.Context, o *exportOptions, l libraries.Library, p *gufi.Planner, plan gufi.Plan, res *ExportResult) (*ExportDownloadResult, error) {
	t, err := e.Target(l.IndexRoot)
	if err != nil {
		return nil, err
	}
	target, err := remoteExportTarget(t, plan)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "studio-export-")
	if err != nil {
		return nil, apierr.New(500, "the export cannot be made: %v", err)
	}
	cleanup := func() { os.RemoveAll(dir) }
	file, err := ExportPath(dir, o.Name)
	if err != nil {
		cleanup()
		return nil, err
	}
	pieces := plan.Raw && o.Format == gufi.ExportText
	t0 := time.Now()
	st, err := e.remoteSh(ctx, t, `set -u
s=$(mktemp -d "${TMPDIR:-/tmp}/studio-export.XXXXXX") || exit 3
printf '%s\n' "$s"
`, time.Minute)
	hosted := err == nil && st.Code == 0 && strings.TrimSpace(st.Stdout) != ""
	var run remote.Result
	if hosted {
		staging := strings.TrimSpace(st.Stdout)
		defer func() {
			_, _ = e.remoteSh(context.WithoutCancel(ctx), t, `rm -rf -- `+shQuote(staging), time.Minute)
		}()
		staged := path.Join(staging, o.Name)
		run, err = e.remoteGufiExport(ctx, t, p, plan, o.Format, staged, target)
		if err == nil && run.Code != 0 && strings.TrimSpace(run.Stdout) == "" {
			why := lastLine(run.Stderr)
			if why == "" {
				why = strconv.Itoa(run.Code)
			}
			err = apierr.New(502, "gufi_query on %s failed: %s", remote.SiteName(t.Site), why)
		}
		if err == nil && pieces {
			r, rerr := e.remoteSh(ctx, t, joinPieces(staging, o.Name), ExportTimeout)
			if rerr != nil {
				err = rerr
			} else if r.Code != 0 {
				err = apierr.New(502, "the export on %s could not be joined into one file: %s", remote.SiteName(t.Site), lastLine(r.Stderr))
			}
		}
		if err == nil {
			// Written here as the host sends it, so a file larger than this
			// computer's memory is never held whole on the way.
			f, ferr := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
			if ferr != nil {
				err = apierr.New(500, "the export could not be written here: %v", ferr)
			} else {
				cat, cerr := e.RemoteGufi(ctx, t.Site, t.Key, []string{"cat", "--", staged}, GufiOpts{Timeout: ExportTimeout, To: f})
				closeErr := f.Close()
				switch {
				case cerr != nil:
					err = cerr
				case cat.Code != 0:
					err = apierr.New(502, "the export on %s could not be read: %s", remote.SiteName(t.Site), lastLine(cat.Stderr))
				case closeErr != nil:
					err = apierr.New(500, "the export could not be written here: %v", closeErr)
				}
			}
		}
	} else {
		// A login that runs only gufi_query cannot stage a file, and its
		// printed rows would be held whole on this server: no full export.
		cleanup()
		if err != nil {
			return nil, err
		}
		return nil, apierr.New(409, "%s", NoFullExportThere(t.Site))
	}
	if err == nil {
		err = e.exportUnread(l, res, ranThere(run))
	}
	// One file here: what the host wrote (its threads joined there) or the
	// rows it printed, whatever the query was.
	written := ExportFiles(file, false)
	if err == nil && len(written) == 0 {
		err = apierr.New(500, "gufi_query wrote no export: %s", orExit(gufi.Result{Stdout: []byte(run.Stdout), Stderr: run.Stderr, ExitCode: run.Code}))
	}
	if err == nil {
		err = cutShort(dir, written, o.Format)
	}
	if err == nil {
		written, err = res.finish(p, plan, dir, o.Name, written)
	}
	if err != nil {
		cleanup()
		return nil, err
	}
	res.Path, res.Files, res.ElapsedMS = file, written, time.Since(t0).Milliseconds()
	if o.Format == gufi.ExportSQLite {
		res.Table = gufi.ExportTable
	}
	res.Warning = exportWarning(ranThere(run))
	return &ExportDownloadResult{ExportResult: res, File: file, Cleanup: cleanup}, nil
}
