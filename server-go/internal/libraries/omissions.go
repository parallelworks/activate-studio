package libraries

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Omission is a library a search or query left out, or searched in part.
type Omission struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Reason  string `json:"reason"`
	Partial bool   `json:"partial"`
	// TimeLimit: it was stopped at the search time limit, which Settings,
	// Indexing, Sync and search changes.
	TimeLimit bool `json:"timeLimit,omitempty"`
	// Quiet: all that is missing are folders its account may not open.
	Quiet bool `json:"quiet,omitempty"`
}

// Omissions is a list that joins a second reason for the same library.
type Omissions struct {
	mu   sync.Mutex
	List []Omission
}

// Add is addOmission.
func (l *Omissions) Add(o Omission) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.List {
		w := &l.List[i]
		if w.ID != o.ID {
			continue
		}
		switch {
		case w.Partial && !o.Partial:
			// None of it was searched: what was said of the part that
			// was (its words, a folder of it) no longer matters.
			w.Reason = o.Reason
		case o.Partial && !w.Partial:
		case !strings.Contains("; "+w.Reason+"; ", "; "+o.Reason+"; "):
			w.Reason += "; " + o.Reason
		}
		w.Partial, w.Quiet = w.Partial && o.Partial, w.Quiet && o.Quiet
		w.TimeLimit = w.TimeLimit || o.TimeLimit
		return
	}
	l.List = append(l.List, o)
}

// Items is the list so far.
func (l *Omissions) Items() []Omission {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Omission{}, l.List...)
}

// Set replaces the list.
func (l *Omissions) Set(list []Omission) {
	l.mu.Lock()
	l.List = list
	l.mu.Unlock()
}

func short(m string, n int) string {
	lines := strings.Split(strings.TrimSpace(m), "\n")
	line := ""
	for _, l := range lines {
		if l != "" {
			line = l
		}
	}
	u := utf16Units(line)
	if len(u) > n {
		return utf16String(u[:n-1]) + "…"
	}
	return line
}

var deniedText = regexp.MustCompile(`(?i)Operation not permitted|Permission denied`)

// IsDenied is isDeniedError.
func IsDenied(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, fs.ErrPermission) || deniedText.MatchString(err.Error())
}

// DeniedReason is deniedReason.
func DeniedReason(folder string) string {
	if runtime.GOOS == "darwin" {
		return "macOS has not allowed ACTIVATE Studio to read " + folder + "; allow it in System Settings, Privacy & Security, Files and Folders (or Full Disk Access)"
	}
	return "permission denied reading " + folder
}

var deniedRoots sync.Map // root -> deniedAt

type deniedAt struct {
	denied bool
	at     time.Time
}

// RootDenied is rootDenied: whether a library's folder cannot be listed,
// looked at once a minute.
func RootDenied(root string) bool {
	if v, ok := deniedRoots.Load(root); ok && time.Since(v.(deniedAt).at) < time.Minute {
		return v.(deniedAt).denied
	}
	_, err := os.ReadDir(root)
	d := err != nil && IsDenied(err)
	deniedRoots.Store(root, deniedAt{d, time.Now()})
	return d
}

// DeniedRecord is what a build could not read (denied.json).
type DeniedRecord struct {
	Folders []string `json:"folders"`
	Files   int      `json:"files"`
	At      string   `json:"at"`
}

func (r *Registry) deniedFile(id string) string {
	if id == PrimaryID {
		return filepath.Join(r.o.IndexBase, "denied.json")
	}
	return filepath.Join(r.BuiltLibraryDir(id), "denied.json")
}

// ReadDenied is readDenied.
func (r *Registry) ReadDenied(id string) *DeniedRecord {
	b, err := os.ReadFile(r.deniedFile(id))
	if err != nil {
		return nil
	}
	var d DeniedRecord
	if json.Unmarshal(b, &d) != nil || d.Folders == nil || (len(d.Folders) == 0 && d.Files == 0) {
		return nil
	}
	return &d
}

// PrimaryIndexing and PrimaryBuilt say whether the main folder's index is
// being built and was ever built (indexing.ts); PrimaryEmpty, that its last
// sync found nothing at all in the folder and kept the index as it was, and
// whether that folder was another than the one indexed
// (index.Indexer.FolderEmpty).
// TODO(index track): set these from internal/index.
var (
	PrimaryIndexing = func() bool { return false }
	PrimaryBuilt    = func() bool { return false }
	PrimaryEmpty    = func() (empty, other bool) { return false, false }
	// PrimaryHeld are the folders in the main folder its last sync kept
	// as the last pass indexed them (index.Indexer.HeldFolders).
	PrimaryHeld = func() []index.HeldFolder { return nil }
)

