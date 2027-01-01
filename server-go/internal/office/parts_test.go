package office

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"strings"
	"testing"
	"time"
)

var bmp = string(le("BM", uint32(58), uint32(0), uint32(54), uint32(40), int32(1), int32(1), uint16(1), uint16(24), make([]byte, 28)))

func le(v ...any) []byte {
	var b bytes.Buffer
	for _, x := range v {
		switch x := x.(type) {
		case string:
			b.WriteString(x)
		case []byte:
			b.Write(x)
		default:
			binary.Write(&b, binary.LittleEndian, x)
		}
	}
	return b.Bytes()
}

func packed(b []byte) []byte {
	var w bytes.Buffer
	z := gzip.NewWriter(&w)
	z.Write(b)
	z.Close()
	return w.Bytes()
}

func emfRecord(kind uint32, data []byte) []byte {
	data = append(data, make([]byte, -len(data)&3)...)
	return le(kind, uint32(8+len(data)), data)
}

// emf is a metafile of records, with its header's count and size.
func emf(records ...[]byte) []byte {
	body := append(bytes.Join(records, nil), emfRecord(14, le(uint32(0), uint32(16), uint32(20)))...)
	return append(le(uint32(1), uint32(88), make([]byte, 32), " EMF", uint32(0x10000), uint32(88+len(body)), uint32(len(records)+2), uint16(1), uint16(0), make([]byte, 28)), body...)
}

func wmfRecord(kind uint16, data []byte) []byte {
	data = append(data, make([]byte, len(data)%2)...)
	return le(uint32(3+len(data)/2), kind, data)
}

func wmf(records ...[]byte) []byte {
	body := append(bytes.Join(records, nil), wmfRecord(0, nil)...)
	most := 3
	for _, r := range records {
		most = max(most, len(r)/2)
	}
	return append(le(uint32(0x9AC6CDD7), make([]byte, 18), uint16(1), uint16(9), uint16(0x300), uint32(9+len(body)/2), uint16(1), uint32(most), uint16(0)), body...)
}

var (
	line   = emfRecord(54, le(int32(30), int32(40)))                                                          // LINETO
	hidden = emfRecord(70, le(uint32(60), "EMF+", uint32(0x05004008), "<svg><image href='"+away+"'/></svg>")) // GDICOMMENT
	wline  = wmfRecord(0x0213, le(int16(30), int16(40)))
	escape = wmfRecord(0x0626, le(uint16(15), uint16(40), "WMFC", uint32(1), away+" "))
)

