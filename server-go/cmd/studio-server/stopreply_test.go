//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestHelperStopReplyServer is the server the reply test runs as a process.
func TestHelperStopReplyServer(t *testing.T) {
	if os.Getenv("STUDIO_TEST_STOP_REPLY") != "1" {
		t.Skip("run by TestAReplyUnderWayAtATermIsStoredAndReadBack")
	}
	os.Exit(run())
}

// The real server, answering a chat from a model that has written its
// first words and then holds: a TERM, as the window's close sends, stores
// the reply with what it had and the notice under it, and the next start
// reads it back. The server ends without waiting out the 20 s.
func TestAReplyUnderWayAtATermIsStoredAndReadBack(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	hold := make(chan struct{})
	defer close(hold)
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/models"):
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"data":[{"id":"test-model","object":"model"}]}`)
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, `data: {"model":"test-model","choices":[{"index":0,"delta":{"content":"The first half."}}]}`+"\n\n")
			w.(http.Flusher).Flush()
			select {
			case <-hold:
			case <-r.Context().Done():
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer gw.Close()

	dir := t.TempDir()
	for _, d := range []string{"kb", "web", "home", "data/index"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(dir, "web", "index.html"), []byte("<html></html>"), 0o644)
	start := func(t *testing.T) (port int, stop func() time.Duration) {
		port = freeTCPPort(t)
		cmd := exec.Command(self, "-test.run=^TestHelperStopReplyServer$")
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + filepath.Join(dir, "home"), "STUDIO_TEST_STOP_REPLY=1",
			"KB_ROOT=" + filepath.Join(dir, "kb"), "INDEX_BASE=" + filepath.Join(dir, "data", "index"), "GUFI_BIN=" + filepath.Join(dir, "no-gufi"),
			"STUDIO_NODE=off", "HOST=127.0.0.1", "PORT=" + strconv.Itoa(port), "STUDIO_WEB_DIST=" + filepath.Join(dir, "web"),
			"PW_GATEWAY_URL=" + gw.URL + "/v1", "PW_API_KEY=k", "AI_ENABLED=1", "STUDIO_UPDATE_URL=http://127.0.0.1:1"}
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		ended := make(chan struct{})
		go func() { cmd.Wait(); close(ended) }()
		t.Cleanup(func() {
			select {
			case <-ended:
			default:
				cmd.Process.Kill()
				<-ended
			}
		})
		for end := time.Now().Add(60 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			if r, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/version", port)); err == nil {
				r.Body.Close()
				break
			}
			if time.Now().After(end) {
				t.Fatal("the server did not answer in 60 s")
			}
		}
		return port, func() time.Duration {
			at := time.Now()
			cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-ended:
			case <-time.After(40 * time.Second):
				t.Fatal("the server did not end 40 s after a TERM")
			}
			return time.Since(at)
		}
	}

	port, stop := start(t)
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	b, _ := json.Marshal(map[string]any{"model": "test-model", "conversationId": "c-term", "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "Write it all."}}})
	go func() {
		if res, err := http.Post(base+"/api/chat/stream", "application/json", bytes.NewReader(b)); err == nil {
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
		}
	}()
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		var g map[string]any
		if res, err := http.Get(base + "/api/chat/conversations/c-term/generating"); err == nil {
			json.NewDecoder(res.Body).Decode(&g)
			res.Body.Close()
		}
		if s, _ := g["content"].(string); s == "The first half." {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the reply's first words did not come")
		}
	}
	took := stop()
	t.Logf("the server ended %v after the TERM", took.Round(10*time.Millisecond))

	port, stop = start(t)
	defer stop()
	res, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/chat/conversations/c-term", port))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var c struct {
		Messages []struct {
			ID           string `json:"id"`
			Role         string `json:"role"`
			Content      string `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(res.Body).Decode(&c); err != nil {
		t.Fatal(err)
	}
	var reply string
	var reason string
	for _, m := range c.Messages {
		if m.Role == "assistant" {
			reply, reason = m.Content, m.FinishReason
		}
	}
	if !strings.HasPrefix(reply, "The first half.\n\n*The Studio was closed while it was writing this reply") || reason != "closed" {
		t.Fatalf("the next start reads the reply as %q (%s): %+v", reply, reason, c.Messages)
	}
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}
