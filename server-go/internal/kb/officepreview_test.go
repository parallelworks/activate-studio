package kb_test

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const onePixelPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

func officePackage(t *testing.T, file string, members map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, body := range members {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(body, "png:") {
			b, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(body, "png:"))
			w.Write(b)
		} else {
			w.Write([]byte(body))
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func officeLibrary(t *testing.T) (string, func(string) (int, map[string]any, []byte, string)) {
	t.Helper()
	dir := t.TempDir()
	// No LibreOffice here, whatever the host has.
	t.Setenv("SOFFICE_BIN", filepath.Join(dir, "no-soffice"))
	root, get, _ := viewing(t)

	const p = `xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	rel := func(id, target string) string {
		return `<Relationship Id="` + id + `" Type="t" Target="` + target + `"/>`
	}
	rels := func(r ...string) string {
		return `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + strings.Join(r, "") + `</Relationships>`
	}
	sp := func(body, ph string) string {
		return `<p:sp><p:nvSpPr><p:cNvPr id="1" name="s"/><p:cNvSpPr/><p:nvPr>` + ph + `</p:nvPr></p:nvSpPr><p:txBody>` + body + `</p:txBody></p:sp>`
	}
	para := func(text, lvl string) string {
		pr := ""
		if lvl != "" {
			pr = `<a:pPr lvl="` + lvl + `"/>`
		}
		return `<a:p>` + pr + `<a:r><a:t>` + text + `</a:t></a:r></a:p>`
	}
	officePackage(t, filepath.Join(root, "deck.pptx"), map[string]string{
		"ppt/presentation.xml":            `<p:presentation ` + p + `><p:sldIdLst><p:sldId id="257" r:id="rId3"/><p:sldId id="256" r:id="rId2"/></p:sldIdLst></p:presentation>`,
		"ppt/_rels/presentation.xml.rels": rels(rel("rId2", "slides/slide1.xml"), rel("rId3", "slides/slide2.xml")),
		// Listed second in the deck's order, though its file is slide1.
		"ppt/slides/slide1.xml": `<p:sld ` + p + `><p:cSld><p:spTree>` + sp(para("Second slide", ""), `<p:ph type="title"/>`) + sp(para("Tom &amp; Jerry", ""), "") + `</p:spTree></p:cSld></p:sld>`,
		"ppt/slides/slide2.xml": `<p:sld ` + p + `><p:cSld><p:spTree>` + sp(para("Opening", ""), `<p:ph type="ctrTitle"/>`) + sp(para("Point one", "")+para("Detail", "1"), "") +
			`<p:grpSp>` + sp(para("In a group", ""), "") + `</p:grpSp>` +
			`<p:graphicFrame><a:graphic><a:graphicData><a:tbl><a:tr><a:tc><a:txBody>` + para("h1", "") + `</a:txBody></a:tc><a:tc><a:txBody>` + para("h2", "") + `</a:txBody></a:tc></a:tr></a:tbl></a:graphicData></a:graphic></p:graphicFrame>` +
			`<p:pic><p:blipFill><a:blip r:embed="rId9"/></p:blipFill></p:pic><p:pic><p:blipFill><a:blip r:embed="rId8"/></p:blipFill></p:pic></p:spTree></p:cSld></p:sld>`,
		"ppt/slides/_rels/slide2.xml.rels": rels(rel("rId9", "../media/image1.png"), rel("rId8", "../media/image2.emf")),
		"ppt/media/image1.png":             "png:" + onePixelPNG,
		"ppt/media/image2.emf":             "not shown",
	})
	officePackage(t, filepath.Join(root, "report.docx"), map[string]string{
		"word/document.xml": `<w:document xmlns:w="w" xmlns:a="a" xmlns:r="r"><w:body>
      <w:p><w:pPr><w:pStyle w:val="Title"/></w:pPr><w:r><w:t>Annual report</w:t></w:r></w:p>
      <w:p><w:pPr><w:pStyle w:val="Heading2"/></w:pPr><w:r><w:t>Results</w:t></w:r></w:p>
      <w:p><w:r><w:t xml:space="preserve">Revenue </w:t></w:r><w:r><w:t>grew.</w:t></w:r></w:p>
      <w:p><w:pPr><w:numPr><w:ilvl w:val="1"/></w:numPr></w:pPr><w:r><w:t>A bullet</w:t></w:r></w:p>
      <w:tbl><w:tr><w:tc><w:p><w:r><w:t>a</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>b</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
      <w:p><w:r><w:drawing><a:blip r:embed="rIdImg"/></w:drawing></w:r></w:p>
    </w:body></w:document>`,
		"word/_rels/document.xml.rels": rels(rel("rIdImg", "media/chart.png")),
		"word/media/chart.png":         "png:" + onePixelPNG,
	})
	officePackage(t, filepath.Join(root, "book.xlsx"), map[string]string{
		"xl/workbook.xml":            `<workbook xmlns:r="r"><sheets><sheet name="Budget" r:id="rId1"/><sheet name="Notes" r:id="rId2"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": rels(rel("rId1", "worksheets/sheet1.xml"), rel("rId2", "worksheets/sheet2.xml")),
		"xl/sharedStrings.xml":       `<sst><si><t>Item</t></si><si><r><t>Co</t></r><r><t>st</t></r></si><si><t>Paper</t></si></sst>`,
		"xl/worksheets/sheet1.xml":   `<worksheet><sheetData><row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row><row r="2"><c r="A2" t="s"><v>2</v></c><c r="C2"><v>12.5</v></c><c r="D2" t="b"><v>1</v></c></row></sheetData></worksheet>`,
		"xl/worksheets/sheet2.xml":   `<worksheet><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>Free text</t></is></c></row></sheetData></worksheet>`,
	})
	officePackage(t, filepath.Join(root, "talk.odp"), map[string]string{
		"content.xml":    `<office:document-content xmlns:office="o" xmlns:draw="d" xmlns:text="t" xmlns:presentation="p" xmlns:xlink="x"><office:body><office:presentation><draw:page draw:name="p1"><draw:frame presentation:class="title"><draw:text-box><text:p>ODP title</text:p></draw:text-box></draw:frame><draw:frame><draw:text-box><text:p>Body<text:s text:c="2"/>text</text:p></draw:text-box></draw:frame><draw:frame><draw:image xlink:href="Pictures/p.png"/></draw:frame></draw:page></office:presentation></office:body></office:document-content>`,
		"Pictures/p.png": "png:" + onePixelPNG,
	})
	officePackage(t, filepath.Join(root, "paper.odt"), map[string]string{
		"content.xml": `<office:document-content xmlns:office="o" xmlns:text="t" xmlns:table="tb"><office:body><office:text><text:h text:outline-level="1">Intro</text:h><text:p>First<text:tab/>para</text:p><text:list><text:list-item><text:p>Item one</text:p></text:list-item></text:list><table:table><table:table-row><table:table-cell><text:p>c1</text:p></table:table-cell><table:table-cell table:number-columns-repeated="2"><text:p>r</text:p></table:table-cell></table:table-row></table:table></office:text></office:body></office:document-content>`,
	})
	os.WriteFile(filepath.Join(root, "old.ppt"), []byte("binary 97-2003 file"), 0o644)
	os.WriteFile(filepath.Join(root, "broken.pptx"), []byte("not a zip at all"), 0o644)

	return root, func(u string) (int, map[string]any, []byte, string) {
		w := get(u)
		var body map[string]any
		json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body, w.Body.Bytes(), w.Header().Get("Content-Type")
	}
}

func sameJSON(t *testing.T, what string, got any, want string) {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, w) {
		g, _ := json.Marshal(got)
		t.Errorf("%s:\n got %s\nwant %s", what, g, want)
	}
}

func TestOfficePreviewOutlines(t *testing.T) {
	_, get := officeLibrary(t)

	code, deck, raw, _ := get("/api/kb/office-preview?path=deck.pptx")
	if code != 200 || deck["kind"] != "slides" {
		t.Fatalf("deck: %d %s", code, raw)
	}
	slides := deck["slides"].([]any)
	one, two := slides[0].(map[string]any), slides[1].(map[string]any)
	if one["title"] != "Opening" || two["title"] != "Second slide" {
		t.Errorf("slides out of the deck's order: %q, %q", one["title"], two["title"])
	}
	sameJSON(t, "the opening slide", one["blocks"], `[
		{"t":"p","text":"Point one","level":0},
		{"t":"p","text":"Detail","level":1},
		{"t":"p","text":"In a group","level":0},
		{"t":"table","rows":[["h1","h2"]]},
		{"t":"img","media":"ppt/media/image1.png"}]`)
	sameJSON(t, "the second slide", two["blocks"], `[{"t":"p","text":"Tom & Jerry","level":0}]`)

	code, doc, raw, _ := get("/api/kb/office-preview?path=report.docx")
	if code != 200 {
		t.Fatalf("docx: %d %s", code, raw)
	}
	sameJSON(t, "the Word document", doc["blocks"], `[
		{"t":"h","level":1,"text":"Annual report"},
		{"t":"h","level":2,"text":"Results"},
		{"t":"p","text":"Revenue grew."},
		{"t":"p","text":"A bullet","list":true,"level":1},
		{"t":"table","rows":[["a","b"]]},
		{"t":"img","media":"word/media/chart.png"}]`)

	code, book, raw, _ := get("/api/kb/office-preview?path=book.xlsx")
	if code != 200 {
		t.Fatalf("xlsx: %d %s", code, raw)
	}
	sameJSON(t, "the workbook", book["sheets"], `[
		{"name":"Budget","rows":[["Item","Cost"],["Paper","","12.5","TRUE"]],"truncated":false},
		{"name":"Notes","rows":[["Free text"]],"truncated":false}]`)

	code, odp, raw, _ := get("/api/kb/office-preview?path=talk.odp")
	if code != 200 {
		t.Fatalf("odp: %d %s", code, raw)
	}
	sameJSON(t, "the OpenDocument slides", odp["slides"], `[{"n":1,"title":"ODP title","blocks":[{"t":"p","text":"Body  text"},{"t":"img","media":"Pictures/p.png"}]}]`)
	_, odt, _, _ := get("/api/kb/office-preview?path=paper.odt")
	sameJSON(t, "the OpenDocument text", odt["blocks"], `[
		{"t":"h","level":1,"text":"Intro"},
		{"t":"p","text":"First\tpara"},
		{"t":"p","text":"Item one","list":true},
		{"t":"table","rows":[["c1","r","r"]]}]`)
}

func TestOfficeMediaServesOnlyPictures(t *testing.T) {
	_, get := officeLibrary(t)
	code, _, body, typ := get("/api/kb/office-media?path=deck.pptx&name=ppt/media/image1.png")
	if code != 200 || typ != "image/png" || !bytes.HasPrefix(body, []byte{0x89, 'P', 'N', 'G'}) {
		t.Errorf("the picture: %d %s %.8q", code, typ, body)
	}
	for _, name := range []string{"ppt/slides/slide1.xml", "ppt/media/image2.emf", "../../etc/passwd", "ppt/media/missing.png"} {
		if code, _, _, _ := get("/api/kb/office-media?path=deck.pptx&name=" + url.QueryEscape(name)); code != 400 && code != 404 {
			t.Errorf("%s: %d", name, code)
		}
	}
}

func TestOfficePreviewRefusals(t *testing.T) {
	_, get := officeLibrary(t)
	if code, _, raw, _ := get("/api/kb/office-preview?path=old.ppt"); code != 415 {
		t.Errorf("a 97-2003 file: %d %s", code, raw)
	}
	if code, body, raw, _ := get("/api/kb/office-preview?path=broken.pptx"); code != 422 || !strings.Contains(fmt.Sprint(body["error"]), "not a readable Office package") {
		t.Errorf("a file that is not a package: %d %s", code, raw)
	}
	// Without LibreOffice the page images are refused with the reason, which
	// sends the viewer to the outline.
	if code, body, raw, _ := get("/api/kb/pdf-info?path=deck.pptx"); code != 415 || !strings.Contains(fmt.Sprint(body["error"]), "LibreOffice") {
		t.Errorf("page images without LibreOffice: %d %s", code, raw)
	}
}
