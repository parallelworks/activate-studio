//go:build unix

package extdb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
)

// holdingBin is bin with tool wrapped: a call whose arguments hold when
// marks it has begun (the file it returns) and waits to be stopped.
func holdingBin(t *testing.T, bin, tool, when string) (dir, began string) {
	t.Helper()
	dir = t.TempDir()
	began = filepath.Join(t.TempDir(), "began")
	es, _ := os.ReadDir(bin)
	for _, e := range es {
		if e.Name() != tool {
			os.Symlink(filepath.Join(bin, e.Name()), filepath.Join(dir, e.Name()))
		}
	}
	script := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in *\"%s\"*) : > '%s'; exec sleep 60;; esac\nexec '%s' \"$@\"\n", when, began, filepath.Join(bin, tool))
	if err := os.WriteFile(filepath.Join(dir, tool), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, began
}

// sigterm is what studio-remote's context ends with at a SIGTERM: the
// cause signal.NotifyContext gives it.
func sigterm(t *testing.T) error {
	t.Helper()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	syscall.Kill(os.Getpid(), syscall.SIGTERM)
	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("no SIGTERM came")
	}
	return context.Cause(ctx)
}

// A conversion stopped (the helper's SIGTERM, which studio-remote turns
// into a canceled context) says it was stopped and by what, at whichever
// step the stop finds it: not that gufi_query could not read the shards,
// gufi_sqlite3 could not write vectors or the endpoint failed, nor a bare
// "context canceled". The tree is left as it was.
func TestAStoppedConversionSaysItWasStopped(t *testing.T) {
	bin := convertBin(t)
	stop := sigterm(t)
	for _, tc := range []struct {
		name    string
		vectors bool
		// hold gives the gufi tools to use and a file that appears once
		// the step to stop has begun ("" stops it before it starts).
		hold func(t *testing.T) (string, string, *embed.OpenAI)
	}{
		{"before it starts", false, func(t *testing.T) (string, string, *embed.OpenAI) { return bin, "", nil }},
		{"while its folders are written", true, func(t *testing.T) (string, string, *embed.OpenAI) {
			dir, began := holdingBin(t, bin, "gufi_sqlite3", "d.ext_vectors")
			return dir, began, nil
		}},
		{"while it is read back", false, func(t *testing.T) (string, string, *embed.OpenAI) {
			dir, began := holdingBin(t, bin, "gufi_query", "external-copy")
			return dir, began, nil
		}},
		{"while the endpoint embeds", true, func(t *testing.T) (string, string, *embed.OpenAI) {
			began := filepath.Join(t.TempDir(), "began")
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// The body read, the server sees the client go.
				io.Copy(io.Discard, r.Body)
				os.WriteFile(began, nil, 0o644)
				select {
				case <-r.Context().Done():
				case <-time.After(time.Minute):
				}
			}))
			t.Cleanup(srv.Close)
			return bin, began, &embed.OpenAI{BaseURL: srv.URL, Model: "test/bge", Client: srv.Client()}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files, vecs := map[string]string{}, map[string]int{}
			for i := range 4 {
				name := fmt.Sprintf("d%d/f%d.txt", i, i)
				files[name] = fmt.Sprintf("folder %d heron kestrel", i)
				if tc.vectors {
					vecs[name] = i + 1
				}
			}
			src, tree := studioTree(t, bin, files, nil, vecs)
			run, began, client := tc.hold(t)
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			if began == "" {
				cancel(stop)
			} else {
				go func() {
					for range 3000 {
						if _, err := os.Stat(began); err == nil {
							cancel(stop)
							return
						}
						time.Sleep(10 * time.Millisecond)
					}
				}()
			}
			o := ConvertOptions{Dir: filepath.Join(t.TempDir(), ".extdb"), Source: src, GufiBin: run, Vectors: tc.vectors}
			if client != nil {
				o.Endpoint, o.EmbedModel = client, client.Model
			}
			rep, err := ConvertTree(ctx, tree, o)
			if began != "" {
				if _, serr := os.Stat(began); serr != nil {
					t.Fatalf("the step to stop never began: %v (%+v)", err, rep)
				}
			}
			if !errors.Is(err, context.Canceled) {
				t.Errorf("error %v, want one that is context.Canceled", err)
			}
			if !strings.Contains(rep.Why, "stopped") || !strings.Contains(rep.Why, stop.Error()) {
				t.Errorf("why %q: want it stopped, by %q", rep.Why, stop)
			}
			for _, blame := range []string{"gufi_query", "gufi_sqlite3", "endpoint", "context canceled"} {
				if strings.Contains(rep.Why, blame) {
					t.Errorf("why %q names %q", rep.Why, blame)
				}
			}
			if rep.Format != LegacyPrefix || rep.Shards != 0 {
				t.Errorf("report %+v, want the Studio's format and no shards", rep)
			}
			filepath.WalkDir(tree, func(p string, d os.DirEntry, e error) error {
				if e == nil && d.IsDir() {
					if s := shardsIn(t, p); len(s) > 0 {
						t.Errorf("%s keeps shards %v", p, s)
					}
					if db := filepath.Join(p, "db.db"); len(tablesOf(t, db)) == 0 {
						t.Errorf("%s lost the Studio's tables", db)
					}
				}
				return nil
			})
		})
	}
}

// A conversion stopped while it drops the Studio's own tables, after its
// shards were read back, is in GUFI's format: its report's Error says the
// drop was stopped, not that gufi_sqlite3 failed.
func TestAConversionStoppedInItsDropSaysSo(t *testing.T) {
	bin := convertBin(t)
	stop := sigterm(t)
	files := map[string]string{"d0/f0.txt": "heron by the water", "d1/f1.txt": "kestrel over the moor"}
	src, tree := studioTree(t, bin, files, nil, nil)
	run, began := holdingBin(t, bin, "gufi_sqlite3", "DROP TABLE")
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	go func() {
		for range 3000 {
			if _, err := os.Stat(began); err == nil {
				cancel(stop)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	rep, err := ConvertTree(ctx, tree, ConvertOptions{Dir: filepath.Join(t.TempDir(), ".extdb"), Source: src, GufiBin: run})
	if _, serr := os.Stat(began); serr != nil {
		t.Fatalf("the drop never began: %v (%+v)", err, rep)
	}
	if err != nil || rep.Format != Prefix {
		t.Fatalf("%v (%+v), want it in GUFI's format", err, rep)
	}
	if !strings.Contains(rep.Error, "stopped") || !strings.Contains(rep.Error, stop.Error()) || strings.Contains(rep.Error, "gufi_sqlite3") {
		t.Errorf("error %q: want the drop stopped, by %q", rep.Error, stop)
	}
}
