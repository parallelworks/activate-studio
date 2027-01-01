// Package kb is the knowledge base's files: the roots a request may reach,
// path resolution and its safety checks, listings and file contents, the
// file operations (move, copy, rename, delete, upload), previews, and
// labels. It ports server/src/kb.ts, move.ts, preview.ts, officePreview.ts,
// uploads.ts, tags.ts, tagsOverlay.ts and libraryLabels.ts, and the KB file
// routes of routes.ts (docs/GO-PORT.md, "KB files").
//
// The package's Go API (Roots, Resolve, ListDir, ReadFileContent, the
// operations, Tags, Indexer) is what other tracks call; the routes are
// registered by Register.
package kb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/staging"
)

// Roots are the directories the KB lives in, as config.ts names them.
type Roots struct {
	KBRoot    string // KB_ROOT: the main library's files
	IndexBase string // INDEX_BASE: the Studio's own state
	IndexDir  string // STUDIO_INDEX_DIR, else IndexBase: the index and its caches
	GufiIndex string // IndexDir/gufi/<basename of KBRoot>
	GufiBin   string
}

// RootsFrom are the roots of the server's configuration.
func RootsFrom(c config.Config) Roots {
	return Roots{KBRoot: c.KBRoot, IndexBase: c.IndexBase, IndexDir: c.IndexDir, GufiIndex: c.GufiIndex, GufiBin: c.GufiBin}
}

// ExtractCache is EXTRACT_CACHE: extracted text by KB path.
func (r Roots) ExtractCache() string { return filepath.Join(r.IndexDir, "extract") }

// ExtractPath is the extracted-text cache file of a KB-relative path.
func (r Roots) ExtractPath(rel string) string {
	return filepath.Join(r.ExtractCache(), ExtractRel(rel))
}

// ExtractRel is a KB-relative path's extract cache entry, relative to the
// cache: its folders as they are, and its name made by ExtractName.
func ExtractRel(rel string) string {
	i := strings.LastIndexAny(rel, "/"+string(filepath.Separator))
	return rel[:i+1] + ExtractName(rel[i+1:])
}

// nameMax is the longest name a directory entry takes, in bytes, on APFS,
// ext4 and most other file systems.
const nameMax = 255

// ExtractName is the name of a file's extract cache entry: <name>.txt, or,
// where that would not fit a directory entry, the name cut short with a
// hash of the whole of it.
func ExtractName(name string) string {
	if len(name)+len(".txt") <= nameMax {
		return name + ".txt"
	}
	sum := sha256.Sum256([]byte(name))
	tail := "~" + hex.EncodeToString(sum[:8]) + ".txt"
	cut := nameMax - len(tail)
	for cut > 0 && !utf8.RuneStart(name[cut]) {
		cut--
	}
	return name[:cut] + tail
}

// DropExtract removes a KB-relative path's extract cache entry.
func (r Roots) DropExtract(rel string) {
	os.Remove(r.ExtractPath(rel))
}

// Renderings is where what a library's files are shown as is kept: office
// documents as PDF (pdf), PDF pages as PNG (pages), meshed 3D models
// (models), each by the file's path. lib is the library's StateKey, and ""
// the main library, whose folder is beside the others' and not above them,
// so no path in one library leads to what is kept for another.
func (r Roots) Renderings(lib string) string {
	if lib == "" {
		return filepath.Join(r.IndexBase, renderingsDir, "main")
	}
	return filepath.Join(r.IndexBase, renderingsDir, "libraries", lib)
}

// renderingKinds are the folders of a library's renderings, one a kind.
var renderingKinds = []string{"office", "pages", "models"}

// rendering is where one kind is kept of the file or folder at rel in lib.
// A rel that climbs stays in the folder.
func (r Roots) rendering(lib, kind, rel string) string {
	return filepath.Join(r.Renderings(lib), kind, filepath.Clean("/"+filepath.ToSlash(rel)))
}

// ModelCachePath is the mesh kept of a 3D model at rel in lib.
func (r Roots) ModelCachePath(lib, rel string) string { return r.rendering(lib, "models", rel+".mdl") }

