package foldergate

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// cachePackages are where a search, a file or a label count is read and
// may be kept: a person's reading of the shared library kept there must
// be kept for that person alone.
var cachePackages = []string{"search", "libapi", "kb"}

// keptPlaces are the maps, sync.Maps and caches of cachePackages, each
// with why a person's reading of the shared library kept there is never
// given to anyone else.
var keptPlaces = map[string]string{
	"kb/remotepreview.go:viewerChecks.m":           whyReader,
	"kb/resolve.go:remoteStats.m":                  whyReader,
	"kb/selectionzip.go:selections.open":           whyReader,
	"libapi/exportdownloads.go:made":               whyReader,
	"search/details.go:counts.m":                   whyReader,
	"search/personlabels.go:personMapStore.m":      whyReader,
	"search/details.go:detailsCache.m":             whyReader,
	"search/topology.go:topoCache.m":               whyReader,
	"kb/stats.go:statsCache.m":                     whyLocal,
	"kb/stats.go:statsCache.gens":                  whyState,
	"kb/stats.go:countsDrops.at":                   whyState,
	"search/kept.go:keptState.listing":             whyLocal,
	"search/recent.go:recent.m":                    whyLocal,
	"search/walk.go:dbCache.dbs":                   whyLocal,
	"search/walk.go:dbCache.vecs":                  whyLocal,
	"search/walkthreads.go:folderCounts":           whyLocal,
	"kb/office.go:Office.cache":                    whyByPath,
	"kb/sheetgrid.go:Grid.cache":                   whyByPath,
	"kb/overlay.go:overlayFile.Entries":            whyStudioOwn,
	"kb/tags.go:Tags.cache":                        whyStudioOwn,
	"kb/tags.go:Tags.dirs":                         whyStudioOwn,
	"kb/tags.go:tagMaps.dirs":                      whyStudioOwn,
	"kb/tags.go:tagMaps.files":                     whyStudioOwn,
	"kb/liblabels.go:LibraryLabels.errs":           whyOthers,
	"kb/liblabels.go:LibraryLabels.pruned":         whyOthers,
	"kb/liblabels.go:LibraryLabels.stamps":         whyOthers,
	"kb/liblabels.go:LibraryLabels.stores":         whyOthers,
	"kb/liblabels.go:libLabelStore.Entries":        whyOthers,
	"kb/routes.go:Module.own":                      whyOthers,
	"libapi/bucket.go:buckets.layouts":             whyBucket,
	"libapi/bucket.go:buckets.listing":             whyBucket,
	"libapi/bucketindex.go:bucketEdits.locks":      whyBucket,
	"libapi/bucketindex.go:bucketEdits.pending":    whyBucket,
	"libapi/buckettext.go:bucketTexts.running":     whyBucket,
	"libapi/bucketwrite.go:bucketWriting.refusals": whyBucket,
	"libapi/bucketwrite.go:bucketWriting.uploads":  whyBucket,
	"libapi/pwbucket.go:pwBuckets.lists":           whyBucket,
	"libapi/pwbucket.go:pwBuckets.opens":           whyBucket,
	"libapi/pwbucket.go:pwBuckets.visits":          whyBucket,
	"kb/jobs.go:Jobs.jobs":                         whyState,
	"kb/remotepreview.go:copyLocks.m":              whyState,
	"kb/copywhole.go:copying":                      "the names copies under way in this Studio are made under, which a start's clear-up leaves alone; holds no reading of anybody's",
	"kb/textedit.go:textLocks":                     whyState,
	"kb/uploadparts.go:partUpload.busy":            whyState,
	"kb/uploadparts.go:uploads.lefts":              whyState,
	"kb/uploadparts.go:uploads.open":               whyState,
	"libapi/build.go:builds.denials":               whyState,
	"libapi/build.go:builds.kicks":                 whyState,
	"libapi/build.go:builds.locks":                 whyState,
	"libapi/build.go:builds.phases":                whyState,
	"libapi/build.go:builds.pagesLooks":            whyState,
	"libapi/build.go:builds.running":               whyState,
	"libapi/build.go:builds.unreadSaid":            whyState,
	"libapi/localwrite.go:follower.pending":        whyState,
	"libapi/localwrite.go:follower.running":        whyState,
	"kb/ops.go:Files.Cache":                        whyLocal,
	"libapi/build.go:syncState.latest":             whyState,
	"libapi/copy.go:copies.locks":                  whyState,
	"libapi/copy.go:copies.looking":                whyState,
	"libapi/copy.go:copies.running":                whyState,
	"libapi/extdbpreview.go:extWrites.again":       whyState,
	"libapi/extdbpreview.go:extWrites.anyway":      whyState,
	"libapi/extdbpreview.go:extWrites.running":     whyState,
	"libapi/extdbpreview.go:extWrites.timers":      whyState,
	"search/export.go:exporting":                   whyState,
	"search/person.go:personPlaces.holding":        whyState,
	"search/person.go:personPlaces.running":        whyState,
	"kb/hitlabels.go:indexDir.files":               whyOnce,
	"kb/json.go:Obj.vals":                          whyOnce,
	"kb/liblabels.go:orderedCounts.n":              whyOnce,
	"kb/office.go:officeZip.entries":               whyOnce,
	"kb/office.go:xel.attrs":                       whyOnce,
	"kb/routes.go:body.m":                          whyOnce,
	"kb/sheetgrid.go:GridSheet.RowHeights":         whyOnce,
	"libapi/citedpaths.go:citing.failed":           whyOnce,
	"libapi/citedpaths.go:citing.known":            whyOnce,
	"libapi/extdbpreview.go:ownFolder.tables":      whyOnce,
	"libapi/textcheck.go:folderHas.entries":        whyOnce,
	"libapi/textcheck.go:folderHas.shards":         whyOnce,
	"libapi/textcheck.go:folderHas.words":          whyOnce,
	"search/details.go:labelCounts.m":              whyOnce,
	"search/labelreach.go:LabelReach.leads":        whyOnce,
	"kb/libraries.go:Library.CacheRoot":            whyOnce,
	"kb/errors.go:uvMessages":                      whyTable,
	"kb/office.go:officeImageTypes":                whyTable,
	"kb/office.go:xmlEntities":                     whyTable,
	"kb/preview.go:MIME":                           whyTable,
	"libapi/libapi.go:buildsOf":                    whyPerApp,
	"libapi/libapi.go:searchAnswer.LastSearch":     "one answer's own: what the asker's libraries said of this search, gone with the answer",
	"search/lastsearch.go:heard.ok":                "one search's own: which of its libraries answered, gone with the search",
	"search/of.go:ofs":                             whyPerApp,
	"search/gufivt.go:vtTokens":                    "gufi_vt's places for one statement; a person's reading never goes through gufi_vt (search scope.go)",
}

