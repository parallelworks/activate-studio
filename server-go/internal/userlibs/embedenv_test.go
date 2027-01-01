//go:build !windows

package userlibs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/embedendpoint"
)

// The endpoint a build on another system embeds with is written to the
// build's folder there, 0600, over the session's stdin; a build with none
// gets the file empty, so a build killed before its trap ran leaves no key
// for the next.
func TestRemoteBuildGetsTheEndpointFile(t *testing.T) {
	h := newHarness(t, nil)
	h.homes["me@box"] = filepath.Join(h.dir, "box")
	id := "u-box-1"
	file := filepath.Join(h.homes["me@box"], ".activate-studio", "builds", id, "embed.env")
	read := func() string {
		t.Helper()
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// No endpoint: the file is there and empty.
	if err := h.m.sendEmbedEnv(context.Background(), "me@box", "", id, "", embedendpoint.Config{}, false); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != "" {
		t.Fatalf("with no endpoint the file is %q", got)
	}
	if fi, err := os.Stat(file); err != nil {
		t.Fatal(err)
	} else if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}

	// An endpoint and the main folder's model: the key is in the file, and
	// the session's command line is the script and the build's id alone.
	st := embedendpoint.Of(h.m.IndexBase)
	if _, err := st.Save("https://openrouter.ai/api/v1", "sk-test-key-1234", []string{"m/a"}, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.m.Settings.File, []byte(`{"libraries": {"kb": {"embedModel": "m/a"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	model, cfg, ok := h.m.buildEndpoint()
	if !ok || model != "m/a" {
		t.Fatalf("buildEndpoint: %q %+v %v", model, cfg, ok)
	}
	if err := h.m.sendEmbedEnv(context.Background(), "me@box", "", id, model, cfg, true); err != nil {
		t.Fatal(err)
	}
	got := read()
	for _, want := range []string{
		"export STUDIO_EMBED_ENDPOINT='https://openrouter.ai/api/v1'",
		"export STUDIO_EMBED_API_KEY='sk-test-key-1234'",
		"export STUDIO_EMBED_MODELS='m/a'",
		"export STUDIO_EMBED_MODEL='m/a'",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("embed.env lacks %q:\n%s", want, got)
		}
	}
	if fi, err := os.Stat(file); err != nil {
		t.Fatal(err)
	} else if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
}
