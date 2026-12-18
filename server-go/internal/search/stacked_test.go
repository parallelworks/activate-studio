package search

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// Libraries on one host are searched in one remote gufi_query with their
// index roots stacked, so a search across them is one round trip; a
// library on another host gets its own. Each hit goes back to its own
// library, and a host that fails names its libraries and leaves the rest.
func TestLibrariesOnOneHostShareOneRemoteQuery(t *testing.T) {
	dir := t.TempDir()
	ix, kb, home := filepath.Join(dir, "ix"), filepath.Join(dir, "kb"), filepath.Join(dir, "home")
	bin := filepath.Join(home, "gufi", "bin")
	runs := filepath.Join(dir, "runs.log")
	for _, d := range []string{ix, kb, bin, filepath.Join(home, "idx", "a"), filepath.Join(home, "idx", "b"), filepath.Join(home, "idx", "c")} {
		os.MkdirAll(d, 0o755)
	}
	// One line per run with its index roots; a name row for each root given,
	// except on the broken host, whose gufi_query fails.
	os.WriteFile(filepath.Join(bin, "gufi_query"), []byte(`#!/bin/sh
R=$(printf '\036')
row() { printf '%s' "$1"; shift; for c in "$@"; do printf '%s%s' "$R" "$c"; done; printf '\n'; }
roots=""
for a in "$@"; do case "$a" in "$HOME"/idx/*) roots="$roots $(basename "$a")" ;; esac; done
echo "$roots" >> '`+runs+`'
case "$roots" in *c*) echo "Error: cannot open database" >&2; exit 1 ;; esac
case "$*" in
  *"SELECT 'n', "*)
    for a in "$@"; do case "$a" in "$HOME"/idx/*) b=$(basename "$a"); row n 2 "$a/notes/$b-plan.md" "$b-plan.md" 7 1700000000 "" ;; esac; done ;;
esac
`), 0o755)
	h := sha256.Sum256([]byte("single"))
	ud := filepath.Join(ix, "users", hex.EncodeToString(h[:])[:16])
	os.MkdirAll(ud, 0o755)
	os.WriteFile(filepath.Join(ud, "owner"), []byte("single"), 0o644)
	def := func(id, label, site, n string) map[string]any {
		return map[string]any{"id": id, "label": label, "site": site, "resource": "pw://u/" + site, "sourceDir": "~",
			"sourceRoot": filepath.Join(home, "src", n), "indexRoot": filepath.Join(home, "idx", n), "gufiBin": bin, "state": "ready",
			"run": nil, "error": nil, "builtAt": nil, "directories": 1, "files": 1, "scheduler": nil}
	}
	// a and b share a host; c is on another, which fails.
	b, _ := json.Marshal([]any{def("u-a", "Library A", "cluster-1", "a"), def("u-b", "Library B", "cluster-1", "b"), def("u-c", "Library C", "cluster-2", "c")})
	os.WriteFile(filepath.Join(ud, "libraries.json"), b, 0o644)
	getenv := func(k string) string {
		return map[string]string{"PW_API_KEY": "deployment-key", "PW_GATEWAY_URL": "https://platform.test/api/openai/v1"}[k]
	}
	pool := remote.New(remote.Options{Getenv: getenv, IndexBase: ix, Spawn: func(site, key, command string) *exec.Cmd {
		c := exec.Command("bash", "-c", command)
		c.Env = append(os.Environ(), "HOME="+home)
		return c
	}})
	t.Cleanup(pool.Close)
	reg := libraries.New(libraries.Options{KBRoot: kb, IndexBase: ix, GufiIndex: filepath.Join(ix, "gufi", "kb"),
		GufiBin: filepath.Join(dir, "no-local-gufi"), Getenv: getenv, SSHSite: remote.SSHSite})
	e := &Engine{Reg: reg, Keys: libraries.DeploymentKeys{Getenv: getenv}, GufiBin: filepath.Join(dir, "no-local-gufi"),
		GufiIndex: filepath.Join(ix, "gufi", "kb"), KBRoot: kb, IndexBase: ix, Pool: pool, Remote: &remote.Runners{Pool: pool}, Getenv: getenv}

	all, _, err := e.Reg.Scope([]string{"all"}, libraries.ViewerOf(""), "kb")
	if err != nil {
		t.Fatal(err)
	}
	var libs []libraries.Library
	for _, l := range all {
		if l.Remote() {
			libs = append(libs, l)
		}
	}
	if got := ids(libs); !slices.Equal(got, []string{"u-a", "u-b", "u-c"}) {
		t.Fatalf("libraries %v", got)
	}
	omitted := &libraries.Omissions{}
	hits := e.SearchScope(context.Background(), libs, "plan", 10, ScopeOpts{Omitted: omitted})

	raw, _ := os.ReadFile(runs)
	var ran []string
	for _, l := range strings.Split(string(raw), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			ran = append(ran, l)
		}
	}
	sort.Strings(ran)
	// The search's one run per host (the remote session may first ask its
	// thread count, which is not gufi_query).
	if !slices.Equal(ran, []string{"a b", "c"}) {
		t.Errorf("runs %q", ran)
	}
	var got [][2]string
	for _, h := range hits {
		got = append(got, [2]string{h.Library.ID, h.Path})
	}
	sort.Slice(got, func(i, j int) bool { return got[i][0] < got[j][0] })
	if !slices.Equal(got, [][2]string{{"u-a", "notes/a-plan.md"}, {"u-b", "notes/b-plan.md"}}) {
		t.Errorf("hits %v", got)
	}
	var left []string
	for _, o := range omitted.List {
		left = append(left, o.ID)
	}
	if !slices.Equal(left, []string{"u-c"}) {
		t.Errorf("omitted %v: the failing host names its library", left)
	}
}
