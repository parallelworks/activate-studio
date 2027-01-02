// Package pagesread is the record a cache entry keeps of a PDF's pages
// that were not read: how many pages the PDF has, which were left unread
// and why (the page limit, the time limit, a page that failed, or the
// text limit, past which a page would add nothing). Only an
// entry of a document that was not read whole has one, or, where its pages
// were read to the end after the build, one of another form ("<!-- studio
// pages 180, read to the end -->"); an entry of a document read whole is
// as it always was.
//
// The record is a comment on the entry's first line, the line the Studio
// writes itself (downmark's provenance line, or the stamp line), where no
// text of the file can stand:
//
//	<!-- extracted by downmark 0.10.0 --> <!-- studio pages 180, not read: p31-180 --> <!-- studio source ... -->
//	<!-- studio source ... --> <!-- studio pages 180, not read: f7 p31-180 -->
//
// Before the stamp after a provenance line, and after it on a stamp line:
// where the earlier readers of the line (v1.240 and before) keep it when
// they rewrite the stamp, and read the stamp as they always did. The line
// stays within the 256 bytes those readers look at.
//
// It has no dependencies, so the packages that show the record (the
// viewer, read_kb_file, the library's card) read it as the extractor
// writes it.
package pagesread

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Why is why pages were not read.
type Why string

const (
	// PageLimit: past the pages the Studio reads of a file in a build.
	PageLimit Why = "page limit"
	// TimeLimit: past the time the Studio gives a file's pages.
	TimeLimit Why = "time limit"
	// Failed: the page was asked for and could not be read.
	Failed Why = "failed"
	// TextLimit: past the text the Studio keeps of a file (TextChars), so
	// that reading the page would add nothing.
	TextLimit Why = "text limit"
)

// TextChars is the most text the Studio keeps of a file, in characters
// (extract's MaxText; a test keeps them the same).
const TextChars = 500_000

// Span is pages First to Last, not read for Why.
type Span struct {
	First, Last int
	Why         Why
}

// Tally is N pages not read for Why, whose numbers the record does not
// give (where they do not fit on the first line).
type Tally struct {
	Why Why
	N   int
}

// Record is a document's pages and those not read.
type Record struct {
	Pages   int
	NotRead []Span
	// Counted are pages not read that the record counts without naming.
	Counted []Tally
	// ReadToEnd: every page was read, after the build had left some
	// (the other form, see toEnd). Such a record is not Partial.
	ReadToEnd bool
}

// ScannedLimit is how many scanned pages of a file the Studio reads when
// it builds a library.
const ScannedLimit = 30

// Prefix opens the record's comment.
const Prefix = "<!-- studio pages "

const end = " -->"

// The prefixes a first line the Studio wrote opens with: extract's
// ProvenancePrefix and kb's StampPrefix (a test keeps them the same).
const (
	provenancePrefix = "<!-- extracted by downmark "
	stampPrefix      = "<!-- studio source "
)

// HeadLimit is how much of an entry's first line the earlier readers look
// at: the line, its newline included, must be within it.
const HeadLimit = 256

// Partial says whether the record has pages not read.
func (r Record) Partial() bool { return r.Pages > 0 && r.Unread() > 0 }

// Unread is how many pages were not read.
func (r Record) Unread() int {
	n := r.counted()
	for _, s := range r.NotRead {
		n += s.Last - s.First + 1
	}
	return n
}

// counted is how many pages the record counts without naming.
func (r Record) counted() int {
	n := 0
	for _, t := range r.Counted {
		n += t.N
	}
	return n
}

// unreadFor is how many pages were not read for w.
func (r Record) unreadFor(w Why) int {
	n := r.countedOf(w)
	for _, s := range r.NotRead {
		if s.Why == w {
			n += s.Last - s.First + 1
		}
	}
	return n
}

// Build is the record of a document of pages pages whose pages in whys
// were not read, for the reason given each. Pages past the document's
// count are left out.
func Build(pages int, whys map[int]Why) Record {
	r := Record{Pages: pages}
	var nums []int
	for p := range whys {
		if p >= 1 && p <= pages {
			nums = append(nums, p)
		}
	}
	sort.Ints(nums)
	for _, p := range nums {
		w := whys[p]
		if n := len(r.NotRead); n > 0 && r.NotRead[n-1].Why == w && r.NotRead[n-1].Last == p-1 {
			r.NotRead[n-1].Last = p
			continue
		}
		r.NotRead = append(r.NotRead, Span{First: p, Last: p, Why: w})
	}
	return r
}

