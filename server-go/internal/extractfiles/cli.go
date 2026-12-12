package extractfiles

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/parallelworks/activate-studio/server-go/internal/extdb"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/cli"
)

const usage = `usage: index-extract <command> [options]

commands:
  files    read the files of a list and write their text to an extraction artifact
  vectors  give each chunk of an extraction artifact a vector, with gufi_sqlite3 and a GGUF model
  spread   put the records of extraction artifacts into a spread tree
  shards   write each folder's permission shards of an index from a spread tree
  schema   print the SQL of the tables the artifact and the index's external databases hold

index-extract files --list FILE|- --out ARTIFACT.db [--prefix ext|studio] [--root DIR | --rclone REMOTE:PATH | --socket PATH] [--strip PREFIX] [--delim D]
  [--extra-info S] [--shard K/N] [--retry] [--max-size BYTES] [--extract-cache DIR] [--jobs N] [--progress]
  [--no-ocr] [--no-documents] [--pdf-reader auto|pdftotext|pypdf] [--soffice PATH]
  [--extractors FILE] [--report FILE]
index-extract vectors --artifact ARTIFACT.db --model FILE.gguf [--gufi-sqlite3 PATH] [--model-name NAME] [--dims N] [--max-chars N] [--pooling mean|cls]
index-extract spread --spread DIR --fsid NAME [--prefix ext|studio] ARTIFACT.db...
index-extract shards --spread DIR --fsid NAME --index DIR [--prefix ext|studio] [--extra-info S] [--gufi-sqlite3 PATH]

--prefix chooses the format. ext (the default) writes GUFI's common
external database schema as GUFI main's queries read it (ext_ur.db,
ext_gr.db, ext_or.db, ext_<uid>_<gid>.db, ext_vectors with --gufi-sqlite3,
a spread tree under ext/), and extra_info qualifies each inode with its
file system. Give files --extra-info, or set STUDIO_FSID, to the site's
own id of the file system, so every run and every node keys its files the
same way. Without either, files uses for a file system many computers
mount (NFS, Lustre, GPFS, BeeGFS, CephFS) what is mounted
(server:/export), for a disk of this computer its name and the mount
point of the files (host:/mnt/data), and for --rclone the remote and path;
--socket needs --extra-info. shards copies the records of --extra-info, by
default --fsid. studio is the Studio's older format, kept for libraries
the Studio has not converted: studio_XX_<uid>_<gid>.db shards, a spread
tree under studio/, and an empty extra_info by default.
`

// Main is the index-extract command: args without the program name; the
// exit status is 0, 1 when the run failed, 2 for a bad command line.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "files":
		return filesMain(args[1:], stdin, stdout, stderr)
	case "spread", "shards":
		return loadMain(args[0], args[1:], stdout, stderr)
	case "vectors":
		return vectorsMain(args[1:], stdout, stderr)
	case "schema":
		fmt.Fprint(stdout, extdb.Schema)
		return 0
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "index-extract: unknown command %q\n%s", args[0], usage)
	return 2
}

