package office

import (
	"archive/zip"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"hash/crc32"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// What a package may hold, variables so the tests can lower them.
var (
	maxParts = 20_000
	maxXML   = int64(128 << 20) // one XML part
	maxTotal = int64(1 << 30)   // what is unpacked of it, each time it is
	maxAttrs = 1000             // of one element

	// cleanWithin is how long one document may take.
	cleanWithin = 20 * time.Second
)

// cleaning has a place for each document cleaned at a time: one takes a
// core, and memory of several times its largest part.
var cleaning = make(chan struct{}, 2)

var (
	errDamaged = &Refused{"This document is damaged or is made in a way the Studio does not convert, so its pages are not shown.", "damaged, or made in a way the Studio does not convert"}
	errBig     = &Refused{"This document is too large to convert, so its pages are not shown.", "too large"}
	errSlow    = &Refused{"This document takes too long to read, so its pages are not shown.", "takes too long to read"}
)

var typeRe = regexp.MustCompile(`^application/vnd\.oasis\.opendocument\.[a-z-]+$`)

// format is the family a package is of.
type format int

const (
	openDocument format = iota
	openXML
)

type partKind int

const (
	partLeftOut partKind = iota
	partXML
	partPicture  // of pixels, kept as it is
	partMetafile // a drawing in records (metafile.go)
	partType     // OpenDocument's mimetype
)

type part struct {
	f    *zip.File
	kind partKind
}

type pkg struct {
	ctx    context.Context
	format format
	parts  map[string]*part
	order  []string
	links  map[string]map[string]link // relationships, by part and id
	total  int64                      // what was unpacked so far
}

// counted reads for p, up to what one document may unpack and while it has
// time.
type counted struct {
	p *pkg
	r io.Reader
}

func (c *counted) Read(b []byte) (int, error) {
	if err := c.p.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.r.Read(b)
	if c.p.total += int64(n); c.p.total > maxTotal {
		return n, errBig
	}
	return n, err
}

// kept is err where it ends the whole document: a limit, or no more time;
// nil where it is one part that cannot be read.
func (p *pkg) kept(err error) error {
	if e := p.ctx.Err(); e != nil {
		return e
	}
	var no *Refused
	if errors.As(err, &no) {
		return no
	}
	return nil
}

// failed is the error of a part that could not be read.
func (p *pkg) failed(err error) error {
	if kept := p.kept(err); kept != nil {
		return kept
	}
	return errDamaged
}

// open unpacks a part.
func (p *pkg) open(f *zip.File) (io.Reader, func() error, error) {
	r, err := f.Open()
	if err != nil {
		return nil, nil, errDamaged
	}
	return &counted{p, r}, r.Close, nil
}

// Clean writes the package in src to w anew: the parts of known kinds, each
// name once, the XML ones without the addresses that lead out of it and
// metafiles without what is no drawing. The error is a *Refused for a
// package that cannot be read for certain, or not within cleanWithin, and
// ctx's where that ended it. Two are cleaned at a time.
func Clean(ctx context.Context, src io.ReaderAt, size int64, w io.Writer) error {
	select {
	case cleaning <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-cleaning }()
	within, cancel := context.WithTimeout(ctx, cleanWithin)
	defer cancel()
	err := clean(within, src, size, w)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if within.Err() != nil && err != nil {
		return errSlow
	}
	return err
}

func clean(ctx context.Context, src io.ReaderAt, size int64, w io.Writer) error {
	z, err := zip.NewReader(src, size)
	if err != nil {
		return errDamaged
	}
	if len(z.File) > maxParts {
		return errBig
	}
	if !apart(z.File) {
		return errDamaged
	}
	p := &pkg{ctx: ctx, parts: map[string]*part{}, links: map[string]map[string]link{}}
	seen := map[string]bool{}
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		if f.Flags&1 != 0 {
			return errLocked
		}
		low := strings.ToLower(f.Name)
		if !partName(f.Name) || seen[low] {
			return errDamaged
		}
		seen[low] = true
		p.parts[f.Name] = &part{f: f}
		p.order = append(p.order, f.Name)
	}
	_, types := p.parts["[Content_Types].xml"]
	_, content := p.parts["content.xml"]
	_, mime := p.parts["mimetype"]
	switch {
	case types && !content && !mime:
		p.format = openXML
	case content && !types:
		p.format = openDocument
	default:
		return errDamaged
	}
	for _, name := range p.order {
		pt := p.parts[name]
		if p.leftOut(name) {
			continue
		}
		head, err := p.head(pt.f)
		if err != nil {
			return p.failed(err)
		}
		pt.kind = p.kindOf(name, head)
		if pt.kind == partMetafile {
			b, err := p.metafile(name)
			if err != nil {
				return err
			}
			if b == nil {
				pt.kind = partLeftOut
			}
		}
		// What a document keeps beside its pages, in any form: one that
		// cannot be read is left out, and the pages are still shown.
		if pt.kind == partXML && strings.HasPrefix(strings.ToLower(name), "customxml/") && !p.readable(name) {
			pt.kind = partLeftOut
		}
	}
	if p.format == openDocument && p.encrypted() {
		return errLocked
	}
	if p.format == openXML {
		if err := p.readLinks(); err != nil {
			return err
		}
	}
	out := zip.NewWriter(w)
	// A package's type is its first part, stored.
	if mime {
		if err := p.write(out, "mimetype"); err != nil {
			return err
		}
	}
	for _, name := range p.order {
		if name == "mimetype" {
			continue
		}
		if err := p.write(out, name); err != nil {
			return err
		}
	}
	return out.Close()
}

