package office

import (
	"encoding/xml"
	"strings"
	"testing"
)

// otherFile are formulas that read something other than their own file, or
// that may: by what each is, the formula as Excel and as OpenDocument
// writes it, and the word of it that no copy may hold.
var otherFile = []struct{ what, excel, odf, word string }{
	{"a file by its address", `'file:///srv/kipper.xlsx'#$S.A1`, `['file:///srv/kipper.ods'#$S.A1]`, "kipper"},
	{"a file beside", `'kipper.xlsx'#$S.A1`, `['kipper.ods'#$S.A1]`, "kipper"},
	{"a file beside, no quotes", `kipper.xlsx#$S.A1`, `[kipper.ods#$S.A1]`, "kipper"},
	{"a workbook by its number", `[1]kipper!A1`, `[1]kipper!A1`, "kipper"},
	{"a workbook by its number, after a name", `x[1]kipper!A1`, `x[1]kipper!A1`, "kipper"},
	{"a workbook by its number, in quotes", `'[1]a kipper'!A1`, `'[1]a kipper'!A1`, "kipper"},
	{"a workbook's name by its number", `[1]!kipper`, `[1]!kipper`, "kipper"},
	{"a workbook by its path", `'/srv/[a.xlsx]kipper'!A1`, `'/srv/[a.xlsx]kipper'!A1`, "kipper"},
	{"a workbook on a share", `'\\host\a\[a.xlsx]kipper'!A1`, `'\\host\a\[a.xlsx]kipper'!A1`, "kipper"},
	{"a workbook in Excel's grammar", `SUM([1]kipper!A1:A3)`, `msoxl:=SUM([1]kipper!A1:A3)`, "kipper"},
	{"a program", `soffice|'/srv/kipper'!A1`, `soffice|'/srv/kipper'!A1`, "kipper"},
	{"a program in quotes", `'soffice|kipper'!A1`, `'soffice|kipper'!A1`, "kipper"},
	{"WEBSERVICE", `WEBSERVICE("a")`, `WEBSERVICE("a")`, "WEBSERVICE"},
	{"WEBSERVICE with its prefix", `_xlfn.WEBSERVICE("a")`, `COM.MICROSOFT.WEBSERVICE("a")`, "WEBSERVICE"},
	{"WEBSERVICE in small letters", `1+WebService ("a")`, `1+WebService ("a")`, "WebService"},
	{"WEBSERVICE after a hard space", "WEBSERVICE\u00a0(\"a\")", "WEBSERVICE\u00a0(\"a\")", "WEBSERVICE"},
	{"WEBSERVICE within", `IF(A1>0,SUM(1,WEBSERVICE("a")),0)`, `IF([.A1]>0;SUM(1;WEBSERVICE("a"));0)`, "WEBSERVICE"},
	{"FILTERXML", `FILTERXML(A1,"//a")`, `FILTERXML([.A1];"//a")`, "FILTERXML"},
	{"DDE", `DDE("soffice","a","A1")`, `DDE("soffice";"a";"A1")`, "DDE"},
	{"INDIRECT", `INDIRECT("A"&1)`, `INDIRECT("A"&1)`, "INDIRECT"},
	{"INDIRECT in a range", `SUM(A1:INDIRECT("A3"))`, `SUM([.A1]:INDIRECT("A3"))`, "INDIRECT"},
	{"HYPERLINK", `HYPERLINK("https://site.example","a")`, `HYPERLINK("https://site.example";"a")`, "HYPERLINK"},
	{"IMAGE", `IMAGE("https://site.example/a.png")`, `IMAGE("https://site.example/a.png")`, "IMAGE"},
	{"RTD", `RTD("a",,"b")`, `RTD("a";;"b")`, "RTD"},
	{"CALL", `CALL("a","b","c")`, `CALL("a";"b";"c")`, "CALL"},
	{"REGISTER", `REGISTER("a","b","c")`, `REGISTER("a";"b";"c")`, "REGISTER"},
	{"REGISTER.ID", `REGISTER.ID("a","b")`, `REGISTER.ID("a";"b")`, "REGISTER"},
	{"an unknown name", `KIPPER(1)`, `KIPPER(1)`, "KIPPER"},
	{"an unknown name with dots", `com.example.KIPPER(1)`, `com.example.KIPPER(1)`, "KIPPER"},
	{"an unknown name in other letters", "ＳＵＭ(1)", "ＳＵＭ(1)", "ＳＵＭ"},
	{"an unknown name with a mark", "KIPPER\u0301(1)", "KIPPER\u0301(1)", "KIPPER"},
	{"a text not ended", `"a"&"KIPPER(1)`, `"a"&"KIPPER(1)`, "KIPPER"},
	{"a name not ended", `'KIPPER!A1`, `'KIPPER!A1`, "KIPPER"},
}

