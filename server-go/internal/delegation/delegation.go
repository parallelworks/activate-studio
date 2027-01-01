// Package delegation hands a piece of work to pw code: one session in a
// library folder, with the chosen agent instructions written into that
// folder's AGENTS.md and the goal set, so pw code works until the goal is
// met and does its own splitting. The Studio keeps a record of each
// session it started this way, watches it, and when it finishes indexes
// the folder and lists what the agent wrote. The sessions themselves are
// on the Code page, which marks these.
package delegation

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/agentsmd"
	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// Record is a session the Studio started for a delegated piece of work.
type Record struct {
	Owner     string `json:"owner"`
	Site      string `json:"site"`
	Session   string `json:"session"`
	Workspace string `json:"workspace"`
	// Folder is the library folder it works in, "" when it works outside
	// the library.
	Folder       string `json:"folder,omitempty"`
	Instructions string `json:"instructions,omitempty"`
	Objective    string `json:"objective"`
	Goal         string `json:"goal,omitempty"`
	Started      string `json:"started"`
	// State is working, finished (settled with no error), stopped (on an
	// error, which Error gives), or waiting (for the person's approval).
	State    string   `json:"state"`
	Finished string   `json:"finished,omitempty"`
	Error    string   `json:"error,omitempty"`
	Files    []string `json:"files,omitempty"`
	// More is how many files there are beyond Files.
	More int `json:"more,omitempty"`
	// ModelNote says the session was moved to another model at its start.
	ModelNote string `json:"modelNote,omitempty"`
	// Unrecorded is set on the answer to a start whose record could not
	// be kept: the session runs, but is not listed or finished here.
	Unrecorded string `json:"unrecorded,omitempty"`
}

// Unrecorded is what a start whose record could not be kept says.
const Unrecorded = "the Studio could not keep its record, so it is not listed under Delegated and its folder is not indexed when it finishes; find it on the Code page"

// Start is what to start.
type Start struct {
	Site, Key, Objective, Goal, Model, PermissionMode string
	MaxTurns                                          float64
	// Instructions is an agent instructions template, applied to the
	// folder's AGENTS.md; "" for none.
	Instructions string
	// Folder is a library folder to work in; "" for a new one under
	// agents/<instructions>/.
	Folder string
	// ModelFor moves the new session off a model the person's connection
	// does not offer (agentsites.StartAgent.ModelFor).
	ModelFor func(current string) (pick, why string)
}

// Service starts, records and watches delegated sessions.
type Service struct {
	A     *app.App
	Sites func() *agentsites.Sites
	// Poll is how often a watched session is looked at.
	Poll time.Duration
	// Watch is how long a session is watched before the Studio stops
	// looking; the record says it is still working, and the next look at
	// it (agent_status, the Code page) picks it up again.
	Watch time.Duration
	// Hold is how long a session that has stopped on an error with its
	// goal still active must stay so before its record is finished. The
	// daemon reads such a session idle for a moment at the end of a failed
	// turn, before the goal's check is armed and the session reads running
	// again; the next turn clears the error.
	Hold time.Duration

	mu       sync.Mutex
	watching map[string]bool
	erred    map[string]erred
}

// erred is when a look first found a session stopped on an error with
// its goal active, and the error it had.
type erred struct {
	at  time.Time
	err string
}

// Default is the service Register made.
var Default *Service

// New is a service over a's library and the registered agent sites.
func New(a *app.App) *Service {
	return &Service{A: a, Sites: agentsites.Current, Poll: 20 * time.Second, Watch: 12 * time.Hour, Hold: 2 * time.Second,
		watching: map[string]bool{}, erred: map[string]erred{}}
}

