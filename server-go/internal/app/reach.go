package app

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
)

// LinksFile, in INDEX_BASE, holds the folders outside the main library that
// its administrators let links lead to.
const LinksFile = "library-links.json"

// LinkFolders is the folders LinksFile names.
func LinkFolders(indexBase string) []string {
	var v struct {
		Folders []string `json:"folders"`
	}
	b, err := os.ReadFile(filepath.Join(indexBase, LinksFile))
	if err != nil || json.Unmarshal(b, &v) != nil {
		return nil
	}
	return v.Folders
}

// LinksInStep says whether the main library's index is in step with the
// rule links are opened by now (internal/index, applyLinks): until it is,
// it may hold the text of links that are not opened any more.
func LinksInStep(indexBase string) bool {
	p, ok := reach.Current()
	if !ok || !p.Hold {
		return true
	}
	var v struct {
		Applied string `json:"applied"`
	}
	b, err := os.ReadFile(filepath.Join(indexBase, LinksFile))
	return err == nil && json.Unmarshal(b, &v) == nil && v.Applied == reach.Rule()
}

// ownFiles are the folders and files the Studio keeps for itself, which no
// library opens (internal/reach).
func ownFiles(cfg config.Config) []string {
	env := os.Getenv
	home, _ := os.UserHomeDir()
	or := func(v, d string) string {
		if v == "" && home != "" {
			return d
		}
		return v
	}
	data := env("STUDIO_DATA_DIR")
	own := []string{cfg.IndexBase, cfg.IndexDir, filepath.Join(cfg.IndexDir, "gufi"), data, env("STUDIO_CONFIG_FILE"), env("PW_CREDENTIALS_DIR")}
	if data != "" {
		own = append(own, filepath.Join(data, "studio.env"))
	}
	if cfg.AuthEnabled() {
		// What people export holds what each of them may read.
		own = append(own, env("STUDIO_EXPORT_DIR"))
	}
	if home != "" {
		own = append(own, filepath.Join(home, ".activate-studio"), filepath.Join(home, ".pw-studio"),
			filepath.Join(home, ".config", "pw"), filepath.Join(home, ".local", "state", "pw"), filepath.Join(home, ".local", "state", "pw-studio"))
	}
	own = append(own, filepath.Join(or(env("XDG_CONFIG_HOME"), filepath.Join(home, ".config")), "pw"),
		filepath.Join(or(env("XDG_STATE_HOME"), filepath.Join(home, ".local", "state")), "pw"),
		filepath.Join(or(env("XDG_STATE_HOME"), filepath.Join(home, ".local", "state")), "pw-studio"))
	// A library kept in the very folder the state is in: that folder is the
	// library, so its state is named one by one.
	for _, dir := range []string{cfg.IndexBase, cfg.IndexDir, data} {
		if same(dir, cfg.KBRoot) {
			for _, n := range stateNames {
				own = append(own, filepath.Join(dir, n))
			}
		}
	}
	out := own[:0]
	for _, p := range own {
		if p != "" && filepath.IsAbs(p) || p == cfg.IndexBase || p == cfg.IndexDir {
			out = append(out, p)
		}
	}
	return out
}

func same(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	x, err1 := os.Stat(a)
	y, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(x, y)
}

// stateNames are what INDEX_BASE and STUDIO_DATA_DIR hold, apart from names
// a library has too (uploads, models, agents).
var stateNames = []string{
	".credentials-secret", ".soffice", ".studio-instance", "access.json", "agents-md", "branding", "chat-write-places.json", "claude-code-in-use.json",
	"chat-engine.json", "conversations.json", "conversations-endpoints.json", "conversations.json.unread", "delegation", "denied.json", "embed-cache.db", "embed-wheels", "exports", "extensions", "extract", "extractors.json", "fleet",
	"gufi", "harness", "held-tool-calls.json", "history", "index-build.json", "index-depth.json", "index-on-launch", "index-runs.json", "indexed-root", "indexing.json",
	"libraries", "libraries.json", "library-caps.json", "library-links.json", "library-names.json", "link-log", "links.json", "logs",
	"made-documents.json", "model-cache", "no-token-cap.json", "pages-read.json", "pdf-pages", "pdf-preview", "pw-cli.json", "pwcode", "pwcode-commands.json",
	"pwcode-models.json", "remote-previews", "remote-stats.json", "remotes", "renderings", "runs.jsonl", "saved-queries.json", "semantic-map",
	"semantic-map.json", "settings.json", "shares.json", "skip-dirs.txt", "ssh", "stash", "state-format.json", "studio-tools-id",
	"studio-tools-machines.json", "studio.env", "sweep-state.json", "tags-overlay.json", "tasks", "transfers", "unread", "updates", "user-credentials.json",
	"users", "voice-run.json", "wasm-cache",
}