// The comment gives each reason by a letter, then its pages, or their
// count where their numbers do not fit:
//
//	<!-- studio pages 180, not read: f45 p46-180 -->
//	<!-- studio pages 180, not read: f+12 p46-180 -->
//
// f for a page that failed, p the page limit, t the time limit, x the
// text limit.
var letters = map[Why]byte{Failed: 'f', PageLimit: 'p', TimeLimit: 't', TextLimit: 'x'}

// how a reason is written: its pages, from its first page to its last,
// or counted.
type how int

const (
	exact how = iota
	firstToLast
	count
)

// Comment is the record as the first line carries it, within room bytes.
// Where the pages do not fit, the pages that failed are counted; then the
// page, time and text limits' pages are each taken from the first to the
// last; then the text limit's are counted too; then every reason is
// counted. The pages that failed are never taken from the first to the
// last, which would count pages that were read. Only where even the
// counts do not fit, "" (and the entry keeps no record).
func (r Record) Comment(room int) string {
	if !r.Partial() {
		if c := r.toEnd(); c != "" && len(c) <= room {
			return c
		}
		return ""
	}
	for _, step := range []map[Why]how{
		{},
		{Failed: count},
		{Failed: count, PageLimit: firstToLast, TimeLimit: firstToLast, TextLimit: firstToLast},
		{Failed: count, PageLimit: firstToLast, TimeLimit: firstToLast, TextLimit: count},
		{Failed: count, PageLimit: count, TimeLimit: count, TextLimit: count},
	} {
		if c := r.comment(step); len(c) <= room {
			return c
		}
	}
	return ""
}

// comment is the comment with each reason written as step says, its
// pages where it says nothing.
func (r Record) comment(step map[Why]how) string {
	var b strings.Builder
	b.WriteString(Prefix)
	b.WriteString(strconv.Itoa(r.Pages))
	b.WriteString(notReadSaid)
	for i, w := range r.reasons() {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteByte(letters[w])
		spans := r.spansOf(w)
		h := step[w]
		if r.countedOf(w) > 0 {
			h = count // its numbers are not known
		}
		if h == firstToLast && r.takesIn(w, spans[0].First, spans[len(spans)-1].Last) {
			// From the first to the last would take in pages of another
			// reason, and count them twice.
			h = count
		}
		switch h {
		case count:
			b.WriteString("+" + strconv.Itoa(r.unreadFor(w)))
		case firstToLast:
			b.WriteString(pageRange(spans[0].First, spans[len(spans)-1].Last))
		default:
			for j, sp := range spans {
				if j > 0 {
					b.WriteByte(',')
				}
				b.WriteString(pageRange(sp.First, sp.Last))
			}
		}
	}
	b.WriteString(end)
	return b.String()
}

const notReadSaid = ", not read: "

// reasons are the record's reasons, in the order of their letters: f, p,
// t, x.
func (r Record) reasons() []Why {
	var out []Why
	for _, w := range []Why{Failed, PageLimit, TimeLimit, TextLimit} {
		if r.unreadFor(w) > 0 {
			out = append(out, w)
		}
	}
	return out
}

// takesIn says whether pages of a reason other than w stand between first
// and last.
func (r Record) takesIn(w Why, first, last int) bool {
	for _, s := range r.NotRead {
		if s.Why != w && s.Last >= first && s.First <= last {
			return true
		}
	}
	return false
}

func (r Record) spansOf(w Why) []Span {
	var out []Span
	for _, s := range r.NotRead {
		if s.Why == w {
			out = append(out, s)
		}
	}
	return out
}

func (r Record) countedOf(w Why) int {
	n := 0
	for _, t := range r.Counted {
		if t.Why == w {
			n += t.N
		}
	}
	return n
}