func owner(r *http.Request) string {
	if u := auth.UserOf(r); u != nil && u.ID != "" {
		return u.ID
	}
	return "single"
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// folderFor is a new folder under agents/<who>/ for an objective: the
// date and time and its first words.
func folderFor(who, objective string, now time.Time) string {
	words := strings.Fields(slugRe.ReplaceAllString(strings.ToLower(objective), " "))
	if len(words) > 5 {
		words = words[:5]
	}
	slug := strings.Join(words, "-")
	if len(slug) > 40 {
		slug = strings.TrimRight(slug[:40], "-")
	}
	name := now.UTC().Format("20060102-1504")
	if slug != "" {
		name += "-" + slug
	}
	return "agents/" + who + "/" + name
}

// Start starts a session for the work: instructions into the folder's
// AGENTS.md first, then the session there with the objective and goal.
// Where the site does not see the library, the session works in a
// folder of its own there and the instructions open its brief instead.
func (s *Service) Start(r *http.Request, o Start) (*Record, error) {
	sites := s.Sites()
	if sites == nil {
		return nil, apierr.New(503, "piko is not set up on this Studio")
	}
	auth := s.A.Cfg.AuthEnabled()
	objective := strings.TrimSpace(o.Objective)
	if objective == "" {
		return nil, apierr.New(400, "an objective is required")
	}
	name, body := "", ""
	if o.Instructions != "" {
		if agentsmd.Default == nil {
			return nil, apierr.New(503, "agent instructions are not set up on this Studio")
		}
		n, t, err := agentsmd.Default.Instructions(o.Instructions)
		if err != nil {
			return nil, err
		}
		name, body = n, t
	}
	who := name
	if who == "" {
		who = "delegated"
	}
	rel := o.Folder
	named := rel != ""
	if named {
		c, err := agentsmd.CleanFolder(rel)
		if err != nil || c == "" {
			return nil, apierr.New(400, "folder: a folder in the library, relative to its top, with no .. or dot folders")
		}
		rel = c
	} else {
		rel = folderFor(who, objective, time.Now())
	}
	start := agentsites.StartAgent{Site: o.Site, Key: o.Key, Objective: objective, Goal: o.Goal, MaxTurns: o.MaxTurns,
		Model: o.Model, PermissionMode: o.PermissionMode, Library: s.A.Cfg.KBRoot, Folder: rel, ModelFor: o.ModelFor}
	// The instructions go into the folder before the session is made, so
	// its first turn reads them. The folder is written as the person, like
	// any Library write; where they cannot write it, the session works
	// outside the library.
	//
	// applied is the folder only when these instructions were not in it
	// before, so a start that fails takes out only what it put in, never
	// instructions the person had applied there; made says the folder
	// itself was new.
	var applied agentsmd.Folder
	made := false
	inLibrary := true
	if name != "" {
		f, _, err := agentsmd.Default.FolderToWrite(r, "", rel)
		had := false
		if err == nil {
			had = hasInstructions(f, name)
			_, serr := reach.Stat(s.A.Cfg.KBRoot, filepath.Join(s.A.Cfg.KBRoot, filepath.FromSlash(rel)))
			made = os.IsNotExist(serr)
			err = agentsmd.Default.ApplyNamed(f, name, nil)
		}
		if err == nil && had {
			f = nil
		}
		switch {
		case err == nil:
			applied = f
		case named:
			return nil, err
		default:
			inLibrary = false
		}
	} else if agentsmd.Default == nil {
		inLibrary = false
	} else if _, _, err := agentsmd.Default.FolderToWrite(r, "", rel); err != nil {
		if named {
			return nil, err
		}
		inLibrary = false
	}
	var st *jsonv.Object
	var err error
	if inLibrary {
		st, err = sites.Start(r.Context(), start, auth)
		var ae *apierr.Error
		if err != nil && !named && errors.As(err, &ae) && ae.Status == 400 && strings.Contains(ae.Message, "does not see") {
			inLibrary = false
		}
	}
	if !inLibrary {
		if applied != nil {
			// The site does not see the library: take the instructions out
			// of the folder they went into, and the folder when that left
			// it empty.
			agentsmd.RemoveInstructions(applied, name)
			if made {
				dir := filepath.Join(s.A.Cfg.KBRoot, filepath.FromSlash(rel))
				if reach.Change(s.A.Cfg.KBRoot, dir, os.Remove) == nil {
					reach.Change(s.A.Cfg.KBRoot, filepath.Dir(dir), os.Remove)
				}
			}
		}
		st, err = s.startOutside(r, sites, start, body)
	}
	if err != nil {
		if applied != nil && inLibrary {
			agentsmd.RemoveInstructions(applied, name)
			if made {
				reach.Change(s.A.Cfg.KBRoot, filepath.Join(s.A.Cfg.KBRoot, filepath.FromSlash(rel)), os.Remove)
			}
		}
		return nil, err
	}
	folder := ""
	if v, ok := st.Get("library"); ok {
		folder, _ = v.(string)
	}
	rec := &Record{Owner: owner(r), Site: text(jsonv.Path(st, "site")), Session: text(jsonv.Path(st, "session")),
		Workspace: text(jsonv.Path(st, "workspace")), Folder: folder, Instructions: name, Objective: objective,
		Goal: strings.TrimSpace(o.Goal), Started: time.Now().UTC().Format(time.RFC3339), State: "working",
		ModelNote: text(jsonv.Path(st, "modelNote"))}
	if s.save(rec) != nil {
		out := *rec
		out.Unrecorded = Unrecorded
		return &out, nil
	}
	s.watch(rec.Session, o.Key)
	return rec, nil
}

// hasInstructions says whether f's AGENTS.md already carries the named
// instructions. When it cannot be read it says yes, so nothing the person
// may have put there is taken out.
func hasInstructions(f agentsmd.Folder, name string) bool {
	b, found, err := f.Read(agentsmd.FileName)
	if err != nil {
		return true
	}
	if !found {
		return false
	}
	names, err := agentsmd.Applied(string(b))
	return err != nil || slices.Contains(names, name)
}

// startOutside starts the session where the site does not see the
// library, with the instructions at the top of its brief.
func (s *Service) startOutside(r *http.Request, sites *agentsites.Sites, o agentsites.StartAgent, text string) (*jsonv.Object, error) {
	o.Library, o.Folder = "", ""
	if text != "" {
		o.Objective = "Work by these instructions:\n\n" + text + "\n\n---\n\n" + o.Objective
	}
	return sites.Start(r.Context(), o, s.A.Cfg.AuthEnabled())
}

/* ---- the record ---- */

func (s *Service) file() string {
	return filepath.Join(s.A.Cfg.IndexBase, "delegation", "sessions.json")
}

// maxRecords is how many records are kept for each person; their oldest
// go first, so one person's delegations never push out another's.
const maxRecords = 500

func (s *Service) load() []Record {
	b, _ := unread.Read(s.A.Cfg.IndexBase, s.file(), false, unread.Array)
	var out []Record
	json.Unmarshal(b, &out)
	return out
}

// records is the records for a change, or the refusal where the file
// cannot be read: a record is never saved over records not read. A file
// that is not a list is moved aside (internal/unread).
func (s *Service) records() ([]Record, error) {
	b, err := unread.ForChange(s.A.Cfg.IndexBase, s.file(), unread.Array)
	if err != nil || b == nil {
		return nil, err
	}
	var out []Record
	json.Unmarshal(b, &out)
	return out, nil
}

func (s *Service) store(rs []Record) error {
	rs = trim(rs, maxRecords)
	f := s.file()
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(rs, "", " ")
	if err != nil {
		return err
	}
	tmp := f + ".part"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, f)
}

