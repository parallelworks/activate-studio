package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

func webDist(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "assets"), 0o755)
	os.WriteFile(filepath.Join(d, "index.html"), []byte("<html>shell</html>"), 0o644)
	os.WriteFile(filepath.Join(d, "assets", "index-AbCd1234.js"), []byte("js"), 0o644)
	os.WriteFile(filepath.Join(d, "logo.svg"), []byte("<svg/>"), 0o644)
	os.WriteFile(filepath.Join(d, "manifest.webmanifest"), []byte("static"), 0o644)
	return d
}

func front(t *testing.T, dist string) *httptest.Server {
	t.Helper()
	cfg := config.Config{WebDist: dist, GufiBin: t.TempDir(), GufiIndex: filepath.Join(t.TempDir(), "none")}
	srv := httptest.NewServer(New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil))
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, u string) (*http.Response, string) {
	t.Helper()
	res, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	return res, string(b)
}

func TestHealthz(t *testing.T) {
	f := front(t, webDist(t))
	res, body := get(t, f.URL+"/healthz")
	if res.StatusCode != 200 || strings.TrimSpace(body) != `{"gufi":false,"ok":true}` {
		t.Fatalf("healthz %d %s", res.StatusCode, body)
	}
}

func TestStaticAndFallback(t *testing.T) {
	f := front(t, webDist(t))
	res, body := get(t, f.URL+"/assets/index-AbCd1234.js")
	if body != "js" || res.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("hashed asset: %q %q", body, res.Header.Get("Cache-Control"))
	}
	res, body = get(t, f.URL+"/logo.svg")
	if body != "<svg/>" || res.Header.Get("Cache-Control") != "no-store, must-revalidate" {
		t.Fatalf("plain file: %q %q", body, res.Header.Get("Cache-Control"))
	}
	for _, p := range []string{"/", "/stats/map", "/../../etc/passwd", "/assets/"} {
		res, body = get(t, f.URL+p)
		if res.StatusCode != 200 || body != "<html>shell</html>" || res.Header.Get("Cache-Control") != "no-store, must-revalidate" {
			t.Fatalf("%s: %d %q", p, res.StatusCode, body)
		}
	}
	// An API path no route serves is a JSON 404, and so is one outside
	// /api/ that is never the web app's.
	for _, p := range []string{"/api/nothing", "/v1/nothing", "/internal/nothing"} {
		res, body = get(t, f.URL+p)
		if res.StatusCode != 404 || !strings.Contains(body, "not found") {
			t.Fatalf("%s: %d %s", p, res.StatusCode, body)
		}
	}
	// The manifest is its route's, though web/dist has a file of that name.
	res, body = get(t, f.URL+"/manifest.webmanifest")
	if res.StatusCode != 200 || !strings.Contains(body, `"start_url"`) {
		t.Fatalf("manifest: %d %s", res.StatusCode, body)
	}
}

// A file's ETag is W/"<size hex>-<mtime ms hex>", as earlier releases sent
// it, and a request that sends it back gets a 304. The page, which the
// server writes the configured icons into, has its content's.
func TestStaticETag(t *testing.T) {
	dist := webDist(t)
	os.WriteFile(filepath.Join(dist, "robots.txt"), []byte("User-agent: *\nAllow\n"), 0o644)
	mtime := time.UnixMilli(1793987792827)
	os.Chtimes(filepath.Join(dist, "robots.txt"), mtime, mtime)
	srv := front(t, dist)
	revalidate := func(path, tag string) {
		t.Helper()
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		req.Header.Set("If-None-Match", tag)
		req.Header.Set("Accept-Encoding", "identity")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNotModified {
			t.Fatalf("%s revalidation: %d, want 304", path, res.StatusCode)
		}
	}
	res, err := http.Get(srv.URL + "/robots.txt")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	want := `W/"14-1a1b2014fbb"` // 20 bytes, 1793987792827 ms
	if got := res.Header.Get("ETag"); got != want {
		t.Fatalf("ETag %q, want %q", got, want)
	}
	revalidate("/robots.txt", want)

	req, _ := http.NewRequest("GET", srv.URL+"/some/deep/link", nil)
	req.Header.Set("Accept-Encoding", "identity")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	page := res.Header.Get("ETag")
	if !regexp.MustCompile(`^W/"[0-9a-f]{16}"$`).MatchString(page) {
		t.Fatalf("page ETag %q", page)
	}
	revalidate("/", page)
}

// A response its client left (the session relay ends one by panicking with
// http.ErrAbortHandler) is still in the access log.
func TestAbortedResponseIsLogged(t *testing.T) {
	logs := make(chan string, 16)
	cfg := config.Config{WebDist: webDist(t), GufiBin: t.TempDir(), GufiIndex: filepath.Join(t.TempDir(), "none")}
	s := New(cfg, slog.New(slog.NewTextHandler(writerFunc(func(b []byte) { logs <- string(b) }), nil)), nil)
	s.routes.HandleFunc("GET /api/__test/abort", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("data: 0\n\n"))
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	})
	f := httptest.NewServer(s)
	t.Cleanup(f.Close)
	res, err := http.Get(f.URL + "/api/__test/abort")
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	for {
		select {
		case line := <-logs:
			if !strings.Contains(line, "path=/api/__test/abort") {
				continue
			}
			if !strings.Contains(line, "aborted=true") || !strings.Contains(line, "via=go") {
				t.Fatalf("log line %q", line)
			}
			return
		case <-time.After(5 * time.Second):
			t.Fatal("the aborted response was not logged")
		}
	}
}

type writerFunc func([]byte)

func (f writerFunc) Write(b []byte) (int, error) { f(append([]byte(nil), b...)); return len(b), nil }
