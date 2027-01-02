package unread

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// LibraryName is the name library id is shown by, for the notices of its
// own files ("Library NAME: labels.json"); the id where it is nil or says
// none. internal/libapi sets it.
var LibraryName func(id string) string

// OwnListSaid is what the person whose own list of libraries could not be
// read is told, without the file's name: while it is not read, and once a
// copy of it is kept.
const OwnListSaid = "The list of your libraries could not be read, so some of your libraries may be missing. An administrator can bring them back."

// OwnListTitle is the line OwnListSaid is shown under, without the file's
// name either.
const OwnListTitle = "Some of your libraries may be missing"

var (
	// ownListRe is a person's own list of libraries or bucket libraries,
	// by their folder's hash (libraries.OwnerHash).
	ownListRe = regexp.MustCompile(`^users/([0-9a-f]{16})/(?:libraries|buckets)\.json$`)
	// noticesRe is a person's record of notices (internal/notices).
	noticesRe = regexp.MustCompile(`^notices/[0-9a-f]+\.json$`)
	// libFileRe is a file of a library's own folder.
	libFileRe = regexp.MustCompile(`^libraries/([^/]+)/([^/]+)$`)
	// copyRe is the end Aside gives a copy's name: when it was kept.
	copyRe = regexp.MustCompile(`\.\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}\.\d{3}Z(?:-\d+)?$`)
)

// whose is rel's person, for a person's own list (the hash of their
// folder, and the sentence they are told under its line); "" for a file of
// no one's.
func whose(rel string) (hash, said, title string) {
	if m := ownListRe.FindStringSubmatch(rel); m != nil {
		return m[1], OwnListSaid, OwnListTitle
	}
	return "", "", ""
}

// ownerOf is who the person's folder hash in INDEX_BASE/users is (its
// owner file, libraries.KeepOwner), for administrators: their id as the
// sign-in gives it, less the "user:" it carries, as the Studio shows a
// person elsewhere; "" where that does not read or is not a name of one
// line.
func ownerOf(indexBase, hash string) string {
	b, err := os.ReadFile(filepath.Join(indexBase, "users", hash, "owner"))
	o := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(b)), "user:"))
	if err != nil || o == "" || len(o) > 200 || strings.ContainsFunc(o, unicode.IsControl) {
		return ""
	}
	return o
}

// what is what rel is, said after its name ("" for nothing to add): whose
// list it is for a person's own (nothing where their owner file does not
// read).
func what(indexBase, rel string) string {
	if m := ownListRe.FindStringSubmatch(rel); m != nil {
		o := ownerOf(indexBase, m[1])
		switch {
		case o == "":
			return ""
		case strings.HasSuffix(rel, "/buckets.json"):
			return ", " + o + "'s list of bucket libraries,"
		}
		return ", " + o + "'s list of libraries,"
	}
	switch {
	case noticesRe.MatchString(rel):
		return ", one person's record of notices,"
	case rel == delegations:
		return ", the record of delegations,"
	}
	return ""
}

// delegations is the record of delegated work (internal/delegation).
const delegations = "delegation/sessions.json"

// titleOf is the notice's line for rel not read.
func titleOf(rel string) string {
	switch {
	case noticesRe.MatchString(rel):
		return "One person's record of notices could not be read"
	case rel == delegations:
		return "The record of delegations could not be read"
	}
	return filepath.Base(rel) + " could not be read"
}

// titled is h's title with the library its file is of named, as the
// index's notices are ("Library NAME: labels.json could not be read").
func titled(h Held) Held {
	m := libFileRe.FindStringSubmatch(h.rel)
	if m == nil || !strings.HasPrefix(h.Title, m[2]) {
		return h
	}
	name := m[1]
	if LibraryName != nil {
		if n := strings.TrimSpace(LibraryName(m[1])); n != "" {
			name = n
		}
	}
	h.Title = "Library " + name + ": " + h.Title
	return h
}

// since is what is out of use while what was in rel is only in its copy.
func since(rel string) string {
	switch {
	case rel == "libraries.json":
		return "The libraries added in Settings that were in it are not listed since."
	case ownListRe.MatchString(rel):
		return "Its libraries are not listed for its owner since."
	case rel == "transfers/active.json":
		return "The transfers that were in it are not listed since."
	case rel == "held-tool-calls.json":
		return "The calls that waited in it for approval cannot be approved since."
	case rel == "computers.json":
		return "The threads set for computers in it are not used since."
	case rel == "library-names.json":
		return "The names given to libraries in it are not shown since."
	case rel == "saved-queries.json":
		return "The saved queries in it are not listed since."
	case libFileRe.MatchString(rel) && strings.HasSuffix(rel, "/labels.json"):
		return "The labels in it are not shown since."
	}
	return "What was in it is not used since."
}