func escaped(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// The places of a workbook a formula or a reference is in, where @@
// stands for it.
var excelPlaces = map[string]file{
	"a cell":                      {"xl/worksheets/sheet1.xml", `<worksheet><c><f>@@</f><v>1</v></c></worksheet>`},
	"a cell without a value":      {"xl/worksheets/sheet1.xml", `<worksheet><c><f>@@</f></c></worksheet>`},
	"a cell in pieces":            {"xl/worksheets/sheet1.xml", `<worksheet><c><f>1+<!-- a -->@@</f></c></worksheet>`},
	"a shared formula":            {"xl/worksheets/sheet1.xml", `<worksheet><c><f t="shared" ref="A1:A2" si="3">@@</f><v>1</v></c><c><f t="shared" si="3"/><v>2</v></c></worksheet>`},
	"an array formula":            {"xl/worksheets/sheet1.xml", `<worksheet><c><f t="array" ref="A1:A2">@@</f><v>1</v></c></worksheet>`},
	"a data table":                {"xl/worksheets/sheet1.xml", `<worksheet><c><f t="dataTable" ref="A1:A2" r1="@@"/><v>1</v></c></worksheet>`},
	"a defined name":              {"xl/workbook.xml", `<workbook><definedNames><definedName name="q">@@</definedName></definedNames></workbook>`},
	"a conditional format":        {"xl/worksheets/sheet1.xml", `<worksheet><conditionalFormatting sqref="A1"><cfRule type="expression"><formula>@@</formula></cfRule></conditionalFormatting></worksheet>`},
	"a colour scale":              {"xl/worksheets/sheet1.xml", `<worksheet><cfRule type="colorScale"><colorScale><cfvo type="formula" val="@@"/></colorScale></cfRule></worksheet>`},
	"a newer conditional format":  {"xl/worksheets/sheet1.xml", `<worksheet xmlns:x14="urn:a" xmlns:xm="urn:b"><x14:cfRule><xm:f>@@</xm:f></x14:cfRule></worksheet>`},
	"a validation list":           {"xl/worksheets/sheet1.xml", `<worksheet><dataValidations><dataValidation type="list" sqref="A1"><formula1>@@</formula1><formula2>@@</formula2></dataValidation></dataValidations></worksheet>`},
	"a chart range":               {"xl/charts/chart1.xml", `<c:chartSpace xmlns:c="urn:c"><c:numRef><c:f>@@</c:f><c:numCache/></c:numRef></c:chartSpace>`},
	"a newer chart's range":       {"xl/charts/chartEx1.xml", `<cx:chartSpace xmlns:cx="urn:c"><cx:strDim><cx:f dir="row">@@</cx:f></cx:strDim></cx:chartSpace>`},
	"a chart's pivot":             {"xl/charts/chart1.xml", `<c:chartSpace xmlns:c="urn:c"><c:pivotSource><c:name>@@</c:name></c:pivotSource></c:chartSpace>`},
	"a pivot source's range":      {"xl/pivotCache/pivotCacheDefinition1.xml", `<pivotCacheDefinition><cacheSource type="worksheet"><worksheetSource ref="@@" sheet="S"/></cacheSource></pivotCacheDefinition>`},
	"a pivot source's name":       {"xl/pivotCache/pivotCacheDefinition1.xml", `<pivotCacheDefinition><cacheSource type="worksheet"><worksheetSource name="@@"/></cacheSource></pivotCacheDefinition>`},
	"a pivot's own field":         {"xl/pivotCache/pivotCacheDefinition1.xml", `<pivotCacheDefinition><cacheField name="a" formula="@@"/></pivotCacheDefinition>`},
	"a table's column":            {"xl/tables/table1.xml", `<table><calculatedColumnFormula>@@</calculatedColumnFormula><totalsRowFormula>@@</totalsRowFormula></table>`},
	"a shape's text":              {"xl/drawings/drawing1.xml", `<xdr:wsDr xmlns:xdr="urn:x"><xdr:sp macro="@@" textlink="@@"/></xdr:wsDr>`},
	"a control in an old drawing": {"xl/drawings/vmlDrawing1.vml", `<xml xmlns:x="urn:x"><x:ClientData><x:FmlaRange>@@</x:FmlaRange><x:FmlaLink>@@</x:FmlaLink><x:FmlaMacro>@@</x:FmlaMacro></x:ClientData></xml>`},
}

var odfPlaces = map[string]string{
	"a cell":                   `<table:table-cell table:formula="of:=@@" office:value-type="float" office:value="1"/>`,
	"a cell, no prefix":        `<table:table-cell table:formula="@@"/>`,
	"an array formula":         `<table:table-cell table:number-matrix-rows-spanned="2" table:formula="of:=@@"/>`,
	"a defined name":           `<table:named-expression table:name="q" table:expression="of:=@@"/>`,
	"a named range":            `<table:named-range table:name="q" table:cell-range-address="@@"/>`,
	"a validation list":        `<table:content-validation table:condition="of:cell-content-is-in-list(@@)" table:base-cell-address="@@"/>`,
	"a style's condition":      `<style:map style:condition="is-true-formula(@@)" style:base-cell-address="@@"/>`,
	"a conditional format":     `<calcext:conditional-format calcext:target-range-address="@@"><calcext:condition calcext:value="formula-is(@@)" calcext:base-cell-address="@@"/></calcext:conditional-format>`,
	"a colour scale":           `<calcext:color-scale-entry calcext:type="formula" calcext:value="@@"/>`,
	"a data bar":               `<calcext:formatting-entry calcext:type="formula" calcext:value="@@"/>`,
	"a chart range":            `<chart:series chart:values-cell-range-address="@@" chart:label-cell-address="@@"/>`,
	"a pivot source":           `<table:data-pilot-table table:target-range-address="@@" table:buttons="@@"><table:source-cell-range table:cell-range-address="@@"/></table:data-pilot-table>`,
	"a filter":                 `<table:filter table:condition-source-range-address="@@" table:target-range-address="@@"/>`,
	"a scenario":               `<table:scenario table:scenario-ranges="@@"/>`,
	"a chart's ranges to read": `<draw:object draw:notify-on-update-of-ranges="@@"/>`,
}

func TestNoFormulaReadsAnotherFile(t *testing.T) {
	inExcel := func(f file, formula string) map[string]string {
		f.data = strings.ReplaceAll(f.data, "@@", escaped(formula))
		parts, _ := cleaned(t, docx(t, "", "", f))
		return map[string]string{f.name: parts[f.name]}
	}
	inODF := func(place, formula string) map[string]string {
		place = strings.ReplaceAll(place, "@@", escaped(formula))
		parts, _ := cleaned(t, odt(t, `<text:p xmlns:calcext="urn:a" xmlns:chart="urn:b">`+place+`</text:p>`))
		return map[string]string{"content.xml": parts["content.xml"]}
	}
	for _, bad := range otherFile {
		for name, place := range excelPlaces {
			for part, x := range inExcel(place, bad.excel) {
				if strings.Contains(x, bad.word) {
					t.Errorf("%s in %s: %s: %s", bad.what, name, part, x)
				}
			}
		}
		for name, place := range odfPlaces {
			for part, x := range inODF(place, bad.odf) {
				if strings.Contains(x, bad.word) {
					t.Errorf("%s in %s: %s: %s", bad.what, name, part, x)
				}
			}
		}
	}
	for _, bad := range otherFile[:12] {
		f := file{"xl/pivotCache/pivotCacheDefinition1.xml", `<a><worksheetSource ref="A1" sheet="@@"/></a>`}
		for _, x := range inExcel(f, bad.excel) {
			if strings.Contains(x, bad.word) {
				t.Errorf("%s as a pivot source's sheet: %s", bad.what, x)
			}
		}
	}
	// A reference to the file's own cells stays in each of them.
	for name, place := range excelPlaces {
		if name == "a chart's pivot" || name == "a control in an old drawing" {
			continue // left out whole
		}
		for _, x := range inExcel(place, `S1!$A$9`) {
			if !strings.Contains(x, `S1!$A$9`) {
				t.Errorf("a plain reference in %s is gone: %s", name, x)
			}
		}
	}
	for name, place := range odfPlaces {
		for _, x := range inODF(place, `$S1.$A$9`) {
			if !strings.Contains(x, `$S1.$A$9`) {
				t.Errorf("a plain reference in %s is gone: %s", name, x)
			}
		}
	}
}

// The other cells of a shared formula that is not kept keep their values
// and not their place in it.
func TestASharedFormulaGoesWhole(t *testing.T) {
	parts, _ := cleaned(t, docx(t, "", "", file{"xl/worksheets/sheet1.xml", `<worksheet><c r="A1"><f t="shared" ref="A1:A2" si="0">[1]S!A1</f><v>11</v></c><c r="A2"><f t="shared" si="0"/><v>22</v></c><c r="A3"><f>SUM(B1:B2)</f><v>33</v></c></worksheet>`}))
	x := parts["xl/worksheets/sheet1.xml"]
	for _, v := range []string{"<v>11</v>", "<v>22</v>", "<v>33</v>", "<f>SUM(B1:B2)</f>"} {
		if !strings.Contains(x, v) {
			t.Errorf("no %s in %s", v, x)
		}
	}
	if strings.Count(x, "<f") != 1 {
		t.Errorf("a formula is left: %s", x)
	}
}

// An external link part, with the relationship that names the workbook, is
// left out, and nothing refers to it.
func TestAnExternalLinkPartIsLeftOut(t *testing.T) {
	rels := func(s string) string {
		return `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + s + `</Relationships>`
	}
	parts, _ := cleaned(t, docx(t, "", "",
		file{"xl/workbook.xml", `<workbook xmlns:r="` + relNS + `"><externalReferences><externalReference r:id="rId9"/></externalReferences></workbook>`},
		file{"xl/_rels/workbook.xml.rels", rels(`<Relationship Id="rId9" Type="` + relNS + `/externalLink" Target="externalLinks/externalLink1.xml"/>`)},
		file{"xl/externalLinks/externalLink1.xml", `<externalLink xmlns:r="` + relNS + `"><externalBook r:id="rId1"/></externalLink>`},
		file{"xl/externalLinks/_rels/externalLink1.xml.rels", rels(`<Relationship Id="rId1" Type="` + relNS + `/externalLinkPath" Target="kipper.xlsx" TargetMode="External"/>`)},
		file{"xl/pivotCache/pivotCacheDefinition1.xml", `<pivotCacheDefinition xmlns:r="` + relNS + `"><cacheSource><worksheetSource ref="A1" sheet="S" r:id="rId1"/></cacheSource></pivotCacheDefinition>`},
		file{"xl/pivotCache/_rels/pivotCacheDefinition1.xml.rels", rels(`<Relationship Id="rId1" Type="` + relNS + `/externalLinkPath" Target="kipper.xlsx" TargetMode="External"/>`)},
	))
	for part, x := range parts {
		if strings.Contains(part, "externalLink") || strings.Contains(x, "externalLink") || strings.Contains(x, "kipper") || strings.Contains(x, "rId") && strings.HasPrefix(part, "xl/") {
			t.Errorf("%s: %s", part, x)
		}
	}
}