// Nothing is handed to LibreOffice that was not read as what it says it
// is: no fonts, nothing packed, and metafiles without the records that
// hold a file of another kind.
func TestPartsThatAreKept(t *testing.T) {
	inWord := func(name, data string) (string, bool) {
		parts, _ := cleaned(t, docx(t, `<a:blip r:embed="rId1"/>`, "rId1 image "+strings.TrimPrefix(name, "word/"), file{name, data}))
		x, ok := parts[name]
		if rel := strings.Contains(parts["word/_rels/document.xml.rels"], "rId1"); rel != ok {
			t.Errorf("%s: the part is there %v, its relationship %v", name, ok, rel)
		}
		return x, ok
	}
	inODF := func(name, data string) (string, bool) {
		parts, _ := cleaned(t, odt(t, `<text:p><draw:image xlink:href="`+name+`"/></text:p>`, file{name, data}))
		x, ok := parts[name]
		if ref := strings.Contains(parts["content.xml"], name); ref != ok {
			t.Errorf("%s: the part is there %v, what names it %v", name, ok, ref)
		}
		return x, ok
	}
	drawing := svg(`<image xlink:href="` + away + `"/>`)
	webp := string(le("RIFF", uint32(30), "WEBPVP8 ", uint32(18), drawing[:18]))
	for name, c := range map[string]struct {
		ext, data string
		want      string // "" for a part left out
	}{
		"a drawing packed as a font": {".odttf", string(packed([]byte(drawing))), ""},
		"a font disguised":           {".odttf", "\x8a\x11\x02 some font", ""},
		"a font":                     {".ttf", "\x00\x01\x00\x00 some font", ""},
		"an OpenType font":           {".otf", "OTTO some font", ""},
		"a web font":                 {".woff", "wOFF some font", ""},
		"a packed drawing":           {".svgz", string(packed([]byte(drawing))), ""},
		"a packed picture":           {".png", string(packed([]byte(png))), ""},
		"a PDF":                      {".png", "%PDF-1.4", ""},
		"PostScript":                 {".png", "%!PS-Adobe-3.0 EPSF-3.0", ""},
		"a picture":                  {".png", png, png},
		"a drawing behind WEBP":      {".webp", webp, ""},
		"a metafile":                 {".emf", string(emf(line)), string(emf(line))},
		"a metafile with a comment":  {".emf", string(emf(line, hidden, line)), string(emf(line, line))},
		"a packed metafile":          {".emz", string(packed(emf(hidden, line))), string(emf(line))},
		"a metafile by another name": {".png", string(emf(hidden)), string(emf())},
		"an old metafile":            {".wmf", string(wmf(wline, escape)), string(wmf(wline))},
		"an old packed metafile":     {".wmz", string(packed(wmf(escape, wline, wline))), string(wmf(wline, wline))},
		"what follows a metafile":    {".emf", string(emf(line)) + drawing, string(emf(line))},
		"what follows a packed one":  {".emz", string(packed(emf(line))) + string(packed([]byte(drawing))), string(emf(line))},
		"a metafile cut short":       {".emf", string(emf(line, line)[:len(emf(line, line))-24]), ""},
		"a record of no length":      {".emf", string(emf(le(uint32(54), uint32(0)), line)), ""},
		"a record past the end":      {".emf", string(emf(le(uint32(54), uint32(4000)), line)), ""},
		"a record of no known kind":  {".emf", string(emf(emfRecord(999, []byte(away)), line)), string(emf(line))},
		"an old record past the end": {".wmf", string(wmf(le(uint32(4000), uint16(0x213)), wline)), ""},
		"a colour profile's file":    {".emf", string(emf(emfRecord(112, []byte(away)), line)), string(emf(line))},
		"a bitmap":                   {".bmp", bmp, bmp},
		"no bitmap":                  {".bmp", "BM" + strings.Repeat("x", 60), ""},
	} {
		for where, in := range map[string]func(string, string) (string, bool){"Word": inWord, "OpenDocument": inODF} {
			at := "word/media/a" + c.ext
			if where == "OpenDocument" {
				at = "Pictures/a" + c.ext
			}
			got, ok := in(at, c.data)
			if ok != (c.want != "") || got != c.want {
				t.Errorf("%s in %s: kept %v\n got %q\nwant %q", name, where, ok, got, c.want)
			}
			if strings.Contains(got, "away") {
				t.Errorf("%s in %s: it names the file", name, where)
			}
		}
	}
	// A picture written as data in a drawing is judged like a part.
	for name, c := range map[string]struct {
		data string
		keep bool
	}{"a picture": {png, true}, "a metafile": {string(emf(hidden)), false}, "a packed metafile": {string(packed(emf(hidden))), false}, "WEBP": {webp, false}, "a drawing": {drawing, false}} {
		b64 := base64.StdEncoding.EncodeToString([]byte(c.data))
		parts, _ := cleaned(t, odt(t, `<text:p/>`, file{"Pictures/a.svg", svg(`<image xlink:href="data:image/png;base64,` + b64 + `"/>`)}))
		if got := strings.Contains(parts["Pictures/a.svg"], b64); got != c.keep {
			t.Errorf("%s as data in a drawing: kept %v", name, got)
		}
	}
}

