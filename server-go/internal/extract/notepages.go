package extract

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	gpdf "github.com/giraffesyo/pdf"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pytext"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// A cache written before the pages record (v1.240 and earlier) holds
// entries of scanned documents read in part with nothing to say so.
// NotePages looks over a cache's PDF entries once, and then only over those
// written since (an earlier Studio may have written some in between): an
// entry of one that was read with OCR and has more scanned pages than the
// page limit gets its record, on its first line as a pass writes it now.
// What an entry written before the record says is taken from the entry and
// the PDF alone, with no OCR: where downmark asks OCR about more than
// ocrMaxPages pages (those with no text, or little text and pictures),
// those of them that paint a picture and have no OCR mark were left unread
// for the page limit, wherever they stand, as downmark asks about pages
// several at once (one that paints none has nothing OCR reads); after the OCR of
// the fallback reader (OCRHeader), the pages past ocrMaxPages. An entry's
// text is never changed, only its first line, so its words and passages
// stay as they are. An entry whose record says it was read to its end
// (pagesread) is whole, and is left as it is.

// notedFile is where NotePages keeps, in a cache, when it last looked.
const notedFile = ".pages-noted.json"

// noted is what notedFile holds: the version of the rules, and the time
// the last look began; entries written before it were looked at.
type noted struct {
	Version int   `json:"version"`
	Through int64 `json:"through"`
}

const notedVersion = 1

// NoteOptions say which cache NotePages looks over.
type NoteOptions struct {
	// KBRoot is the library's folder, CacheRoot its extract cache.
	KBRoot, CacheRoot string
	// Pace is a pause after each entry it reads, so that it keeps to the
	// background.
	Pace time.Duration
	// Stop ends the look early when it returns true.
	Stop func() bool
	// Busy, while it returns true (the library's passes run, and may be
	// writing the entries), leaves an entry with no record as it is: the
	// look then counts what it can but is not Complete.
	Busy func() bool
}

// PartialFile is a document read in part.
type PartialFile struct {
	Path  string           `json:"path"`
	Pages pagesread.Record `json:"-"`
	// Said is the record in words, for the card.
	Said string `json:"said"`
}

// PagesNoted is what NotePages found: every document of the cache read in
// part, the first UnreadMax of them named, and how many entries it gave a
// record now.
type PagesNoted struct {
	Partial int
	Files   []PartialFile
	// Unread is how many pages those documents left unread in all.
	Unread int
	Marked int
	// Complete is false where the look was stopped before its end: what it
	// found is then not the count.
	Complete bool
}

// Count is what the look found as a card says it, nil where it found no
// document read in part.
func (n PagesNoted) Count() *pagesread.Count {
	if n.Partial == 0 {
		return nil
	}
	c := &pagesread.Count{Documents: n.Partial, Pages: n.Unread}
	for _, f := range n.Files {
		c.Files = append(c.Files, pagesread.FileSaid{Path: f.Path, Said: f.Said, Readable: f.Pages.Readable() > 0})
	}
	return c
}

