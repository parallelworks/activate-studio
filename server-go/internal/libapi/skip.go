package libapi

import (
	"net/http"
	"path/filepath"
	"slices"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
	"github.com/parallelworks/activate-studio/server-go/internal/skipfile"
)

// What a library the Studio builds leaves out: the folders gufi_dir2index
// passes over (skip-dirs.txt) and the file types whose files keep their
// names but are not read (skip-types.txt), both in the library's own
// folder. Each starts as a copy of the list for all libraries (the main
// folder's) and follows it until someone changes it (skipfile.Follow).

func (b *builds) skipFile(id string) string {
	return filepath.Join(b.s.Reg.BuiltLibraryDir(id), skipfile.DirsFile)
}

func (b *builds) skipTypesFile(id string) string {
	return filepath.Join(b.s.Reg.BuiltLibraryDir(id), skipfile.TypesFile)
}

// skipDirs are the folder names a build or sync of library id passes over:
// its own skip file's, which follows the main folder's until someone
// changes it.
func (b *builds) skipDirs(id string) []string {
	names, _ := b.follow(b.skipFile(id), b.ix().P.SkipFile, b.ix().SkipDirs(), skipfile.Earlier)
	return names
}

// follow is skipfile.Follow, but where the list for all (allFile) is
// there and cannot be read, the library's is read as it is and never
// written from it (index/unread.go): own then says it does not follow.
func (b *builds) follow(file, allFile string, all []string, earlier [][]string) ([]string, bool) {
	if index.UnreadFile(allFile, nil) != nil {
		if names, err := skipfile.Read(file); err == nil {
			return names, true
		}
		return all, false
	}
	return skipfile.Follow(file, all, earlier)
}

// unreadAll is the refusal to write a library's list from the lists for
// all while one of them is there and cannot be read.
func (b *builds) unreadAll() error {
	for _, f := range []string{b.ix().P.SkipFile, b.ix().P.SkipTypesFile} {
		if err := index.UnreadFile(f, nil); err != nil {
			return index.Unread(err)
		}
	}
	return nil
}

// noTypes is what a types file written before seeds were kept lists when
// no one changed it: nothing.
var noTypes = [][]string{{}}

// skipTypes are the file types a build or sync of library id does not
// read, as skipDirs follows the main folder's.
func (b *builds) skipTypes(id string) []string {
	names, _ := b.follow(b.skipTypesFile(id), b.ix().P.SkipTypesFile, b.ix().SkipTypes(), noTypes)
	return skipfile.CleanTypes(names)
}

// skipLists is what GET and PUT /api/libraries/{id}/skip answer: the
// library's lists, whether each is its own (or follows the list for all),
// and the lists for all.
type skipLists struct {
	Dirs     []string `json:"dirs"`
	Types    []string `json:"types"`
	OwnDirs  bool     `json:"ownDirs"`
	OwnTypes bool     `json:"ownTypes"`
	All      allSkip  `json:"all"`
	// Unread: one of its lists, or of the lists for all, is there and
	// cannot be read; nothing is indexed and it is not written over.
	Unread string `json:"unread,omitempty"`
}

type allSkip struct {
	Dirs  []string `json:"dirs"`
	Types []string `json:"types"`
}

func (b *builds) skipListsOf(id string) skipLists {
	all := allSkip{Dirs: b.ix().SkipDirs(), Types: b.ix().SkipTypes()}
	dirs, ownDirs := b.follow(b.skipFile(id), b.ix().P.SkipFile, all.Dirs, skipfile.Earlier)
	types, ownTypes := b.follow(b.skipTypesFile(id), b.ix().P.SkipTypesFile, all.Types, noTypes)
	out := skipLists{Dirs: dirs, Types: skipfile.CleanTypes(types), OwnDirs: ownDirs, OwnTypes: ownTypes, All: all}
	for _, f := range []string{b.skipFile(id), b.skipTypesFile(id), b.ix().P.SkipFile, b.ix().P.SkipTypesFile} {
		if err := index.UnreadFile(f, nil); err != nil {
			out.Unread = index.UnreadWait(err)
			break
		}
	}
	return out
}

// leftOutLibrary is the library of a folder here (or a copy) that the
// request names, whose lists it may read: nil and an error otherwise.
func (s *Service) leftOutLibrary(r *http.Request) (*libraries.Def, error) {
	if !s.localBuildOffered(r) {
		return nil, apierr.New(403, singleUserBuild)
	}
	id := r.PathValue("id")
	d := s.Reg.AddedDef(id)
	if d == nil || d.Build == nil || d.Bucket != nil {
		return nil, apierr.New(404, "%s is not a library the Studio builds of a folder", id)
	}
	return d, nil
}

// skipGet is GET /api/libraries/{id}/skip.
func (s *Service) skipGet(w http.ResponseWriter, r *http.Request) error {
	d, err := s.leftOutLibrary(r)
	if err != nil {
		return err
	}
	apierr.JSON(w, 200, s.builds.skipListsOf(d.ID))
	return nil
}

