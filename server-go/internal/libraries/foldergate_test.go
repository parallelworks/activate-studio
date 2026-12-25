package libraries_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// The registry is where an id becomes the shared library: with the setting
// on or not known, a request the gate closed, or one it never marked, is
// refused there, whichever way the id is written and whichever lookup is
// used, and the shared library is answered to work the gate let through.
// With the setting off, nothing changes. Get and Find read an id as the
// Studio did before the setting (foldergate.FindID), and Scope too: "KB"
// or "\ufeffkb" is no library to them, in every state, as it was. Find
// still takes the shared library's name in any case.
func TestTheRegistryRefusesTheSharedLibraryToAClosedRequest(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "kb"), 0o755)
	on := true
	reg := libraries.New(libraries.Options{KBRoot: filepath.Join(dir, "kb"), IndexBase: filepath.Join(dir, "ix"),
		GufiIndex: filepath.Join(dir, "ix", "gufi", "kb"), GufiBin: filepath.Join(dir, "no-gufi"),
		Getenv: func(string) string { return "" }, FoldersOn: func() bool { return on }})
	const why = "closed here for the test"
	closed := foldergate.Close(context.Background(), &foldergate.Refusal{Status: http.StatusForbidden, Reason: why})
	open := foldergate.Open(context.Background())
	lookups := map[string]func(ctx context.Context, id string) (libraries.Library, error){
		"Get": func(ctx context.Context, id string) (libraries.Library, error) {
			return reg.Get(ctx, id, "", libraries.Deployment)
		},
		"Find": func(ctx context.Context, id string) (libraries.Library, error) {
			return reg.Find(ctx, id, "", libraries.Deployment)
		},
		"Scope": func(ctx context.Context, id string) (libraries.Library, error) {
			libs, _, err := reg.Scope(ctx, []string{id}, libraries.Deployment, "")
			if err != nil || len(libs) == 0 {
				return libraries.Library{}, err
			}
			return libs[0], nil
		},
	}
	label := ""
	for _, l := range reg.List("", libraries.Deployment) {
		if l.Primary {
			label = l.Label
		}
	}
	if label == "" || strings.EqualFold(label, "kb") {
		t.Fatalf("the shared library's name: %q", label)
	}
	for name, look := range lookups {
		for _, id := range []string{"kb", "KB", " kb", "kb ", "\tkb", "\u00a0kb", "\ufeffkb", "", label, " " + strings.ToUpper(label)} {
			if name == "Scope" && strings.TrimSpace(id) == "" || name == "Get" && strings.Contains(strings.ToLower(id), strings.ToLower(label)) {
				continue // an empty scope is Get's; Get takes ids only
			}
			if !strings.Contains(strings.ToLower(id), strings.ToLower(label)) && foldergate.FindID(id) != foldergate.SharedID {
				for _, st := range []bool{true, false} {
					on = st
					for _, ctx := range []context.Context{closed, open, context.Background()} {
						if l, err := look(ctx, id); err == nil && l.Primary {
							t.Errorf("%s(%q), setting %v: the shared library", name, id, st)
						}
					}
				}
				continue
			}
			on = true
			if _, err := look(closed, id); err == nil || !strings.Contains(err.Error(), why) {
				t.Errorf("%s(%q), closed: %v", name, id, err)
			}
			if _, err := look(context.Background(), id); err == nil {
				t.Errorf("%s(%q), unmarked with the setting on: no refusal", name, id)
			}
			if l, err := look(open, id); err != nil || !l.Primary {
				t.Errorf("%s(%q), let through: %+v %v", name, id, l, err)
			}
			on = false
			if l, err := look(context.Background(), id); err != nil || !l.Primary {
				t.Errorf("%s(%q), setting off: %+v %v", name, id, l, err)
			}
		}
	}
}
