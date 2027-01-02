package libapi

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/mounts"
	"github.com/parallelworks/activate-studio/server-go/internal/version"
)

// A library's own log, and its text for support: what someone sends when
// its build went wrong, in one block they read before they copy it.

// libraryLogLines is how many of its log lines a library's log shows.
const libraryLogLines = 1000

// phaseEnded keeps p, a phase of library id's pass, once it has ended:
// a new pass starts its list again.
func (b *builds) phaseEnded(id string, p index.Phase) {
	b.mu.Lock()
	defer b.mu.Unlock()
	list := b.phases[id]
	switch p.State {
	case "running":
		// The first phase of a pass to run starts a new list.
		if len(list) > 0 && list[len(list)-1].State != "running" && phaseAt(list, p.ID) >= 0 {
			list = nil
		}
		if phaseAt(list, p.ID) < 0 {
			list = append(list, p)
		}
	case "done", "failed", "skipped":
		if i := phaseAt(list, p.ID); i >= 0 {
			list[i] = p
		} else {
			list = append(list, p)
		}
	default:
		return
	}
	b.phases[id] = list
}

func phaseAt(list []index.Phase, id string) int {
	for i, p := range list {
		if p.ID == id {
			return i
		}
	}
	return -1
}

// logLibrary is the library a request for its log or support text names:
// one the Studio builds here.
func (s *Service) logLibrary(r *http.Request) (*libraries.Def, error) {
	if !s.localBuildOffered(r) {
		return nil, apierr.New(403, singleUserBuild)
	}
	id := r.PathValue("id")
	d := s.Reg.AddedDef(id)
	if d == nil || d.Build == nil {
		return nil, apierr.New(404, "%s is not a library the Studio builds", id)
	}
	return d, nil
}