func filesMain(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("index-extract files", flag.ContinueOnError)
	fs.SetOutput(stderr)
	list := fs.String("list", "-", "the file list, - for standard input: one line per file, inode, mtime, size and path")
	out := fs.String("out", "", "the extraction artifact to write (made if missing; a run goes on from what it holds)")
	root := fs.String("root", "", "the folder a relative path is found in (default: the working directory)")
	strip := fs.String("strip", "", "a leading path to remove from each listed path, such as the index's top folder")
	delim := fs.String("delim", `\x1e`, "the list's column separator (GUFI's default)")
	extra := fs.String("extra-info", "", "the extra_info written with every record: the site's id of the files' file system (default: STUDIO_FSID, else the file system's own; with --prefix studio, empty; see below)")
	prefix := fs.String("prefix", extdb.Prefix, "the format: ext (GUFI's common external database schema) or studio (the Studio's older format, for libraries it has not converted)")
	shard := fs.String("shard", "", "K/N: read only the files whose inode modulo N is K, as one job of an array of N")
	retry := fs.Bool("retry", false, "read again every file the artifact holds without text (skipped, empty, missing, changed or failed)")
	cache := fs.String("extract-cache", "", "an extract cache to use and keep (default: a temporary one)")
	rcloneRoot := fs.String("rclone", "", "read the files from this rclone remote and path (store:bucket/prefix) instead of a folder: one request for each object")
	rcloneBin := fs.String("rclone-bin", "rclone", "with --rclone: the rclone program")
	rcloneConf := fs.String("rclone-config", "", "with --rclone: an rclone configuration file (default: rclone's own)")
	socket := fs.String("socket", "", "read the files from the program that listens on this unix socket instead of a folder: one request for each object")
	maxSize := fs.Int64("max-size", 0, "leave unread, as skipped, a file listed as larger than this many bytes (0: no limit)")
	ef := cli.AddExtractorFlags(fs)
	progress := fs.Bool("progress", false, "print @progress lines on stdout")
	report := fs.String("report", "", "also write the summary to this JSON file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *out == "" || fs.NArg() > 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	if err := checkPrefix(*prefix); err != nil {
		fmt.Fprintln(stderr, "index-extract:", err)
		return 2
	}
	d, err := ParseDelim(*delim)
	if err != nil {
		fmt.Fprintln(stderr, "index-extract:", err)
		return 2
	}
	var sh Shard
	if *shard != "" {
		if sh, err = ParseShard(*shard); err != nil {
			fmt.Fprintln(stderr, "index-extract:", err)
			return 2
		}
	}
	in, total := stdin, -1
	if *list != "-" {
		f, err := os.Open(*list)
		if err != nil {
			fmt.Fprintln(stderr, "index-extract:", err)
			return 2
		}
		defer f.Close()
		in = f
		if *progress {
			total = countLines(*list)
		}
	}
	extraSet := false
	fs.Visit(func(f *flag.Flag) { extraSet = extraSet || f.Name == "extra-info" })
	var src Source = Local{Root: *root, Strip: *strip}
	ext := !extdb.Legacy(*prefix)
	if ext && !extraSet && *socket != "" {
		// What the program behind the socket reads is not a file system
		// of this computer, so nothing here names it.
		fmt.Fprintln(stderr, "index-extract: with --socket, give --extra-info, the id of what the socket reads")
		return 2
	}
	if ext && !extraSet && *rcloneRoot == "" {
		// The file system of the first listed file, or of --root.
		br := bufio.NewReaderSize(in, 1<<16)
		in = br
		where := *root
		if line, _ := br.Peek(1 << 15); len(line) > 0 {
			if i := bytes.IndexByte(line, '\n'); i >= 0 {
				line = line[:i]
			}
			if e, err := ParseLine(string(line), d); err == nil {
				p := stripPath(e.Path, *strip)
				if !filepath.IsAbs(p) {
					p = filepath.Join(*root, filepath.FromSlash(p))
				}
				where = filepath.Dir(p)
			}
		}
		if where == "" {
			where = "."
		}
		*extra = extdb.Fsid(where)
	}
	if *rcloneRoot != "" {
		if *root != "" {
			fmt.Fprintln(stderr, "index-extract: --root and --rclone name two places to read from; give one")
			return 2
		}
		r, err := ParseRcloneRoot(*rcloneRoot)
		if err != nil {
			fmt.Fprintln(stderr, "index-extract:", err)
			return 2
		}
		src = Rclone{Bin: *rcloneBin, Root: r, Config: *rcloneConf, Strip: *strip, Tmp: filepath.Dir(*out)}
		if ext && !extraSet {
			*extra = "rclone:" + r
		}
	}
	if *socket != "" {
		if *root != "" || *rcloneRoot != "" {
			fmt.Fprintln(stderr, "index-extract: --socket, --root and --rclone each name a place to read from; give one")
			return 2
		}
		src = NewSocket(*socket, *strip, filepath.Dir(*out))
	}
	x, rc := ef.Extractor(stderr)
	if x == nil {
		return rc
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var mu sync.Mutex
	o := Options{
		List: in, Total: total, Delim: d,
		Source: src, Strip: *strip, MaxSize: *maxSize,
		ExtraInfo: *extra, Prefix: *prefix, Shard: sh, Out: *out, Retry: *retry, Cache: *cache, Jobs: ef.Jobs(),
		Log: func(s string) { mu.Lock(); fmt.Fprintln(stderr, s); mu.Unlock() },
	}
	if *progress {
		o.Progress = func(done, total int, b int64) {
			line, _ := json.Marshal(map[string]any{"phase": "files", "done": done, "total": total, "bytes": b})
			mu.Lock()
			fmt.Fprintf(stdout, "@progress %s\n", line)
			mu.Unlock()
		}
	}
	s, err := Run(ctx, x, o)
	b, _ := json.Marshal(s)
	mu.Lock()
	fmt.Fprintf(stdout, "%s\n", b)
	mu.Unlock()
	if *report != "" {
		if werr := os.WriteFile(*report, b, 0o644); werr != nil && err == nil {
			err = werr
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "index-extract:", err)
		return 1
	}
	if s.Stopped {
		return 1
	}
	return 0
}

// checkPrefix refuses a --prefix that is neither format, so a misspelt
// one is not taken for GUFI's.
func checkPrefix(p string) error {
	if p != extdb.Prefix && p != extdb.LegacyPrefix {
		return fmt.Errorf("--prefix %q: give ext (GUFI's format) or studio (the Studio's older one)", p)
	}
	return nil
}

// countLines is a list file's line count, for progress; -1 when it
// cannot be read.
func countLines(file string) int {
	f, err := os.Open(file)
	if err != nil {
		return -1
	}
	defer f.Close()
	n := 0
	r := bufio.NewReaderSize(f, 1<<20)
	buf := make([]byte, 1<<20)
	last := byte('\n')
	for {
		k, err := r.Read(buf)
		n += bytes.Count(buf[:k], []byte{'\n'})
		if k > 0 {
			last = buf[k-1]
		}
		if err != nil {
			break
		}
	}
	if last != '\n' {
		n++
	}
	return n
}

// loadMain is the spread and shards commands.
func loadMain(cmd string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("index-extract "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	top := fs.String("spread", "", "the spread tree's top folder")
	fsid := fs.String("fsid", "", "the name of the file system or store the records are of, a folder of the spread tree")
	prefix := fs.String("prefix", extdb.Prefix, "the prefix family and format: ext (GUFI's common external database schema) or studio (the Studio's older format, for libraries it has not converted)")
	index := fs.String("index", "", "shards: the index whose folders get the shards")
	extra := fs.String("extra-info", "", "shards: the extra_info of the records to copy (default: --fsid; with --prefix studio, empty)")
	gufiSqlite3 := fs.String("gufi-sqlite3", "", "shards: gufi_sqlite3, to give the shards ext_vectors from the vectors in the spread tree")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := checkPrefix(*prefix); err != nil {
		fmt.Fprintln(stderr, "index-extract:", err)
		return 2
	}
	extraSet := false
	fs.Visit(func(f *flag.Flag) { extraSet = extraSet || f.Name == "extra-info" })
	if !extraSet && !extdb.Legacy(*prefix) {
		*extra = *fsid
	}
	s := extdb.Spread{Top: *top, Prefix: *prefix, Fsid: *fsid}
	if err := s.Check(); err != nil {
		fmt.Fprintln(stderr, "index-extract:", err)
		return 2
	}
	var out any
	switch cmd {
	case "spread":
		if fs.NArg() == 0 {
			fmt.Fprint(stderr, usage)
			return 2
		}
		var total extdb.SpreadStats
		for _, a := range fs.Args() {
			st, err := extdb.LoadSpread(s, a)
			total.Files += st.Files
			total.Chunks += st.Chunks
			total.Vectors += st.Vectors
			total.DBs += st.DBs
			if err != nil {
				fmt.Fprintf(stderr, "index-extract: %s: %v\n", a, err)
				return 1
			}
		}
		out = total
	case "shards":
		if *index == "" || fs.NArg() > 0 {
			fmt.Fprint(stderr, usage)
			return 2
		}
		st, err := extdb.FillShardsWith(s, *index, *extra, extdb.ShardOptions{GufiSqlite3: *gufiSqlite3})
		if err != nil {
			fmt.Fprintln(stderr, "index-extract:", err)
			return 1
		}
		out = st
	}
	b, _ := json.Marshal(out)
	fmt.Fprintf(stdout, "%s\n", b)
	return 0
}

// vectorsMain is the vectors command.
func vectorsMain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("index-extract vectors", flag.ContinueOnError)
	fs.SetOutput(stderr)
	artifact := fs.String("artifact", "", "the extraction artifact whose chunks get vectors")
	bin := fs.String("gufi-sqlite3", "gufi_sqlite3", "gufi_sqlite3, with sqlite-vec and sqlite-lembed")
	model := fs.String("model", "", "the GGUF embedding model")
	name := fs.String("model-name", extdb.DefaultModelName, "the name the vectors carry (vector_model_name)")
	dims := fs.Int("dims", 384, "the model's dimensions")
	maxChars := fs.Int("max-chars", 800, "the model's window: the most characters one passage of a chunk reads; a longer chunk is embedded as several passages")
	pooling := fs.String("pooling", "mean", "how token states become the vector, mean or cls (a model that declares none is loaded from a copy that declares it)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *artifact == "" || *model == "" || fs.NArg() > 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	e := extdb.Embedder{GufiSqlite3: *bin, Model: *model, ModelName: *name, Dims: *dims, MaxChars: *maxChars, Pooling: *pooling}
	st, err := e.EmbedArtifact(ctx, *artifact)
	b, _ := json.Marshal(st)
	fmt.Fprintf(stdout, "%s\n", b)
	if err != nil {
		fmt.Fprintln(stderr, "index-extract:", err)
		return 1
	}
	return 0
}
