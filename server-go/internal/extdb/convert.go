package extdb

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
	modsqlite "modernc.org/sqlite"
)

// Converting an index tree in place, on the machine that holds it, from the
// Studio's own tables in each db.db (words, gchunks, gvec, gvecmodel, the
// endpoint models' studio_vectors) to GUFI's common external database
// schema: the shards beside each db.db, a
// spread tree and an artifact in a folder of the library's own, and a
// record. Only what the index holds is read: no file is opened. The Studio's
// tables are dropped only once gufi_query there has read what was written,
// so a machine whose GUFI cannot read the shards keeps the index as it was.
// A library built on another system is converted this way, by the Studio's
// helper there (cmd/studio-remote).

// RecordFile is the record of a library's format in its folder, as the
// Studio keeps one for each library written here (extdb.json).
const RecordFile = "extdb.json"

// convertStep is called as ConvertTree passes a step: "listed" once the
// folders with the Studio's own tables are listed, "exported" once their
// text is in the artifact. Tests change what goes on between them.
var convertStep = func(step string) {}

// Record is a library's extdb.json: the format its external databases are
// written in, and what its last write did.
type Record struct {
	// Format is Prefix once the library is written in GUFI's format.
	Format string `json:"format"`
	// Fsid is its records' extra_info, kept so a later write keys them the
	// same.
	Fsid      string `json:"fsid"`
	WrittenAt string `json:"writtenAt,omitempty"`
	Files     int    `json:"files"`
	Shards    int    `json:"shards"`
	// Vectors counts the shards with ext_vectors, Chunks the vectors.
	Vectors int    `json:"vectors"`
	Chunks  int    `json:"chunks,omitempty"`
	Error   string `json:"error,omitempty"`
	// EmbedModel and EmbedEndpoint name the endpoint model the artifact's
	// vectors were last made with, and where: a change to either replaces
	// them, so a query vector of the new model is never compared with
	// passages of the old one.
	EmbedModel    string `json:"embedModel,omitempty"`
	EmbedEndpoint string `json:"embedEndpoint,omitempty"`
	// EmbedChars is the input window those vectors were cut at, in
	// characters; a change re-cuts and re-embeds.
	EmbedChars int `json:"embedChars,omitempty"`
}

// ReadRecord is the record in dir; the zero one where there is none.
func ReadRecord(dir string) Record {
	var rec Record
	if raw, err := os.ReadFile(filepath.Join(dir, RecordFile)); err == nil {
		json.Unmarshal(raw, &rec)
	}
	return rec
}

// WriteRecord puts a record in dir, whole.
func WriteRecord(dir string, rec Record) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(rec, "", "  ")
	tmp := filepath.Join(dir, RecordFile+".tmp")
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, RecordFile))
}

// ConvertOptions are ConvertTree's.
type ConvertOptions struct {
	// Dir is the library's folder on this machine: its record, its
	// artifact and its spread tree (Dir/spread/ext).
	Dir string
	// Source is the folder the index is of: on a first conversion, its
	// file system names the records (Fsid), unless Fsid is given.
	Source string
	// Fsid, when set, is the records' extra_info where Dir has no record.
	Fsid string
	// GufiBin holds gufi_query, which must read what is written, and
	// gufi_sqlite3, which writes ext_vectors and drops the vectors' table.
	GufiBin string
	// Vectors moves the index's vectors (gvec) into ext_vectors; without
	// it they stay in the Studio's own tables and only the text moves.
	Vectors bool
	// Endpoint, when set, makes the vectors of EmbedModel in the artifact
	// with an OpenAI-compatible embeddings endpoint. The index's own tables
	// hold only the Studio's GGUF model, so a library whose embedding model
	// is the endpoint's gets its vectors here, before the spread tree and
	// the shards, and so in ext_vectors. Vectors moves them too.
	Endpoint *embed.OpenAI
	// EmbedModel is the endpoint model's name (vector_model_name); it must
	// equal Endpoint.Model. EmbedChars is the model's window: the most
	// characters of a chunk one passage reads (0 is the offline model's
	// 800). A chunk longer than it is embedded as several passages.
	EmbedModel string
	EmbedChars int
	// WindowFile, when set, is where the model's input window is kept
	// (embed.WindowFile): a refusal narrows it and writes the size that
	// worked, so the next conversion starts there.
	WindowFile string
	// Route is a file's asset_route by its name; nil gives "document".
	Route func(name string) string
	// Threads is gufi_query's -n; 0 is 4.
	Threads int
}