// trim keeps each person's newest n records, in their order.
func trim(rs []Record, n int) []Record {
	count := map[string]int{}
	keep := make([]bool, len(rs))
	for i := len(rs) - 1; i >= 0; i-- {
		if count[rs[i].Owner] < n {
			count[rs[i].Owner]++
			keep[i] = true
		}
	}
	out := rs[:0:0]
	for i, r := range rs {
		if keep[i] {
			out = append(out, r)
		}
	}
	return out
}

// save adds the record, or replaces the one for its session. A record
// that cannot be written is logged: the session it is for goes on.
func (s *Service) save(rec *Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rs, err := s.records()
	if err != nil {
		s.A.Log.Warn("delegation: the record could not be written", "session", rec.Session, "state", rec.State, "err", err)
		return err
	}
	found := false
	for i := range rs {
		if rs[i].Session == rec.Session && rs[i].Site == rec.Site {
			rs[i] = *rec
			found = true
			break
		}
	}
	if !found {
		rs = append(rs, *rec)
	}
	if err = s.store(rs); err != nil {
		s.A.Log.Warn("delegation: the record could not be written", "session", rec.Session, "state", rec.State, "err", err)
	}
	return err
}

func (s *Service) get(session string) *Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.load() {
		if r.Session == session {
			return &r
		}
	}
	return nil
}

