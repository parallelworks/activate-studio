package extdb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// oneVector embeds every query as the same unit vector.
type oneVector struct{ d int }

func (o oneVector) Present() bool { return true }
func (o oneVector) Embed(context.Context, []string) ([][]byte, error) {
	return [][]byte{vecOf(o.d)}, nil
}

// remoteEngine is the Studio's search over one library on another system
// whose index is tree there (a bash on this computer stands in for its
// session), with def's ext as the Studio keeps it.
func remoteEngine(t *testing.T, bin, tree string, ext *libraries.RemoteExt, query int) (*search.Engine, []libraries.Library) {
	t.Helper()
	return remoteEngineFor(t, bin, tree, func(d *libraries.UserDef) { d.Ext = ext }, query)
}

// remoteEngineFor is remoteEngine with the definition as edit leaves it.
func remoteEngineFor(t *testing.T, bin, tree string, edit func(*libraries.UserDef), query int) (*search.Engine, []libraries.Library) {
	t.Helper()
	dir := t.TempDir()
	ix, kb := filepath.Join(dir, "ix"), filepath.Join(dir, "kb")
	h := sha256.Sum256([]byte("single"))
	ud := filepath.Join(ix, "users", hex.EncodeToString(h[:])[:16])
	os.MkdirAll(ud, 0o755)
	os.MkdirAll(kb, 0o755)
	os.WriteFile(filepath.Join(ud, "owner"), []byte("single"), 0o644)
	yes := true
	def := libraries.UserDef{ID: "u-papers", Label: "Papers", Site: "cluster-a", SourceDir: "~", IndexRoot: &tree, GufiBin: &bin, State: "ready",
		FullText: &yes, Vectors: &yes}
	edit(&def)
	b, _ := json.Marshal([]libraries.UserDef{def})
	os.WriteFile(filepath.Join(ud, "libraries.json"), b, 0o644)
	getenv := func(k string) string {
		if k == "PW_API_KEY" {
			return "deployment-key"
		}
		return ""
	}
	pool := remote.New(remote.Options{Getenv: getenv, IndexBase: ix, Spawn: func(site, key, command string) *exec.Cmd {
		return exec.Command("bash", "-c", command)
	}})
	t.Cleanup(pool.Close)
	reg := libraries.New(libraries.Options{KBRoot: kb, IndexBase: ix, GufiIndex: filepath.Join(ix, "gufi", "kb"),
		GufiBin: filepath.Join(dir, "no-local-gufi"), Getenv: getenv, SSHSite: remote.SSHSite})
	e := &search.Engine{Reg: reg, Keys: libraries.DeploymentKeys{Getenv: getenv}, GufiBin: filepath.Join(dir, "no-local-gufi"),
		GufiIndex: filepath.Join(ix, "gufi", "kb"), KBRoot: kb, IndexBase: ix, Pool: pool, Remote: &remote.Runners{Pool: pool}, Getenv: getenv,
		Embed: oneVector{query}}
	libs, _, err := reg.Scope(context.Background(), []string{"u-papers"}, libraries.ViewerOf(""), "kb")
	if err != nil || len(libs) != 1 {
		t.Fatalf("scope: %v %v", libs, err)
	}
	return e, libs
}

// hitsOf are a search's hits as "name kinds".
func hitsOf(hs []search.ScopedHit) []string {
	var out []string
	for _, h := range hs {
		k := append([]string{}, h.Kinds...)
		sort.Strings(k)
		out = append(out, h.Name+" "+strings.Join(k, ","))
	}
	return out
}

// A library on another system converted there searches as before through
// the Studio's own search: by words from ext_bm25 and by meaning from
// ext_vectors, each file once, with no words or gvec table left to read;
// one written with its vectors kept reads them from gvec still.
func TestConvertedRemoteLibrarySearch(t *testing.T) {
	bin := convertBin(t)
	files := map[string]string{"heron.txt": "the heron colony nests by the river", "kestrel.txt": "kestrel survey of the moor", "sub/budget.txt": "budget for the river observatory"}
	vecs := map[string]int{"heron.txt": 3, "sub/budget.txt": 7}
	t.Setenv("STUDIO_EXTERNAL_DB_PATTERN", `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`)
	ctx := context.Background()
	for _, c := range []struct {
		name    string
		vectors bool
	}{{"text and vectors", true}, {"text alone", false}} {
		t.Run(c.name, func(t *testing.T) {
			src, tree := studioTree(t, bin, files, nil, vecs)
			// The model a build there names today.
			filepath.Walk(tree, func(p string, info os.FileInfo, err error) error {
				if err == nil && info.Name() == "db.db" {
					if out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), p, "UPDATE gvecmodel SET model = '"+search.ONNXModelID+"';").CombinedOutput(); err != nil {
						t.Fatalf("%v %s", err, out)
					}
				}
				return nil
			})
			rep, err := ConvertTree(ctx, tree, ConvertOptions{Dir: filepath.Join(t.TempDir(), ".extdb"), Source: src, GufiBin: bin, Vectors: c.vectors})
			if err != nil {
				t.Fatal(err)
			}
			ext := &libraries.RemoteExt{Format: rep.Format, Converted: true, VectorsKept: rep.VectorsKept, Files: rep.Files, Shards: rep.Shards, Vectors: rep.Vectors, Chunks: rep.Chunks}
			e, libs := remoteEngine(t, bin, tree, ext, 7)
			if !libs[0].ExtText || libs[0].ExtVectorsOnly != c.vectors {
				t.Fatalf("library %+v", libs[0])
			}
			words := hitsOf(e.SearchScope(ctx, libs, "kestrel", 10, search.ScopeOpts{DeadlineMs: -1}))
			if strings.Join(words, "|") != "kestrel.txt fts,name" {
				t.Errorf("words: %v", words)
			}
			river := hitsOf(e.SearchScope(ctx, libs, "river", 10, search.ScopeOpts{DeadlineMs: -1}))
			sort.Strings(river)
			if strings.Join(river, "|") != "budget.txt fts|heron.txt fts" {
				t.Errorf("words in two folders: %v", river)
			}
			// By meaning, near the budget's vector; with words too, the
			// budget is one hit found both ways.
			meaning := hitsOf(e.SearchScope(ctx, libs, "observatory", 10, search.ScopeOpts{Semantic: true, DeadlineMs: -1}))
			if len(meaning) == 0 || meaning[0] != "budget.txt fts,vector" {
				t.Errorf("meaning: %v", meaning)
			}
			names := map[string]int{}
			for _, h := range meaning {
				names[strings.Fields(h)[0]]++
			}
			for n, k := range names {
				if k != 1 {
					t.Errorf("%s %d times: %v", n, k, meaning)
				}
			}
		})
	}
}
