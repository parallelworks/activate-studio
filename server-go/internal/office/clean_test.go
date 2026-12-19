package office

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

// away is what no cleaned part holds: the address of another file.
const away = "file:///srv/private/away.png"

const (
	odfNS = `xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0" xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0" xmlns:xlink="http://www.w3.org/1999/xlink"`
	relNS = `http://schemas.openxmlformats.org/officeDocument/2006/relationships`
	docNS = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="` + relNS + `" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:v="urn:schemas-microsoft-com:vml" xmlns:o="urn:schemas-microsoft-com:office:office"`
	png   = "\x89PNG\r\n\x1a\nthe picture"
)

type file struct{ name, data string }

func pack(t *testing.T, files ...file) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, f := range files {
		w, err := z.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Deflate})
		if err == nil {
			_, err = io.WriteString(w, f.data)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func odt(t *testing.T, body string, more ...file) []byte {
	return pack(t, append([]file{
		{"mimetype", "application/vnd.oasis.opendocument.text"},
		{"content.xml", `<office:document-content ` + odfNS + `><office:body><office:text>` + body + `</office:text></office:body></office:document-content>`},
		{"META-INF/manifest.xml", `<manifest:manifest xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0"><manifest:file-entry manifest:full-path="/" manifest:media-type="application/vnd.oasis.opendocument.text"/><manifest:file-entry manifest:full-path="Basic/x.xml" manifest:media-type="text/xml"/><manifest:file-entry manifest:full-path="Pictures/a.png" manifest:media-type="image/png"/></manifest:manifest>`},
	}, more...)...)
}

// docx is a Word document with the relationships rels, each "id kind
// target", or "id kind target External".
func docx(t *testing.T, body, rels string, more ...file) []byte {
	var r strings.Builder
	for _, l := range strings.Split(rels, "\n") {
		if f := strings.Fields(l); len(f) >= 3 {
			r.WriteString(`<Relationship Id="` + f[0] + `" Type="` + relNS + `/` + f[1] + `" Target="` + f[2] + `"`)
			if len(f) > 3 {
				r.WriteString(` TargetMode="External"`)
			}
			r.WriteString(`/>`)
		}
	}
	return pack(t, append([]file{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="png" ContentType="image/png"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/><Override PartName="/word/vbaProject.bin" ContentType="application/vnd.ms-office.vbaProject"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="r1" Type="` + relNS + `/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", `<w:document ` + docNS + `><w:body>` + body + `</w:body></w:document>`},
		{"word/_rels/document.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + r.String() + `</Relationships>`},
	}, more...)...)
}