// ConvertReport is what ConvertTree did, as a build's manifest carries it.
type ConvertReport struct {
	// Format is Prefix when the tree is in GUFI's format, LegacyPrefix
	// when it kept the Studio's own tables; Why says why it did, in one
	// line.
	Format string `json:"format"`
	Why    string `json:"why,omitempty"`
	Fsid   string `json:"fsid,omitempty"`
	// Dir is the library's folder there, with its spread tree and record.
	Dir string `json:"dir,omitempty"`
	// Files and Shards are those written, Vectors the shards with
	// ext_vectors and Chunks the vectors in them.
	Files   int `json:"files"`
	Shards  int `json:"shards"`
	Vectors int `json:"vectors"`
	Chunks  int `json:"chunks"`
	// Dropped counts the db.db files whose Studio tables were dropped.
	Dropped int `json:"dropped"`
	// VectorsKept: the index's vectors stayed in its own tables (gvec),
	// since Vectors was not asked for.
	VectorsKept bool `json:"vectorsKept,omitempty"`
	// EmbedModel is the endpoint model the artifact's vectors were made
	// with, Embedded the vectors the artifact holds for it after this
	// conversion.
	EmbedModel string `json:"embedModel,omitempty"`
	Embedded   int    `json:"embedded,omitempty"`
	// EmbedChars is the input window the model's passages were cut at, in
	// characters.
	EmbedChars int `json:"embedChars,omitempty"`
	// Left counts the files whose text stays in their folders' own
	// tables (a file replaced while it was indexed); Kept names the first
	// of them, with why (ExportStats).
	Left      int        `json:"left,omitempty"`
	Kept      []LeftFile `json:"kept,omitempty"`
	WrittenAt string     `json:"writtenAt,omitempty"`
	// Note says how its load into the spread tree went otherwise
	// (written in place, for want of room).
	Note string `json:"note,omitempty"`
	// Error is a failure after the shards were read back (dropping the
	// Studio's tables): the tree is in GUFI's format, with some of the
	// Studio's tables left, which the next conversion drops.
	Error string `json:"error,omitempty"`
}

// IndexRel is a folder of an index tree as WalkIndex names it: relative
// to the tree, with slashes, "" for the tree itself.
func IndexRel(tree, dir string) string {
	rel, err := filepath.Rel(tree, dir)
	if err != nil || rel == "." {
		return ""
	}
	return filepath.ToSlash(rel)
}

// LeftNote says, in one line, that n files keep their text in the
// Studio's own tables.
func LeftNote(n int) string {
	what := "1 file keeps its"
	if n != 1 {
		what = fmt.Sprintf("%d files keep their", n)
	}
	return what + " text in the index's own tables: the index lists another inode for them now (the index log says why)"
}

// studioTables are the Studio's own text and vector tables in a db.db.
var studioTables = map[string]bool{"words": true, "gchunks": true, "gvec": true, "gvecmodel": true, "studio_vectors": true}

// StudioTables are the Studio's own text and vector tables in a db.db
// (words, gchunks, gvec, gvecmodel, studio_vectors), as a set.
func StudioTables(dbFile string) (map[string]bool, error) { return ownTables(dbFile) }

