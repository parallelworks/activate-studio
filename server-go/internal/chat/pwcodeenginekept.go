package chat

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/codesessions"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// On a Studio of one (no sign-in) the engine a new chat starts with is the
// one last chosen there, in any browser or the app window: each switch
// keeps it, a chat's (PUT /api/chat/conversations/{id}/engine) and a new
// chat's (PUT /api/chat/engine), and so does Install and use my endpoint,
// which switches to piko where it is pressed. engineState takes it in
// place of the browser's own last choice, so a kept engine that cannot
// answer now is taken as that browser's would be, and stays kept. A
// shared Studio keeps none: each person's browser says theirs.

// keptEngine is that engine, with when it was chosen.
type keptEngine struct {
	Engine string `json:"engine"`
	At     string `json:"at,omitempty"`
}

// engineKeptStore keeps it in INDEX_BASE/chat-engine.json. One that cannot
// be read is not written over: a choice made meanwhile is kept in memory,
// and written once the file reads (unread.Kept).
type engineKeptStore struct {
	file string
	mu   sync.Mutex
	read bool
	now  keptEngine
	kept unread.Kept
}

// keptEngineKind is what chat-engine.json holds.
func keptEngineKind(b []byte) bool {
	var v keptEngine
	return json.Unmarshal(b, &v) == nil
}

func (s *engineKeptStore) load() {
	if !s.read {
		s.read = true
		s.kept.IndexBase, s.kept.File, s.kept.Kind = filepath.Dir(s.file), s.file, keptEngineKind
		s.take(s.kept.Load())
		return
	}
	if b, ok := s.kept.Again(); ok {
		s.take(b)
		if s.kept.Owed() {
			s.write()
		}
	}
}

// take takes the file's engine where memory has none: one chosen while
// the file could not be read is the later.
func (s *engineKeptStore) take(b []byte) {
	if s.now.Engine != "" || len(b) == 0 {
		return
	}
	var v keptEngine
	if json.Unmarshal(b, &v) == nil {
		s.now = v
	}
}

func (s *engineKeptStore) get() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	return s.now.Engine
}

func (s *engineKeptStore) set(engine string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	if s.now.Engine == engine && s.kept.Err() == nil {
		return
	}
	s.now = keptEngine{Engine: engine, At: time.Now().UTC().Format(time.RFC3339)}
	s.write()
}

// write writes the engine; kept in memory only while the file cannot be
// read. Call with mu.
func (s *engineKeptStore) write() {
	was, err := s.kept.Before()
	if err != nil {
		return
	}
	s.take(was)
	b, _ := json.MarshalIndent(s.now, "", "  ")
	tmp := s.file + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, s.file)
	}
}

func (m *Module) keptEngines() *engineKeptStore {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	if m.pw.engine == nil {
		m.pw.engine = &engineKeptStore{file: filepath.Join(m.A.Cfg.IndexBase, "chat-engine.json")}
	}
	return m.pw.engine
}

// keptEngine is the engine last chosen on a Studio of one, "" on a shared
// Studio or where none was chosen yet.
func (m *Module) keptEngine() string {
	if m.A.Cfg.AuthEnabled() {
		return ""
	}
	return m.keptEngines().get()
}

// keepEngine keeps engine as the one last chosen, on a Studio of one; it
// says whether it was kept.
func (m *Module) keepEngine(engine string) bool {
	if m.A.Cfg.AuthEnabled() {
		return false
	}
	m.keptEngines().set(engine)
	return true
}

// switchNewChat is PUT /api/chat/engine {engine}: the person switches what
// answers a chat that has no conversation yet. Taken from the Studio's own
// pages only, and only for an engine this Studio offers that can answer,
// as the menu offers them; kept on a Studio of one ({"kept": true}). A
// shared Studio keeps none and checks nothing: the browser's own choice
// stands there, as before ({"kept": false}).
func (m *Module) switchNewChat(w http.ResponseWriter, r *http.Request) error {
	if codesessions.CrossSite(r) {
		return apierr.New(http.StatusForbidden, "What answers new chats is switched from the Studio's own pages.")
	}
	b, err := reqbody.Read(r)
	if err != nil {
		return err
	}
	engine := jsString(b.M()["engine"])
	if m.A.Cfg.AuthEnabled() {
		return reqbody.OK(w, reqbody.O("engine", engine, "kept", false))
	}
	outside := m.harnessNamed(engine)
	if engine != enginePWCode && engine != engineStudio && outside == nil {
		return apierr.New(http.StatusBadRequest, "engine is pwcode, studio, or a harness this Studio offers")
	}
	if engine == enginePWCode {
		if why, _ := m.pwcodeWhyFor(r, nil); why != "" {
			return pwErr(http.StatusConflict, why)
		}
	}
	if outside != nil {
		if why := m.harnessWhy(user(r), outside); why != "" {
			return pwErr(http.StatusConflict, why)
		}
	}
	return reqbody.OK(w, reqbody.O("engine", engine, "kept", m.keepEngine(engine)))
}