// Mine is the person's records, newest first.
func (s *Service) Mine(r *http.Request) []Record {
	s.mu.Lock()
	rs := s.load()
	s.mu.Unlock()
	who := owner(r)
	out := []Record{}
	for i := len(rs) - 1; i >= 0; i-- {
		if rs[i].Owner == who {
			out = append(out, rs[i])
		}
	}
	return out
}

/* ---- watching ---- */

// Settled is whether a session's status (agentsites Status) means it is
// not working: idle with no active goal, stopped on an error, or waiting
// for the person.
func Settled(st *jsonv.Object) bool {
	switch text(jsonv.Path(st, "status")) {
	case "running":
		return false
	case "awaiting_approval", "live_elsewhere":
		return true
	}
	// A turn that ended on an error (a model the connection does not
	// offer, say) leaves the goal active with nothing working on it. The
	// daemon clears the error when the next turn starts, and Look holds a
	// record for a moment before it believes one (see held).
	if text(jsonv.Path(st, "lastError")) != "" {
		return true
	}
	if len(jsonv.Arr(jsonv.Path(st, "approvals"))) > 0 {
		return true
	}
	return !goalActive(st)
}

// watch looks at the session until it settles, then finishes its record.
// A session already watched is left to that watcher.
func (s *Service) watch(session, key string) {
	s.mu.Lock()
	if s.watching[session] {
		s.mu.Unlock()
		return
	}
	s.watching[session] = true
	s.mu.Unlock()
	s.A.Go("delegation watch "+session, func(ctx context.Context) {
		defer func() {
			s.mu.Lock()
			delete(s.watching, session)
			s.mu.Unlock()
		}()
		until := time.Now().Add(s.Watch)
		for time.Now().Before(until) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(s.Poll):
			}
			if done := s.Look(ctx, session, key); done {
				return
			}
		}
	})
}

// Look reads the session's status once and, when it has settled,
// finishes its record: the folder indexed and its files listed. It
// reports whether the record is finished.
func (s *Service) Look(ctx context.Context, session, key string) bool {
	rec := s.get(session)
	sites := s.Sites()
	if rec == nil || sites == nil {
		return true
	}
	st, err := sites.Status(ctx, rec.Site, key, session, 1, s.A.Cfg.AuthEnabled())
	if err != nil {
		if notFound(err) {
			rec.State, rec.Finished = "gone", time.Now().UTC().Format(time.RFC3339)
			s.save(rec)
			return true
		}
		return false
	}
	if !Settled(st) || !s.held(session, st) {
		if rec.State != "working" {
			rec.State = "working"
			s.save(rec)
		}
		return false
	}
	// A session still waiting for an approval was finished when it began
	// to wait: look again on the next poll, without indexing the folder
	// and rewriting the record each time.
	if rec.State == "waiting" && waiting(st) {
		return false
	}
	s.finish(ctx, rec, st)
	return rec.State != "waiting"
}