// ownTables is a db.db's Studio tables.
func ownTables(dbFile string) (map[string]bool, error) {
	db, err := sql.Open("sqlite", sqliteuri.File(dbFile, "mode=ro&_pragma=busy_timeout(30000)"))
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil && studioTables[n] {
			out[n] = true
		}
	}
	return out, rows.Err()
}

// ConvertTree writes an index tree's text, and with Vectors its vectors,
// in GUFI's common schema and drops the Studio's own tables that held
// them. An error before the drop leaves the tree as it was (its new shards
// removed) and the report says why in Why; the caller keeps the Studio's
// format. One stopped (its context ended: the helper's SIGTERM, the server
// stopping) says so, whatever step it stopped.
func ConvertTree(ctx context.Context, tree string, o ConvertOptions) (ConvertReport, error) {
	rep := ConvertReport{Format: LegacyPrefix, Dir: o.Dir}
	fail := func(err error) (ConvertReport, error) {
		// The step the stop found fails with what the stop did to it (a
		// gufi_query killed, an endpoint call cut short): that is the stop.
		if ctx.Err() != nil {
			err = stopped(ctx, "the write")
		}
		rep.Why = oneLine(err.Error())
		return rep, err
	}
	if _, err := os.Stat(filepath.Join(tree, "db.db")); err != nil {
		return fail(fmt.Errorf("%s holds no GUFI index", tree))
	}
	if o.Dir == "" {
		return fail(errors.New("extdb: a conversion needs the library's folder"))
	}
	// The folders that still hold the Studio's tables, and whether any has
	// vectors.
	type own struct {
		dir    string
		tables map[string]bool
	}
	var owns []own
	gvec := false
	err := filepath.WalkDir(tree, func(dir string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		dbFile := filepath.Join(dir, "db.db")
		if _, err := os.Stat(dbFile); err != nil {
			return nil
		}
		t, err := ownTables(dbFile)
		if err != nil {
			return fmt.Errorf("%s: %w", dbFile, err)
		}
		if len(t) > 0 {
			owns = append(owns, own{dir, t})
			gvec = gvec || t["gvec"]
		}
		return nil
	})
	if err != nil {
		return fail(err)
	}
	convertStep("listed")
	sqlite3 := filepath.Join(o.GufiBin, "gufi_sqlite3")
	query := filepath.Join(o.GufiBin, "gufi_query")
	if !executable(query) {
		return fail(fmt.Errorf("there is no gufi_query in %s to read GUFI's format", o.GufiBin))
	}
	rec := ReadRecord(o.Dir)
	fsid := rec.Fsid
	if fsid == "" {
		fsid = o.Fsid
	}
	if fsid == "" {
		src := o.Source
		if src == "" {
			src = tree
		}
		fsid = Fsid(src)
	}
	rep.Fsid = fsid
	if err := os.MkdirAll(o.Dir, 0o755); err != nil {
		return fail(err)
	}
	artifact := filepath.Join(o.Dir, ArtifactFile)
	spread := Spread{Top: filepath.Join(o.Dir, "spread"), Prefix: Prefix, Fsid: FsidFolder(fsid), Alone: true}
	// The artifact an earlier Studio wrote, before anything reads this one.
	earlier := filepath.Join(o.Dir, EarlierArtifactFile)
	fold, err := FoldEarlier(artifact, earlier, Prefix, tree)
	if err != nil {
		return fail(err)
	}
	// An earlier conversion's vectors are in the artifact, not in the
	// index's own tables: they must be written to the shards again, or
	// dropped, even where no table holds them now.
	artifactVecs := artifactVectors(artifact)
	endpointing := o.Endpoint != nil && o.EmbedModel != ""
	moveVecs := o.Vectors && (gvec || endpointing || artifactVecs > 0)
	note := ""
	if moveVecs && !executable(sqlite3) {
		// The text moves; the vectors stay where search reads them.
		moveVecs = false
		note = fmt.Sprintf("the vectors stay in the Studio's tables: there is no gufi_sqlite3 in %s to write GUFI's vector tables", o.GufiBin)
	}
	base := endpointBase(o.Endpoint)
	// A model the library no longer uses leaves vectors no query of the
	// current model matches. They go only after the new model's vectors
	// are in: a switch whose endpoint call fails keeps the old vectors,
	// and the search with them. The same model at another endpoint keeps
	// its rows too: they are re-embedded in place below, since the new
	// endpoint answers different vectors.
	prev := rec.EmbedModel
	stale := prev != "" && prev != o.EmbedModel
	sameName := o.EmbedModel != "" && prev == o.EmbedModel && rec.EmbedEndpoint != base
	ex, err := ExportTree(ctx, tree, artifact, ExportOptions{Fsid: fsid, Route: o.Route, Vectors: moveVecs})
	if err != nil {
		return fail(err)
	}
	convertStep("exported")
	if moveVecs && endpointing {
		e := Embedder{Endpoint: o.Endpoint, ModelName: o.EmbedModel, MaxChars: o.EmbedChars, Force: sameName, WindowFile: o.WindowFile}
		st, err := e.EmbedArtifact(ctx, artifact)
		if err != nil {
			return fail(fmt.Errorf("the embedding endpoint %s (%s): %w", o.Endpoint.BaseURL, o.EmbedModel, err))
		}
		// An endpoint that refused every passage is a failed switch too: the
		// old model's vectors stay rather than give way to none.
		if stale && st.Chunks == 0 && st.Failed > 0 {
			return fail(fmt.Errorf("the embedding endpoint %s (%s) embedded none of %d passages: %s", o.Endpoint.BaseURL, o.EmbedModel, st.Failed, st.FirstError))
		}
		rep.EmbedModel, rep.Embedded, rep.EmbedChars = o.EmbedModel, st.Chunks, st.Window
	}
	// The endpoint's vectors of files the export passed by are new in the
	// artifact too, so they are loaded as well.
	// What the earlier artifact gave goes into the spread tree too.
	since := ex.Since
	if fold.Load > 0 {
		since = min(since, fold.Since)
	}
	// Loaded always: the tree records what it may lack (a write stopped
	// partway), and a load with nothing to put writes nothing.
	ls, err := LoadSpreadSince(spread, artifact, since)
	rep.Note = ls.Note
	if err != nil {
		return fail(err)
	}
	if stale {
		if _, err := DropModelVectors(ctx, artifact, spread, prev); err != nil {
			return fail(fmt.Errorf("removing the vectors of %s: %w", prev, err))
		}
	}
	// A folder it keeps is checked against its db.db (shardsCurrent).
	opts := ShardOptions{Ctx: ctx, Artifact: artifact, Check: true}
	if moveVecs {
		opts.GufiSqlite3 = sqlite3
	}
	// A library converted before has its shards written again only in the
	// folders an index pass wrote the Studio's tables into since, where the
	// text changed, and in those with none yet, as the Studio's own write
	// does: a folder converted before keeps its own. Writing every folder's
	// took nearly all of a write that changed little (404 folders of 29,000
	// files: two minutes and more with nothing changed). Every folder is
	// written where the spread tree may hold what the folder's shards lack
	// outside those: a new model, an endpoint's vectors, the records of an
	// earlier Studio folded in.
	if rec.Format == Prefix && !stale && !endpointing && fold.Load == 0 {
		mine := map[string]bool{}
		for _, w := range owns {
			mine[w.dir] = true
		}
		opts.Only = func(dir string) bool { return mine[dir] || !hasShard(dir) }
	}
	undo := func() {
		pat := ShardPattern(Prefix)
		for _, w := range owns {
			entries, _ := os.ReadDir(w.dir)
			for _, e := range entries {
				if pat.MatchString(e.Name()) {
					os.Remove(filepath.Join(w.dir, e.Name()))
				}
			}
		}
	}
	var sh ShardStats
	var got readBackCounts
	for {
		sh, err = FillShardsWith(spread, tree, fsid, opts)
		if err != nil {
			undo()
			return fail(err)
		}
		if moveVecs && sh.VectorError != "" {
			undo()
			return fail(fmt.Errorf("gufi_sqlite3 in %s could not write GUFI's vector tables: %s", o.GufiBin, oneLine(sh.VectorError)))
		}
		// gufi_query there must read what search will ask of it.
		got, err = readBack(ctx, query, tree, o.Threads, sh.Vectors > 0)
		short := err == nil && (got.files != sh.Files || (sh.Files > 0 && got.chunks == 0) || (sh.Vectors > 0 && got.vectors == 0))
		if (err != nil || short) && opts.Only != nil {
			// A shard kept as it was may be what cannot be read (cut short,
			// or written by a GUFI this one cannot read): every folder's
			// are written again, as before shards were kept.
			opts.Only = nil
			continue
		}
		if err != nil {
			undo()
			return fail(fmt.Errorf("gufi_query in %s cannot read GUFI's common external databases: %s", o.GufiBin, oneLine(err.Error())))
		}
		if short {
			undo()
			return fail(fmt.Errorf("gufi_query in %s read %d of the %d files written in GUFI's format", o.GufiBin, got.files, sh.Files))
		}
		break
	}
	// Its records are in the artifact and the spread tree now.
	if err := RemoveEarlier(earlier); err != nil {
		return fail(err)
	}
	// Where its shards have vectors, a Studio before this one that writes it
	// next keeps them.
	if sh.Vectors > 0 {
		if err := keepVectorsForEarlier(earlier); err != nil {
			note = strings.TrimPrefix(note+"; going back to v1.235 or earlier would write its shards without vectors: "+oneLine(err.Error()), "; ")
		}
	}
	rep.Format, rep.Files, rep.Shards, rep.Vectors, rep.Chunks = Prefix, sh.Files, sh.Shards, sh.Vectors, got.vectors
	rep.VectorsKept = gvec && !moveVecs
	rep.WrittenAt = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	// Now the Studio's own tables go: text always, vectors where they
	// moved; but not in a folder with text the export could not put.
	drop := []string{"words"}
	if moveVecs {
		drop = append(drop, "gvec", "gvecmodel", "gchunks", "studio_vectors")
	}
	rep.Left, rep.Kept = ex.Left, ex.Kept
	dirs := make([]string, len(owns))
	for i, w := range owns {
		dirs[i] = w.dir
	}
	keep, held, unread := Droppable(tree, dirs, ex)
	var dbs []string
	for _, d := range keep {
		dbs = append(dbs, filepath.Join(d, "db.db"))
	}
	for d, why := range held {
		rep.Kept = append(rep.Kept, LeftFile{Path: IndexRel(tree, d), Why: "the folder keeps its own tables: " + why})
	}
	for i, d := range unread {
		if i == LeftMax {
			break
		}
		rep.Kept = append(rep.Kept, LeftFile{Path: IndexRel(tree, d), Why: WhyNotRead})
	}
	if ex.Left > 0 {
		note = strings.TrimPrefix(note+"; "+LeftNote(ex.Left), "; ")
	}
	if len(unread) > 0 {
		note = strings.TrimPrefix(note+"; "+UnreadNote(len(unread)), "; ")
	}
	n, busy, derr := dropTables(ctx, sqlite3, dbs, drop)
	rep.Dropped = n
	for i, f := range busy {
		if i == LeftMax {
			break
		}
		rep.Kept = append(rep.Kept, LeftFile{Path: IndexRel(tree, filepath.Dir(f)), Why: WhyBusy})
	}
	if len(busy) > 0 {
		note = strings.TrimPrefix(note+"; "+BusyNote(len(busy)), "; ")
	}
	if derr != nil && ctx.Err() != nil {
		rep.Error = oneLine(stopped(ctx, "dropping the Studio's own tables").Error() + "; the next write drops the rest")
	} else if derr != nil {
		rep.Error = oneLine("dropping the Studio's own tables: " + derr.Error())
	} else if note != "" {
		rep.Error = note
	}
	rec.Format, rec.Fsid, rec.WrittenAt, rec.Error = Prefix, fsid, rep.WrittenAt, rep.Error
	rec.Files, rec.Shards, rec.Vectors, rec.Chunks = rep.Files, rep.Shards, rep.Vectors, rep.Chunks
	if moveVecs && endpointing {
		rec.EmbedModel, rec.EmbedEndpoint, rec.EmbedChars = o.EmbedModel, base, rep.EmbedChars
	} else {
		// The shards hold no endpoint model's vectors: the next conversion
		// makes them afresh.
		rec.EmbedModel, rec.EmbedEndpoint, rec.EmbedChars = "", "", 0
	}
	if err := WriteRecord(o.Dir, rec); err != nil && rep.Error == "" {
		rep.Error = oneLine(err.Error())
	}
	return rep, nil
}

