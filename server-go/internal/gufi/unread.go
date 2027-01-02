package gufi

import (
	"regexp"
	"slices"
	"strings"
)

// Unread is the folders of an index a gufi_query that answered (exit 0)
// said on stderr that it did not read, by the path it gave each: those its
// account may not open (Denied) and those whose db.db is no database
// (Damaged). A folder with no db.db, or one it may not open, it passes by
// without a word. Cut: stderr was not kept whole, so there may be more.
type Unread struct {
	Denied, Damaged []string
	Cut             bool
}

func (u Unread) None() bool { return len(u.Denied)+len(u.Damaged) == 0 }

var (
	// DeniedLine is an error of permissions.
	DeniedLine   = regexp.MustCompile(`(?i)Operation not permitted|Permission denied|EPERM|EACCES`)
	mkdirFailed  = regexp.MustCompile(`^mkdir /.*/db\.db failure:`)
	namedPath    = regexp.MustCompile("[\"'`]?(/[^\"'`\\n]*?)[\"'`]?(?::\\s|\\s\\(|$)")
	missingLine  = regexp.MustCompile(`(?i)No such file or directory|ENOENT`)
	notRead      = regexp.MustCompile(`(?i)^(?:Error: )?(?:Could not|Cannot|Can't|Failed to) (?:open|stat|read|access)\b`)
	damagedLines = []*regexp.Regexp{
		regexp.MustCompile(`^(?:Error: )?Cannot attach database "(/.*)/db\.db" as .*(?:not a database|malformed)`),
		regexp.MustCompile(`^Error: (?:file is not a database|database disk image is malformed): (/.*?)/db\.db: "`),
	}
)

// pathsIn is the absolute paths named in stderr's lines take takes, each
// once.
func pathsIn(stderr string, take func(line string) bool) []string {
	var out []string
	seen := map[string]bool{}
	for line := range strings.SplitSeq(stderr, "\n") {
		if !take(line) {
			continue
		}
		if m := namedPath.FindStringSubmatch(line); m != nil {
			p := strings.TrimRight(m[1], "/")
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out
}

func deniedLine(l string) bool { return DeniedLine.MatchString(l) && !mkdirFailed.MatchString(l) }

// DeniedPaths are the absolute paths named in permission errors a tool
// printed, one per line.
func DeniedPaths(stderr string) []string { return pathsIn(stderr, deniedLine) }

// MissingPaths are the absolute paths named in "not there" errors a tool
// printed (GUFI's Could not stat directory "...": No such file or
// directory), one per line.
func MissingPaths(stderr string) []string { return pathsIn(stderr, missingLine.MatchString) }

// UnreadOf reads stderr, of a gufi_query, cut where it was not kept whole.
// A line that is not about a folder (a warning, an error of the SQL, which
// it prints whole) is none of it.
func UnreadOf(stderr string, cut bool) Unread {
	u := Unread{Cut: cut}
	if stderr == "" {
		return u
	}
	u.Denied = pathsIn(stderr, func(l string) bool { return notRead.MatchString(l) && deniedLine(l) })
	seen := map[string]bool{}
	for line := range strings.SplitSeq(stderr, "\n") {
		if p, ok := damagedIn(line); ok && !seen[p] {
			seen[p] = true
			u.Damaged = append(u.Damaged, p)
		}
	}
	return u
}

func damagedIn(line string) (string, bool) {
	for _, re := range damagedLines {
		if m := re.FindStringSubmatch(line); m != nil {
			return m[1], true
		}
	}
	return "", false
}

// OtherLines is what of stderr UnreadOf does not read.
func OtherLines(stderr string) string {
	var out []string
	for line := range strings.SplitSeq(stderr, "\n") {
		if _, damaged := damagedIn(line); strings.TrimSpace(line) != "" && !damaged && !(notRead.MatchString(line) && deniedLine(line)) {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// Add is u with what v names besides.
func (u *Unread) Add(v Unread) {
	join := func(a, b []string) []string {
		for _, p := range b {
			had := false
			for _, x := range a {
				had = had || x == p
			}
			if !had {
				a = append(a, p)
			}
		}
		return a
	}
	u.Denied, u.Damaged, u.Cut = join(u.Denied, v.Denied), join(u.Damaged, v.Damaged), u.Cut || v.Cut
}

// Under is paths as they are named in the index at root ("" is root
// itself), in order, and not those elsewhere: gufi_query's threads name
// them in any order, and the example given is the same each time. A root under ~ is named as the home
// folder makes it.
func Under(root string, paths []string) []string {
	root = strings.TrimRight(root, "/")
	var out []string
	for _, p := range paths {
		p = strings.TrimRight(p, "/")
		if tail, ok := strings.CutPrefix(root, "~/"); ok {
			if i := strings.Index(p+"/", "/"+tail+"/"); i >= 0 {
				p = "~/" + p[i+1:]
			}
		}
		if rel, ok := strings.CutPrefix(p+"/", root+"/"); ok {
			out = append(out, strings.TrimSuffix(rel, "/"))
		}
	}
	slices.Sort(out)
	return out
}