func expectsWords(l Library) bool { return !l.Primary && l.Depth != "" && l.Depth != "names" }
func building(l Library) bool {
	return l.Build != nil && (l.Build.State == "building" || l.Build.State == "updating")
}

// DeniedText is what search says of the folders the library id's last
// pass could not read: "a folder could not be read (…)", "" for none.
// Settings shows it on the library's card too.
func (r *Registry) DeniedText(id string) string {
	d := r.ReadDenied(id)
	if d == nil || len(d.Folders) == 0 {
		return ""
	}
	what := "a folder"
	if n := len(d.Folders); n != 1 {
		what = fmt.Sprintf("%d folders", n)
	}
	return what + " could not be read (" + DeniedReason(d.Folders[0]) + ")"
}

// Gap is libraryGap: what a library's state leaves out, nil for nothing.
func (r *Registry) Gap(l Library, words, meaning bool) *Omission {
	o := func(reason string, partial bool) *Omission {
		return &Omission{ID: l.ID, Label: l.Label, Reason: reason, Partial: partial}
	}
	if l.Missing != "" {
		if l.Caps.Index {
			return o("its folder, "+l.Missing+", is not there now; results are from its last pass", true)
		}
		return o("its folder, "+l.Missing+", is not there now", false)
	}
	if l.Empty != "" && l.Caps.Index {
		return o("its folder, "+l.Empty+", is empty now; results are from its last pass", true)
	}
	if root := l.SourceRoot; root != "" && l.Site == "" && RootDenied(root) {
		if l.Caps.Index {
			return o(DeniedReason(root)+"; results are from its last pass", true)
		}
		return o(DeniedReason(root), false)
	}
	if !l.Caps.Index {
		if (l.Build != nil && l.Build.State == "building") || (l.Primary && PrimaryIndexing()) {
			return o("being built; searchable once its first pass is done", false)
		}
		if l.Build != nil && l.Build.State == "failed" {
			msg := "its build failed"
			if l.Build.Error != nil && *l.Build.Error != "" {
				msg += ": " + short(*l.Build.Error, 160)
			}
			return o(msg, false)
		}
		if l.Primary && !PrimaryBuilt() {
			return o("not indexed yet", false)
		}
		return o("index not found", false)
	}
	var reasons []string
	if t := r.DeniedText(l.ID); t != "" && l.Site == "" {
		reasons = append(reasons, t)
	}
	if g := FormatGap(l.Format); g != "" {
		reasons = append(reasons, g)
	}
	if words && expectsWords(l) && !l.Caps.FullText && (building(l) || r.Lacks(l, "fullText")) {
		if building(l) {
			reasons = append(reasons, "words not searched yet: its text is being read")
		} else {
			reasons = append(reasons, "words not searched: its index has no text yet")
		}
	}
	if meaning && !l.Primary && l.Meaning != "" && l.Meaning != "off" && !l.Caps.Vectors && (building(l) || r.Lacks(l, "vectors")) {
		switch {
		case !building(l):
			reasons = append(reasons, "not searched by meaning: its index has no vectors yet")
		case l.Caps.FullText:
			reasons = append(reasons, "not searched by meaning yet: meaning is still being computed")
		default:
			reasons = append(reasons, "not searched by meaning yet: its text is being read")
		}
	}
	if len(reasons) == 0 {
		return nil
	}
	return o(strings.Join(reasons, "; "), true)
}

var (
	sshish  = regexp.MustCompile(`(?i)ssh|connect|resolve|timed out|refused|unreachable|host key|broken pipe|reset by peer|No route`)
	missing = regexp.MustCompile(`(?i)ENOENT|no such file|index not built|the index is not there`)
)

// QueryTooLong begins what a query is refused with where its computer
// takes no command that long (search.tooLongThere).
const QueryTooLong = "the query is too long to run on "

// FailureReason is failureReason.
func FailureReason(l Library, err error) string {
	// Nothing was searched: it says itself what to do, and is not cut.
	if said := err.Error(); strings.HasPrefix(said, QueryTooLong) {
		return strings.TrimSuffix(said, ".")
	}
	m := short(err.Error(), 160)
	// A library on another computer: what was refused was refused there,
	// by ssh or by that account's permissions, never by this computer.
	if l.Site != "" {
		return remoteFailure(l, err.Error(), m)
	}
	if IsDenied(err) {
		root := l.SourceRoot
		if root == "" {
			root = l.Label
		}
		return DeniedReason(root)
	}
	if l.Site != "" && sshish.MatchString(m) {
		return "not reachable over ssh: " + m
	}
	if missing.MatchString(m) {
		return "index not found"
	}
	if f := FormatFailure(m, l.Format); f != "" {
		return f
	}
	return "search failed: " + m
}