// stoppedError is a step its context stopped: what it was, and what
// stopped it. errors.Is finds the context's error in it.
type stoppedError struct {
	what  string
	cause error
	err   error
}

func (e stoppedError) Error() string {
	msg := e.what + " was stopped before it ended"
	// A cause given (a signal's, which errors.Is also takes for
	// context.Canceled) says what stopped it; a plain cancel says nothing.
	if e.cause != nil && e.cause != context.Canceled {
		msg += " (" + e.cause.Error() + ")"
	}
	return msg
}

func (e stoppedError) Unwrap() error { return e.err }

// stopped is the error of what, stopped by ctx's end.
func stopped(ctx context.Context, what string) error {
	return stoppedError{what: what, cause: context.Cause(ctx), err: ctx.Err()}
}

var fsidUnsafe = regexp.MustCompile(`[^a-z0-9.-]+`)

// FsidFolder is a file system id as a spread tree folder name, as the
// Studio names a folder library's here (libapi.BucketFsid of no
// endpoint): lower case, each run of other characters _, at most 80.
func FsidFolder(fsid string) string {
	whole := strings.ToLower(strings.Trim("/"+strings.Trim(fsid, "/"), "/"))
	name := strings.Trim(fsidUnsafe.ReplaceAllString(whole, "_"), "_")
	if name == "" || name == "." || name == ".." {
		name = "bucket"
	}
	const most = 80
	if len(name) > most {
		sum := sha1.Sum([]byte(whole))
		name = name[:most-9] + "-" + fmt.Sprintf("%x", sum[:4])
	}
	return name
}

