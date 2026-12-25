package mainlib

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// The line on the main library's card follows whether its index in use
// follows the folders' permissions; other libraries' lines do not.
func TestTheLineFollowsTheFolders(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"KB_ROOT": filepath.Join(dir, "kb"), "INDEX_BASE": filepath.Join(dir, "ix"), "STUDIO_NODE": "off",
		"AUTH_JWKS_URL": "http://127.0.0.1:1/jwks", "AUTH_REQUIRED": "1"}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	for state, want := range map[app.FolderState]string{
		app.FoldersOff:      "Everyone who signs in can read it and change files.",
		app.FoldersOn:       "Only people the folder permissions allow can open its folders. Administrators change files.",
		app.FoldersNotKnown: "Only administrators can open it until its access setting is checked.",
	} {
		a.SetFolderState(state)
		if got := Says(a, true); got != want {
			t.Errorf("%v: %q", state, got)
		}
		if got := Says(a, false); got != "Everyone who signs in can read it." {
			t.Errorf("%v, another library: %q", state, got)
		}
	}
}

// While the shared library follows its folders' permissions, or it is not
// known whether it does, only administrators change or add to it, whatever
// Settings says; Settings keeps its own choice, back in force with the
// setting off.
func TestOnlyAdministratorsChangeWhileTheFoldersDecide(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"KB_ROOT": filepath.Join(dir, "kb"), "INDEX_BASE": filepath.Join(dir, "ix"), "STUDIO_NODE": "off",
		"AUTH_JWKS_URL": "http://127.0.0.1:1/jwks", "AUTH_REQUIRED": "1"}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	person := Person{AuthEnabled: true, ID: "ada", Username: "ada"}
	for _, saved := range []Rule{{AddersEveryone, EditorsEveryone}, {AddersEveryone, EditorsAdmins}, {AddersAdmins, EditorsAdmins}} {
		if err := a.Settings.Update(map[string]any{"mainLibraryAdders": saved.Adders, "mainLibraryEditors": saved.Editors}); err != nil {
			t.Fatal(err)
		}
		for _, state := range []app.FolderState{app.FoldersOn, app.FoldersNotKnown} {
			a.SetFolderState(state)
			if w, add, _ := AccessOf(person, RuleOf(a)); w || add {
				t.Errorf("%v, saved %+v: write %v add %v", state, saved, w, add)
			}
			if e := a.Settings.Effective(); e.MainLibraryAdders != saved.Adders || e.MainLibraryEditors != saved.Editors {
				t.Errorf("%v: Settings changed: %s %s", state, e.MainLibraryAdders, e.MainLibraryEditors)
			}
		}
		a.SetFolderState(app.FoldersOff)
		if got := RuleOf(a); got != saved {
			t.Errorf("off, saved %+v: %+v", saved, got)
		}
	}
}
