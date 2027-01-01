package tryagain_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
	"github.com/parallelworks/activate-studio/server-go/internal/tryagain"
)

// source is a platform at srv, trusted where trust is set, as the install
// reads one.
func source(t *testing.T, srv *httptest.Server, trust bool) *pikoinstall.Source {
	t.Helper()
	u, _ := url.Parse(srv.URL)
	src, err := pikoinstall.PlatformSource(u.Host)
	if err != nil {
		t.Fatal(err)
	}
	if trust {
		src.Client.Transport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	}
	return src
}

// TestMoment holds the rule to the errors the install gives for each way a
// platform fails: an answer of 5xx or 429, no answer in time, a refused or
// cut-off connection are of the moment; a 404, a certificate not trusted
// and a manifest that does not verify are not.
func TestMoment(t *testing.T) {
	standIn := func(h http.HandlerFunc) *httptest.Server {
		s := httptest.NewTLSServer(h)
		t.Cleanup(s.Close)
		return s
	}
	answering := func(code int) *httptest.Server {
		return standIn(func(w http.ResponseWriter, r *http.Request) {
			if code == http.StatusOK {
				w.Write([]byte("not a signed manifest"))
				return
			}
			http.Error(w, "no", code)
		})
	}
	manifest := func(src *pikoinstall.Source, ctx context.Context) error {
		_, err := src.Manifest(ctx)
		return err
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := l.Addr().String()
	l.Close()
	refused, _ := pikoinstall.PlatformSource(closed)
	late := standIn(func(w http.ResponseWriter, r *http.Request) { time.Sleep(2 * time.Second) })
	cut := standIn(func(w http.ResponseWriter, r *http.Request) {
		if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
			c.Close()
		}
	})
	srv := answering(404)

	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{"503", manifest(source(t, answering(503), true), context.Background()), true},
		{"502", manifest(source(t, answering(502), true), context.Background()), true},
		{"429", manifest(source(t, answering(429), true), context.Background()), true},
		{"404", manifest(source(t, answering(404), true), context.Background()), false},
		{"403", manifest(source(t, answering(403), true), context.Background()), false},
		{"a manifest that does not verify", manifest(source(t, answering(200), true), context.Background()), false},
		{"a certificate not trusted, as the install says it", manifest(source(t, srv, false), context.Background()), false},
		{"a certificate not trusted, as Go says it", func() error {
			_, err := source(t, srv, false).Client.Get(srv.URL)
			return err
		}(), false},
		{"refused", manifest(refused, context.Background()), true},
		{"no answer in time", func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			return manifest(source(t, late, true), ctx)
		}(), true},
		{"the connection cut off", manifest(source(t, cut, true), context.Background()), true},
		{"a pw download answered 503", errors.New("the platform answered 503 Service Unavailable for pw-darwin-arm64"), true},
		{"nil", nil, false},
	} {
		if c.err == nil && c.name != "nil" {
			t.Errorf("%s: no error", c.name)
			continue
		}
		if got := tryagain.Moment(c.err); got != c.want {
			t.Errorf("%s: Moment(%v) = %v, want %v", c.name, c.err, got, c.want)
		}
	}
}

// fake is a test that Read may end: Fatalf records and stops the read.
type fake struct {
	testing.TB
	fatal string
	logs  []string
}

type stopped struct{}

func (f *fake) Helper()                        {}
func (f *fake) Logf(format string, a ...any)   { f.logs = append(f.logs, fmt.Sprintf(format, a...)) }
func (f *fake) Fatalf(format string, a ...any) { f.fatal = fmt.Sprintf(format, a...); panic(stopped{}) }

func run(f *fake, read func() (string, error)) (v string) {
	defer func() {
		if r := recover(); r != nil && r != (stopped{}) {
			panic(r)
		}
	}()
	return tryagain.Read(f, "the manifest", read)
}

// TestRead tries again after each wait while the failure is of the moment,
// and stops at once at any other, or after the last wait.
func TestRead(t *testing.T) {
	waits, within := tryagain.Waits, tryagain.Within
	t.Cleanup(func() { tryagain.Waits, tryagain.Within = waits, within })
	tryagain.Waits = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	tryagain.Within = time.Minute
	moment := errors.New("the platform answered 503 Service Unavailable for its CLI manifest")
	other := errors.New("the platform answered 404 Not Found for its CLI manifest")
	reads := func(errs ...error) (func() (string, error), *atomic.Int32) {
		var n atomic.Int32
		return func() (string, error) {
			i := int(n.Add(1)) - 1
			if i < len(errs) && errs[i] != nil {
				return "", errs[i]
			}
			return "the list", nil
		}, &n
	}

	f := &fake{TB: t}
	read, n := reads(moment, moment, nil)
	if v := run(f, read); v != "the list" || n.Load() != 3 || f.fatal != "" || len(f.logs) != 2 {
		t.Errorf("503 twice then the list: %q after %d reads, fatal %q, logs %q", v, n.Load(), f.fatal, f.logs)
	}
	if !strings.Contains(strings.Join(f.logs, "\n"), "the manifest failed for now") {
		t.Errorf("logs: %q", f.logs)
	}

	f = &fake{TB: t}
	read, n = reads(other)
	if run(f, read); n.Load() != 1 || !strings.Contains(f.fatal, "404") || len(f.logs) != 0 {
		t.Errorf("404: %d reads, fatal %q, logs %q", n.Load(), f.fatal, f.logs)
	}

	f = &fake{TB: t}
	read, n = reads(moment, moment, moment, moment, moment)
	if run(f, read); n.Load() != 4 || !strings.Contains(f.fatal, "503") {
		t.Errorf("503 every time: %d reads (want 4), fatal %q", n.Load(), f.fatal)
	}

	// Within bounds the waits from the first try.
	tryagain.Waits = []time.Duration{time.Millisecond, time.Hour}
	f = &fake{TB: t}
	read, n = reads(moment, moment, nil)
	if run(f, read); n.Load() != 2 || !strings.Contains(f.fatal, "503") {
		t.Errorf("a wait past Within: %d reads (want 2), fatal %q", n.Load(), f.fatal)
	}
}
