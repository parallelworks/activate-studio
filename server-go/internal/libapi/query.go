package libapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
	"io"
	"io/fs"
	"math/big"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

func readBody(r *http.Request) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return []byte("{}"), nil
	}
	return b, nil
}

func (s *Service) query(w http.ResponseWriter, r *http.Request) error {
	body, err := readBody(r)
	if err != nil {
		return err
	}
	viewer, err := s.viewer(r)
	if err != nil {
		return err
	}
	ctx, commands := gufitrace.Start(s.personReason(search.WithKeptAnswers(s.asAdmin(r)), r), "query")
	res, err := s.Engine.QueryScope(ctx, body, viewer, s.kbLabel())
	cmds := commands()
	if cmds == nil {
		cmds = []gufitrace.Command{}
	}
	if err != nil {
		return gufiError(w, err, cmds)
	}
	b, err := jsonobj.Marshal(res)
	if err != nil {
		return err
	}
	g, _ := jsonobj.Marshal(cmds)
	out := append(append(append(b[:len(b)-1:len(b)-1], []byte(`,"gufi":`)...), g...), '}')
	writeRaw(w, 200, out)
	return nil
}

// asAdmin is r's context, marked where the person in it administers the
// Studio.
func (s *Service) asAdmin(r *http.Request) context.Context {
	if admin, _ := mainlib.AdminRequest(s.a, r); admin {
		return search.Administers(r.Context())
	}
	return r.Context()
}

// gufiError answers an error the client may see with the GUFI commands that
// ran before it; any other error is the handler's.
func gufiError(w http.ResponseWriter, err error, cmds []gufitrace.Command) error {
	var kb *apierr.Error
	if errors.As(err, &kb) {
		apierr.JSON(w, kb.Status, struct {
			Error string              `json:"error"`
			Gufi  []gufitrace.Command `json:"gufi"`
		}{kb.Message, cmds})
		return nil
	}
	return err
}

// exportRefused: a full export writes every row where the query runs, or
// sends them, so where people sign in its administrators and each library's
// owner run one, or everyone where the Studio's setting says so.
const exportRefused = search.ExportRefused

// queryExport is POST /api/query/export: the body POST /api/query takes,
// or saved naming a saved query (the body's other fields over its payload),
// with name, format, overwrite and destination. destination "server" (the
// default) writes every row the query matches where the query runs, on the
// library's own host for one there (search.Engine.Export); "download" sends
// the file to the person: it answers a one-time link the page saves from, so

// FullDownloadOff is why a full export is not sent to the person's computer
// on a Studio people sign in to: it is kept on the server instead, where
// its size is the host's to bear, not every visitor's.
const FullDownloadOff = "On a Studio people sign in to, a full export is kept on the server, not downloaded."

// the download streams to disk (search.Engine.ExportDownload).
func (s *Service) queryExport(w http.ResponseWriter, r *http.Request) error {
	body, err := readBody(r)
	if err != nil {
		return err
	}
	viewer, err := s.viewer(r)
	if err != nil {
		return err
	}
	admin, _ := mainlib.AdminRequest(s.a, r)
	// A person, never the deployment's own listing: where people sign in the
	// front refuses a request without one, and the setting is people's.
	everyone := viewer != nil && s.a.Settings.Effective().QueryExporters == "everyone"
	access := search.ExportAccess{Admin: admin, Everyone: everyone}
	// Refused before the name or a saved query it names is read, so a person
	// who may not export learns nothing of either. A saved query's payload
	// can name the library of whoever saved it, so a refusal is asked again
	// over the payload, and answered with the first one.
	refusal := s.Engine.ExportPermit(r.Context(), body, viewer, s.kbLabel(), access)
	merged, mergeErr := s.withSaved(body)
	if refusal != nil {
		if mergeErr != nil || s.Engine.ExportPermit(r.Context(), merged, viewer, s.kbLabel(), access) != nil {
			return refusal
		}
	} else if mergeErr != nil {
		return mergeErr
	}
	body = merged
	var b struct {
		Destination string `json:"destination"`
		Name        string `json:"name"`
		Overwrite   bool   `json:"overwrite"`
	}
	_ = json.Unmarshal(body, &b)
	// A person who is not an administrator overwrites only their own export:
	// the folder is shared, and the file would be theirs to fetch before its
	// record said so.
	if !admin && b.Overwrite && b.Name != "" && b.Destination != search.ExportDownload {
		dir := s.Engine.ExportDir()
		if p, err := search.ExportPath(dir, b.Name); err == nil {
			if _, err := os.Lstat(p); err == nil && !madeBy(dir, filepath.Base(p), viewerKey(viewer)) {
				return apierr.New(403, "%s is another person's export; choose another name.", b.Name)
			}
		}
	}
	ctx, commands := gufitrace.Start(s.asAdmin(r), "query")
	cmds := func() []gufitrace.Command {
		c := commands()
		if c == nil {
			return []gufitrace.Command{}
		}
		return c
	}
	if b.Destination == search.ExportDownload {
		if s.authEnabled(r) {
			return apierr.New(403, "%s", FullDownloadOff)
		}
		res, err := s.Engine.ExportDownload(ctx, body, viewer, s.kbLabel(), access)
		if err != nil {
			return gufiError(w, err, cmds())
		}
		// The file waits for the page's download link, which the browser or
		// the app window streams to disk; the page never holds the rows.
		tok, err := keepForFetch(res, viewer)
		if err != nil {
			return err
		}
		apierr.JSON(w, 200, struct {
			*search.ExportResult
			Name string              `json:"name"`
			URL  string              `json:"url"`
			Gufi []gufitrace.Command `json:"gufi"`
		}{res.ExportResult, filepath.Base(res.File), "/api/query/export-downloads/" + tok, cmds()})
		return nil
	}
	res, err := s.Engine.Export(ctx, body, viewer, s.kbLabel(), access)
	if err != nil {
		return gufiError(w, err, cmds())
	}
	// Only a file on this computer has a link here, and only for a person who
	// may fetch it (an export's file is the administrators' where people sign
	// in, unless the setting opens full exports to everyone): a library's
	// owner exports their own library, and reads the path it names.
	var download []string
	if !res.Remote {
		if err := recordMakers(s.Engine.ExportDir(), res.Files, viewerKey(viewer)); err != nil {
			s.a.Log.Warn("query export: who made it was not recorded: " + err.Error())
		}
	}
	if !res.Remote && (admin || access.Everyone) {
		download = make([]string, len(res.Files))
		for i, f := range res.Files {
			download[i] = "/api/query/exports/" + url.PathEscape(filepath.Base(f))
		}
	}
	apierr.JSON(w, 200, struct {
		*search.ExportResult
		Download []string            `json:"download"`
		Gufi     []gufitrace.Command `json:"gufi"`
	}{res, download, cmds()})
	return nil
}