// apart says whether no two parts share bytes of the file: one packed run
// listed many times unpacks to as many times its size.
func apart(files []*zip.File) bool {
	type span struct{ from, to int64 }
	var at []span
	for _, f := range files {
		data, err := f.DataOffset()
		if err != nil || f.CompressedSize64 > 1<<40 {
			return false
		}
		// The part's own header is before its data: 30 bytes and its name.
		at = append(at, span{data - 30 - int64(len(f.Name)), data + int64(f.CompressedSize64)})
	}
	slices.SortFunc(at, func(a, b span) int { return cmp.Compare(a.from, b.from) })
	for i := 1; i < len(at); i++ {
		if at[i].from < at[i-1].to {
			return false
		}
	}
	return true
}

// readable says whether a part is XML that can be written anew.
func (p *pkg) readable(name string) bool {
	in, err := p.read(name)
	return err == nil && walkXML(p.ctx, in, nil, rules{start: func(*node) bool { return true }}) == nil
}

// encrypted says whether an OpenDocument package's list of parts has one
// that needs a password.
func (p *pkg) encrypted() bool {
	const name = "META-INF/manifest.xml"
	pt := p.parts[name]
	if pt == nil || pt.kind != partXML {
		return false
	}
	in, err := p.read(name)
	return err == nil && bytes.Contains(in, []byte("encryption-data"))
}

// partName says whether a part's name is one an Office program writes.
func partName(n string) bool {
	if n == "" || !utf8.ValidString(n) || strings.ContainsAny(n, "\\:") || strings.HasPrefix(n, "/") || path.Clean(n) != n || strings.HasPrefix(n, "../") {
		return false
	}
	return !strings.ContainsFunc(n, func(r rune) bool { return r < ' ' || r == 0x7f })
}

// leftOut are parts no page needs: macros, dialogs and toolbars, data
// connections, what is kept of other workbooks, and embedded files, whose
// picture the page shows.
func (p *pkg) leftOut(name string) bool {
	low := strings.ToLower(name)
	var dirs []string
	if p.format == openDocument {
		dirs = []string{"basic/", "dialogs/", "scripts/", "configurations2/", "thumbnails/"}
		if strings.HasPrefix(low, "meta-inf/") && low != "meta-inf/manifest.xml" {
			return true
		}
		if strings.HasSuffix(low, ".rdf") {
			return true
		}
	} else {
		dirs = []string{"embeddings/", "externallinks/", "querytables/", "activex/", "ctrlprops/", "_xmlsignatures/"}
		if path.Base(low) == "connections.xml" || path.Base(low) == "xmlmaps.xml" {
			return true
		}
	}
	for _, d := range dirs {
		if strings.HasPrefix(low, d) || strings.Contains(low, "/"+d) {
			return true
		}
	}
	return false
}

// xmlNames are the suffixes of parts that have to be XML.
var xmlNames = map[string]bool{".xml": true, ".rels": true, ".vml": true, ".svg": true}

func (p *pkg) kindOf(name string, head []byte) partKind {
	low := strings.ToLower(name)
	if name == "mimetype" {
		return partType
	}
	if xmlNames[path.Ext(low)] {
		return partXML
	}
	text := bytes.TrimLeft(bytes.TrimPrefix(head, []byte("\xEF\xBB\xBF")), " \t\r\n")
	switch {
	case bytes.HasPrefix(text, []byte("<")):
		return partXML
	case isPicture(head):
		return partPicture
	case isMetafile(head):
		return partMetafile
	case bytes.HasPrefix(head, []byte("\x1f\x8b")):
		// Windows metafiles are kept packed (.emz, .wmz).
		if z, err := gzip.NewReader(bytes.NewReader(head)); err == nil {
			in := make([]byte, 64)
			n, _ := io.ReadFull(z, in)
			if isMetafile(in[:n]) {
				return partMetafile
			}
		}
	}
	return partLeftOut
}

// isPicture says whether what begins with b is a picture of pixels. Fonts
// are none of the kept kinds: a page is drawn with the fonts of the
// machine.
func isPicture(b []byte) bool {
	for _, s := range []string{"\x89PNG\r\n\x1a\n", "\xff\xd8\xff", "GIF87a", "GIF89a", "II*\x00", "MM\x00*"} {
		if bytes.HasPrefix(b, []byte(s)) {
			return true
		}
	}
	// A bitmap's two letters begin other files too: LibreOffice looks at
	// its reserved bytes or its header's size.
	return len(b) >= 26 && bytes.HasPrefix(b, []byte("BM")) && bytes.Equal(b[6:10], make([]byte, 4)) && (b[14] == 12 || b[14] >= 40) && b[15] == 0 ||
		len(b) >= 12 && bytes.HasPrefix(b, []byte("RIFF")) && string(b[8:12]) == "WEBP" && !otherRe.Match(b)
}