// RemoveFolderRenderings drops what is kept of everything in a folder of
// the main library.
func (r Roots) RemoveFolderRenderings(rel string) { r.RemoveFolderRenderingsIn("", rel) }

// RemoveFolderRenderingsIn is RemoveFolderRenderings in the library lib
// (its StateKey).
func (r Roots) RemoveFolderRenderingsIn(lib, rel string) {
	for _, kind := range renderingKinds {
		os.RemoveAll(r.rendering(lib, kind, rel))
	}
}

// Error is a KbError: a status and a message the client sees.
func Error(status int, format string, a ...any) error { return apierr.New(status, format, a...) }

// Suffix sets and limits of config.ts.
var (
	ExcludeDirs = set(".git", "node_modules", ".venv", "venv", "__pycache__", "dist", "build",
		".cache", ".pytest_cache", "screenshots", ".ipynb_checkpoints")
	// ExcludeFileSuffixes are what compilers leave beside the sources.
	ExcludeFileSuffixes = []string{".pyc", ".so", ".o"}
	TextSuffixes        = set(".md", ".txt", ".py", ".sh", ".yaml", ".yml", ".json", ".csv", ".tsv", ".xml",
		".html", ".css", ".js", ".ts", ".tsx", ".svg", ".toml", ".cfg", ".ini", ".def", ".mjs", ".sql",
		".log", ".conf", ".env", ".service")
	ExtractedSuffixes = set(".pdf", ".docx", ".pptx", ".xlsx", ".doc", ".ppt", ".xls", ".odt", ".odp", ".ods")
	ImageSuffixes     = set(".png", ".jpg", ".jpeg", ".gif", ".webp")
	ModelSuffixes     = set(".stl", ".step", ".stp")
	// VisibleDotDirs are dot directories the Library shows anyway.
	VisibleDotDirs = set(".agents")
)

// MaxPreviewBytes is MAX_PREVIEW_BYTES.
const MaxPreviewBytes = 512 * 1024

// ProvenancePrefix opens extracted text that downmark converted
// (preextract.ts).
const ProvenancePrefix = "<!-- extracted by downmark "

// StampPrefix opens the line an extract cache entry carries, naming the
// size, mtime, ctime and SHA-256 its source had when the entry was read.
// A downmark entry carries it after the provenance line; another entry
// carries it as its first line. It is metadata, not content: the readers
// skip it and a rewritten entry carries exactly one.
const StampPrefix = "<!-- studio source "

// StampEnd closes the stamp line.
const StampEnd = " -->"

func set(v ...string) map[string]bool {
	m := make(map[string]bool, len(v))
	for _, s := range v {
		m[s] = true
	}
	return m
}

// Kinds of entries, as KbEntry['kind'].
const (
	KindText      = "text"
	KindExtracted = "extracted"
	KindImage     = "image"
	KindModel     = "model"
	KindBinary    = "binary"
	KindDir       = "dir"
)

// ExtName is path.extname: the suffix from the last dot of the base name,
// "" for a name with no dot or only a leading one.
func ExtName(p string) string {
	// Node's posix extname, scanned from the end.
	startDot, startPart, end, pre := -1, 0, -1, 0
	matchedSlash := true
	for i := len(p) - 1; i >= 0; i-- {
		c := p[i]
		if c == '/' {
			if !matchedSlash {
				startPart = i + 1
				break
			}
			continue
		}
		if end == -1 {
			matchedSlash = false
			end = i + 1
		}
		if c == '.' {
			if startDot == -1 {
				startDot = i
			} else if pre != 1 {
				pre = 1
			}
		} else if startDot != -1 {
			pre = -1
		}
	}
	if startDot == -1 || end == -1 || pre == 0 || (pre == 1 && startDot == end-1 && startDot == startPart+1) {
		return ""
	}
	return p[startDot:end]
}

