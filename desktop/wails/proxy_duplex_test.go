package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// lateEOF holds back the read that finds the end of a request's body, as
// when the proxy's Transport is descheduled between the body's last bytes
// and that read.
type lateEOF struct {
	io.ReadCloser
	left int64
}

func (b *lateEOF) Read(p []byte) (int, error) {
	if b.left <= 0 {
		time.Sleep(30 * time.Millisecond)
	}
	n, err := b.ReadCloser.Read(p)
	b.left -= int64(n)
	return n, err
}

// The Studio answers a chat message with its stream's headers as soon as it
// has the body. Go's HTTP/1 server closes a request's body once its handler
// writes the response header, unless the handler asked for full duplex; the
// proxy's Transport reads the body once more after its last byte, finds it
// closed, and drops the connection to the Studio, so the page's stream ended
// before its first word.
func TestProxyStreamAnsweredBeforeTheBodysEndIsWhole(t *testing.T) {
	studio := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, ": open\n\n")
		w.(http.Flusher).Flush()
		time.Sleep(60 * time.Millisecond)
		fmt.Fprint(w, "event: done\ndata: {}\n\n")
	}))
	defer studio.Close()
	port, err := strconv.Atoi(studio.URL[strings.LastIndex(studio.URL, ":")+1:])
	if err != nil {
		t.Fatal(err)
	}
	p := NewProxy(&App{})
	p.SetServer(port, true)
	local := p.LocalHandler()
	shell := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = &lateEOF{ReadCloser: r.Body, left: r.ContentLength}
		local.ServeHTTP(w, r)
	}))
	defer shell.Close()
	p.localHost = strings.TrimPrefix(shell.URL, "http://")
	body := strings.Repeat("x", 1024)
	for i := 0; i < 5; i++ {
		// Keep-alive, as the page's requests are.
		tr := &http.Transport{}
		res, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Post(shell.URL+"/api/chat/stream", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		got, err := io.ReadAll(res.Body)
		res.Body.Close()
		tr.CloseIdleConnections()
		if err != nil || !strings.Contains(string(got), "event: done") {
			t.Fatalf("request %d: the stream was cut: %q, %v", i, got, err)
		}
	}
}