const (
	whyReader    = "a person's reading is kept under a key that holds them (their id, or their index's place and key), for AsPersonTTL at most, and given to them alone"
	whyLocal     = "kept for index trees on this host only; a person's reading is on their system and is never kept here"
	whyByPath    = "keyed by a file on this host; a person's file there is a kept copy, used for them only once it was read as them (kb viewerChecks)"
	whyStudioOwn = "the Studio's own labels of the shared library; never a person's: their counts, their hits' labels and their label conditions come from their own walk of its index (search PersonLabels)"
	whyOthers    = "the Studio's labels of the other libraries, or which AGENTS.md files of people's spaces are its own; never the shared library's"
	whyBucket    = "buckets (libapi bucket code); never the shared library"
	whyState     = "locks, timers, uploads and jobs by library, path or person; holds nothing read"
	whyOnce      = "a value built for one call, one file or one answer, not kept between requests"
	whyTable     = "a fixed table"
	whyPerApp    = "one per Studio"
)

// TestEveryKeptPlaceSaysWhoseItIs fails on a map, sync.Map or cache kept
// beyond a request in search, libapi or kb that keptPlaces does not list:
// a new one says whether it may hold a person's reading, and if so that
// its key holds the reader.
func TestEveryKeptPlaceSaysWhoseItIs(t *testing.T) {
	fs := token.NewFileSet()
	found := map[string]bool{}
	kept := func(e ast.Expr) bool {
		switch x := e.(type) {
		case *ast.MapType:
			return true
		case *ast.StarExpr:
			return false
		case *ast.SelectorExpr:
			return x.Sel.Name == "Map" && isIdent(x.X, "sync")
		}
		return false
	}
	for _, pkg := range cachePackages {
		files, _ := filepath.Glob(filepath.Join("..", pkg, "*.go"))
		for _, p := range files {
			if strings.HasSuffix(p, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fs, p, nil, 0)
			if err != nil {
				t.Errorf("%s: %v", p, err)
				continue
			}
			rel := pkg + "/" + filepath.Base(p)
			fields := func(owner string, st *ast.StructType) {
				for _, fl := range st.Fields.List {
					for _, nm := range fl.Names {
						if kept(fl.Type) || strings.Contains(strings.ToLower(nm.Name), "cache") {
							found[rel+":"+owner+"."+nm.Name] = true
						}
					}
				}
			}
			for _, d := range f.Decls {
				g, ok := d.(*ast.GenDecl)
				if !ok {
					continue
				}
				for _, s := range g.Specs {
					switch x := s.(type) {
					case *ast.TypeSpec:
						if st, ok := x.Type.(*ast.StructType); ok {
							fields(x.Name.Name, st)
						}
					case *ast.ValueSpec:
						if g.Tok != token.VAR {
							continue
						}
						for i, nm := range x.Names {
							var typ ast.Expr = x.Type
							if typ == nil && i < len(x.Values) {
								if cl, ok := x.Values[i].(*ast.CompositeLit); ok {
									typ = cl.Type
								}
							}
							if typ == nil {
								continue
							}
							if st, ok := typ.(*ast.StructType); ok {
								fields(nm.Name, st)
							} else if kept(typ) {
								found[rel+":"+nm.Name] = true
							}
						}
					}
				}
			}
		}
	}
	var missing []string
	for k := range found {
		if keptPlaces[k] == "" {
			missing = append(missing, k)
		}
	}
	sort.Strings(missing)
	for _, k := range missing {
		t.Errorf("%s is kept beyond a request: list it in keptPlaces with whose readings it holds", k)
	}
	for k := range keptPlaces {
		if !found[k] {
			t.Errorf("%s is listed but no longer there: take it out of keptPlaces", k)
		}
	}
	if len(found) < 20 {
		t.Errorf("the scan found only %d places; is it reading the server's code?", len(found))
	}
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}
