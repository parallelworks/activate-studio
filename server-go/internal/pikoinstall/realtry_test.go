package pikoinstall

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/tryagain"
)

// ended is a test that untilRead may end: Fatalf records and stops it.
type ended struct {
	testing.TB
	fatal string
	waits int
}

type stop struct{}

func (e *ended) Helper()                        {}
func (e *ended) Logf(string, ...any)            { e.waits++ }
func (e *ended) Fatalf(format string, a ...any) { e.fatal = fmt.Sprintf(format, a...); panic(stop{}) }

// TestRealPlatformTriesAMomentAgain is TestRealPlatform's dialog (the press
// is tried the same way) on a stand-in platform whose manifest answers as each case says, in
// turn: a failure of the moment is tried again after a wait, a platform
// that answers by the job's own read is asked once more at once, and a 404
// ends the test at the first read. The Studio's own read is as it was:
// one read a dialog.
func TestRealPlatformTriesAMomentAgain(t *testing.T) {
	waits := tryagain.Waits
	t.Cleanup(func() { tryagain.Waits = waits })
	tryagain.Waits = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}

	for _, c := range []struct {
		name    string
		answers []int // the manifest's first answers, then 200
		dialog  string
		reads   int32
		waits   int
	}{
		{"503 for two reads", []int{503, 503}, "", 3, 1},
		{"a dialog that met a 502, and the platform back at once", []int{502}, "", 3, 0},
		{"no answer, 429, 503, then the platform", []int{0, 429, 503}, "", 5, 1},
		{"404", []int{404, 404}, "the dialog: the platform, read again: the platform answered 404 Not Found", 2, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newStand(t, []byte("pw"))
			s.trust(t)
			var reads atomic.Int32
			inner := s.srv.Config.Handler
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/cli/manifest.json" {
					if i := int(reads.Add(1)) - 1; i < len(c.answers) && c.answers[i] != 200 {
						if c.answers[i] == 0 {
							// No answer: the connection closed.
							if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
								conn.Close()
							}
							return
						}
						http.Error(w, "not now", c.answers[i])
						return
					}
				}
				inner.ServeHTTP(w, r)
			}))
			t.Cleanup(srv.Close)
			u, _ := url.Parse(srv.URL)
			src, err := PlatformSource(u.Host)
			if err != nil {
				t.Fatal(err)
			}
			src.Client.Transport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
			m := testModule(t, map[string]string{"STUDIO_PIKO_SETUP": "on"})
			m.sourceFor = func() (*Source, error) { return src, nil }
			mux := http.NewServeMux()
			m.Routes(mux)

			e := &ended{TB: t}
			func() {
				defer func() {
					if r := recover(); r != nil && r != (stop{}) {
						panic(r)
					}
				}()
				var o Offer
				untilRead(e, src, "the dialog", func() error {
					o = Offer{}
					w := call(mux, "GET", "/api/piko/offer?install=1", "")
					if err := json.Unmarshal(w.Body.Bytes(), &o); err != nil || o.Install == nil {
						return dialogError{w.Code, w.Body.String(), o.Again}
					}
					return nil
				})
			}()
			if !strings.HasPrefix(e.fatal, c.dialog) || (c.dialog == "") != (e.fatal == "") || reads.Load() != c.reads || e.waits != c.waits {
				t.Errorf("ended %q (want %q), %d reads (want %d), %d waits (want %d)", e.fatal, c.dialog, reads.Load(), c.reads, e.waits, c.waits)
			}
		})
	}
}