// NotReadSaid is the pages not read with why, in words:
// "7 (failed), 31-180 (page limit)", "12 pages (failed), 46-180 (page
// limit)".
func (r Record) NotReadSaid() string {
	var parts []string
	for _, w := range r.reasons() {
		var ranges []string
		for _, sp := range r.spansOf(w) {
			ranges = append(ranges, pageRange(sp.First, sp.Last))
		}
		if n := r.countedOf(w); n > 0 {
			ranges = append(ranges, plural(n, "page"))
		}
		parts = append(parts, strings.Join(ranges, ",")+" ("+string(w)+")")
	}
	return strings.Join(parts, ", ")
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

// A document whose pages were read to its end after the build had left
// some has a record of another form, with its page count alone:
//
//	<!-- studio pages 180, read to the end -->
//
// It says that the document is whole though its text is not what a build
// reads of it: the look then leaves the entry as it is, where an entry with
// no record could be one written before the record, and be given one
// from what its text holds. A document read whole in a build has no
// record of either form.
func (r Record) toEnd() string {
	if !r.ReadToEnd || r.Pages < 1 {
		return ""
	}
	return Prefix + strconv.Itoa(r.Pages) + toEndSaid + end
}

const toEndSaid = ", read to the end"

func pageRange(first, last int) string {
	if first == last {
		return strconv.Itoa(first)
	}
	return strconv.Itoa(first) + "-" + strconv.Itoa(last)
}

const num = `[1-9][0-9]{0,6}`

var (
	tokenRE   = regexp.MustCompile(`([fptx])(?:\+(` + num + `)|(` + num + `(?:-` + num + `)?(?:,` + num + `(?:-` + num + `)?)*))`)
	commentRE = regexp.MustCompile(`<!-- studio pages (` + num + `), not read: (?:` + tokenRE.String() + `)(?: ` + tokenRE.String() + `)* -->`)
	toEndRE   = regexp.MustCompile(`<!-- studio pages (` + num + `), read to the end -->`)
	whyOf     = map[string]Why{"f": Failed, "p": PageLimit, "t": TimeLimit, "x": TextLimit}
)

// FromHead is the record on an entry's first line, of head (the entry's
// start). Only a first line the Studio wrote is read: one that opens with
// downmark's provenance line or the stamp, where no text of the file
// stands. ok is false where there is none, and where the record says the
// document was read to its end (r.ReadToEnd).
func FromHead(head string) (r Record, ok bool) {
	line := head
	if nl := strings.IndexByte(line, '\n'); nl >= 0 {
		line = line[:nl]
	}
	if !strings.HasPrefix(line, provenancePrefix) && !strings.HasPrefix(line, stampPrefix) {
		return Record{}, false
	}
	loc := commentRE.FindStringSubmatchIndex(line)
	if loc == nil {
		if e := toEndRE.FindStringSubmatch(line); e != nil {
			r.Pages, _ = strconv.Atoi(e[1])
			r.ReadToEnd = true
		}
		return r, false
	}
	r.Pages, _ = strconv.Atoi(line[loc[2]:loc[3]])
	tokens := line[loc[3]+len(notReadSaid) : loc[1]-len(end)]
	for _, g := range tokenRE.FindAllStringSubmatch(tokens, -1) {
		w := whyOf[g[1]]
		if g[2] != "" {
			n, _ := strconv.Atoi(g[2])
			if n > r.Pages {
				return Record{}, false
			}
			r.Counted = append(r.Counted, Tally{Why: w, N: n})
			continue
		}
		for _, part := range strings.Split(g[3], ",") {
			first, last, ok := parseRange(part)
			if !ok || last > r.Pages {
				return Record{}, false
			}
			r.NotRead = append(r.NotRead, Span{First: first, Last: last, Why: w})
		}
	}
	sort.SliceStable(r.NotRead, func(i, j int) bool { return r.NotRead[i].First < r.NotRead[j].First })
	return r, r.Partial()
}

// FromComment is the record of its comment alone, as an index keeps it.
func FromComment(c string) (Record, bool) {
	return FromHead(stampPrefix + "x -->" + " " + c)
}

func parseRange(s string) (first, last int, ok bool) {
	a, b, isRange := strings.Cut(s, "-")
	first, err := strconv.Atoi(a)
	if err != nil || first < 1 {
		return 0, 0, false
	}
	last = first
	if isRange {
		if last, err = strconv.Atoi(b); err != nil || last < first {
			return 0, 0, false
		}
	}
	return first, last, true
}

// Strip is a first line without the record, of either form: what the
// line was before it.
func Strip(line string) string {
	loc := commentRE.FindStringIndex(line)
	if loc == nil {
		loc = toEndRE.FindStringIndex(line)
	}
	if loc == nil {
		return line
	}
	before, after := line[:loc[0]], line[loc[1]:]
	if strings.HasSuffix(before, " ") {
		before = before[:len(before)-1]
	} else if strings.HasPrefix(after, " ") {
		after = after[1:]
	}
	return before + after
}

// PagesSaid is the record's pages not read in words: "pages 31 to 180",
// "page 45", "pages 31 to 44 and 46 to 180", "pages 46 to 180 and 12
// other pages", "12 pages" (those it counts without naming).
func (r Record) PagesSaid() string {
	var parts []string
	for _, s := range merged(r.NotRead) {
		if s.First == s.Last {
			parts = append(parts, strconv.Itoa(s.First))
		} else {
			parts = append(parts, fmt.Sprintf("%d to %d", s.First, s.Last))
		}
	}
	counted := r.counted()
	if len(parts) == 0 {
		if counted == 0 {
			return ""
		}
		return plural(counted, "page")
	}
	word := "pages "
	if r.Unread() == 1 {
		word = "page "
	}
	if len(parts) > 4 {
		rest := len(parts) - 3
		parts = append(parts[:3], fmt.Sprintf("%d more ranges", rest))
	}
	if counted > 0 {
		parts = append(parts, plural(counted, "other page"))
	}
	if len(parts) == 1 {
		return word + parts[0]
	}
	return word + strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// merged are the spans with those that touch taken together, whatever
// their reasons.
func merged(spans []Span) []Span {
	var out []Span
	for _, s := range spans {
		if n := len(out); n > 0 && out[n-1].Last+1 >= s.First {
			out[n-1].Last = max(out[n-1].Last, s.Last)
			continue
		}
		out = append(out, s)
	}
	return out
}

// Sentence says what was not read and why, for a person or a model:
// "Pages 31 to 180 of 180 were not read: the Studio reads at most 30
// scanned pages of a file when it builds a library."
func (r Record) Sentence() string {
	if !r.Partial() {
		return ""
	}
	verb := " were not read"
	if r.Unread() == 1 {
		verb = " was not read"
	}
	said := r.PagesSaid()
	s := strings.ToUpper(said[:1]) + said[1:] + " of " + strconv.Itoa(r.Pages) + verb + ": "
	var why []string
	has := map[Why]bool{}
	for _, w := range r.reasons() {
		has[w] = true
	}
	if has[PageLimit] {
		why = append(why, fmt.Sprintf("the Studio reads at most %d scanned pages of a file when it builds a library", ScannedLimit))
	}
	if has[TimeLimit] {
		why = append(why, "reading the scanned pages took longer than the time the Studio gives a file")
	}
	if has[TextLimit] {
		why = append(why, "the Studio keeps at most 500,000 characters of a file's text")
	}
	if has[Failed] {
		if n := r.unreadFor(Failed); n == 1 {
			why = append(why, "one page could not be read")
		} else {
			why = append(why, fmt.Sprintf("%d pages could not be read", n))
		}
	}
	return s + strings.Join(why, "; ") + "."
}

// Readable is how many of the pages not read a person's press would read:
// those of the page and time limits, and the failed ones, which a press
// tries once more. The text limit's are not.
func (r Record) Readable() int {
	n := 0
	for _, s := range r.NotRead {
		if s.Why != TextLimit {
			n += s.Last - s.First + 1
		}
	}
	for _, t := range r.Counted {
		if t.Why != TextLimit {
			n += t.N
		}
	}
	return n
}

// HowToReadRest follows the Sentence of a record with pages a press would
// read, where the file can be read so and the person may press: not in
// the file's Indexed text, where the press stands under it.
const HowToReadRest = "To read them, open the file's Indexed text and press Read the remaining pages."

// Count is what a library's card says of its scanned documents read
// in part: how many, the pages they left unread in all, and the first of
// them with what was not read.
type Count struct {
	Documents int        `json:"documents"`
	Pages     int        `json:"pages"`
	Files     []FileSaid `json:"files,omitempty"`
}

// FileSaid is a document read in part, by its path in the library, and
// its record in words (Sentence).
type FileSaid struct {
	Path string `json:"path"`
	Said string `json:"said"`
	// Readable: a press would read some of its pages (Record.Readable).
	Readable bool `json:"readable,omitempty"`
}

// WithHow is c with HowToReadRest after the words of each file a press
// would read pages of, for one who may press; c is not changed.
func (c *Count) WithHow() *Count {
	if c == nil {
		return nil
	}
	out := *c
	out.Files = make([]FileSaid, len(c.Files))
	for i, f := range c.Files {
		if f.Readable {
			f.Said += " " + HowToReadRest
		}
		out.Files[i] = f
	}
	return &out
}