// Possessive is name with an apostrophe and s, or an apostrophe alone
// after an s: Field notes' card, Papers' card, Archive's card.
func Possessive(name string) string {
	if strings.HasSuffix(name, "s") || strings.HasSuffix(name, "S") {
		return name + "'"
	}
	return name + "'s"
}

// notAnsweredSaid is what a call says whose computer's shared connection
// did not answer (remote.notAnswered), with the seconds it waited.
var notAnsweredSaid = regexp.MustCompile(` did not answer in (\d+) seconds\. Check the address`)

// UnansweredReason is why a library on another computer is left out
// where that computer did not answer at all in waited: its name, with no
// word of the search time limit, which a longer one would not help.
func UnansweredReason(l Library, waited time.Duration) string {
	return remote.ShortName(typedSite(l)) + " did not answer in " + strconv.Itoa(int(waited.Round(time.Second)/time.Second)) + " seconds: check that this computer can reach it, over a VPN for example"
}

// SignInRefused says said is ssh refusing the sign-in (signInRefused).
func SignInRefused(said string) bool { return signInRefused.MatchString(said) }

// signInRefused is ssh refusing the sign-in: "me@host: Permission denied
// (publickey,gssapi-with-mic)." with the methods it tried, which a key not
// loaded, an agent gone or a ticket run out all end in, or ssh giving up
// on the methods it had.
// The bracket is open: a long line of methods may be cut before it
// closes, where gufi_query's own "Permission denied (13)" has a number.
var signInRefused = regexp.MustCompile(`(?i)Permission denied \([a-z]|Too many authentication failures|No more authentication methods`)

// typedSite is the site of a library on another computer as its owner
// typed it: a name of ~/.ssh/config and its port, where Site has the
// address ssh reaches, which without them is another door.
func typedSite(l Library) string {
	if l.SSHSite != "" {
		return l.SSHSite
	}
	return l.Site
}

// remoteFailure is FailureReason for a library on another computer
// (l.Site), with said what failed, whole, and m its last line cut to be
// shown: a refused sign-in says which host refused it and how to see why;
// a folder of the index that the account there may not open says so, with
// the host. The kind of failure is read from the whole of what was said,
// so a long line cut short is not taken for another kind.
func remoteFailure(l Library, said, m string) string {
	site := typedSite(l)
	host := remote.ShortName(site)
	switch {
	case notAnsweredSaid.MatchString(said):
		n, _ := strconv.Atoi(notAnsweredSaid.FindStringSubmatch(said)[1])
		return UnansweredReason(l, time.Duration(n)*time.Second)
	case signInRefused.MatchString(said):
		return host + " refused the sign-in over ssh: press Check on " + Possessive(l.Label) + " card in Settings, Indexing, Libraries, or run " + strings.Join(remote.ShellFor(site), " ") + " in a terminal to see why"
	case deniedText.MatchString(said):
		if p := index.DeniedPaths(said); len(p) > 0 {
			return "the account on " + host + " may not open " + p[0]
		}
		return "the account on " + host + " may not read its index"
	case sshish.MatchString(said):
		return "not reachable over ssh: " + m
	case missing.MatchString(said):
		return "index not found"
	}
	if f := FormatFailure(m, l.Format); f != "" {
		return f
	}
	return "search failed: " + m
}