func executable(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0
}

var lineBreaks = regexp.MustCompile(`[\r\n\t]+`)

// oneLine is a message on one line of at most 300 characters.
func oneLine(s string) string {
	s = strings.TrimSpace(lineBreaks.ReplaceAllString(s, " "))
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300])
	}
	return s
}

var cannotRead = regexp.MustCompile(`(?i)no such (module|function): \S+|unrecognized option[^\n]*|unknown option[^\n]*|invalid option[^\n]*`)

type readBackCounts struct{ files, chunks, vectors int }

// ReadBackCounts are what gufi_query read in a tree's shards.
type ReadBackCounts struct{ Files, Chunks, Vectors int }

// ReadBack counts, with gufi_query, the files, chunks and (with vecs)
// vectors in the shards of a tree: an error where that gufi_query cannot
// read them (no --external-copy, fts5 or sqlite-vec).
func ReadBack(ctx context.Context, gufiQuery, tree string, threads int, vecs bool) (ReadBackCounts, error) {
	c, err := readBack(ctx, gufiQuery, tree, threads, vecs)
	return ReadBackCounts{c.files, c.chunks, c.vectors}, err
}

// DropStudioTables drops tables from each db.db and gives their pages
// back, with gufi_sqlite3 where it is there (it alone drops gvec, a vec0
// table), else here; it returns how many it did, and those it left as
// they were being written (BusyNote).
func DropStudioTables(ctx context.Context, gufiSqlite3 string, dbs, tables []string) (int, []string, error) {
	return dropTables(ctx, gufiSqlite3, dbs, tables)
}

