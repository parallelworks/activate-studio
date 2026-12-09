package search

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// A query's SQL without running it (POST /api/query/sql), which the Query
// page shows for a saved query. gufi_query is a stand-in that prints nothing.
func querySQLEngine(t *testing.T) (e *Engine, bin, index string) {
	t.Helper()
	// Not t.TempDir: a query starts the registry's probe of the index in
	// the background, which can still be writing its record under ix when
	// the test ends, and t.TempDir's removal then fails the test.
	dir, err := os.MkdirTemp("", "querysql")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		deadline := time.Now().Add(2 * time.Second)
		for {
			err := os.RemoveAll(dir)
			if err == nil {
				return
			}
			if time.Now().After(deadline) {
				t.Errorf("remove %s: %v", dir, err)
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
	bin = filepath.Join(dir, "bin")
	kb, ix := filepath.Join(dir, "kb"), filepath.Join(dir, "ix")
	index = filepath.Join(ix, "gufi", "kb")
	for _, d := range []string{bin, kb, index} {
		os.MkdirAll(d, 0o755)
	}
	os.WriteFile(filepath.Join(bin, "gufi_query"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	// A built index has a db.db at its root; an empty folder is not indexed yet.
	os.WriteFile(filepath.Join(index, "db.db"), nil, 0o644)
	h := sha256.Sum256([]byte("single"))
	ud := filepath.Join(ix, "users", hex.EncodeToString(h[:])[:16])
	os.MkdirAll(ud, 0o755)
	os.WriteFile(filepath.Join(ud, "owner"), []byte("single"), 0o644)
	libs, _ := json.Marshal([]map[string]any{{
		"id": "u-proj", "label": "proj", "site": "cluster-a", "resource": "pw://alex/cluster-a", "sourceDir": "~/proj", "sourceRoot": nil,
		"indexRoot": "/c/idx/proj", "gufiBin": "/c/bin", "state": "ready", "run": nil, "error": nil, "builtAt": nil, "directories": 1, "files": 1, "scheduler": nil,
	}})
	os.WriteFile(filepath.Join(ud, "libraries.json"), libs, 0o644)
	getenv := func(k string) string {
		return map[string]string{"PW_API_KEY": "deployment-key", "PW_GATEWAY_URL": "https://platform.test/api/openai/v1"}[k]
	}
	// Nothing here runs on the cluster: its command is only shown.
	pool := remote.New(remote.Options{Getenv: getenv, IndexBase: ix, Spawn: func(site, key, command string) *exec.Cmd { return exec.Command("false") }})
	t.Cleanup(pool.Close)
	local := gufi.NewRunner(gufi.NewLocal(bin), nil, gufi.RunnerOptions{})
	reg := libraries.New(libraries.Options{KBRoot: kb, IndexBase: ix, GufiIndex: index, GufiBin: bin, Getenv: getenv, Runner: local, SSHSite: remote.SSHSite})
	return &Engine{Reg: reg, Keys: libraries.DeploymentKeys{Getenv: getenv}, Local: local, GufiBin: bin, GufiIndex: index, KBRoot: kb, IndexBase: ix,
		Pool: pool, Remote: &remote.Runners{Pool: pool}, Getenv: getenv}, bin, index
}

const savedBuilder = `"builder":{"source":"files","filters":[{"field":"extension","op":"eq","value":".PDF"}],"groupBy":"none","sort":"size","dir":"desc","limit":100,"subtree":"reports"}`

func TestQuerySQLShowsWhatARunRuns(t *testing.T) {
	e, bin, index := querySQLEngine(t)
	single := libraries.ViewerOf("")
	sqlOf := func(body string) *QuerySQL {
		t.Helper()
		r, err := e.QuerySQL(context.Background(), []byte(body), single, "kb")
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		return r
	}

	// A builder query: its five stages, with the filter, order and limit it was saved with.
	r := sqlOf(`{` + savedBuilder + `}`)
	var flags []string
	sql := map[string]string{}
	for _, s := range r.Stages {
		flags = append(flags, s.Flag)
		sql[s.Flag] = s.SQL
	}
	if !slices.Equal(flags, []string{"-I", "-K", "-E", "-J", "-G"}) {
		t.Errorf("stages %v", flags)
	}
	if sql["-I"] != "CREATE TABLE t (path TEXT, size INT64, mtime INT64);" {
		t.Errorf("-I %q", sql["-I"])
	}
	if !regexp.MustCompile(`^INSERT INTO t SELECT rpath\(sname, sroll\)\|\|'/'\|\|vrpentries\.name, size, mtime FROM vrpentries WHERE \(lower\(.*\) = 'pdf'\) ORDER BY size DESC LIMIT 100;$`).MatchString(sql["-E"]) {
		t.Errorf("-E %q", sql["-E"])
	}
	if sql["-G"] != "SELECT path, size, datetime(mtime, 'unixepoch') FROM agg ORDER BY size DESC LIMIT 100;" {
		t.Errorf("-G %q", sql["-G"])
	}
	if len(r.Commands) != 1 || r.Commands[0].Site != "" {
		t.Fatalf("commands %+v", r.Commands)
	}
	if c := r.Commands[0].Command; !strings.HasPrefix(c, gufi.ShellQuote(filepath.Join(bin, "gufi_query"))+` -n 8 -d $'\x1e' -a 1 -I 'CREATE TABLE t`) || !strings.HasSuffix(c, " "+gufi.ShellQuote(filepath.Join(index, "reports"))) {
		t.Errorf("command %s", c)
	}

	// A canned query and raw SQL.
	if g := sqlOf(`{"canned":"big_directories","n":7}`).Stages; g[len(g)-1].Flag != "-G" || g[len(g)-1].SQL != "SELECT path, files, bytes FROM agg ORDER BY bytes DESC LIMIT 7;" {
		t.Errorf("canned stages %+v", g)
	}
	raw := sqlOf(`{"sql":"SELECT name, size FROM vrpentries WHERE size > 10;"}`)
	if len(raw.Stages) != 1 || raw.Stages[0] != (gufi.Stage{Flag: "-E", SQL: "SELECT name, size FROM vrpentries WHERE size > 10;"}) {
		t.Errorf("raw stages %+v", raw.Stages)
	}
	if !regexp.MustCompile(` -E 'SELECT name, size FROM vrpentries WHERE size > 10;' \S+$`).MatchString(raw.Commands[0].Command) {
		t.Errorf("raw command %s", raw.Commands[0].Command)
	}
	_, err := e.QuerySQL(context.Background(), []byte(`{"sql":"DELETE FROM vrpentries"}`), single, "kb")
	var ae *apierr.Error
	if !errors.As(err, &ae) || ae.Status != 400 {
		t.Errorf("DELETE: %v", err)
	}

	// The command shown is the command a run of the same query records.
	for _, body := range []string{`{` + savedBuilder + `}`, `{"canned":"largest","n":5}`, `{"sql":"SELECT name FROM vrpentries;"}`} {
		var shown []string
		for _, c := range sqlOf(body).Commands {
			shown = append(shown, c.Command)
		}
		ctx, recorded := gufitrace.Start(context.Background(), "query")
		if _, err := e.QueryScope(ctx, []byte(body), single, "kb"); err != nil {
			t.Fatalf("run %s: %v", body, err)
		}
		var ran []string
		for _, c := range recorded() {
			ran = append(ran, c.Command)
		}
		if !slices.Equal(ran, shown) {
			t.Errorf("%s:\n ran   %q\n shown %q", body, ran, shown)
		}
	}
}

func TestQuerySQLOfALibraryOnACluster(t *testing.T) {
	e, _, _ := querySQLEngine(t)
	single := libraries.ViewerOf("")
	r, err := e.QuerySQL(context.Background(), []byte(`{`+savedBuilder+`,"library":"u-proj"}`), single, "kb")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Commands) != 1 || r.Commands[0].Site != "cluster-a" {
		t.Fatalf("commands %+v", r.Commands)
	}
	// Its own gufi_query and index, and four threads.
	if c := r.Commands[0].Command; !strings.HasPrefix(c, `/c/bin/gufi_query -n 4 -d $'\x1e' -a 1 `) || !strings.HasSuffix(c, " /c/idx/proj/reports") {
		t.Errorf("command %s", c)
	}
	// Every library at once: one command each.
	all, err := e.QuerySQL(context.Background(), []byte(`{"canned":"largest","n":5,"library":"all"}`), single, "kb")
	if err != nil {
		t.Fatal(err)
	}
	var sites []string
	for _, c := range all.Commands {
		sites = append(sites, c.Site)
	}
	if !slices.Equal(sites, []string{"", "cluster-a"}) {
		t.Errorf("sites %q", sites)
	}
}
