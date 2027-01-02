package kb

import (
	"net/http"

	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
)

// Added is told of each request that put files into a library, the main
// library or a person's own, by upload, by URL or by copy, once it has
// answered with success. The getting-started checklist records the first
// one of each person (internal/gettingstarted); nil, nothing is told.
var Added func(r *http.Request)

// added calls Added after next answers a request with a 2xx status.
func added(next func(w http.ResponseWriter, r *http.Request) error) func(w http.ResponseWriter, r *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		sw := &statusWriter{ResponseWriter: w}
		err := next(sw, r)
		if err == nil && sw.status >= 200 && sw.status < 300 && Added != nil {
			Added(r)
		}
		return err
	}
}

// statusWriter keeps the status a handler wrote; a handler that writes a
// body first has written 200.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// changed records a change to the main library by the person in r
// (mainlib.Changed): one app log line for each path.
func (m *Module) changed(r *http.Request, action string, paths ...string) {
	mainlib.Changed(m.A.Log, r, action, paths...)
}

// changedMoves is changed for moved, renamed or copied items, each with
// where it went.
func (m *Module) changedMoves(r *http.Request, action string, moved []Moved) {
	for _, mv := range moved {
		mainlib.ChangedTo(m.A.Log, mainlib.Account(r), action, mv.From, mv.To)
	}
}

// LabelsChanged tells open pages that labels the Studio keeps for lib were
// changed by r's person; the main library's tell them as its files do.
func LabelsChanged(r *http.Request, lib Library) {
	if lib.AsViewer() || lib.Bucket {
		mainlib.TouchFor(mainlib.Account(r))
		return
	}
	mainlib.Touch()
}