// shardsPattern is the --external-copy pattern of the shards alone.
const shardsPattern = `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`

// readBack counts, with gufi_query, the files, chunks and (with vecs)
// vectors in the shards of a tree.
func readBack(ctx context.Context, query, tree string, threads int, vecs bool) (readBackCounts, error) {
	if threads <= 0 {
		threads = 4
	}
	args := []string{"-n", strconv.Itoa(threads), "-d", "|", "-a", "1", "--no-print-sql-on-err",
		"-I", "CREATE TABLE t (f INT64, c INT64, v INT64);", "-K", "CREATE TABLE agg (f INT64, c INT64, v INT64);",
		"--external-copy", shardsPattern, "INSERT INTO t SELECT count(*), 0, 0 FROM extdb.ext_assets;",
		"--external-copy", shardsPattern, "INSERT INTO t SELECT 0, count(*), 0 FROM extdb.ext_bm25;"}
	if vecs {
		args = append(args, "--external-copy", shardsPattern, "INSERT INTO t SELECT 0, 0, count(*) FROM extdb.ext_vectors WHERE vector_native_dimensions > 0;")
	}
	args = append(args, "-E", "SELECT 1 WHERE 0;", "-J", "INSERT INTO agg SELECT sum(f), sum(c), sum(v) FROM t;",
		"-G", "SELECT sum(f), sum(c), sum(v) FROM agg;", tree)
	cctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, query, args...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	msg := strings.TrimSpace(stderr.String())
	if err != nil {
		if msg == "" {
			msg = err.Error()
		}
		return readBackCounts{}, errors.New(lastLine(msg))
	}
	// A statement gufi_query could not run is printed, and the walk goes
	// on: one whose SQLite lacks fts5 or sqlite-vec fails here. A shard
	// with no vectors has no ext_vectors, which the counts allow for.
	if m := cannotRead.FindString(msg); m != "" {
		return readBackCounts{}, errors.New(lastLine(msg[:strings.Index(msg, m)+len(m)]))
	}
	f := strings.Split(lastLine(stdout.String()), "|")
	if len(f) < 3 {
		return readBackCounts{}, fmt.Errorf("it answered %q", oneLine(stdout.String()))
	}
	num := func(s string) int { n, _ := strconv.Atoi(strings.TrimSpace(s)); return n }
	return readBackCounts{num(f[0]), num(f[1]), num(f[2])}, nil
}

