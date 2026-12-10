package userlibs

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/embedendpoint"
)

// The embedding endpoint a build on another system embeds with: the Studio
// writes it to the build's folder there before the build starts, in a file
// the build sources and removes when it ends (build_run.sh, extdb_run.sh),
// so the key is never on a command line or in a log there. A build with no
// endpoint gets the file empty, so a build killed before its trap ran
// leaves no key for the next one.

const embedEnvPut = `umask 077; a="$HOME/.activate-studio/builds/$1"; mkdir -p "$a" && chmod go-rwx "$a" 2>/dev/null && cat > "$a/embed.env"`

// buildEndpoint is the endpoint model a build on another system embeds
// with there, and the endpoint that serves it: the main folder's model, as
// index.SettingsStore.Built gives every library built here. ok is false for
// the Studio's own model, and for a model the endpoint no longer serves:
// the build then falls back to the Studio's model, as the Studio's own
// settings do.
func (m *Module) buildEndpoint() (string, embedendpoint.Config, bool) {
	model := m.Settings.EmbedModel("kb")
	if model == "" {
		return "", embedendpoint.Config{}, false
	}
	store := embedendpoint.Of(m.IndexBase)
	c := store.Resolve()
	if c.BaseURL == "" || !store.Listed(model) {
		return "", embedendpoint.Config{}, false
	}
	return model, c, true
}

// sendEmbedEnv writes the endpoint configuration to the build's folder
// there; with ok false the file is emptied. The key goes over the session's
// stdin, not a command line.
func (m *Module) sendEmbedEnv(ctx context.Context, site, key, id string, model string, c embedendpoint.Config, ok bool) error {
	var b strings.Builder
	// Passages tile only under the embedding endpoint preview
	// (embed.Tiling); the remote pass cuts as before without it.
	if embed.Tiling() {
		b.WriteString("export STUDIO_EMBED_TILE=1\n")
	}
	if ok {
		fmt.Fprintf(&b, "export STUDIO_EMBED_ENDPOINT=%s\n", shQuote(c.BaseURL))
		fmt.Fprintf(&b, "export STUDIO_EMBED_API_KEY=%s\n", shQuote(c.Key))
		fmt.Fprintf(&b, "export STUDIO_EMBED_MODELS=%s\n", shQuote(strings.Join(c.Models, ",")))
		fmt.Fprintf(&b, "export STUDIO_EMBED_MODEL=%s\n", shQuote(model))
	}
	r, err := m.Pool.RunOnce(ctx, site, key, []string{"sh", "-c", embedEnvPut, "_", id}, 60*time.Second, strings.NewReader(b.String()))
	if err != nil {
		return err
	}
	if r.Code != 0 {
		return fmt.Errorf("%s", lastOrExit(r.Stderr, r.Code))
	}
	return nil
}

// shQuote quotes s for sh with single quotes, escaping each one.
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
