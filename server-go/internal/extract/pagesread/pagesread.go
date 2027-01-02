// Package pagesread is the record a cache entry keeps of a PDF's pages
// that were not read: how many pages the PDF has, which were left unread
// and why (the page limit, the time limit, a page that failed, or the
// text limit, past which a page would add nothing). Only an
// entry of a document that was not read whole has one; an entry of a
// document read whole is as it always was.
//
// The record is a comment on the entry's first line, the line the Studio
// writes itself (downmark's provenance line, or the stamp line), where no
// text of the file can stand:
//
//	<!-- extracted by downmark 0.10.0 --> <!-- studio pages 180, not read: 31-180 (page limit) --> <!-- studio source ... -->
//	<!-- studio source ... --> <!-- studio pages 180, not read: 31-180 (page limit) -->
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

// Record is a document's pages and those not read.
type Record struct {
	Pages   int
	NotRead []Span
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

// Partial says whether the record names pages not read.
func (r Record) Partial() bool { return r.Pages > 0 && len(r.NotRead) > 0 }

// Unread is how many pages were not read.
func (r Record) Unread() int {
	n := 0
	for _, s := range r.NotRead {
		n += s.Last - s.First + 1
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

// Comment is the record as the first line carries it, within room bytes:
// where the spans do not fit, those of one reason are taken together from
// the first to the last, and where that does not fit either, "" (and the
// entry keeps no record).
func (r Record) Comment(room int) string {
	if !r.Partial() {
		return ""
	}
	if c := r.comment(); len(c) <= room {
		return c
	}
	// Each reason from its first page to its last.
	var coarse []Span
	seen := map[Why]int{}
	for _, s := range r.NotRead {
		if i, ok := seen[s.Why]; ok {
			coarse[i].Last = s.Last
			continue
		}
		seen[s.Why] = len(coarse)
		coarse = append(coarse, s)
	}
	if c := (Record{Pages: r.Pages, NotRead: coarse}).comment(); len(c) <= room {
		return c
	}
	return ""
}

// NotReadSaid is the pages not read with why, as the comment gives them:
// "7 (failed), 31-180 (page limit)".
func (r Record) NotReadSaid() string {
	var b strings.Builder
	r.writeNotRead(&b)
	return b.String()
}

func (r Record) comment() string {
	var b strings.Builder
	b.WriteString(Prefix)
	b.WriteString(strconv.Itoa(r.Pages))
	b.WriteString(", not read: ")
	r.writeNotRead(&b)
	b.WriteString(end)
	return b.String()
}

func (r Record) writeNotRead(b *strings.Builder) {
	// Spans of one reason together, in the order each reason first comes.
	var order []Why
	by := map[Why][]string{}
	for _, s := range r.NotRead {
		if _, ok := by[s.Why]; !ok {
			order = append(order, s.Why)
		}
		by[s.Why] = append(by[s.Why], pageRange(s.First, s.Last))
	}
	for i, w := range order {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(strings.Join(by[w], ","))
		b.WriteString(" (" + string(w) + ")")
	}
}

func pageRange(first, last int) string {
	if first == last {
		return strconv.Itoa(first)
	}
	return strconv.Itoa(first) + "-" + strconv.Itoa(last)
}

var (
	commentRE = regexp.MustCompile(`<!-- studio pages ([1-9][0-9]{0,6}), not read: ((?:[0-9,-]+ \((?:page limit|time limit|failed|text limit)\)(?:, )?)+) -->`)
	groupRE   = regexp.MustCompile(`([0-9,-]+) \((page limit|time limit|failed|text limit)\)`)
)

// FromHead is the record on an entry's first line, of head (the entry's
// start). Only a first line the Studio wrote is read: one that opens with
// downmark's provenance line or the stamp, where no text of the file
// stands. ok is false where there is none.
func FromHead(head string) (r Record, ok bool) {
	line := head
	if nl := strings.IndexByte(line, '\n'); nl >= 0 {
		line = line[:nl]
	}
	if !strings.HasPrefix(line, provenancePrefix) && !strings.HasPrefix(line, stampPrefix) {
		return Record{}, false
	}
	m := commentRE.FindStringSubmatch(line)
	if m == nil {
		return Record{}, false
	}
	r.Pages, _ = strconv.Atoi(m[1])
	for _, g := range groupRE.FindAllStringSubmatch(m[2], -1) {
		for _, part := range strings.Split(g[1], ",") {
			first, last, ok := parseRange(part)
			if !ok || last > r.Pages {
				return Record{}, false
			}
			r.NotRead = append(r.NotRead, Span{First: first, Last: last, Why: Why(g[2])})
		}
	}
	sort.Slice(r.NotRead, func(i, j int) bool { return r.NotRead[i].First < r.NotRead[j].First })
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

// Strip is a first line without the record: what the line was before it.
func Strip(line string) string {
	loc := commentRE.FindStringIndex(line)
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
// "page 45", "pages 31 to 44 and 46 to 180".
func (r Record) PagesSaid() string {
	var parts []string
	for _, s := range merged(r.NotRead) {
		if s.First == s.Last {
			parts = append(parts, strconv.Itoa(s.First))
		} else {
			parts = append(parts, fmt.Sprintf("%d to %d", s.First, s.Last))
		}
	}
	word := "pages "
	if r.Unread() == 1 {
		word = "page "
	}
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return word + parts[0]
	}
	if len(parts) > 4 {
		rest := len(parts) - 3
		parts = append(parts[:3], fmt.Sprintf("%d more ranges", rest))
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
	for _, sp := range r.NotRead {
		has[sp.Why] = true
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
		n := 0
		for _, sp := range r.NotRead {
			if sp.Why == Failed {
				n += sp.Last - sp.First + 1
			}
		}
		if n == 1 {
			why = append(why, "one page could not be read")
		} else {
			why = append(why, fmt.Sprintf("%d pages could not be read", n))
		}
	}
	return s + strings.Join(why, "; ") + "."
}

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
}
