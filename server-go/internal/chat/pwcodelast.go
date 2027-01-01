package chat

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// The model each person chose last for pw code here, beside a new chat's
// message box, in a session's own composer or at the Code page's start. A
// new pw code chat starts with it, whatever browser it is in; the model
// Settings names is for a person who has chosen none, or whose own is gone.

// lastModel is that model, with the allocation that bills it ("" for none).
type lastModel struct {
	Model      string `json:"model"`
	Allocation string `json:"allocation,omitempty"`
	At         string `json:"at,omitempty"`
}

// lastModelStore keeps them by person in INDEX_BASE/pwcode-models.json.
// One that cannot be read is not written over: what people choose
// meanwhile is kept in memory, and joins the file's once it reads, at the
// next look (unread.Kept).
type lastModelStore struct {
	file string
	mu   sync.Mutex
	all  map[string]lastModel
	kept unread.Kept
}

func (s *lastModelStore) load() {
	if s.all == nil {
		s.all = map[string]lastModel{}
		s.kept.IndexBase, s.kept.File, s.kept.Kind = filepath.Dir(s.file), s.file, lastModelsKind
		s.take(s.kept.Load())
		return
	}
	// One not read is looked at again; once it reads, what was chosen or
	// forgotten meanwhile is written into it.
	if b, ok := s.kept.Again(); ok {
		s.take(b)
		if s.kept.Owed() {
			s.write()
		}
	}
}

// take takes into memory the models of a file read, for the people memory
// has none for (a model forgotten meanwhile is kept as one of none).
func (s *lastModelStore) take(b []byte) {
	var was map[string]lastModel
	_ = json.Unmarshal(b, &was)
	for user, l := range was {
		if _, ok := s.all[user]; !ok {
			s.all[user] = l
		}
	}
}

// lastModelsKind is what pwcode-models.json holds.
func lastModelsKind(b []byte) bool {
	var v map[string]lastModel
	return json.Unmarshal(b, &v) == nil
}

func (s *lastModelStore) get(user string) lastModel {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	return s.all[user]
}

// set keeps l for user, or forgets theirs where it names no model.
func (s *lastModelStore) set(user string, l lastModel) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	had, ok := s.all[user]
	// While the file cannot be read, one forgotten is kept as one of none
	// even where memory has none: the file may have one.
	if had.Model == l.Model && had.Allocation == l.Allocation && (ok || s.kept.Err() == nil) {
		return
	}
	if l.Model != "" {
		l.At = time.Now().UTC().Format(time.RFC3339)
	}
	// One of none stands for a model forgotten until the file is written.
	s.all[user] = lastModel{Model: l.Model, Allocation: l.Allocation, At: l.At}
	s.write()
}

// write writes the models; kept in memory only while the file cannot be
// read. Call with mu.
func (s *lastModelStore) write() {
	was, err := s.kept.Before()
	if err != nil {
		return
	}
	s.take(was)
	maps.DeleteFunc(s.all, func(_ string, l lastModel) bool { return l.Model == "" })
	b, _ := json.MarshalIndent(s.all, "", "  ")
	tmp := s.file + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, s.file)
	}
}

func (m *Module) lastModels() *lastModelStore {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	if m.pw.last == nil {
		m.pw.last = &lastModelStore{file: filepath.Join(m.A.Cfg.IndexBase, "pwcode-models.json")}
	}
	return m.pw.last
}

// keepsModel is whether there is a person to keep a model for: the one
// signed in, or on a Studio without sign-in everyone there.
func (m *Module) keepsModel(r *http.Request) bool {
	return !m.A.Cfg.AuthEnabled() || user(r) != nil
}

// choseModel keeps the model the viewer chose for a session, on another
// machine where relay. An allocation of nil says nothing of what bills it,
// so the one it had stays.
func (m *Module) choseModel(r *http.Request, model string, allocation *string, relay bool) {
	model = strings.TrimSpace(model)
	if model == "" || (relay && machinesModel(model)) || len(model) > 300 || len(deref(allocation)) > 300 || !m.keepsModel(r) {
		return
	}
	l := lastModel{Model: model, Allocation: deref(allocation)}
	if had := m.lastModels().get(userID(r)); allocation == nil && had.Model == model {
		l.Allocation = had.Allocation
	}
	m.lastModels().set(userID(r), l)
}

// machinesModel is whether a model is one a machine has of its own (an
// inference server set up there), which no other machine knows.
func machinesModel(id string) bool {
	return !platformModel(id) && !pwcode.IsClaudeModel(id)
}

// rememberModel is PUT /api/chat/pwcode/model {model, allocation, machine}:
// the model picked beside a new chat's message box, kept as it is picked, so
// that a page loaded again before the first message still has it. machine is
// the one the chat is set to start on.
func (m *Module) rememberModel(w http.ResponseWriter, r *http.Request) error {
	b, err := reqbody.Read(r)
	if err != nil {
		return err
	}
	model := strings.TrimSpace(jsString(b.Get("model")))
	if model == "" {
		return apierr.New(http.StatusBadRequest, "Name the model.")
	}
	var alloc *string
	if v, ok := b.Get("allocation").(string); ok {
		alloc = &v
	}
	machine := strings.TrimSpace(jsString(b.Get("machine")))
	m.choseModel(r, model, alloc, machine != "" && machine != directMachine)
	l := m.startModel(r)
	return reqbody.OK(w, reqbody.O("lastModel", l.Model, "lastAllocation", l.Allocation))
}

// startModel is the model the viewer's new chats start with where they pick
// none: the one they chose last.
func (m *Module) startModel(r *http.Request) lastModel {
	if !m.keepsModel(r) {
		return lastModel{}
	}
	l := m.lastModels().get(userID(r))
	if m.endpointOnlyHere(r) {
		// With no sign-in, a model of piko's own list: the last where it
		// is one, else the entry the Studio handed piko.
		if em := m.endpointOnlyModel(l.Model); em != l.Model {
			return lastModel{Model: em}
		}
	}
	if l.Model == "" || (pwcode.IsClaudeModel(l.Model) && pwcode.ClaudeCodeOff(auth.ContextWithUser(r.Context(), user(r))) != "") {
		return lastModel{}
	}
	return l
}

// createWithLast makes a session, on last where it names a model. One that
// pw code refuses for its model (gone, or not for this person any more) is
// made without it, and the model is kept no longer.
func (m *Module) createWithLast(ctx context.Context, r *http.Request, c pwcode.Client, req *jsonv.Object, last lastModel) (*jsonv.Object, error) {
	if last.Model == "" {
		return pwcode.CreateSession(ctx, c, req)
	}
	on := req.Clone()
	on.Set("model", last.Model)
	if last.Allocation != "" {
		on.Set("allocation", last.Allocation)
	}
	s, err := pwcode.CreateSession(ctx, c, on)
	var de *pwcode.DaemonError
	if !errors.As(err, &de) {
		return s, err
	}
	switch de.Status {
	case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusUnprocessableEntity:
	default:
		return s, err
	}
	s, again := pwcode.CreateSession(ctx, c, req)
	if again != nil && again.Error() != pwcode.NoModel {
		// Refused for something else too.
		return nil, err
	}
	m.lastModels().set(userID(r), lastModel{})
	return s, again
}
