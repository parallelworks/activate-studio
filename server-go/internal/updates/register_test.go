package updates

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// newTestApp is an App for a clone at root.
func newTestApp(t *testing.T, root string) *app.App {
	t.Helper()
	// The host's environment must not choose the mode: a Parallel Works
	// host sets PW_PLATFORM_HOST, which would make /api/updates hosted (403),
	// and the app bundle and payload variables would make it app or package.
	t.Setenv("PW_PLATFORM_HOST", "")
	t.Setenv("STUDIO_APP_BUNDLE", "")
	t.Setenv("STUDIO_PAYLOAD_ROOT", "")
	cfg := config.Config{ProjectRoot: root, IndexBase: t.TempDir(), KBRoot: t.TempDir(), Port: 6031}
	return app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
}

func TestRegisterServesRoutes(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := newTestApp(t, root)
	mux := http.NewServeMux()
	Register(mux, a)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/updates", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"mode":"clone"`) {
		t.Fatalf("GET /api/updates: %d %s", rec.Code, rec.Body.String())
	}
	// The updater adds no busy check of its own: an idle server is idle.
	if a.Busy() {
		t.Fatal("busy with nothing running")
	}
}