// otherRe finds what LibreOffice takes a file for by words near its
// beginning, which it looks for before it looks for WEBP.
var otherRe = regexp.MustCompile(`(?i)<svg|<\?xml|<!doctype|%PDF|%!PS|SECTION|PCD_|XPM|#define`)

func isMetafile(b []byte) bool {
	return bytes.HasPrefix(b, []byte("\xd7\xcd\xc6\x9a")) || bytes.HasPrefix(b, []byte("\x01\x00\x09\x00\x00\x03")) ||
		len(b) >= 44 && bytes.HasPrefix(b, []byte("\x01\x00\x00\x00")) && string(b[40:44]) == " EMF"
}

// head is the first bytes of a part.
func (p *pkg) head(f *zip.File) ([]byte, error) {
	r, shut, err := p.open(f)
	if err != nil {
		return nil, err
	}
	defer shut()
	b := make([]byte, 4096)
	n, err := io.ReadFull(r, b)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, err
	}
	return b[:n], nil
}

// read is a part whole.
func (p *pkg) read(name string) ([]byte, error) {
	r, shut, err := p.open(p.parts[name].f)
	if err != nil {
		return nil, err
	}
	defer shut()
	b, err := io.ReadAll(io.LimitReader(r, maxXML+1))
	if err != nil {
		return nil, p.failed(err)
	}
	if int64(len(b)) > maxXML {
		return nil, errBig
	}
	return b, nil
}

func (p *pkg) write(out *zip.Writer, name string) error {
	pt := p.parts[name]
	if pt.kind == partLeftOut {
		return nil
	}
	var from io.Reader
	switch pt.kind {
	case partPicture:
		r, shut, err := p.open(pt.f)
		if err != nil {
			return err
		}
		defer shut()
		// What was looked at is what is written.
		head := make([]byte, 4096)
		n, err := io.ReadFull(r, head)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return p.failed(err)
		}
		if p.kindOf(name, head[:n]) != partPicture {
			return errDamaged
		}
		from = io.MultiReader(bytes.NewReader(head[:n]), r)
	case partMetafile:
		b, err := p.metafile(name)
		if err != nil {
			return err
		}
		from = bytes.NewReader(b)
	case partType:
		b, err := p.read(name)
		if err != nil {
			return err
		}
		t := strings.TrimSpace(string(b))
		if !typeRe.MatchString(t) {
			return errDamaged
		}
		// Its size goes before it: LibreOffice does not open a package whose
		// stored part has it after.
		n := uint64(len(t))
		w, err := out.CreateRaw(&zip.FileHeader{Name: name, Method: zip.Store, CRC32: crc32.ChecksumIEEE([]byte(t)), CompressedSize64: n, UncompressedSize64: n})
		if err == nil {
			_, err = io.WriteString(w, t)
		}
		return err
	case partXML:
		b, err := p.read(name)
		if err != nil {
			return err
		}
		if b, err = p.cleanXML(name, b); err != nil {
			return err
		}
		if b == nil {
			return nil
		}
		from = bytes.NewReader(b)
	}
	w, err := out.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
	if err != nil {
		return err
	}
	_, err = io.Copy(w, from)
	if err != nil && (errors.Is(err, zip.ErrChecksum) || errors.Is(err, zip.ErrFormat) || errors.Is(err, io.ErrUnexpectedEOF)) {
		return errDamaged
	}
	return err
}

// inside is the part of the package that ref, written in the part from,
// names, "" for none. Only what is kept counts.
func (p *pkg) inside(from, ref string) string {
	ref, _, _ = strings.Cut(ref, "#")
	if ref == "" || strings.ContainsAny(ref, ":\\?%") {
		return ""
	}
	at := strings.TrimPrefix(ref, "/")
	if at == ref {
		at = path.Join(path.Dir(from), ref)
	}
	if pt := p.parts[path.Clean(at)]; pt != nil && pt.kind != partLeftOut {
		return path.Clean(at)
	}
	return ""
}

// insideDocument says whether ref, written in the OpenDocument part from,
// names a part of the package, or a document embedded in it as a folder of
// parts. It is written from the folder of its own part down, and no other
// way: LibreOffice takes the rest for a file beside the document.
func (p *pkg) insideDocument(from, ref string) bool {
	ref = strings.TrimPrefix(ref, "./")
	if ref == "" || ref == "." || strings.ContainsAny(ref, ":\\?%#") || path.Clean(ref) != ref || strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "..") {
		return false
	}
	at := path.Join(path.Dir(from), ref)
	if pt := p.parts[at]; pt != nil {
		return pt.kind != partLeftOut
	}
	pt := p.parts[path.Join(at, "content.xml")]
	return pt != nil && pt.kind == partXML
}

func sortedIDs(m map[string]link) []string {
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
