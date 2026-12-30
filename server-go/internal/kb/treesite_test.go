package kb

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// sitesStub is a library over plain ssh, added by a name of ~/.ssh/config
// with a port, and one on a cluster.
type sitesStub struct{ remoteStub }

func (s *sitesStub) All(*http.Request) ([]Library, error) {
	return []Library{
		{ID: "lab", Label: "Lab", IndexRoot: remotePrefix + "lab", Site: "me@10.0.0.5", SSHSite: "ssh://lab:2222"},
		{ID: "work", Label: "Work", IndexRoot: remotePrefix + "work", Site: "pw://ada/cluster-a"},
	}, nil
}

// All libraries names a library over ssh by its host as it was added, not
// by the address ssh reaches.
func TestAllLibrariesNamesAnSSHHostAsAdded(t *testing.T) {
	ix := t.TempDir()
	env := map[string]string{"KB_ROOT": t.TempDir(), "INDEX_BASE": ix, "STUDIO_NODE": "off", "GUFI_BIN": filepath.Join(ix, "no-gufi")}
	cfg, _ := config.Load(func(k string) string { return env[k] })
	m := New(app.New(cfg, slog.New(slog.DiscardHandler), nil, nil))
	mux := http.NewServeMux()
	m.Routes(mux)
	old := LibraryResolver
	LibraryResolver = &sitesStub{}
	defer func() { LibraryResolver = old }()
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/kb/tree?library=all", nil))
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"Lab (on lab:2222)"`) || !strings.Contains(body, `"Work (on cluster-a)"`) || strings.Contains(body, "10.0.0.5") {
		t.Errorf("%d %s", rec.Code, body)
	}
}
