package index

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
)

// Links of the main library that lead outside it (internal/reach): the
// folders its administrators let them lead to, those not opened, and the
// index brought in step when either changes.

// linksFile is app.LinksFile.
type linksFile struct {
	Folders []string `json:"folders"`
	// Applied is the rule the index was last brought in step with
	// (reach.Rule).
	Applied string `json:"applied,omitempty"`
}

var linksFileMu sync.Mutex

// changeLinks changes app.LinksFile.
func (ix *Indexer) changeLinks(change func(f *linksFile)) error {
	linksFileMu.Lock()
	defer linksFileMu.Unlock()
	f := ix.readLinks()
	change(&f)
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(ix.P.IndexBase, 0o755); err != nil {
		return err
	}
	file := filepath.Join(ix.P.IndexBase, app.LinksFile)
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

func (ix *Indexer) readLinks() linksFile {
	var f linksFile
	if b, err := os.ReadFile(filepath.Join(ix.P.IndexBase, app.LinksFile)); err == nil {
		_ = json.Unmarshal(b, &f)
	}
	return f
}

// Link is a link of the main library that leads outside it.
type Link struct {
	Path string `json:"path"`
	// Target is what the link holds.
	Target string `json:"target"`
	// Own: it leads to the Studio's own files, which no list lets through.
	Own     bool `json:"own,omitempty"`
	refused bool
	// text: its folder's index may hold its text, as it leads to no folder,
	// or to nothing that is there now.
	text bool
	// changed: it is not the link that was indexed, so its folder's index
	// may hold the text of where it led.
	changed bool
}

// outsideLinks are the links the index names that lead outside the main
// library, or to the Studio's own files in it, and those changed since.
func (ix *Indexer) outsideLinks(ctx context.Context) ([]Link, error) {
	if !exists(filepath.Join(ix.P.GufiIndex, "db.db")) || ix.App == nil || ix.App.Gufi == nil {
		return nil, nil
	}
	res, err := ix.App.Gufi.Run(ctx, gufi.Command{Tool: gufi.ToolQuery, Args: []string{"-n", strconv.Itoa(min(max(runtime.NumCPU(), 1), 16)), "-d", gufi.Delim,
		"-E", "SELECT rpath(sname, sroll, name), linkname FROM vrpentries WHERE type = 'l';", ix.P.GufiIndex}})
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 && len(res.Stdout) == 0 {
		return nil, gufi.RawError(string(res.Stdout), res.Stderr)
	}
	var out []Link
	for _, row := range gufi.ParseRows(string(res.Stdout), 2) {
		rel := ix.History.kbRel(row[0])
		if rel == "" {
			continue
		}
		abs := filepath.Join(ix.P.KBRoot, filepath.FromSlash(rel))
		if !sameLink(abs, row[1]) {
			out = append(out, Link{Path: rel, changed: true})
			continue
		}
		no := reach.Check(ix.P.KBRoot, abs)
		l := Link{Path: rel, refused: reach.Refused(no), Own: errors.Is(no, reach.ErrOwn)}
		if !l.refused && !reach.Outside(ix.P.KBRoot, abs) {
			continue
		}
		if l.Target, err = os.Readlink(abs); err != nil {
			continue
		}
		st, err := os.Stat(abs)
		l.text = err != nil || !st.IsDir()
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b Link) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

// sameLink says whether there is a link at abs that leads to target, and
// not by way of another link, which may have changed.
func sameLink(abs, target string) bool {
	to, err := os.Readlink(abs)
	if err != nil || to != target {
		return false
	}
	if !filepath.IsAbs(to) {
		to = filepath.Join(filepath.Dir(abs), to)
	}
	st, err := os.Lstat(to)
	return err != nil || st.Mode()&fs.ModeSymlink == 0
}

// applyLinks brings the index in step with the rule links are opened by,
// where it changed since the index was last written: the folders with links
// that lead outside are indexed again, whole, so the text of a link not
// opened goes and that of one now opened comes.
func (ix *Indexer) applyLinks(ctx context.Context) error {
	was, now := ix.readLinks().Applied, reach.Rule()
	if was == now {
		return nil
	}
	links, err := ix.outsideLinks(ctx)
	if err != nil {
		return err
	}
	var folders []string
	for _, l := range links {
		if l.refused || l.changed {
			ix.dropDrawn(l.Path)
		}
		// Before there was a rule every link was followed.
		if !l.changed && (!l.text || was == "" && !l.refused) {
			continue
		}
		if l.refused || l.changed {
			os.Remove(extract.CacheFile(ix.P.ExtractCache, l.Path))
		}
		dir := path.Dir(l.Path)
		if dir == "." {
			dir = ""
		}
		if !slices.Contains(folders, dir) {
			folders = append(folders, dir)
		}
	}
	var trees []string
	if was == "" {
		for _, rel := range reach.OwnIn(ix.P.KBRoot) {
			at := filepath.Join(ix.P.GufiIndex, rel)
			switch st, err := os.Lstat(filepath.Join(ix.P.KBRoot, rel)); {
			case exists(filepath.Join(at, "db.db")):
				trees = append(trees, at)
			case err != nil || st.IsDir() || !exists(filepath.Join(filepath.Dir(at), "db.db")):
				continue
			default:
				os.Remove(extract.CacheFile(ix.P.ExtractCache, filepath.ToSlash(rel)))
				ix.dropDrawn(filepath.ToSlash(rel))
				dir := filepath.ToSlash(filepath.Dir(rel))
				if dir == "." {
					dir = ""
				}
				if !slices.Contains(folders, dir) {
					folders = append(folders, dir)
				}
			}
		}
	}
	applied := func() error { return ix.changeLinks(func(f *linksFile) { f.Applied = now }) }
	if len(folders)+len(trees) == 0 {
		return applied()
	}
	_, err = ix.enqueue("folder", "", "Updating the folders with links that lead outside the library", func(c *jobCtx) error {
		c.whole = true
		var failed error
		for _, tree := range trees {
			if rel, err := filepath.Rel(ix.P.GufiIndex, tree); err == nil {
				failed = errors.Join(failed, rmTree(filepath.Join(ix.P.ExtractCache, rel)))
			}
			failed = errors.Join(failed, rmTree(tree))
		}
		for _, dir := range folders {
			if c.aborted() {
				return ErrCancelled
			}
			at := filepath.Join(ix.P.GufiIndex, dir)
			if !exists(filepath.Join(at, "db.db")) {
				continue
			}
			// No folder of the library any more: a sync would take it out
			// of the index.
			if st, err := reach.Lstat(ix.P.KBRoot, filepath.Join(ix.P.KBRoot, dir)); dir != "" && (errors.Is(err, fs.ErrNotExist) || reach.Refused(err) || err == nil && !st.IsDir()) {
				failed = errors.Join(failed, rmTree(at), rmTree(filepath.Join(ix.P.ExtractCache, dir)))
				ix.afterChange(dir)
				continue
			}
			if err := c.indexAlone(dir); err != nil {
				failed = errors.Join(failed, fmt.Errorf("%s: %w", dir, err))
			}
		}
		if failed != nil {
			return failed
		}
		return applied()
	}, "links:"+now)
	return err
}

// dropDrawn removes what the file or folder at rel was drawn as: its pages
// and its mesh.
func (ix *Indexer) dropDrawn(rel string) {
	roots := kb.Roots{KBRoot: ix.P.KBRoot, IndexBase: ix.P.IndexBase}
	(&kb.Previews{Roots: roots}).RemovePreview(rel)
	os.Remove(roots.ModelCachePath("", rel))
	roots.RemoveFolderRenderings(rel)
}

// linksShown is how many links GET /api/index/links names.
const linksShown = 200

func (ix *Indexer) registerLinks(mux *http.ServeMux, wrap func(func(http.ResponseWriter, *http.Request) error) http.HandlerFunc) {
	answer := func(w http.ResponseWriter, r *http.Request) error {
		p, _ := reach.Current()
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		links, err := ix.outsideLinks(ctx)
		if err != nil {
			return err
		}
		refused := []Link{}
		n := 0
		for _, l := range links {
			if l.refused {
				if n++; n <= linksShown {
					refused = append(refused, l)
				}
			}
		}
		folders := p.Allow
		if folders == nil {
			folders = []string{}
		}
		w.Header().Set("Cache-Control", "no-store")
		return writeOK(w, ordered{{"held", p.Hold}, {"folders", folders}, {"count", n}, {"refused", refused}}.Map())
	}
	admin := func(h func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
		return wrap(func(w http.ResponseWriter, r *http.Request) error {
			if err := ix.requireAdmin(r); err != nil {
				return err
			}
			return h(w, r)
		})
	}
	mux.HandleFunc("GET /api/index/links", admin(answer))
	mux.HandleFunc("PUT /api/index/links", admin(func(w http.ResponseWriter, r *http.Request) error {
		list, ok := readBody(r)["folders"].([]any)
		if !ok {
			return apierr.New(400, "folders: a list of folders on the Studio's host")
		}
		folders := []string{}
		for _, v := range list {
			s, ok := v.(string)
			if !ok {
				return apierr.New(400, "folders: a list of folders on the Studio's host")
			}
			if s = strings.TrimSpace(s); s == "" {
				continue
			}
			p, err := reach.Place(s)
			if err != nil {
				return err
			}
			if !slices.Contains(folders, p) {
				folders = append(folders, p)
			}
		}
		if err := ix.changeLinks(func(f *linksFile) { f.Folders = folders }); err != nil {
			return err
		}
		reach.SetAllow(folders)
		ix.App.Log.Info("the folders links of the main library may lead to were changed", "folders", strings.Join(folders, ", "))
		if err := ix.applyLinks(context.WithoutCancel(r.Context())); err != nil {
			ix.Log.Write("index: links that lead outside the library: " + err.Error())
		}
		return answer(w, r)
	}))
}