// Copies are the copies kept in Dir (Aside), one entry each for
// administrators, read from the folder itself so they are there after a
// restart too: which file it was, where the copy is, what is out of use
// since, and how to bring it back. Each is named by the copy's own name,
// so a later copy is a new entry, and goes once the copy is removed. A
// person's own list also has its sentence for that person (Held.For).
func Copies(indexBase string) []Held {
	if indexBase == "" {
		return nil
	}
	dir := filepath.Join(indexBase, Dir)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Held
	for _, e := range ents {
		kept := e.Name()
		end := copyRe.FindStringIndex(kept)
		if e.IsDir() || end == nil {
			continue
		}
		at := filepath.Join(dir, kept)
		file, written := origin(indexBase, kept[:end[0]])
		rel := name(indexBase, file)
		hash, said, title := whose(rel)
		then, back := ", and a new one written. ", "; this drops what was saved since."
		if !written {
			// The write after it failed (a full disk), or the new one
			// was removed.
			then, back = "; no new one is there now. ", "."
		}
		admin := file + what(indexBase, rel) + " did not hold what the Studio writes there; before the next save it was moved to " + at + then + since(rel) +
			" To restore it, repair the copy, stop the Studio, put it back as " + file + " and start it again" + back + " The notice goes with the copy, or with Dismiss."
		out = append(out, titled(Held{File: file, At: at, Why: "kept", Title: titleOf(rel) + "; a copy is kept", Admin: admin, Others: said, OthersTitle: title, For: hash, rel: rel}))
	}
	return out
}

// origin is the file a copy named dashed (Aside's name for it: its path
// in INDEX_BASE with each "/" a "-") was, and whether a file is there now:
// the file there now whose path gives that name; else, for a file of a
// shape the Studio keeps, the path its name alone gives, its folder there
// or not; else the deepest folder that is there, with the rest as the
// file's name.
func origin(indexBase, dashed string) (string, bool) {
	parts := strings.Split(dashed, "-")
	aside := filepath.Join(indexBase, Dir)
	var there func(dir string, rest []string) string
	there = func(dir string, rest []string) string {
		for k := len(rest); k >= 1; k-- {
			p := filepath.Join(dir, strings.Join(rest[:k], "-"))
			st, err := os.Stat(p)
			switch {
			case err != nil:
			case k == len(rest) && !st.IsDir():
				return p
			case k < len(rest) && st.IsDir() && p != aside:
				if f := there(p, rest[k:]); f != "" {
					return f
				}
			}
		}
		return ""
	}
	if f := there(indexBase, parts); f != "" {
		return f, true
	}
	if rel := shaped(dashed); rel != "" {
		return filepath.Join(indexBase, filepath.FromSlash(rel)), false
	}
	var deepest func(dir string, rest []string) (string, int)
	deepest = func(dir string, rest []string) (string, int) {
		best, depth := filepath.Join(dir, strings.Join(rest, "-")), 0
		for k := 1; k < len(rest); k++ {
			p := filepath.Join(dir, strings.Join(rest[:k], "-"))
			if st, err := os.Stat(p); err != nil || !st.IsDir() || p == aside {
				continue
			}
			if f, d := deepest(p, rest[k:]); d+1 > depth {
				best, depth = f, d+1
			}
		}
		return best, depth
	}
	f, _ := deepest(indexBase, parts)
	return f, false
}

var (
	ownListCopyRe = regexp.MustCompile(`^users-([0-9a-f]{16})-(libraries|buckets)\.json$`)
	noticesCopyRe = regexp.MustCompile(`^notices-([0-9a-f]+)\.json$`)
	libCopyRe     = regexp.MustCompile(`^libraries-(.+)-(labels\.json|writes\.json|skip-dirs\.txt|skip-types\.txt|depth-state\.json|[^-]+)$`)
)

// shaped is the file a copy named dashed was where its name alone says,
// for the files of a shape the Studio keeps; "" for any other.
func shaped(dashed string) string {
	if m := ownListCopyRe.FindStringSubmatch(dashed); m != nil {
		return "users/" + m[1] + "/" + m[2] + ".json"
	}
	if m := noticesCopyRe.FindStringSubmatch(dashed); m != nil {
		return "notices/" + m[1] + ".json"
	}
	if dashed == "transfers-active.json" {
		return "transfers/active.json"
	}
	if dashed == "delegation-sessions.json" {
		return delegations
	}
	if m := libCopyRe.FindStringSubmatch(dashed); m != nil {
		return "libraries/" + m[1] + "/" + m[2]
	}
	return ""
}