// Embedded fonts go with all that names them.
func TestEmbeddedFontsAreLeftOut(t *testing.T) {
	parts, _ := cleaned(t, docx(t, `<w:p/>`, "rId1 fontTable fontTable.xml",
		file{"word/fontTable.xml", `<w:fonts ` + docNS + `><w:font w:name="Kept"><w:embedRegular r:id="rId1" w:fontKey="{0}"/><w:embedBold r:id="rId2"/></w:font></w:fonts>`},
		file{"word/_rels/fontTable.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="` + relNS + `/font" Target="fonts/font1.odttf"/><Relationship Id="rId2" Type="` + relNS + `/font" Target="fonts/font2.png"/></Relationships>`},
		file{"word/fonts/font1.odttf", "\x01\x02 a font"}, file{"word/fonts/font2.png", png},
		file{"ppt/presentation.xml", `<p:presentation xmlns:p="urn:p" xmlns:r="` + relNS + `"><p:embeddedFontLst><p:embeddedFont><p:regular r:id="rId9"/></p:embeddedFont></p:embeddedFontLst><p:sldSz cx="1"/></p:presentation>`}))
	if x := parts["word/fontTable.xml"]; strings.Contains(x, "embed") || !strings.Contains(x, "Kept") {
		t.Errorf("the table of fonts: %s", x)
	}
	if x := parts["word/_rels/fontTable.xml.rels"]; strings.Contains(x, "font1") || strings.Contains(x, "font2") {
		t.Errorf("its relationships: %s", x)
	}
	if x := parts["ppt/presentation.xml"]; strings.Contains(x, "embeddedFont") || !strings.Contains(x, "sldSz") {
		t.Errorf("the presentation: %s", x)
	}
	parts, _ = cleaned(t, odt(t, `<text:p/>`, file{"Fonts/a.ttf", "\x00\x01\x00\x00 a font"},
		file{"styles.xml", `<office:document-styles ` + odfNS + ` xmlns:svg="urn:svg"><style:font-face style:name="Kept"><svg:font-face-src><svg:font-face-uri xlink:href="Fonts/a.ttf"/></svg:font-face-src></style:font-face></office:document-styles>`}))
	if x := parts["styles.xml"]; strings.Contains(x, "Fonts/") || !strings.Contains(x, "Kept") {
		t.Errorf("the styles: %s", x)
	}
}

// A small file that unpacks to much, or takes long to judge, is refused
// soon, and one that is given up ends at once.
func TestCleaningIsBounded(t *testing.T) {
	refused := func(name string, b []byte, within time.Duration) {
		t.Helper()
		start := time.Now()
		var no *Refused
		if err := Clean(t.Context(), bytes.NewReader(b), int64(len(b)), io.Discard); !errors.As(err, &no) {
			t.Errorf("%s: %v", name, err)
		}
		if d := time.Since(start); d > within {
			t.Errorf("%s: after %v", name, d)
		}
	}
	// Found by the second review: a style in many pieces, parts that share
	// their packed bytes, an element with very many attributes, very many
	// elements.
	for _, n := range []int{32 << 10, 128 << 10} {
		b := odt(t, "<text:p/>", file{"Pictures/a.svg", svg("<style>" + strings.Repeat("a<!---->", n) + "</style>")})
		start := time.Now()
		if err := Clean(t.Context(), bytes.NewReader(b), int64(len(b)), io.Discard); err != nil {
			t.Errorf("a style in pieces: %v", err)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("a style in %d pieces: %v", n, d)
		}
	}
	refused("shared parts", sharedParts(50), 2*time.Second)
	var attrs strings.Builder
	for i := range 200_000 {
		attrs.WriteString(" a")
		attrs.WriteString(strings.Repeat("b", i%50))
		attrs.WriteString(`=""`)
	}
	refused("many attributes", odt(t, "<text:p/>", file{"Pictures/a.svg", "<svg" + attrs.String() + "/>"}), time.Second)
	attrs.Reset()
	for i := range 1001 {
		attrs.WriteString(" a" + string(rune('a'+i%26)) + strings.Repeat("b", i/26) + `="="`)
	}
	refused("1,001 attributes", odt(t, "<text:p"+attrs.String()+"/>"), time.Second)
	// Where a comment ends is as the reader has it.
	refused("attributes behind a comment", odt(t, `<!--><a b='--><text:p`+attrs.String()+`/>`), time.Second)
	refused("attributes behind an instruction", odt(t, `<?a b='?><text:p`+attrs.String()+`/>`), time.Second)
	if err := Clean(t.Context(), bytes.NewReader(odt(t, `<!-- <a`+strings.Repeat(" =", 5000)+` --><text:p text:a="`+strings.Repeat("=", 5000)+`"><![CDATA[<a `+strings.Repeat("=", 5000)+`]]>`+strings.Repeat("= ", 5000)+`</text:p>`)), 0, io.Discard); err == nil {
		t.Error("a file of no size")
	}
	b := odt(t, `<!-- <a`+strings.Repeat(" =", 5000)+` --><text:p text:a="`+strings.Repeat("=", 5000)+`"><![CDATA[<a `+strings.Repeat("=", 5000)+`]]>`+strings.Repeat("= ", 5000)+`</text:p>`)
	if err := Clean(t.Context(), bytes.NewReader(b), int64(len(b)), io.Discard); err != nil {
		t.Errorf("many = that are no attributes: %v", err)
	}

	defer func(d time.Duration, n int64) { cleanWithin, maxTotal = d, n }(cleanWithin, maxTotal)
	many := odt(t, "<text:p/>", file{"Pictures/a.svg", "<svg>" + strings.Repeat("<a/>", 6_000_000) + "</svg>"})
	cleanWithin = 200 * time.Millisecond
	start := time.Now()
	if err := Clean(t.Context(), bytes.NewReader(many), int64(len(many)), io.Discard); err != errSlow {
		t.Errorf("past its time: %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("past its time, ended after %v", d)
	}
	cleanWithin = time.Minute
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start = time.Now()
	if err := Clean(ctx, bytes.NewReader(many), int64(len(many)), io.Discard); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("given up: %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("given up, ended after %v", d)
	}

	// Each time a part is read counts: here a relationships part is read
	// to see what is kept, and another is beside it.
	rel := `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + strings.Repeat(" ", 40_000) + `</Relationships>`
	maxTotal = 100_000
	refused("parts read that are more than the limit", docx(t, "<w:p/>", "", file{"a/_rels/a.rels", rel}, file{"a/_rels/b.rels", rel}, file{"a/_rels/c.rels", rel}), time.Second)
}

// At most two documents are cleaned at a time, and a third that is given
// up meanwhile does not wait.
func TestTwoAreCleanedAtATime(t *testing.T) {
	b := odt(t, "<text:p/>")
	for range cap(cleaning) {
		cleaning <- struct{}{}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := Clean(ctx, bytes.NewReader(b), int64(len(b)), io.Discard); !errors.Is(err, context.DeadlineExceeded) || cap(cleaning) != 2 {
		t.Errorf("%v, %d at a time", err, cap(cleaning))
	}
	for range cap(cleaning) {
		<-cleaning
	}
	if err := Clean(t.Context(), bytes.NewReader(b), int64(len(b)), io.Discard); err != nil {
		t.Error(err)
	}
}

// sharedParts is a package whose n relationship parts are one packed run of
// bytes.
func sharedParts(n int) []byte {
	raw := []byte("<Relationships>" + strings.Repeat(" ", 20<<20) + "</Relationships>")
	var z bytes.Buffer
	w, _ := zlib.NewWriterLevel(&z, 9)
	w.Write(raw)
	w.Close()
	data := z.Bytes()[2 : z.Len()-4]
	var front bytes.Buffer
	zw := zip.NewWriter(&front)
	for name, s := range map[string]string{"[Content_Types].xml": "<Types/>", "word/document.xml": "<document/>"} {
		f, _ := zw.Create(name)
		io.WriteString(f, s)
	}
	zw.Close()
	b := front.Bytes()
	end := bytes.LastIndex(b, []byte("PK\x05\x06"))
	at := binary.LittleEndian.Uint32(b[end+16:])
	list, body := bytes.Clone(b[at:end]), bytes.Clone(b[:at])
	off := uint32(len(body))
	sum := crc32.ChecksumIEEE(raw)
	name := "a/_rels/00.rels"
	body = append(body, le(uint32(0x04034b50), uint16(20), uint16(0), uint16(8), uint32(0), sum, uint32(len(data)), uint32(len(raw)), uint16(len(name)), uint16(0), name, data)...)
	for i := range n {
		name := "a/_rels/" + string(rune('0'+i/10)) + string(rune('0'+i%10)) + ".rels"
		list = append(list, le(uint32(0x02014b50), uint16(20), uint16(20), uint16(0), uint16(8), uint32(0), sum, uint32(len(data)), uint32(len(raw)), uint16(len(name)), make([]byte, 8), uint32(0), off, name)...)
	}
	return append(append(body, list...), le(uint32(0x06054b50), uint32(0), uint16(n+2), uint16(n+2), uint32(len(list)), uint32(len(body)), uint16(0))...)
}

// Formulas and fields that read as plain only when their quotes or their
// pieces are taken wrongly (the second review).
func TestFormulasAndFieldsAreReadInOrder(t *testing.T) {
	for _, f := range []string{`'a"b'!A1&INDIRECT(A5)&'c"d'!A1`, `'a"b'!A1&_xlfn.WEBSERVICE(A5)&'c"d'!A1`, `'a"b'!A1`, `"a'b"&INDIRECT(A5)&"c'd"`, `"a""b"&INDIRECT(A5)`, `'a''b'!A1&INDIRECT(A5)&'c'!A1`} {
		if plainFormula(f, false) {
			t.Errorf("%s is plain", f)
		}
	}
	for _, f := range []string{`of:=[$'a"b'.A1]&INDIRECT([.A5])&[$'c"d'.A1]`} {
		if plainFormula(f, true) {
			t.Errorf("%s is plain", f)
		}
	}
	for _, f := range []string{`"it's"&'a b'!A1&"it's"`, `'it''s'!A1&"say ""hi"""`, `IF(A1="'",1,2)`} {
		if !plainFormula(f, false) {
			t.Errorf("%s is not plain", f)
		}
	}
	pic := `<w:instrText> INCLUDEPICTURE "` + away + `" \d </w:instrText>`
	for name, hide := range map[string]string{
		"an element that is skipped": `<z:z xmlns:z="urn:z">HYPERLINK </z:z>`,
		"another kind of element":    `<z:instrText xmlns:z="urn:z">HYPERLINK </z:instrText>`,
		"a choice not taken":         `<mc:AlternateContent xmlns:mc="urn:mc"><mc:Choice Requires="zz"><w:instrText>HYPERLINK </w:instrText></mc:Choice></mc:AlternateContent>`,
		"a choice with a quote":      `<mc:AlternateContent xmlns:mc="urn:mc"><mc:Choice Requires="zz"><w:instrText>HYPERLINK "</w:instrText></mc:Choice></mc:AlternateContent>`,
		"plain text":                 `<w:t>HYPERLINK </w:t>`,
	} {
		parts, _ := cleaned(t, docx(t, field(hide, pic), ""))
		if x := parts["word/document.xml"]; strings.Contains(x, "away") || strings.Contains(x, "INCLUDEPICTURE") || !strings.Contains(x, "shown") {
			t.Errorf("behind %s: %s", name, x)
		}
	}
	// What is hidden from one reader of a field and not from another: it is
	// written in one piece, as it was judged.
	hide := func(s string) string {
		return `<mc:AlternateContent xmlns:mc="urn:mc"><mc:Choice Requires="zz"><w:instrText>` + s + `</w:instrText></mc:Choice></mc:AlternateContent>`
	}
	parts, _ := cleaned(t, docx(t, field(hide("HYPERLINK "), `<w:instrText>INCL</w:instrText>`, hide("x"), `<w:instrText>UDEPICTURE "https://away.example/x"</w:instrText>`), ""))
	if x := parts["word/document.xml"]; strings.Contains(x, ">INCL<") || strings.Contains(x, ">UDEP") {
		t.Errorf("a field in hidden pieces: %s", x)
	}
	parts, _ = cleaned(t, docx(t, field(`<w:instrText>HYPER</w:instrText>`, `<w:instrText>LINK "https://site.example/"</w:instrText>`), ""))
	if x := parts["word/document.xml"]; !strings.Contains(x, `> HYPERLINK &#34;https://site.example/&#34; <`) {
		t.Errorf("a field in pieces: %s", x)
	}
	// A formula with something in it that is none.
	for _, f := range []string{`<f>INDIRECT(A5)<f>1</f></f>`, `<f>INDI<x/>RECT(A5)</f>`, `<f>A1&amp;"<x>"</x>&amp;INDIRECT(A5)&amp;"a"</f>`} {
		parts, _ := cleaned(t, xlsx(t, `<row r="1"><c r="A1">`+f+`<v>7</v></c></row>`))
		if x := parts["xl/worksheets/sheet1.xml"]; strings.Contains(x, "RECT") || !strings.Contains(x, "<v>7</v>") {
			t.Errorf("%s: %s", f, x)
		}
	}
	parts, _ = cleaned(t, xlsx(t, `<x14:formula1 xmlns:x14="urn:x14" xmlns:xm="urn:xm"><xm:f>Sheet1!$A$1:$A$3</xm:f></x14:formula1>`))
	if x := parts["xl/worksheets/sheet1.xml"]; !strings.Contains(x, "Sheet1!$A$1:$A$3") {
		t.Errorf("a list's cells: %s", x)
	}
	for s, want := range map[string]bool{
		`HYPERLINK "https://site.example/a" \h`: true, `HYPERLINK \l "_Toc12"`: true, `DOCPROPERTY Title \* MERGEFORMAT`: true, `TOC \o "1-3" \h \z \u`: true, `REF _Ref1 \h`: true,
		`HYPERLINK "` + away + `"`: false, `HYPERLINK "/srv/private/a"`: false, `HYPERLINK "https://a" INCLUDETEXT "b"`: false, `HYPERLINK "INCLUDETEXT" "b"`: false, `PAGE LINK Excel.Sheet "a"`: false, `REF DDEAUTO a b`: false,
	} {
		if got := plainField(s); got != want {
			t.Errorf("%s: %v", s, got)
		}
	}
}

func xlsx(t *testing.T, rows string) []byte {
	return docx(t, "<w:p/>", "", file{"xl/worksheets/sheet1.xml", `<worksheet>` + rows + `</worksheet>`})
}

// A see-through picture in a metafile is laid on white: LibreOffice draws
// the record without its transparency, black where there is nothing.
func TestSeeThroughPicturesAreLaidOnWhite(t *testing.T) {
	blend := func(constant, format byte, pixels []byte) []byte {
		return emfRecord(114, le(make([]byte, 32), []byte{0, 0, constant, format}, make([]byte, 40), uint32(108), uint32(40), uint32(148), uint32(len(pixels)), int32(2), int32(1),
			uint32(40), int32(2), int32(1), uint16(1), uint16(32), make([]byte, 24), pixels))
	}
	in := []byte{0, 0, 0, 0, 10, 20, 30, 128}
	for _, c := range []struct {
		constant, format byte
		want             []byte
	}{{255, 1, []byte{255, 255, 255, 255, 137, 147, 157, 255}}, {255, 0, in}, {0, 1, []byte{255, 255, 255, 255, 255, 255, 255, 255}}} {
		got := metafile(emf(blend(c.constant, c.format, in)))
		if want := emf(blend(c.constant, c.format, c.want)); !bytes.Equal(got, want) {
			t.Errorf("%d %d:\n got %v\nwant %v", c.constant, c.format, got, want)
		}
	}
	// One whose pixels are not where it says.
	bad := blend(255, 1, in)
	order.PutUint32(bad[96:], 4000)
	if got := metafile(emf(bad, line)); !bytes.Equal(got, emf(line)) {
		t.Errorf("pixels past the end: %v", got)
	}
}
