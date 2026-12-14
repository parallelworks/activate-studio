package userlibs

import (
	"context"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/folders"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// What Add a library chooses from on other systems: the hosts in the
// person's ssh config, a folder's folders, and what a folder holds. Each is
// read as the person, over the session a library there is read with.

// sshHosts is the hosts the ssh config of the account the Studio runs as
// names, on a Studio one person uses, whose account that is: their names
// and nothing else of the file.
func (m *Module) sshHosts(w who) (any, error) {
	if !w.sshAllowed() {
		return nil, errSSHSingle()
	}
	home := m.Home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	names := []any{}
	if home != "" {
		for _, n := range remote.ConfigHosts(filepath.Join(home, ".ssh", "config")) {
			names = append(names, n)
		}
	}
	return jsonv.NewObject("hosts", names), nil
}

// remoteFolders lists the folders in one directory of the system a request
// names (GET ?cluster= or ?destination=&sshOptions=, and path and filter),
// as the person.
func (m *Module) remoteFolders(r *http.Request, w who) (any, error) {
	q := r.URL.Query()
	b := jsonv.NewObject()
	for _, k := range []string{"cluster", "destination", "sshOptions"} {
		if v := q.Get(k); v != "" {
			b.Set(k, v)
		}
	}
	t, err := m.spaceSession(w, b)
	if err != nil {
		return nil, err
	}
	dir := q.Get("path")
	if controlChars.MatchString(dir) || units(dir) > 1024 {
		return nil, apierr.New(400, "path: a folder on that host")
	}
	if m.Pool.IsDirect(t.site, t.key) {
		return m.indexFolders(r.Context(), t, dir, q.Get("gufiBin"), q.Get("filter"))
	}
	res, err := m.Pool.Run(r.Context(), t.site, t.key, []string{"sh", "-c", folders.Script, "studio-folders", dir}, 30*time.Second)
	if err != nil && m.Pool.IsDirect(t.site, t.key) {
		return m.indexFolders(r.Context(), t, dir, q.Get("gufiBin"), q.Get("filter"))
	}
	if err != nil {
		return nil, m.reachErr(r.Context(), t, err)
	}
	l := folders.Parse(res.Stdout)
	if l == nil {
		return nil, apierr.New(400, "%s is not a folder your account there can read.", dir)
	}
	return l.Filter(q.Get("filter")), nil
}

// countSpace is what the folder a request names holds, counted as the
// person for a few seconds at most; null where it cannot be read.
func (m *Module) countSpace(ctx context.Context, w who, b *jsonv.Object) (any, error) {
	t, err := m.spaceSession(w, b)
	if err != nil {
		return nil, err
	}
	folder, err := m.spaceFolder(ctx, t, b)
	if err != nil {
		return nil, err
	}
	none := struct {
		Count any `json:"count"`
	}{}
	// A login that runs only gufi_query cannot count a folder's files; its
	// check reads the folder as an index instead.
	if m.Pool.IsDirect(t.site, t.key) {
		return none, nil
	}
	secs := jsonv.FormatNumber(folders.CountFor.Seconds())
	res, err := m.Pool.Run(ctx, t.site, t.key, []string{"sh", "-c", folders.CountScript, "studio-count", folder, secs}, folders.CountFor+25*time.Second)
	if err != nil && m.Pool.IsDirect(t.site, t.key) {
		return none, nil
	}
	if err != nil {
		return nil, m.reachErr(ctx, t, err)
	}
	var count any
	if c := folders.ParseCount(res.Stdout); c != nil {
		count = c
	}
	return struct {
		Count any `json:"count"`
	}{count}, nil
}

// reachErr is why a session to t did not open, with what to do about it.
func (m *Module) reachErr(ctx context.Context, t *spaceTarget, err error) error {
	if t.transport == "ssh" && ctx.Err() == nil {
		return apierr.New(502, "%s", t.host.Advice(err.Error()))
	}
	return m.sessionErr(t.name, t.key, err)
}

// indexFolders lists a folder's folders on a host whose login runs only
// gufi_query, with gufi_query: inside a GUFI index tree, its folders are
// the index's (as a library's folders are listed, search.RemoteTree).
// Anywhere else nothing can be listed there, which the picker shows as a
// note, and the path is typed.
func (m *Module) indexFolders(ctx context.Context, t *spaceTarget, dir, bin, filter string) (any, error) {
	if dir == "" || hasTilde(dir) || !strings.HasPrefix(dir, "/") {
		return nil, apierr.New(409, "%s runs only gufi_query for your login, so its folders are listed only inside a GUFI index. Type the absolute path of the index, the folder that holds its top db.db.", t.name)
	}
	if !strings.HasPrefix(bin, "/") {
		bin = ""
	}
	// Level 0 is the folder itself, there when it is in an index; level 1
	// its folders that are, so a folder above an index lists it too.
	r, err := m.engine().RemoteGufi(ctx, t.site, t.key, []string{libraries.GufiTool(bin, ""), "-d", "\x1e", "-n", "1", "--min-level", "0", "--max-level", "1",
		"-S", "SELECT level(), name FROM vrsummary;", dir}, search.GufiOpts{Timeout: 30 * time.Second, Hide: true, Source: "libraries"})
	if err != nil {
		return nil, m.reachErr(ctx, t, err)
	}
	seen := map[string]bool{}
	l := &folders.Listing{Path: path.Clean(dir), Entries: []folders.Entry{}}
	rows := 0
	for _, line := range strings.Split(r.Stdout, "\n") {
		level, name, ok := strings.Cut(line, "\x1e")
		if !ok {
			continue
		}
		rows++
		// A rolled-up folder names those below it by their path: direct
		// children alone are listed.
		if level != "1" || name == "" || strings.Contains(name, "/") || seen[name] {
			continue
		}
		seen[name] = true
		l.Entries = append(l.Entries, folders.Entry{Name: name})
	}
	if rows == 0 {
		return nil, apierr.New(409, "%s holds no GUFI index, and %s runs only gufi_query for your login, so its folders cannot be listed. Type the absolute path of the index, the folder that holds its top db.db.", dir, t.name)
	}
	sort.Slice(l.Entries, func(i, j int) bool { return l.Entries[i].Name < l.Entries[j].Name })
	return l.Filter(filter), nil
}