// skipPut is PUT /api/libraries/{id}/skip: {dirs} or {types}, a list of
// the library's own, or {follow: true}, both lists following the lists for
// all again. The library's next sync applies them; one is asked for.
func (s *Service) skipPut(w http.ResponseWriter, r *http.Request) error {
	if s.otherSite(r) {
		return apierr.New(403, "A page of another site cannot change your libraries."+sessions.OtherSiteRemedy)
	}
	d, err := s.leftOutLibrary(r)
	if err != nil {
		return err
	}
	body, err := reqbody.Read(r)
	if err != nil {
		return err
	}
	dirs, hasDirs, err := strList(body, "dirs")
	if err != nil {
		return err
	}
	types, hasTypes, err := strList(body, "types")
	if err != nil {
		return err
	}
	follow := body.Get("follow") == true
	if !follow && !hasDirs && !hasTypes {
		return apierr.New(400, "dirs or types: a list of names; or follow: true")
	}
	b := s.builds
	// A list that cannot be read is not written over, nor written from a
	// list for all that cannot be read (index/unread.go).
	if follow {
		if err := b.unreadAll(); err != nil {
			return err
		}
	}
	for _, f := range []struct {
		file string
		set  bool
	}{{b.skipFile(d.ID), follow || hasDirs}, {b.skipTypesFile(d.ID), follow || hasTypes}} {
		if f.set {
			if err := index.UnreadSkip(f.file); err != nil {
				return err
			}
		}
	}
	if follow {
		if err := skipfile.Reset(b.skipFile(d.ID), b.ix().SkipDirs()); err != nil {
			return err
		}
		if err := skipfile.Reset(b.skipTypesFile(d.ID), b.ix().SkipTypes()); err != nil {
			return err
		}
	}
	if hasDirs {
		if err := skipfile.Own(b.skipFile(d.ID), skipfile.CleanDirs(dirs)); err != nil {
			return err
		}
	}
	if hasTypes {
		if err := skipfile.Own(b.skipTypesFile(d.ID), skipfile.CleanTypes(types)); err != nil {
			return err
		}
	}
	b.requestSync(d.ID, 2*time.Second)
	apierr.JSON(w, 200, b.skipListsOf(d.ID))
	return nil
}

// leaveOut makes the lists of a library just added the lists for all with
// what its form asked to leave out besides ({leaveOut: {dirs, types}}):
// lists of its own. Nothing asked leaves them following the lists for all.
func (b *builds) leaveOut(id string, body reqbody.Body) error {
	m, _ := body.Get("leaveOut").(map[string]any)
	if m == nil {
		return nil
	}
	more := reqbody.Body{Value: m, Present: true}
	dirs, _, err := strList(more, "dirs")
	if err != nil {
		return err
	}
	types, _, err := strList(more, "types")
	if err != nil {
		return err
	}
	if len(skipfile.CleanDirs(dirs))+len(skipfile.CleanTypes(types)) > 0 {
		if err := b.unreadAll(); err != nil {
			return err
		}
	}
	if dirs = skipfile.CleanDirs(dirs); len(dirs) > 0 {
		all := b.ix().SkipDirs()
		if err := skipfile.Own(b.skipFile(id), skipfile.CleanDirs(append(slices.Clone(all), dirs...))); err != nil {
			return err
		}
	}
	if types = skipfile.CleanTypes(types); len(types) > 0 {
		all := b.ix().SkipTypes()
		if err := skipfile.Own(b.skipTypesFile(id), skipfile.CleanTypes(append(slices.Clone(all), types...))); err != nil {
			return err
		}
	}
	return nil
}

// checkLeaveOut is a 400 for a leaveOut that is not {dirs, types} lists of
// names, before anything is added.
func checkLeaveOut(body reqbody.Body) error {
	if !body.Has("leaveOut") || body.Get("leaveOut") == nil {
		return nil
	}
	m, ok := body.Get("leaveOut").(map[string]any)
	if !ok {
		return apierr.New(400, "leaveOut: {dirs, types}, lists of names")
	}
	more := reqbody.Body{Value: m, Present: true}
	for _, k := range []string{"dirs", "types"} {
		if _, _, err := strList(more, k); err != nil {
			return err
		}
	}
	return nil
}

// strList is body[k] as a list of strings: has is false where there is no
// such key, and an error where it is not a list of strings.
func strList(body reqbody.Body, k string) (list []string, has bool, err error) {
	if !body.Has(k) {
		return nil, false, nil
	}
	l, ok := body.Get(k).([]any)
	if !ok {
		return nil, true, apierr.New(400, "%s: a list of names", k)
	}
	list = make([]string, 0, len(l))
	for _, v := range l {
		s, ok := v.(string)
		if !ok {
			return nil, true, apierr.New(400, "%s: a list of names", k)
		}
		list = append(list, s)
	}
	return list, true, nil
}