func field(parts ...string) string {
	b := `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r>`
	for _, p := range parts {
		b += `<w:r>` + p + `</w:r>`
	}
	return b + `<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>shown</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
}

func cleaned(t *testing.T, b []byte) (map[string]string, []byte) {
	t.Helper()
	var out bytes.Buffer
	if err := Clean(t.Context(), bytes.NewReader(b), int64(len(b)), &out); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	parts := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		x, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		parts[f.Name] = string(x)
	}
	return parts, out.Bytes()
}

func svg(body string) string {
	return `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><rect width="3"/>` + body + `</svg>`
}

// No way a document has of naming another file is in the copy, and what
// stands beside it still is.
func TestACopyNamesNoOtherFile(t *testing.T) {
	image := func(href string) string { return `<text:p>stays<draw:image xlink:href="` + href + `"/></text:p>` }
	inSVG := func(body string) []byte {
		return odt(t, image("Pictures/a.svg"), file{"Pictures/a.svg", svg(body)})
	}
	para := `<w:p><w:r><w:t>stays</w:t></w:r></w:p>`
	for name, b := range map[string][]byte{
		"a picture":                  odt(t, image(away)),
		"a picture on the web":       odt(t, image("http://away.example/away.png")),
		"a picture in references":    odt(t, image("&#102;ile:///srv/private/&#97;way.png")),
		"a picture after a space":    odt(t, image(" \n"+away)),
		"a picture by its path":      odt(t, image("/srv/private/away.png")),
		"a picture above":            odt(t, image("../../private/away.png")),
		"a picture beside":           odt(t, image("away.png")),
		"another prefix":             odt(t, `<text:p>stays<draw:image xmlns:q="http://www.w3.org/1999/xlink" q:href="`+away+`"/></text:p>`),
		"a base":                     odt(t, `<text:p xml:base="file:///srv/private/away/">stays<draw:image xlink:href="a.png"/></text:p>`),
		"a section":                  odt(t, `<text:section><text:section-source xlink:href="`+away+`"/><text:p>stays</text:p></text:section>`),
		"a sheet":                    odt(t, `<table:table><table:table-source xlink:href="`+away+`"/><table:p>stays</table:p></table:table>`),
		"another file's sheet":       odt(t, `<table:table table:name="'`+away+`'#$A"/><text:p>stays</text:p>`),
		"a formula":                  odt(t, `<table:table-cell table:formula="of:=['`+away+`'#$A.A1]"/><text:p>stays</text:p>`),
		"a program":                  odt(t, `<table:table-cell table:formula="of:=DDE(&quot;soffice&quot;;&quot;`+away+`&quot;;&quot;A1&quot;)"/><text:p>stays</text:p>`),
		"a frame":                    odt(t, `<draw:frame><draw:floating-frame xlink:href="`+away+`"/></draw:frame><text:p>stays</text:p>`),
		"a style sheet":              odt(t, `<?xml-stylesheet href="`+away+`"?><!-- `+away+` --><text:p>stays</text:p>`),
		"a fill in the styles":       odt(t, `<text:p>stays</text:p>`, file{"styles.xml", `<office:document-styles ` + odfNS + `><draw:fill-image xlink:href="` + away + `"/></office:document-styles>`}),
		"a template in the settings": odt(t, `<text:p>stays</text:p>`, file{"settings.xml", `<office:document-settings ` + odfNS + ` xmlns:config="urn:oasis:names:tc:opendocument:xmlns:config:1.0"><config:config-item config:name="CurrentDatabaseDataSource" config:type="string">` + away + `</config:config-item></office:document-settings>`}),
		"a document within":          odt(t, `<text:p>stays<draw:object xlink:href="./Object 1"/></text:p>`, file{"Object 1/content.xml", `<office:document-content ` + odfNS + `>` + image(away) + `</office:document-content>`}),
		"a package within":           odt(t, `<text:p>stays<draw:object-ole xlink:href="./Obj"/></text:p>`, file{"Obj", string(odt(t, image(away)))}),
		"a macro":                    odt(t, `<text:p>stays</text:p>`, file{"Basic/Standard/script-lb.xml", "<x>" + away + "</x>"}),
		"a page in PostScript":       odt(t, image("Pictures/a.eps"), file{"Pictures/a.eps", "%!PS-Adobe-3.0\n(" + away + ") run"}),
		"a PDF":                      odt(t, image("Pictures/a.pdf"), file{"Pictures/a.pdf", "%PDF-1.4 " + away}),
		"svg image":                  inSVG(`<image xlink:href="` + away + `"/>`),
		"svg use":                    inSVG(`<use xlink:href="` + away + `#a"/>`),
		"svg import":                 inSVG(`<style>@import "` + away + `";</style>`),
		"svg style":                  inSVG(`<style>a{fill:url(` + away + `#a)}</style>`),
		"svg style in pieces":        inSVG(`<style>a{fill:url(<!-- x -->` + away + `#a)}</style>`),
		"svg attribute":              inSVG(`<g fill="url('` + away + `#a')"/>`),
		"svg escapes":                inSVG(`<g style="fill:u\72l(away.png#a)"/>`),
		"svg animation":              inSVG(`<image><set attributeName="href" to="` + away + `"/></image>`),
		"svg in svg":                 inSVG(`<image xlink:href="data:image/svg+xml;base64,YXdheS5wbmc="/>`),
		"svg by another name":        odt(t, image("Pictures/a.png"), file{"Pictures/a.png", svg(`<image xlink:href="` + away + `"/>`)}),
		"word link":                  docx(t, para+`<a:blip r:link="rId1"/>`, "rId1 image "+away+" External"),
		"word link inside":           docx(t, para+`<a:blip r:embed="rId1"/>`, "rId1 image "+away),
		"word link as a hyperlink":   docx(t, para+`<a:blip r:link="rId1"/>`, "rId1 hyperlink "+away+" External"),
		"word vml":                   docx(t, para+`<v:imagedata src="`+away+`" o:href="`+away+`"/>`, ""),
		"word field":                 docx(t, para+field(`<w:instrText>INCLUDEPICTURE "`+away+`" \d</w:instrText>`), ""),
		"word field in pieces":       docx(t, para+field(`<w:instrText>INCLUDE</w:instrText>`, `<w:t>PICTURE "file:///srv/pri</w:t>`, `<w:instrText>vate/away.png"</w:instrText>`), ""),
		"word field in a field":      docx(t, para+field(`<w:instrText>QUOTE </w:instrText>`, field(`<w:instrText>INCLUDETEXT "`+away+`"</w:instrText>`)), ""),
		"word field in one":          docx(t, para+`<w:fldSimple w:instr="INCLUDETEXT &quot;`+away+`&quot;"/>`, ""),
		"word field unended":         docx(t, para+`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>INCLUDEPICTURE "`+away+`"</w:instrText></w:r></w:p>`, ""),
		"word page":                  docx(t, para+`<w:altChunk r:id="rId1"/>`, "rId1 aFChunk a.html", file{"word/a.html", `<html><img src="` + away + `"></html>`}),
		"word data":                  docx(t, para, "rId1 settings settings.xml", file{"word/settings.xml", `<w:settings ` + docNS + `><w:mailMerge><w:connectString w:val="` + away + `"/></w:mailMerge><w:attachedTemplate r:id="rId1"/></w:settings>`}, file{"word/_rels/settings.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="` + relNS + `/attachedTemplate" Target="` + away + `" TargetMode="External"/></Relationships>`}),
		"word within":                docx(t, para+`<o:OLEObject r:id="rId1"/>`, "rId1 package embeddings/a.docx", file{"word/embeddings/a.docx", string(odt(t, image(away)))}),
		"a cell":                     docx(t, para, "", file{"xl/worksheets/sheet1.xml", `<worksheet><c><f>WEBSERVICE("` + away + `")</f><v>1</v></c></worksheet>`}),
		"a cell in pieces":           docx(t, para, "", file{"xl/worksheets/sheet1.xml", `<worksheet><c><f>'file:///srv/<!-- x -->private/away.png'#$A.A1</f></c><c><f>WEB<!-- x -->SERVICE("` + away + `")</f></c></worksheet>`}),
		"many cells":                 docx(t, para, "", file{"xl/worksheets/sheet1.xml", `<worksheet><c><f si="0">'[` + away + `]A'!A1</f></c><c><f si="0"/></c></worksheet>`}),
		"a name":                     docx(t, para, "", file{"xl/workbook.xml", `<workbook><definedNames><definedName name="q">'[` + away + `]A'!A1</definedName></definedNames></workbook>`}),
		"another workbook":           docx(t, para, "", file{"xl/externalLinks/externalLink1.xml", `<externalLink><x>` + away + `</x></externalLink>`}),
	} {
		t.Run(name, func(t *testing.T) {
			parts, _ := cleaned(t, b)
			text := ""
			for part, x := range parts {
				text += x
				if strings.Contains(x, "away") || strings.Contains(x, "YXdheS5wbmc") {
					t.Errorf("%s holds it: %s", part, x)
				}
			}
			if !strings.Contains(text, "stays") {
				t.Errorf("the rest of it is gone: %v", parts)
			}
		})
	}
}

func TestACopyKeepsTheDocument(t *testing.T) {
	b := odt(t, `<text:p>A &lt;b&gt; &amp; "c"<text:a xlink:href="https://site.example/page">a link</text:a><draw:image xlink:href="Pictures/a.png"/><draw:image xlink:href="Pictures/b.svg"/><table:table-cell table:formula="of:=SUM([.A1:.A3];[$'My sheet'.B2])"/></text:p>`,
		file{"Pictures/a.png", png}, file{"Pictures/b.svg", svg(`<g fill="url(#a)"/><use xlink:href="#a"/>`)})
	parts, raw := cleaned(t, b)
	for _, want := range []string{`A &lt;b&gt; &amp; &#34;c&#34;`, `xlink:href="https://site.example/page"`, `xlink:href="Pictures/a.png"`, `xlink:href="Pictures/b.svg"`, `of:=SUM([.A1:.A3];[$&#39;My sheet&#39;.B2])`} {
		if !strings.Contains(parts["content.xml"], want) {
			t.Errorf("no %s in %s", want, parts["content.xml"])
		}
	}
	if parts["Pictures/a.png"] != png || !strings.Contains(parts["Pictures/b.svg"], `fill="url(#a)"`) || !strings.Contains(parts["Pictures/b.svg"], `href="#a"`) {
		t.Errorf("the pictures: %q", parts)
	}
	if m := parts["META-INF/manifest.xml"]; strings.Contains(m, "Basic") || !strings.Contains(m, "Pictures/a.png") {
		t.Errorf("the list of parts: %s", m)
	}
	// A package is known by its first part, stored, with its size before it.
	z, _ := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if f := z.File[0]; f.Name != "mimetype" || f.Method != zip.Store || f.Flags&8 != 0 {
		t.Errorf("the first part: %+v", f.FileHeader)
	}

	parts, _ = cleaned(t, docx(t, `<w:p w:rsidR="00A1"><w:hyperlink r:id="rId2"><w:r><w:t xml:space="preserve"> a link </w:t></w:r></w:hyperlink><a:blip r:embed="rId1"/><o:idmap data="1,2"/></w:p>`+field(`<w:instrText>PAGE </w:instrText>`, `<w:instrText> \* MERGEFORMAT</w:instrText>`)+field(`<w:instrText>HYPERLINK "https://site.example"</w:instrText>`),
		"rId1 image media/a.png\nrId2 hyperlink https://site.example/ External", file{"word/media/a.png", png}, file{"customXml/item1.xml", "\xff\xfe<\x00a\x00/\x00>\x00"},
		file{"xl/worksheets/sheet1.xml", `<worksheet><c><f>IF(N(A1)&gt;0,"see http://x.example/","")</f></c></worksheet>`}))
	d := parts["word/document.xml"]
	for _, want := range []string{`r:id="rId2"`, `r:embed="rId1"`, `xml:space="preserve"> a link <`, `PAGE `, ` \* MERGEFORMAT`, `HYPERLINK &#34;https://site.example&#34;`, `data="1,2"`} {
		if !strings.Contains(d, want) {
			t.Errorf("no %s in %s", want, d)
		}
	}
	if r := parts["word/_rels/document.xml.rels"]; !strings.Contains(r, `Target="media/a.png"`) || !strings.Contains(r, `Target="https://site.example/" TargetMode="External"`) {
		t.Errorf("the relationships: %s", r)
	}
	if s := parts["xl/worksheets/sheet1.xml"]; !strings.Contains(s, "see http://x.example/") {
		t.Errorf("a text in a formula: %s", s)
	}
	if c := parts["[Content_Types].xml"]; strings.Contains(c, "vbaProject") || !strings.Contains(c, "/word/document.xml") {
		t.Errorf("the kinds of parts: %s", c)
	}
	if _, ok := parts["customXml/item1.xml"]; ok {
		t.Error("a part that cannot be read is kept")
	}
}

func TestPlainFormulas(t *testing.T) {
	for s, want := range map[string]bool{
		`SUM(A1:B3)`: true, `IF('Data (HIDE)'!$A$1="","a(b",N(B2))`: true, `'Data (HIDE)'!#REF!`: true, `"file:///x"&A1`: true,
		`Costs[[A]:[B]]`: true, `_xlfn.XLOOKUP(A1,B:B,C:C)`: true, `B6-INT(B6)`: true, "": true,
		`WEBSERVICE("http://a")`: false, `INDIRECT("A"&1)`: false, `[1]Sheet!A1`: false, `'[a.xlsx]S'!A1`: false, `'file:///a.xlsx'#$S.A1`: false,
		`'\\host\a\[b.xlsx]S'!A1`: false, `soffice|'x'!A1`: false, `HYPERLINK("https://a.example","x")`: false, `HYPERLINK(A1)`: false, `"a`: false, `'a`: false,
		`IMPORTXML(A1)`: false, `"x"&WEBSERVICE (A1)`: false, `SUM(A1)+CALL("x")`: false,
	} {
		if got := plainFormula(s, false); got != want {
			t.Errorf("%s: %v", s, got)
		}
	}
	for s, want := range map[string]bool{
		`of:=SUM([.A1:.A3];[$'a b'.B2])`: true, `cell-content-is-between(1,2)`: true, `is-true-formula(MOD([.A1];2)=0)`: true, `of:=[.A1]+#REF!`: true, `value()>=0`: true, `oooc:=SUM([.A1])`: true, `formula-is([.A1]>1)`: true, `$S.$A$1:.$B$2 $'a b'.A1`: true,
		`of:=['file:///a.ods'#$S.A1]`: false, `of:=WEBSERVICE("x")`: false, `of:=DDE("a";"b";"c")`: false, `of:=['a.ods'#$S.A1]`: false,
	} {
		if got := plainFormula(s, true); got != want {
			t.Errorf("%s: %v", s, got)
		}
	}
}

// What cannot be read for certain is refused whole.
func TestRefusedPackages(t *testing.T) {
	content := func(s string) file { return file{"content.xml", s} }
	mime := file{"mimetype", "application/vnd.oasis.opendocument.text"}
	plain := content(`<office:document-content ` + odfNS + `/>`)
	for name, b := range map[string][]byte{
		"a part twice":        pack(t, mime, plain, plain),
		"twice by case":       pack(t, mime, plain, file{"Content.XML", "<a/>"}),
		"a name that climbs":  pack(t, mime, plain, file{"../a.xml", "<a/>"}),
		"a name from the top": pack(t, mime, plain, file{"/a.xml", "<a/>"}),
		"a Windows name":      pack(t, mime, plain, file{`a\b.xml`, "<a/>"}),
		"a document type":     pack(t, mime, content(`<!DOCTYPE a [<!ENTITY u "file:///x">]><a>&u;</a>`)),
		"an entity":           pack(t, mime, content(`<a>&u;</a>`)),
		"another encoding":    pack(t, mime, content(`<?xml version="1.0" encoding="ISO-8859-1"?><a/>`)),
		"UTF-16":              pack(t, mime, content("\xff\xfe<\x00a\x00/\x00>\x00")),
		"not well formed":     pack(t, mime, content(`<a><b></a></b>`)),
		"two roots":           pack(t, mime, content(`<a/><b/>`)),
		"an attribute twice":  pack(t, mime, content(`<a xmlns:p="u" xmlns:q="u" p:b="1" q:b="2"/>`)),
		"an unknown prefix":   pack(t, mime, content(`<q:a/>`)),
		"another type":        pack(t, file{"mimetype", "text/html"}, plain),
		"both formats":        pack(t, mime, plain, file{"[Content_Types].xml", "<Types/>"}),
		"neither format":      pack(t, file{"a.txt", "a"}),
		"not a package":       []byte("PK\x03\x04 and no more"),
		"a password":          odt(t, "", file{"META-INF/x", ""}),
	} {
		if name == "a password" {
			b = pack(t, mime, plain, file{"META-INF/manifest.xml", `<m><encryption-data/></m>`})
		}
		var no *Refused
		err := Clean(t.Context(), bytes.NewReader(b), int64(len(b)), io.Discard)
		if !errors.As(err, &no) {
			t.Errorf("%s: %v", name, err)
		} else if name == "a password" && no != errLocked {
			t.Errorf("%s: %v", name, no)
		}
	}
	defer func(a int, b, c int64) { maxParts, maxXML, maxTotal = a, b, c }(maxParts, maxXML, maxTotal)
	b := odt(t, "<text:p>"+strings.Repeat("a", 4000)+"</text:p>")
	for _, set := range []func(){func() { maxParts = 2 }, func() { maxParts, maxXML = 100, 1000 }, func() { maxXML, maxTotal = 1<<20, 1000 }} {
		set()
		if err := Clean(t.Context(), bytes.NewReader(b), int64(len(b)), io.Discard); err != errBig {
			t.Errorf("a package past the limits: %v", err)
		}
	}
}