// NotePages looks over the PDF entries of a cache (see above) and counts
// the documents read in part. A cache that is not there counts nothing.
func NotePages(ctx context.Context, o NoteOptions) (PagesNoted, error) {
	var out PagesNoted
	if _, err := os.Stat(o.CacheRoot); err != nil {
		return out, nil
	}
	useCache(o.CacheRoot, nil)
	began := time.Now()
	var seen noted
	if b, err := os.ReadFile(filepath.Join(o.CacheRoot, notedFile)); err == nil {
		if json.Unmarshal(b, &seen) != nil || seen.Version != notedVersion {
			seen = noted{}
		}
	}
	since := time.Unix(0, seen.Through)
	var files []PartialFile
	stopped, skipped := false, false
	err := filepath.WalkDir(o.CacheRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil || (o.Stop != nil && o.Stop()) {
			stopped = true
			return fs.SkipAll
		}
		if d.IsDir() || !strings.HasSuffix(strings.ToLower(d.Name()), ".pdf.txt") {
			return nil
		}
		relEntry, err := filepath.Rel(o.CacheRoot, p)
		if err != nil {
			return nil
		}
		rel := filepath.ToSlash(strings.TrimSuffix(relEntry, ".txt"))
		pages, has := EntryPages(p)
		if pages.ReadToEnd {
			// Read to its end after the build: whole, and not one
			// written before the record.
			return nil
		}
		if !has {
			info, err := d.Info()
			if err != nil || !info.ModTime().After(since) {
				return nil
			}
			if o.Busy != nil && o.Busy() {
				skipped = true
				return nil
			}
			var marked, worked bool
			pages, marked, worked = noteEntry(ctx, p, filepath.Join(o.KBRoot, filepath.FromSlash(rel)))
			if marked {
				out.Marked++
			}
			// The pause follows an entry read with OCR, whose PDF was
			// looked at; one with no OCR is passed by at once.
			if worked && o.Pace > 0 {
				time.Sleep(o.Pace)
			}
		}
		if pages.Partial() {
			out.Partial++
			out.Unread += pages.Unread()
			files = append(files, PartialFile{Path: rel, Pages: pages, Said: pages.Sentence()})
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	if len(files) > UnreadMax {
		files = files[:UnreadMax]
	}
	out.Files = files
	out.Complete = !stopped && !skipped
	if out.Complete {
		b, _ := json.Marshal(noted{Version: notedVersion, Through: began.UnixNano()})
		writeNoted(filepath.Join(o.CacheRoot, notedFile), b)
	}
	return out, nil
}

func writeNoted(file string, b []byte) {
	tmp := file + ".tmp"
	if os.WriteFile(tmp, append(b, '\n'), 0o600) == nil {
		if os.Rename(tmp, file) != nil {
			os.Remove(tmp)
		}
	}
}

// ocrPageMark finds downmark's marks and the page each names.
var ocrPageMark = regexp.MustCompile(`<!--[ \t]*downmark:[ \t]*page[ \t]+(\d+)[ \t]+includes OCR text[ \t]*-->`)

// noteEntry gives the entry at file, of the PDF src, its record where it
// was read in part, and says whether it wrote one, and whether it looked
// at the PDF (an entry read with OCR) rather than at the entry alone.
func noteEntry(ctx context.Context, file, src string) (rec pagesread.Record, marked, worked bool) {
	b, err := os.ReadFile(file)
	if err != nil {
		return pagesread.Record{}, false, false
	}
	text := pytext.Newlines(pytext.Decode(b))
	body := withoutFirstLine(text)
	downmarkOCR := strings.HasPrefix(text, ProvenancePrefix) && strings.Contains(body, downmarkOCRMarker)
	fallbackOCR := strings.Contains(body, OCRHeader)
	if !downmarkOCR && !fallbackOCR {
		return pagesread.Record{}, false, false
	}
	// The entry must still be of the file as it is: one whose source
	// changed is read again by the next pass, which writes the record.
	st, err := os.Stat(src)
	if err != nil {
		return pagesread.Record{}, false, true
	}
	if ok, _ := Current(file, src, st); !ok {
		return pagesread.Record{}, false, true
	}
	unread := map[int]pagesread.Why{}
	var pages int
	if downmarkOCR {
		var asked []askedPage
		pages, asked = askedPages(ctx, src)
		read, last := map[int]bool{}, 0
		for _, m := range ocrPageMark.FindAllStringSubmatch(body, -1) {
			n, _ := strconv.Atoi(m[1])
			read[n], last = true, max(last, n)
		}
		// Past ocrMaxPages asked, every page asked that paints a picture
		// and has no mark was not read. The limit left as many of them as
		// there are such pages past ocrMaxPages, the last to come; downmark
		// asks about several at once, so those are the last in order but
		// for a swap of turns at the limit. So a page after the last page
		// read, or among that many last pages with no mark, was left for
		// the page limit; one before them had its turn and failed, or its
		// time ran out, and is named as failed ("could not be read"). A
		// page of only a photo that gave no text is named too; reading it
		// once more costs less than a page that nobody misses.
		if len(asked) > ocrMaxPages {
			var pictured, none []int
			for _, p := range asked {
				if p.pictures {
					pictured = append(pictured, p.number)
					if !read[p.number] {
						none = append(none, p.number)
					}
				}
			}
			left := max(len(pictured)-ocrMaxPages, 0)
			for i, p := range none {
				unread[p] = pagesread.Failed
				if p > last || i >= len(none)-left {
					unread[p] = pagesread.PageLimit
				}
			}
		}
	} else {
		// The first pages were read; of those after them, a page with
		// nothing on it had nothing to read.
		pages, _ = PDFPageCount(ctx, src)
		some, _ := pagesWithSomething(ctx, src, pages)
		for p := ocrMaxPages + 1; p <= pages; p++ {
			if some == nil || some[p] {
				unread[p] = pagesread.PageLimit
			}
		}
	}
	rec = pagesread.Build(pages, unread)
	if !rec.Partial() {
		return rec, false, true
	}
	// The text stays exactly as it is; only the first line gains the
	// record. An entry changed since it was read here is left to the
	// pass that changed it.
	before, err := os.Stat(file)
	if err != nil {
		return rec, false, true
	}
	prov, body := entryParts(text)
	out := composeEntry(prov, body, EntryStamp(file), rec)
	if _, ok := pagesread.FromHead(out); !ok {
		return pagesread.Record{}, false, true // no first line to carry it
	}
	err = withEntries(ctx, file, false, func() error {
		if now, err := os.Stat(file); err != nil || !now.ModTime().Equal(before.ModTime()) || now.Size() != before.Size() {
			return errSourceChanged
		}
		return writeHeld(file, out)
	})
	if err != nil {
		return pagesread.Record{}, false, true
	}
	return rec, true, true
}

// askedPage is a page downmark asks OCR about, and whether it paints a
// picture: one that paints none has nothing to read, and is never in the
// record.
type askedPage struct {
	number   int
	pictures bool
}

// askedPages is a PDF's page count and the pages downmark asks OCR about,
// in page order: those with no text, and those with little text that
// paint pictures (pdf.go's dmMinGlyphs). The text layer alone is read.
func askedPages(ctx context.Context, src string) (pages int, asked []askedPage) {
	f, err := os.Open(src)
	if err != nil {
		return 0, nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, nil
	}
	guard(func() error {
		doc, err := gpdf.ExtractWithOptions(ctx, f, st.Size(), gpdf.Options{Concurrency: 1})
		if err != nil {
			return err
		}
		pages = doc.PageCount
		for _, p := range doc.Pages {
			if len(p.Glyphs) == 0 || len(p.Glyphs) < dmMinGlyphs && p.ImageCount > 0 {
				asked = append(asked, askedPage{p.Number, p.ImageCount > 0})
			}
		}
		return nil
	})
	return pages, asked
}

// EntryPagesOf is the record of the file rel's entry in a cache: what the
// viewer, read_kb_file and the file's details say.
func EntryPagesOf(cacheRoot, rel string) (pagesread.Record, bool) {
	return kb.CachedPages(rel, cacheRoot)
}