// libraryLog is GET /api/libraries/{id}/log: the index log's lines about
// the library alone, from its recent builds and syncs, newest last
// (?lines=, at most 5000).
func (s *Service) libraryLog(w http.ResponseWriter, r *http.Request) error {
	d, err := s.logLibrary(r)
	if err != nil {
		return err
	}
	n := libraryLogLines
	if f, err := strconv.ParseFloat(r.URL.Query().Get("lines"), 64); err == nil && !math.IsNaN(f) && f >= 1 {
		n = min(int(f), 5000)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, err = w.Write([]byte(s.ix().Log.LibraryLines(d.ID, n)))
	return err
}

// librarySupport is GET /api/libraries/{id}/support: the library's text
// for support, plain, to read and copy.
func (s *Service) librarySupport(w http.ResponseWriter, r *http.Request) error {
	d, err := s.logLibrary(r)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, err = w.Write([]byte(s.supportText(d)))
	return err
}

// supportText is what support needs of library d: the Studio's version
// and the computer's system, what the library is and how it is built, what
// it leaves out, how its last build went as its card says, and its log
// lines. Nothing in it is a key, a token or a password: the library's
// definition is not copied whole, only these fields of it.
func (s *Service) supportText(d *libraries.Def) string {
	var t strings.Builder
	line := func(label, value string) {
		if value != "" {
			fmt.Fprintf(&t, "%s: %s\n", label, value)
		}
	}
	v := version.Of(s.a.Cfg.ProjectRoot)
	ver := v.Version
	if v.Commit != nil && *v.Commit != "" {
		ver += " (" + *v.Commit + ")"
	}
	line(s.a.Settings.Effective().AppName, ver)
	line("System", systemLine())
	t.WriteString("\n")

	line("Library", fmt.Sprintf("%s (%s)", d.Label, d.ID))
	src := ""
	if d.SourceRoot != nil {
		src = *d.SourceRoot
	}
	switch {
	case d.Bucket != nil:
		line("Kind", "index of a bucket, from its listing")
		where := d.Bucket.Location
		if d.Bucket.Path != "" {
			where += "/" + d.Bucket.Path
		}
		line("Listed from", where)
	case d.CopyOf != nil:
		line("Kind", "copy of a folder at a location in Transfers, kept in step with it")
		from := d.CopyOf.Label
		if from == "" {
			from = d.CopyOf.Location
		}
		line("Copied from", from+":/"+strings.TrimLeft(d.CopyOf.Path, "/"))
		line("Copy", src)
	default:
		line("Kind", "index of a folder on this computer, kept in step with it")
		line("Folder", src)
	}
	if d.Bucket == nil && src != "" {
		share := mounts.Network(src)
		if share == "" {
			share = d.Build.Share
		}
		if share != "" {
			line("Network share", share)
		}
	}
	line("Index", d.IndexRoot)
	st := s.ix().Settings.Built(d.ID)
	line("Depth", string(st.Depth))
	if d.Bucket == nil {
		if d.Build.Download {
			line("Online only files", "read, which downloads them")
		} else {
			line("Online only files", "left unread")
		}
		l := s.builds.skipListsOf(d.ID)
		line("Folders left out", listLine(l.Dirs, l.OwnDirs))
		line("File types left out", listLine(l.Types, l.OwnTypes))
	}
	t.WriteString("\n")

	b := d.Build
	state := b.State
	if b.BuiltAt != nil {
		state += ", indexed " + *b.BuiltAt
	}
	line("State", state)
	if b.Error != nil {
		line("Error", *b.Error)
	}
	var counts []string
	if b.Dirs != nil {
		counts = append(counts, plural(*b.Dirs, "folder"))
	}
	if b.Files != nil {
		counts = append(counts, plural(*b.Files, "file"))
	}
	line("Counted", strings.Join(counts, ", "))
	s.builds.mu.Lock()
	phases := append([]index.Phase(nil), s.builds.phases[d.ID]...)
	s.builds.mu.Unlock()
	if len(phases) > 0 {
		t.WriteString("Last pass:\n")
		for _, p := range phases {
			note := p.State
			if p.Note != nil && *p.Note != "" {
				note += ", " + *p.Note
			}
			if p.MS != nil {
				note += fmt.Sprintf(" (%s)", (time.Duration(*p.MS) * time.Millisecond).Round(time.Second))
			}
			fmt.Fprintf(&t, "  %s: %s\n", p.ID, note)
		}
	}
	if b.Unread > 0 {
		fmt.Fprintf(&t, "Could not be read: %d\n", b.Unread)
		for _, u := range b.UnreadFiles {
			fmt.Fprintf(&t, "  %s: %s\n", u.Path, u.Reason)
		}
		if int64(len(b.UnreadFiles)) < b.Unread {
			fmt.Fprintf(&t, "  and %d more, named in the log\n", b.Unread-int64(len(b.UnreadFiles)))
		}
	}
	if c := b.PagesNotRead; c != nil && c.Documents > 0 {
		fmt.Fprintf(&t, "Scanned documents read in part: %d, %s not read\n", c.Documents, plural(int64(c.Pages), "page"))
		for _, f := range c.Files {
			fmt.Fprintf(&t, "  %s: %s\n", f.Path, f.Said)
		}
		if len(c.Files) < c.Documents {
			fmt.Fprintf(&t, "  and %d more\n", c.Documents-len(c.Files))
		}
	}
	if b.NotIndexed > 0 {
		fmt.Fprintf(&t, "Read, but not in the index: %d (the log says why)\n", b.NotIndexed)
	}
	if b.OnlineOnly > 0 {
		fmt.Fprintf(&t, "Online only, left unread: %d\n", b.OnlineOnly)
	}
	t.WriteString("\nIndex log, this library's lines, newest last:\n")
	lines := s.ix().Log.LibraryLines(d.ID, libraryLogLines)
	if lines == "" {
		lines = "(none yet)\n"
	}
	t.WriteString(lines)
	return t.String()
}

// listLine is a skip list as the support text gives it.
func listLine(names []string, own bool) string {
	list := "none"
	if len(names) > 0 {
		list = strings.Join(names, ", ")
	}
	if own {
		return list + " (this library's own list)"
	}
	return list + " (the list for all libraries)"
}

func plural(n int64, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

var (
	systemOnce sync.Once
	systemText string
)

// systemLine is the computer's system and processor: "macOS 15.3, arm64".
func systemLine() string {
	systemOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		name := runtime.GOOS
		switch runtime.GOOS {
		case "darwin":
			name = "macOS"
			if out, err := exec.CommandContext(ctx, "sw_vers", "-productVersion").Output(); err == nil {
				name += " " + strings.TrimSpace(string(out))
			}
		case "linux":
			name = "Linux"
			if b, err := os.ReadFile("/etc/os-release"); err == nil {
				for _, l := range strings.Split(string(b), "\n") {
					if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
						name = strings.Trim(v, `"'`)
					}
				}
			}
			if b, err := os.ReadFile("/proc/version"); err == nil && strings.Contains(strings.ToLower(string(b)), "microsoft") {
				name += " under WSL"
			}
		case "windows":
			name = "Windows"
		}
		systemText = name + ", " + runtime.GOARCH
	})
	return systemText
}