// withSaved is body with the payload of the saved query its saved names
// under its own fields; a body without saved is as it is.
func (s *Service) withSaved(body []byte) ([]byte, error) {
	var b map[string]json.RawMessage
	if json.Unmarshal(body, &b) != nil || b == nil {
		return nil, &apierr.Validation{Message: "body must be an object"}
	}
	raw, ok := b["saved"]
	if !ok {
		return body, nil
	}
	var id string
	if json.Unmarshal(raw, &id) != nil || id == "" {
		return nil, apierr.New(400, "saved is the id of a saved query")
	}
	for _, e := range s.loadSaved() {
		var q struct {
			ID      any                        `json:"id"`
			Payload map[string]json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(e, &q) != nil || q.ID != id {
			continue
		}
		if q.Payload == nil {
			q.Payload = map[string]json.RawMessage{}
		}
		for k, v := range b {
			if k != "saved" {
				q.Payload[k] = v
			}
		}
		return json.Marshal(q.Payload)
	}
	return nil, apierr.New(404, "no saved query %s", id)
}

// exportFile is GET /api/query/exports/{name}: an export's file, for whoever
// may run a full export.
func (s *Service) exportFile(w http.ResponseWriter, r *http.Request) error {
	admin, _ := mainlib.AdminRequest(s.a, r)
	viewer, err := s.viewer(r)
	if err != nil {
		return err
	}
	// A person, never the deployment's own listing, as the export itself asks.
	everyone := viewer != nil && s.a.Settings.Effective().QueryExporters == "everyone"
	if !admin && !everyone {
		return apierr.New(403, exportRefused)
	}
	name := r.PathValue("name")
	p, err := search.ExportPath(s.Engine.ExportDir(), name)
	if err != nil {
		return err
	}
	// Opened to everyone, a person fetches only an export they made: the
	// folder is shared, and its names are the maker's or the time.
	if !admin && !madeBy(s.Engine.ExportDir(), name, viewerKey(viewer)) {
		return apierr.New(404, "no export named %s", name)
	}
	// A link put in the folder is not followed: only what an export wrote.
	// The file opened must be the one Lstat saw, in case a link took its
	// name in between.
	seen, err := os.Lstat(p)
	if err != nil || !seen.Mode().IsRegular() {
		return apierr.New(404, "no export named %s", name)
	}
	f, err := os.Open(p)
	if err != nil {
		return apierr.New(404, "no export named %s", name)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(seen, st) {
		return apierr.New(404, "no export named %s", name)
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	http.ServeContent(w, r, name, st.ModTime(), f)
	return nil
}

func writeRaw(w http.ResponseWriter, status int, b []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(status)
	w.Write(b)
}

func (s *Service) querySQL(w http.ResponseWriter, r *http.Request) error {
	body, err := readBody(r)
	if err != nil {
		return err
	}
	viewer, err := s.viewer(r)
	if err != nil {
		return err
	}
	res, err := s.Engine.QuerySQL(r.Context(), body, viewer, s.kbLabel())
	if err != nil {
		return err
	}
	apierr.JSON(w, 200, res)
	return nil
}

// Saved queries (INDEX_BASE/saved-queries.json), as query.ts keeps them.

func (s *Service) savedFile() string { return filepath.Join(s.a.Cfg.IndexBase, "saved-queries.json") }

func isoNow() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

const starters = `[{"id":"starter-large","name":"Files over 10 MB","createdAt":"%s","payload":{"builder":{"source":"files","filters":[{"field":"size","op":"gt","value":"10485760"}],"groupBy":"none","sort":"size","dir":"desc","limit":200,"subtree":""}}},{"id":"starter-pdfs","name":"Largest PDFs","createdAt":"%s","payload":{"builder":{"source":"files","filters":[{"field":"extension","op":"eq","value":"pdf"}],"groupBy":"none","sort":"size","dir":"desc","limit":100,"subtree":""}}}]`

// loadSaved is the saved queries, none where the file cannot be read.
func (s *Service) loadSaved() []json.RawMessage {
	out, _ := s.saved(false)
	return out
}

func (s *Service) savedForChange() ([]json.RawMessage, error) { return s.saved(true) }

// saved is the saved queries, or why the file was not read: a change is
// never saved over queries not read. For a change that writes (a query
// saved), a file that is not JSON is moved aside, and the change starts
// from none; any other read leaves it (internal/unread).
func (s *Service) saved(change bool) ([]json.RawMessage, error) {
	f := s.savedFile()
	if _, err := os.Lstat(f); errors.Is(err, fs.ErrNotExist) {
		now := isoNow()
		raw := strings.ReplaceAll(starters, "%s", now)
		var seeded []json.RawMessage
		json.Unmarshal([]byte(raw), &seeded)
		if b, err := indent1(seeded); err == nil {
			os.WriteFile(f, b, posixaccess.OwnFile(0o644))
		}
		return seeded, nil
	}
	b, err := unread.Read(s.a.Cfg.IndexBase, f, false, json.Valid)
	if change {
		b, err = unread.ForChange(s.a.Cfg.IndexBase, f, json.Valid)
	}
	if err != nil || b == nil {
		return []json.RawMessage{}, err
	}
	var out []json.RawMessage
	if json.Unmarshal(b, &out) != nil {
		// JSON.parse of something not a list answers as it is.
		return []json.RawMessage{json.RawMessage(b)}, nil
	}
	if out == nil {
		out = []json.RawMessage{}
	}
	return out, nil
}

// indent1 is JSON.stringify(v, null, 1) of raw values kept as they are.
func indent1(v []json.RawMessage) ([]byte, error) {
	b, err := jsonobj.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out strings.Builder
	if err := jsonIndent(&out, b, " "); err != nil {
		return nil, err
	}
	return []byte(out.String()), nil
}

func (s *Service) savedList(w http.ResponseWriter, r *http.Request) error {
	b, err := jsonobj.Marshal(s.loadSaved())
	if err != nil {
		return err
	}
	writeRaw(w, 200, b)
	return nil
}

func randID() string {
	n, _ := rand.Int(rand.Reader, big.NewInt(1e4))
	return "q" + strconv.FormatInt(time.Now().UnixMilli(), 36) + n.String()
}

func (s *Service) savedAdd(w http.ResponseWriter, r *http.Request) error {
	body, err := readBody(r)
	if err != nil {
		return err
	}
	var b struct {
		Name    any             `json:"name"`
		Payload json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(body, &b) != nil {
		return &apierr.Validation{Message: "body must be an object"}
	}
	name := ""
	if b.Name != nil {
		name = jsString(b.Name)
	}
	name = strings.TrimSpace(name)
	if u := []rune(name); len(u) > 80 {
		name = string(u[:80])
	}
	if name == "" || len(b.Payload) == 0 || string(b.Payload) == "null" {
		return apierr.New(400, "name and payload required")
	}
	entry := struct {
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Payload   json.RawMessage `json:"payload"`
		CreatedAt string          `json:"createdAt"`
	}{randID(), name, b.Payload, isoNow()}
	eb, _ := jsonobj.Marshal(entry)
	was, err := s.savedForChange()
	if err != nil {
		return err
	}
	saved := append([]json.RawMessage{eb}, was...)
	if len(saved) > 200 {
		saved = saved[:200]
	}
	out, err := indent1(saved)
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.savedFile(), out, posixaccess.OwnFile(0o644)); err != nil {
		return err
	}
	writeRaw(w, 200, eb)
	return nil
}

func (s *Service) savedDelete(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	var keep []json.RawMessage
	// Read without moving: a file that is not JSON holds no query of id
	// here, so nothing is written and it is left where it is.
	was, err := s.saved(false)
	if unread.Refuses(err) {
		return err
	}
	for _, e := range was {
		var x struct {
			ID any `json:"id"`
		}
		json.Unmarshal(e, &x)
		if x.ID != id {
			keep = append(keep, e)
		}
	}
	if len(keep) == len(was) {
		apierr.JSON(w, 200, map[string]string{"deleted": id})
		return nil
	}
	if keep == nil {
		keep = []json.RawMessage{}
	}
	out, err := indent1(keep)
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.savedFile(), out, posixaccess.OwnFile(0o644)); err != nil {
		return err
	}
	apierr.JSON(w, 200, map[string]string{"deleted": id})
	return nil
}

func jsString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case nil:
		return "null"
	}
	b, _ := json.Marshal(v)
	return string(b)
}