// held says whether a settled session has stayed settled long enough to
// finish its record. Only a session stopped on an error with its goal
// still active is held, for s.Hold from the first look that found it so
// with the same error: a goal session reads that way for a moment between
// a failed turn and the goal's check, and the check goes on with a new
// turn when the error was a passing one.
func (s *Service) held(session string, st *jsonv.Object) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := text(jsonv.Path(st, "lastError"))
	if e == "" || waiting(st) || !goalActive(st) {
		delete(s.erred, session)
		return true
	}
	now := time.Now()
	if s.erred == nil {
		s.erred = map[string]erred{}
	}
	first, ok := s.erred[session]
	if !ok || first.err != e {
		s.erred[session] = erred{now, e}
		return false
	}
	if now.Sub(first.at) < s.Hold {
		return false
	}
	delete(s.erred, session)
	return true
}

// goalActive says whether the session's goal is set and not paused.
func goalActive(st *jsonv.Object) bool {
	g := jsonv.Obj(jsonv.Path(st, "goal"))
	if g == nil {
		return false
	}
	active, _ := g.Get("active")
	paused, _ := g.Get("paused")
	return active == true && paused != true
}

// waiting says whether a settled session waits for a person to approve a
// call.
func waiting(st *jsonv.Object) bool {
	return text(jsonv.Path(st, "status")) == "awaiting_approval" || len(jsonv.Arr(jsonv.Path(st, "approvals"))) > 0
}

// notFound says whether err is the session not being there: this host's
// daemon answers *pwcode.DaemonError, the platform *apierr.Error.
func notFound(err error) bool {
	var de *pwcode.DaemonError
	if errors.As(err, &de) && de.Status == http.StatusNotFound {
		return true
	}
	var ae *apierr.Error
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

func (s *Service) finish(ctx context.Context, rec *Record, st *jsonv.Object) {
	rec.Error = text(jsonv.Path(st, "lastError"))
	switch {
	case waiting(st):
		rec.State = "waiting"
	case rec.Error != "":
		rec.State = "stopped"
	default:
		rec.State = "finished"
	}
	if rec.State != "waiting" {
		rec.Finished = time.Now().UTC().Format(time.RFC3339)
	}
	// The folder is listed and indexed as the Studio, from a poll with no
	// request behind it: not while the shared library follows its
	// folders' permissions (internal/foldergate).
	if rec.Folder != "" && foldergate.Require(ctx, s.A.FolderGateOn()) == nil {
		kb.ReindexForDir(ctx, kb.ProviderIndexer{A: s.A}, rec.Folder)
		rec.Files, rec.More = s.files(rec.Folder)
	}
	s.save(rec)
}

// maxFiles is how many of a folder's files a record lists.
const maxFiles = 50

// files is what is in a library folder, newest first, leaving out hidden
// files and the AGENTS.md the Studio wrote.
func (s *Service) files(rel string) ([]string, int) {
	root := s.A.Cfg.KBRoot
	dir := filepath.Join(root, filepath.FromSlash(rel))
	type file struct {
		rel string
		mod time.Time
	}
	var all []file
	reach.WalkDir(root, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") && p != dir {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || p == filepath.Join(dir, agentsmd.FileName) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		sub, _ := filepath.Rel(root, p)
		all = append(all, file{filepath.ToSlash(sub), info.ModTime()})
		return nil
	})
	sort.Slice(all, func(i, j int) bool { return all[i].mod.After(all[j].mod) })
	out := []string{}
	for _, f := range all[:min(len(all), maxFiles)] {
		out = append(out, f.rel)
	}
	return out, len(all) - len(out)
}

// Resume watches the local sessions whose records say they are still
// working, after a restart. Sessions on clusters need the person's key,
// which is not kept; they are looked at again when the person asks.
func (s *Service) Resume() {
	s.mu.Lock()
	rs := s.load()
	s.mu.Unlock()
	for _, r := range rs {
		if r.State == "working" && r.Site == agentsites.Local {
			s.watch(r.Session, "")
		}
	}
}

// text is a string read from JSON, "" for anything else (absent, null).
func text(v any) string {
	s, _ := v.(string)
	return s
}
