package server

import (
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// idSpellings are ways of writing the shared library's id that a part of
// the Studio might read as it, or not: the gate and every handler must take
// each for the same library.
var idSpellings = []string{"kb", "KB", "Kb", " kb", "kb ", "\tkb", "kb\t", " kb ", "\u00a0kb", "kb\u00a0", "\ufeffkb", "\u200bkb", "kb\u200b",
	"kb/", "kb.", "kb%2F", "", " ", "\u00a0"}

// TestTheSharedLibraryByAnyOtherSpelling: a person who administers nothing
// asks every route that names a library, with the shared library's id
// written each way above, in the path, in the query and in the body, alone,
// in a list, after and before another library, and as a number. With the
// setting on and where it is not known, no answer holds the mark the
// shared library's names and text carry. The gate reads an id widely
// (foldergate.MayNameShared), wider than the Studio finds a library by
// (foldergate.FindID), and where an id becomes the shared library (the
// registry, the maps) a request the gate closed is refused, so a route that
// reads the id its own way is still refused.
func TestTheSharedLibraryByAnyOtherSpelling(t *testing.T) {
	s, a, as := newCanaryBed(t)
	// The bed holds what is looked for: the administrator sees the mark.
	for _, u := range []string{"/api/kb/semantic-map", "/api/libraries/kb/semantic-map/cluster/0", "/api/kb/tree?path=" + canaryMark + "-dir"} {
		if _, out := as("boss", "GET", u, "", nil); !strings.Contains(out, canaryMark) {
			t.Fatalf("the administrator, setting off, %s: %.300s", u, out)
		}
	}
	fill := regexp.MustCompile(`\{[^}]*\}`)
	type ask struct{ label, method, u, body, pattern string }
	var asks []ask
	for _, p := range muxPatterns(t, s.ported) {
		e, listed := foldergate.Routes[p]
		if !listed || e.Reach == foldergate.None || strings.HasSuffix(p, "/ws") || strings.Contains(p, "socket") || strings.Contains(p, "/stream") ||
			strings.Contains(p, "events") || strings.Contains(p, "feed") || p == "GET /api/live" {
			continue
		}
		method, pat, _ := strings.Cut(p, " ")
		hasID := strings.Contains(pat, "{id}")
		path := func(id string) string {
			u := pat
			if hasID {
				u = strings.Replace(u, "{id}", url.PathEscape(id), 1)
			}
			return strings.TrimSuffix(fill.ReplaceAllString(u, "0"), "...")
		}
		body := func(v any) string {
			if method == "GET" {
				return ""
			}
			b, _ := json.Marshal(map[string]any{"library": v, "path": canaryMark + "-dir", "q": "x", "query": "x", "location": "library:" + toString(v)})
			return string(b)
		}
		plain := "path=" + canaryMark + "-dir&q=x&file=" + url.QueryEscape(canaryMark+"-dir/inner.md")
		for _, id := range idSpellings {
			q := url.QueryEscape(id)
			if hasID {
				asks = append(asks, ask{p + " id=" + strconvQ(id), method, path(id) + "?" + plain, body(nil), p})
				continue
			}
			for _, c := range []ask{
				{"query", method, path("") + "?library=" + q + "&" + plain, body(nil), ""},
				{"query, another first", method, path("") + "?library=u-other&library=" + q + "&" + plain, body(nil), ""},
				{"query, another after", method, path("") + "?library=" + q + "&library=u-other&" + plain, body(nil), ""},
				{"query, in a list", method, path("") + "?library=u-other," + q + "&" + plain, body(nil), ""},
				{"location", method, path("") + "?location=" + url.QueryEscape("library:"+id) + "&" + plain, body(nil), ""},
			} {
				c.label, c.pattern = p+" "+c.label+" "+strconvQ(id), p
				asks = append(asks, c)
			}
			if method != "GET" {
				for _, c := range []ask{
					{"body", method, path("") + "?" + plain, body(id), ""},
					{"body list", method, path("") + "?" + plain, body([]any{"u-other", id}), ""},
					{"body list, first", method, path("") + "?" + plain, body([]any{id, "u-other"}), ""},
				} {
					c.label, c.pattern = p+" "+c.label+" "+strconvQ(id), p
					asks = append(asks, c)
				}
			}
		}
		if !hasID {
			asks = append(asks, ask{p + " none", method, path("") + "?" + plain, body(nil), p})
			if method != "GET" {
				asks = append(asks, ask{p + " body number", method, path("") + "?" + plain, body(7), p}, ask{p + " body null", method, path("") + "?" + plain, `{"library":null}`, p})
			}
		}
	}
	for _, state := range []app.FolderState{app.FoldersOn, app.FoldersNotKnown} {
		a.SetFolderState(state)
		t.Run(map[app.FolderState]string{app.FoldersOn: "on", app.FoldersNotKnown: "not known"}[state], func(t *testing.T) {
			shows := map[string]string{}
			run := func(c ask) string {
				ctype := ""
				var b []byte
				if c.body != "" {
					ctype, b = "application/json", []byte(c.body)
				}
				code, out := as("eve", c.method, c.u, ctype, b)
				if i := strings.Index(c.u, "?"); i >= 0 {
					q, _ := url.QueryUnescape(c.u[i+1:])
					out = strings.ReplaceAll(out, q, "")
				}
				for _, echo := range []string{canaryMark + "-dir/inner.md", canaryMark + "-dir"} {
					// The request's own words, given back.
					out = strings.ReplaceAll(strings.ReplaceAll(out, `"`+echo+`"`, ""), "library:"+echo, "")
				}
				if i := strings.Index(out, canaryMark); i >= 0 {
					shows[c.label] = strings.TrimSpace(out[max(0, i-100):min(len(out), i+40)]) + " (" + strconvQ(code) + ")"
				}
				return out
			}
			for _, c := range asks {
				run(c)
			}
			// The second line alone: with the route's entry made to read
			// nothing, the first line lets nothing of it through as the
			// person, and where the id becomes the shared library the request
			// is refused.
			for _, c := range asks {
				switch foldergate.Routes[c.pattern].Target {
				case foldergate.IDPath, foldergate.LibParam, foldergate.Scope, foldergate.Location:
				default:
					continue // nothing in it names a library
				}
				was := foldergate.Routes[c.pattern]
				foldergate.Routes[c.pattern] = foldergate.Entry{}
				c.label = "(second line) " + c.label
				run(c)
				foldergate.Routes[c.pattern] = was
			}
			// A map an answer started making is asked again once made.
			for range 100 {
				building := false
				for _, c := range asks {
					if strings.Contains(c.u, "semantic-map") && strings.Contains(run(c), `"building":true`) {
						building = true
					}
				}
				if !building {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			labels := make([]string, 0, len(shows))
			for l := range shows {
				labels = append(labels, l)
			}
			sort.Strings(labels)
			for _, l := range labels {
				t.Errorf("%s shows the mark: ...%s", l, shows[l])
			}
			if len(asks) < 2000 {
				t.Errorf("only %d requests", len(asks))
			}
			t.Logf("%d requests", len(asks))
		})
	}
}

func strconvQ(v any) string { b, _ := json.Marshal(v); return string(b) }

func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