func lastLine(s string) string {
	ls := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(ls[len(ls)-1])
}

// dropTables drops tables from each db.db and gives their pages back:
// with gufi_sqlite3 (which carries sqlite-vec, for gvec) where it is
// there, 50 files to a process, else here. A db.db being written, its
// lock held or a journal beside it, is left as it is and returned in
// busy: gufi_sqlite3 takes no locks (GUFI opens its databases with
// SQLite's unix-none VFS), so each db.db's lock is taken here and held
// while it is written.
func dropTables(ctx context.Context, sqlite3 string, dbs, tables []string) (done int, busy []string, err error) {
	stmts := func(prefix string) string {
		var b strings.Builder
		for _, t := range tables {
			fmt.Fprintf(&b, "DROP TABLE IF EXISTS %s%s; ", prefix, t)
		}
		return b.String()
	}
	if executable(sqlite3) {
		for i := 0; i < len(dbs); i += 50 {
			var part []string
			var held []*dropLock
			release := func() {
				for _, l := range held {
					l.release()
				}
			}
			for _, f := range dbs[i:min(i+50, len(dbs))] {
				l, being, err := lockForDrop(f)
				if being {
					busy = append(busy, f)
					continue
				}
				if err != nil {
					release()
					return done, busy, fmt.Errorf("%s: %w", f, err)
				}
				held = append(held, l)
				part = append(part, f)
			}
			if len(part) == 0 {
				continue
			}
			var lines []string
			for _, f := range part {
				lines = append(lines, "ATTACH "+quote(f)+" AS d;", "BEGIN; "+stmts("d.")+"COMMIT;", "VACUUM d;", "DETACH d;")
			}
			err := runSqlite3(ctx, sqlite3, ":memory:", lines...)
			release()
			if err != nil {
				return done, busy, err
			}
			done += len(part)
		}
		return done, busy, nil
	}
	for _, f := range dbs {
		l, being, err := lockForDrop(f)
		if being {
			busy = append(busy, f)
			continue
		}
		if err != nil {
			return done, busy, fmt.Errorf("%s: %w", f, err)
		}
		// Written through the connection that holds the lock, which keeps
		// it (locking_mode EXCLUSIVE) for the VACUUM too.
		_, err = l.tx.Exec(stmts(""))
		if err == nil {
			err = l.tx.Commit()
		}
		if err == nil {
			_, err = l.db.Exec("VACUUM")
		}
		l.release()
		if err != nil {
			return done, busy, fmt.Errorf("%s: %w", f, err)
		}
		done++
	}
	return done, busy, nil
}