// Classify is kb.ts's classify.
func Classify(name string, isDir bool) string {
	if isDir {
		return KindDir
	}
	ext := strings.ToLower(ExtName(name))
	switch {
	case TextSuffixes[ext]:
		return KindText
	case ExtractedSuffixes[ext]:
		return KindExtracted
	case ImageSuffixes[ext]:
		return KindImage
	case ModelSuffixes[ext]:
		return KindModel
	}
	return KindBinary
}

// LockFile says whether name is an Office (~$name) or LibreOffice
// (.~lock.name#) lock file: a few bytes saying who has a document open,
// there only while it is. Like the Studio's own files still arriving, it
// is not listed in the Library, not indexed, and not looked at for changes.
func LockFile(name string) bool {
	return strings.HasPrefix(name, "~$") || strings.HasPrefix(name, ".~lock.")
}

// Excluded is kb.ts's excluded: machinery directories and build outputs,
// what is still arriving, and editors' lock files (LockFile).
func Excluded(name string, isDir bool) bool {
	if staging.Name(name) {
		return true
	}
	if isDir {
		return ExcludeDirs[name]
	}
	if LockFile(name) {
		return true
	}
	low := strings.ToLower(name)
	for _, s := range ExcludeFileSuffixes {
		if strings.HasSuffix(low, s) {
			return true
		}
	}
	return false
}

// HiddenName is kb.ts's hiddenName: a dot entry other than the persona
// library.
func HiddenName(name string) bool {
	return strings.HasPrefix(name, ".") && name != "." && !VisibleDotDirs[name]
}

// Resolve is kb.ts's resolveKb: a client's relative path inside base (the
// main library's folder unless a library's own root is given), refused
// with 400 when it leaves base, and with 403 when a link in it leads where
// the library may not (internal/reach). What is read or written is judged
// again as it is opened.
func Resolve(rel, base string) (string, error) {
	abs, err := resolvePath(rel, base)
	if err == nil {
		err = reach.Check(base, abs)
	}
	if err != nil {
		return "", err
	}
	return abs, nil
}

// ResolveShared is Resolve in the shared library's folder (base) for a
// request or tool call: refused where ctx may not reach the shared library
// (internal/foldergate), on being whether the setting is on.
func ResolveShared(ctx context.Context, on bool, rel, base string) (string, error) {
	if err := foldergate.Require(ctx, on); err != nil {
		return "", err
	}
	return Resolve(rel, base)
}

// resolvePath is Resolve without a look at what is there.
func resolvePath(rel, base string) (string, error) {
	cleaned := strings.TrimLeft(rel, "/")
	abs := jsResolve(base, cleaned)
	if abs != base && !strings.HasPrefix(abs, base+string(filepath.Separator)) {
		return "", Error(400, "path escapes the knowledge base root")
	}
	// A file still arriving has no name here yet.
	if staging.In(filepath.ToSlash(abs[len(base):])) {
		return "", Error(404, "not found")
	}
	return abs, nil
}

// InRoot is abs, a path Resolve answered, by its path in base; rel where
// that cannot be said.
func InRoot(abs, base, rel string) string {
	if in, err := filepath.Rel(jsResolve(base, ""), abs); err == nil && filepath.IsLocal(in) {
		return filepath.ToSlash(in)
	}
	return rel
}

// jsResolve is path.resolve(base, rel) for an absolute base: rel joined
// and normalized, no trailing slash. A relative base is taken from the
// working directory, as Node does.
func jsResolve(base, rel string) string {
	if strings.HasPrefix(rel, "/") {
		return filepath.Clean(rel)
	}
	if !filepath.IsAbs(base) {
		if wd, err := os.Getwd(); err == nil {
			base = filepath.Join(wd, base)
		}
	}
	return filepath.Clean(base + "/" + rel)
}

// trimSlashes is rel.replace(/^\/+|\/+$/g, ”).
func trimSlashes(s string) string { return strings.Trim(s, "/") }

// protected is the check every mutation runs on each part of a path: no
// machinery directory and nothing hidden.
func protected(rel string) bool {
	for _, part := range strings.Split(rel, "/") {
		if ExcludeDirs[part] || strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}