// UnreadReason is what a search or a query of a library says of the
// folders of its index (at root, as gufi_query names it) that it did not
// read (u), and whether the rest was: "" for none. quiet: they are folders
// its account may not open and nothing else, which on a large shared disk
// is as it should be.
func UnreadReason(l Library, root string, u gufi.Unread) (reason string, partial, quiet bool) {
	denied, damaged := gufi.Under(root, u.Denied), gufi.Under(root, u.Damaged)
	on := "the account on this computer"
	if l.Remote() || l.Site != "" {
		on = "the account on " + remote.ShortName(typedSite(l))
	}
	on += " may not open "
	if slices.Contains(denied, "") {
		return on + "its index", false, false
	}
	many := func(n int) string {
		s := fmt.Sprintf("%d folders of its index", n)
		if n == 1 {
			s = "one folder of its index"
		}
		if u.Cut {
			s = "at least " + s
		}
		return s
	}
	var said []string
	if n := len(denied); n > 0 {
		what := "a folder of its index"
		if n > 1 || u.Cut {
			what = many(n)
		}
		said = append(said, on+what+", such as "+denied[0])
	}
	if n := len(damaged); n > 0 {
		such := damaged[0]
		if such == "" {
			such = "its top folder"
		}
		if n > 1 {
			said = append(said, "the databases of "+many(n)+" are damaged, such as "+such)
		} else {
			said = append(said, "the database of a folder of its index is damaged: "+such)
		}
	}
	if len(said) == 0 {
		return "", false, false
	}
	return strings.Join(said, "; ") + "; the rest was searched", true, len(damaged) == 0
}

// IndexNotThere begins what a search says of a library whose whole index
// is not there (MissingReason).
const IndexNotThere = "its index is not there"

// MissingReason is what a library whose index (at root, as the walk named
// it) has folders that are not there was told, from the paths a walk
// named as not there: the index itself (deleted or moved, so none of it
// was searched), or folders of it (the rest was searched).
func MissingReason(l Library, root string, paths []string) (reason string, partial bool) {
	where := ""
	if l.Site != "" {
		where = " on " + remote.ShortName(typedSite(l))
	}
	root = strings.TrimRight(root, "/")
	var rels []string
	for _, p := range paths {
		p = strings.TrimRight(p, "/")
		// A root under ~ is named there as the home folder makes it.
		if tail, ok := strings.CutPrefix(root, "~/"); ok {
			if i := strings.Index(p+"/", "/"+tail+"/"); i >= 0 {
				p = "~/" + p[i+1:]
			}
		}
		if p == root {
			return IndexNotThere + where + " (deleted or moved), so none of it was searched", false
		}
		if rel, ok := strings.CutPrefix(p, root+"/"); ok {
			rels = append(rels, rel)
		}
	}
	if len(rels) == 0 {
		return "", false
	}
	what := "a folder of its index is"
	if n := len(rels); n > 1 {
		what = fmt.Sprintf("%d folders of its index are", n)
	}
	return what + " not there" + where + ", such as " + rels[0] + "; the rest was searched", true
}

// OmissionsText is omissionsText.
func OmissionsText(list []Omission) string {
	if len(list) == 0 {
		return ""
	}
	parts := make([]string, len(list))
	for i, o := range list {
		parts[i] = o.Label + " (" + o.Reason + ")"
	}
	return "Left out or searched in part: " + strings.Join(parts, "; ") + "."
}

// RecordDenied is recordDenied: what a build or sync of a library could
// not read; nothing denied clears the record.
func (r *Registry) RecordDenied(id string, folders []string, files int) {
	f := r.deniedFile(id)
	if len(folders) == 0 && files == 0 {
		os.Remove(f)
		return
	}
	seen := map[string]bool{}
	uniq := []string{}
	for _, p := range folders {
		if !seen[p] {
			seen[p] = true
			uniq = append(uniq, p)
		}
	}
	if len(uniq) > 200 {
		uniq = uniq[:200]
	}
	os.MkdirAll(filepath.Dir(f), 0o755)
	b, err := marshalJS(DeniedRecord{Folders: uniq, Files: files, At: nowISO()}, "")
	if err == nil {
		mode := os.FileMode(0o644)
		if id == PrimaryID {
			mode = posixaccess.OwnFile(mode)
		}
		os.WriteFile(f, b, mode)
	}
}

var (
	diskFullRe   = regexp.MustCompile(`(?i)No space left on device|database or disk is full|ENOSPC|File too large|EFBIG|SIGXFSZ`)
	noWriteRe    = regexp.MustCompile(`(?i)EACCES|EPERM|Permission denied|Operation not permitted|read-only file system|EROFS`)
	writeVerbsRe = regexp.MustCompile(`(?i)mkdir|open|rename|write|\.build|index`)
)

// PlainBuildError is plainBuildError: a build's failure in words a
// person can act on.
func PlainBuildError(message string) string {
	if diskFullRe.MatchString(message) {
		return "The disk the index is written on is full, so the new index was not finished. The index in place is untouched; free some space and rebuild."
	}
	if noWriteRe.MatchString(message) && writeVerbsRe.MatchString(message) {
		return "The index folder cannot be written (" + short(message, 120) + "), so nothing was changed. The index in place is untouched; make the folder writable and rebuild."
	}
	return message
}