// dropLock is a db.db's exclusive lock, held by a connection of its own.
type dropLock struct {
	db *sql.DB
	tx *sql.Tx
}

func (l *dropLock) release() {
	l.tx.Rollback()
	l.db.Close()
}

// journalBeside says whether a rollback journal or a write-ahead log is
// beside a db.db.
func journalBeside(f string) bool {
	for _, side := range []string{"-journal", "-wal"} {
		if _, err := os.Lstat(f + side); err == nil {
			return true
		}
	}
	return false
}

// lockForDrop takes f's exclusive lock, not waited for, and holds it until
// release, so that no reader or writer that keeps SQLite's locks is in f
// while it is written. being says f is being written: its lock is held,
// or a journal is beside it (that of a writer at work, or of one that
// stopped, which SQLite's next writer rolls back; not this one).
func lockForDrop(f string) (l *dropLock, being bool, err error) {
	if journalBeside(f) {
		return nil, true, nil
	}
	db, err := sql.Open("sqlite", sqliteuri.File(f, "_pragma=busy_timeout(0)&_pragma=locking_mode(EXCLUSIVE)&_txlock=exclusive"))
	if err != nil {
		return nil, false, err
	}
	db.SetMaxOpenConns(1)
	tx, err := db.Begin()
	if err != nil {
		db.Close()
		var se *modsqlite.Error
		if errors.As(err, &se) && (se.Code()&0xff == sqliteBusy || se.Code()&0xff == sqliteLocked) {
			return nil, true, nil
		}
		return nil, false, err
	}
	l = &dropLock{db, tx}
	// A writer that takes no locks (gufi_sqlite3) may have begun since. A
	// log beside a db.db in WAL mode is this connection's now: none was
	// there, and no other connection has it open, as its lock says.
	if _, err := os.Lstat(f + "-journal"); err == nil {
		l.release()
		return nil, true, nil
	}
	return l, false, nil
}

// WhyBusy is why a folder whose db.db was being written keeps its own
// tables.
const WhyBusy = "the folder keeps its own tables: its db.db was being written"

// SQLite's primary result codes for a lock another holds.
const (
	sqliteBusy   = 5
	sqliteLocked = 6
)

// BusyNote says, in one line, that n folders were being written when their
// Studio tables were to be dropped, and keep them.
func BusyNote(n int) string {
	if n == 1 {
		return "1 folder was being written and was left; Write now takes it"
	}
	return fmt.Sprintf("%d folders were being written and were left; Write now takes them", n)
}
