package main

// The HTTP side of the shell. The window opens a reverse proxy the shell
// serves on a 127.0.0.1 port of its own (chosen over serving the page from
// Wails' own asset origin: streaming arrives as it is written on every
// platform, and the page's origin is a fixed, ordinary http origin that
// alone may call the shell). One handler serves:
//
//   /__shell/     the start page (spinner, or the error with Try Again)
//   anything else the Studio's server, through a reverse proxy that puts the
//                 shim (shell/shim.js) first in every HTML page's <head>
//
// The same handler is Wails' AssetServer handler, which serves the start
// page only: the window starts on Wails' own origin (wails://wails on
// Linux), where the Wails bindings the start page uses are loaded, and
// moves to the proxy's origin once the server answers.

import (
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

//go:embed shell/start.html
var startPage []byte

type Proxy struct {
	app *App

	mu        sync.RWMutex
	port      int  // the Studio's server
	ready     bool // it answered /api/version
	localHost string

	studio *httputil.ReverseProxy

	dropped droppedFiles
}

func NewProxy(app *App) *Proxy {
	p := &Proxy{app: app}
	p.studio = &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(&url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", p.Port())})
			// The page's origin is the shell's port, not the server's: the
			// server checks a WebSocket's Origin (the desktop viewer's)
			// against the host the page asked for.
			r.Out.Header.Set("X-Forwarded-Host", r.In.Host)
			// Loopback: compression buys nothing, and the HTML is edited.
			r.Out.Header.Del("Accept-Encoding")
			// No 304s: the HTML is edited, so a validator the server sent
			// for the original no longer describes it (injectShim), and
			// on loopback sending every file again costs little.
			r.Out.Header.Del("If-None-Match")
			r.Out.Header.Del("If-Modified-Since")
		},
		// Write each chunk as it arrives: chat answers and other streams
		// must not wait for a buffer to fill.
		FlushInterval:  -1,
		ModifyResponse: p.injectShim,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "The Studio's server is not answering: "+err.Error(), http.StatusBadGateway)
		},
	}
	return p
}

func (p *Proxy) Port() int { p.mu.RLock(); defer p.mu.RUnlock(); return p.port }

// SetServer points the proxy at the server, ready or not.
func (p *Proxy) SetServer(port int, ready bool) {
	p.mu.Lock()
	p.port, p.ready = port, ready
	p.mu.Unlock()
}

// AssetHandler is Wails' AssetServer.Handler: the start page only.
func (p *Proxy) AssetHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.serve(w, r, false)
	})
}

// LocalHandler serves the localproxy listener on 127.0.0.1. Only requests
// addressed to it by that name are answered, so a page elsewhere that
// points a host name of its own at 127.0.0.1 cannot reach it.
func (p *Proxy) LocalHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.RLock()
		host := p.localHost
		p.mu.RUnlock()
		if r.Host != host {
			http.Error(w, "wrong host", http.StatusForbidden)
			return
		}
		p.serve(w, r, true)
	})
}

func (p *Proxy) serve(w http.ResponseWriter, r *http.Request, proxyStudio bool) {
	p.mu.RLock()
	ready := p.ready
	p.mu.RUnlock()
	path := r.URL.Path
	switch {
	case path == "/__shell/" || path == "/__shell/index.html":
		p.serveStart(w)
	case path == droppedSend && proxyStudio && ready:
		p.sendDropped(w, r)
	case path == droppedPart && proxyStudio && ready:
		p.sendDroppedPart(w, r)
	case strings.HasPrefix(path, "/__shell/"):
		http.NotFound(w, r)
	case !proxyStudio:
		p.serveStart(w)
	case !ready:
		if r.Method == http.MethodGet && (path == "/" || strings.Contains(r.Header.Get("Accept"), "text/html")) {
			p.serveStart(w)
			return
		}
		http.Error(w, "The Studio's server is starting", http.StatusServiceUnavailable)
	default:
		fullDuplex(w, r)
		p.studio.ServeHTTP(w, r)
	}
}

var fullDuplexOff sync.Once

// fullDuplex keeps a request's body open after the answer starts. Go's
// HTTP/1 server closes it once the handler writes the response header,
// unless the handler asks for full duplex. The Studio answers a chat
// message with its stream's headers as soon as it has read the body, and
// the proxy's Transport reads the body once more after its last byte: when
// that read came after the header was written, it failed, the Transport
// dropped its connection to the Studio, and the page's stream ended before
// its first word. A writer that cannot (HTTP/2, a test recorder) keeps the
// default, logged once; the request goes on either way.
func fullDuplex(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength == 0 {
		return
	}
	if err := http.NewResponseController(w).EnableFullDuplex(); err != nil {
		fullDuplexOff.Do(func() { log.Printf("proxy: request bodies without full duplex: %v", err) })
	}
}

func (p *Proxy) serveStart(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(startPage)
}

var headTag = regexp.MustCompile(`(?i)<head(\s[^>]*)?>`)

// injectShim puts the shim first in the <head> of every HTML page the
// Studio serves, so window.webkit.messageHandlers.studioShell exists before
// any of the page's own scripts run.
func (p *Proxy) injectShim(res *http.Response) error {
	if res.Request.Method != http.MethodGet || res.StatusCode != http.StatusOK ||
		!strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") || res.Header.Get("Content-Encoding") != "" {
		return nil
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil {
		return err
	}
	script := []byte("<script>" + p.app.shimScript() + "</script>")
	if loc := headTag.FindIndex(body); loc != nil {
		body = append(body[:loc[1]:loc[1]], append(script, body[loc[1]:]...)...)
	} else {
		body = append(script, body...)
	}
	res.Body = io.NopCloser(bytes.NewReader(body))
	res.ContentLength = int64(len(body))
	res.Header.Set("Content-Length", strconv.Itoa(len(body)))
	res.Header.Del("ETag")
	res.Header.Set("Cache-Control", "no-store")
	return nil
}
