package office

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"io"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// link is a relationship of an Office Open XML part that is kept.
type link struct {
	kind      string // the last word of its type
	typ       string
	target    string
	hyperlink bool
	external  bool
}

// node is an element's start, its names as written and as they are.
type node struct {
	at    int    // its place among the part's elements, the left out included
	space string // its namespace
	name  string
	attrs []attr
}

type attr struct {
	prefix string
	space  string
	name   string
	value  string
}

func (n *node) get(name string) (string, bool) {
	for _, a := range n.attrs {
		if a.name == name {
			return a.value, true
		}
	}
	return "", false
}

// rules are what one kind of part keeps.
type rules struct {
	// start looks at an element and may change its attributes; false leaves
	// the element out with all in it.
	start func(n *node) bool
	// text is an element's text as it is kept; at is its place among the
	// part's pieces of text, the left out included.
	text func(n *node, s string, at int) string
	// end is told of each element's end, the left out ones apart.
	end func(n *node)
}

// walkXML reads a part strictly, UTF-8 and without a document type, and
// hands it to r, writing what is kept to w. It is an error for a part that
// is not well formed.
func walkXML(in []byte, w *bytes.Buffer, r rules) error {
	in = bytes.TrimPrefix(in, []byte("\xEF\xBB\xBF"))
	d := xml.NewDecoder(bytes.NewReader(in))
	d.Strict = true
	// No CharsetReader: an encoding that is not UTF-8 is an error.
	type open struct {
		raw   xml.Name
		n     *node
		scope map[string]string // the prefixes declared here
	}
	var stack []open
	space := func(prefix string) (string, bool) {
		if prefix == "xml" {
			return "http://www.w3.org/XML/1998/namespace", true
		}
		for i := len(stack) - 1; i >= 0; i-- {
			if s, ok := stack[i].scope[prefix]; ok {
				return s, true
			}
		}
		return "", prefix == ""
	}
	left := 0 // how deep in an element left out
	roots, elements, texts := 0, -1, -1
	if w != nil {
		w.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	}
	for {
		t, err := d.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return errDamaged
		}
		switch t := t.(type) {
		case xml.Directive:
			return errDamaged // a document type
		case xml.StartElement:
			if len(stack) == 0 {
				if roots++; roots > 1 {
					return errDamaged
				}
			}
			if len(stack) > 2000 {
				return errDamaged
			}
			o := open{raw: t.Name}
			elements++
			n := &node{at: elements, name: t.Name.Local}
			for _, a := range t.Attr {
				switch {
				case a.Name.Space == "xmlns":
					if o.scope == nil {
						o.scope = map[string]string{}
					}
					o.scope[a.Name.Local] = a.Value
				case a.Name.Space == "" && a.Name.Local == "xmlns":
					if o.scope == nil {
						o.scope = map[string]string{}
					}
					o.scope[""] = a.Value
				}
			}
			stack = append(stack, o)
			var ok bool
			if n.space, ok = space(t.Name.Space); !ok || strings.Contains(n.name, ":") {
				return errDamaged
			}
			names := map[xml.Name]bool{}
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" || a.Name.Space == "" && a.Name.Local == "xmlns" {
					if key := (xml.Name{Space: "xmlns", Local: a.Name.Space + ":" + a.Name.Local}); names[key] {
						return errDamaged
					} else {
						names[key] = true
					}
					continue
				}
				x := attr{prefix: a.Name.Space, name: a.Name.Local, value: a.Value}
				if x.prefix != "" {
					if x.space, ok = space(x.prefix); !ok {
						return errDamaged
					}
				}
				key := xml.Name{Space: x.space, Local: x.name}
				if names[key] || strings.Contains(x.name, ":") {
					return errDamaged
				}
				names[key] = true
				n.attrs = append(n.attrs, x)
			}
			stack[len(stack)-1].n = n
			if left > 0 {
				left++
				continue
			}
			if !r.start(n) {
				left = 1
				continue
			}
			if w == nil {
				continue
			}
			w.WriteByte('<')
			writeName(w, t.Name)
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" || a.Name.Space == "" && a.Name.Local == "xmlns" {
					writeAttr(w, a.Name, a.Value)
				}
			}
			for _, a := range n.attrs {
				writeAttr(w, xml.Name{Space: a.prefix, Local: a.name}, a.value)
			}
			w.WriteByte('>')
		case xml.EndElement:
			if len(stack) == 0 || stack[len(stack)-1].raw != t.Name {
				return errDamaged
			}
			n := stack[len(stack)-1].n
			stack = stack[:len(stack)-1]
			if left > 0 {
				left--
				continue
			}
			if r.end != nil {
				r.end(n)
			}
			if w != nil {
				w.WriteString("</")
				writeName(w, t.Name)
				w.WriteByte('>')
			}
		case xml.CharData:
			if len(stack) == 0 {
				if len(bytes.TrimSpace(t)) > 0 {
					return errDamaged
				}
				continue
			}
			texts++
			if left > 0 {
				continue
			}
			s := string(t)
			if r.text != nil {
				s = r.text(stack[len(stack)-1].n, s, texts)
			}
			if w != nil {
				xml.EscapeText(w, []byte(s))
			}
		}
		// Comments and processing instructions (a style sheet's address) are
		// left out.
	}
	if len(stack) != 0 || roots != 1 {
		return errDamaged
	}
	return nil
}

func writeName(w *bytes.Buffer, n xml.Name) {
	if n.Space != "" {
		w.WriteString(n.Space)
		w.WriteByte(':')
	}
	w.WriteString(n.Local)
}

func writeAttr(w *bytes.Buffer, n xml.Name, v string) {
	w.WriteByte(' ')
	writeName(w, n)
	w.WriteString(`="`)
	xml.EscapeText(w, []byte(v))
	w.WriteByte('"')
}

// addressRe finds what can be an address of a file or a page: a scheme
// with a slash after it, a drive, a network share.
var addressRe = regexp.MustCompile(`(?i)(^|[^a-z0-9+.\-])[a-z][a-z0-9+.\-]*:[ \t\r\n]*[/\\]|^[ \t\r\n"']*[/\\]{2}|^[ \t\r\n]*/[a-z0-9._~-]+/`)

// isAddress says whether v holds an address, or a style that names one.
func isAddress(v string) bool { return addressRe.MatchString(v) || styleNames(v) }

var urlRe = regexp.MustCompile(`(?i)url\s*\(\s*["']?\s*([^)"']?)`)

// styleNames says whether a style holds an address that is not of a part
// of its own file (url(#name)).
func styleNames(css string) bool {
	for _, m := range urlRe.FindAllStringSubmatch(css, -1) {
		if m[1] != "#" {
			return true
		}
	}
	return false
}

// plainLink says whether v is an address a hyperlink may have: nothing
// opens it as the document is drawn.
func plainLink(v string) bool {
	low := strings.ToLower(strings.TrimSpace(v))
	for _, s := range []string{"http://", "https://", "mailto:", "#"} {
		if strings.HasPrefix(low, s) {
			return true
		}
	}
	return false
}

// addressNames are the attributes that hold an address, whatever it looks
// like: one is kept only where the rules of its part say so.
var addressNames = map[string]bool{"href": true, "src": true, "althref": true, "url": true, "base": true, "codebase": true, "data": true,
	"archive": true, "background": true, "link": true, "poster": true, "action": true, "location": true, "relid": true, "pict": true}

// cleanXML is an XML part without the addresses that lead out of the
// package; nil where nothing of it is kept.
func (p *pkg) cleanXML(name string, in []byte) ([]byte, error) {
	root := ""
	if err := walkRoot(in, &root); err != nil {
		return nil, err
	}
	var r rules
	switch {
	case root == "svg":
		r = svgRules()
	case root == "html":
		return nil, nil
	case p.format == openDocument:
		r = p.openDocumentRules(name)
	case strings.HasSuffix(strings.ToLower(name), ".rels"):
		return p.writeLinks(name), nil
	default:
		var err error
		if r, err = p.openXMLRules(name, in); err != nil {
			return nil, err
		}
	}
	var w bytes.Buffer
	if err := walkXML(in, &w, r); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

func walkRoot(in []byte, root *string) error {
	d := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(in, []byte("\xEF\xBB\xBF"))))
	for {
		t, err := d.RawToken()
		if err != nil {
			return errDamaged
		}
		if s, ok := t.(xml.StartElement); ok {
			*root = strings.ToLower(s.Name.Local)
			return nil
		}
	}
}

// ---- SVG ----

var svgLeftOut = map[string]bool{"script": true, "foreignobject": true, "handler": true, "listener": true, "set": true, "animate": true,
	"animatetransform": true, "animatemotion": true, "animatecolor": true, "iframe": true, "video": true, "audio": true, "object": true, "embed": true,
	"font-face-uri": true, "font-face-src": true, "tref": true, "color-profile": true, "cursor": true}

// svgRules keep in a picture what it draws itself: an address is kept only
// of a name in it, or of a picture written in it.
func svgRules() rules {
	css := ""
	return rules{
		start: func(n *node) bool {
			if svgLeftOut[strings.ToLower(n.name)] {
				return false
			}
			css = ""
			n.keep(func(a attr) bool {
				if addressNames[strings.ToLower(a.name)] {
					return strings.HasPrefix(a.value, "#") || strings.EqualFold(n.name, "image") && pictureData(a.value)
				}
				return !isAddress(a.value) && !strings.Contains(a.value, "\\") && !hiddenStyle(a.value, strings.EqualFold(a.name, "style"))
			})
			return true
		},
		text: func(n *node, s string, at int) string {
			if strings.EqualFold(n.name, "style") {
				// Its text may come in pieces, with comments between them.
				if css += s; hiddenStyle(css, true) || styleNames(css) {
					return ""
				}
			}
			return s
		},
	}
}

// hiddenStyle says whether a style can hold an address some other way than
// url(): an import, or escapes that spell one.
func hiddenStyle(css string, isStyle bool) bool {
	return isStyle && (strings.ContainsAny(css, "\\@") || strings.Contains(css, "/*"))
}

// pictureData says whether v is a picture written as data, of a kind that
// names no other file.
func pictureData(v string) bool {
	v = strings.TrimSpace(v)
	meta, data, ok := strings.Cut(v, ",")
	if !ok || !strings.HasPrefix(strings.ToLower(meta), "data:image/") || !strings.HasSuffix(strings.ToLower(meta), ";base64") {
		return false
	}
	data = strings.Map(func(r rune) rune {
		if strings.ContainsRune(" \t\r\n", r) {
			return -1
		}
		return r
	}, data[:min(len(data), 400)])
	b, err := base64.StdEncoding.DecodeString(data[:len(data)/4*4])
	return err == nil && isPicture(b)
}

// keep keeps the attributes ok answers for.
func (n *node) keep(ok func(a attr) bool) {
	out := n.attrs[:0]
	for _, a := range n.attrs {
		if ok(a) {
			out = append(out, a)
		}
	}
	n.attrs = out
}

// ---- OpenDocument ----

// odfLeftOut are elements that bring in something from elsewhere, or run
// something, by their names.
var odfLeftOut = map[string]bool{"scripts": true, "script": true, "event-listeners": true, "event-listener": true, "forms": true,
	"dde-connection-decls": true, "dde-source": true, "dde-links": true, "dde-link": true,
	"section-source": true, "table-source": true, "cell-range-source": true, "connection-resource": true,
	"database-source-sql": true, "database-source-table": true, "database-source-query": true, "source-service": true,
	"binary-data": true, "applet": true, "plugin": true, "floating-frame": true, "font-face-uri": true, "encryption-data": true}

// isReference says whether an attribute of OpenDocument holds a formula or
// a reference to cells.
func isReference(element, name string) bool {
	switch name {
	case "formula", "condition", "expression", "buttons":
		return true
	case "value":
		// A conditional format's, where a cell's own is a number.
		return element == "condition" || strings.HasSuffix(element, "-entry")
	}
	return strings.Contains(name, "range") || strings.HasSuffix(name, "cell-address")
}

func (p *pkg) openDocumentRules(name string) rules {
	manifest := strings.EqualFold(name, "META-INF/manifest.xml")
	return rules{
		start: func(n *node) bool {
			if odfLeftOut[n.name] {
				return false
			}
			if manifest && n.name == "file-entry" {
				at, _ := n.get("full-path")
				if at != "/" && !strings.HasSuffix(at, "/") && p.parts[at] == nil || p.parts[at] != nil && p.parts[at].kind == partLeftOut {
					return false
				}
			}
			// What a spreadsheet keeps of another one.
			if v, ok := n.get("name"); ok && n.name == "table" && isAddress(v) {
				return false
			}
			hyperlink := n.name == "a"
			n.keep(func(a attr) bool {
				switch {
				case addressNames[a.name]:
					if hyperlink && a.name == "href" {
						return plainLink(a.value)
					}
					return p.insideDocument(name, a.value)
				case isReference(n.name, a.name):
					return plainFormula(a.value, true)
				case manifest && a.name == "full-path":
					return true
				}
				return !isAddress(a.value)
			})
			return true
		},
		text: func(n *node, s string, at int) string {
			if n.name == "config-item" {
				switch t, _ := n.get("type"); t {
				case "string", "base64Binary":
					if strings.ContainsAny(s, ":/\\%") || t == "base64Binary" {
						return ""
					}
				}
			}
			return s
		},
	}
}

// ---- Office Open XML ----

// The addresses of the namespaces and kinds Office Open XML names in
// attributes, which nothing opens.
var schemaRe = regexp.MustCompile(`^https?://(schemas\.openxmlformats\.org|schemas\.microsoft\.com|purl\.oclc\.org|www\.w3\.org)/[A-Za-z0-9/._-]*$`)

// mappingsRe is a list of namespaces for a path in a part, and listRe one
// of numbers.
var (
	mappingsRe = regexp.MustCompile(`^(\s*xmlns:[\w.-]+\s*=\s*('[^']*'|"[^"]*"))*\s*$`)
	listRe     = regexp.MustCompile(`^[0-9, ]*$`)
)

var schemaNames = map[string]bool{"uri": true, "Type": true}

var ooxmlLeftOut = map[string]bool{"attachedTemplate": true, "mailMerge": true, "linkStyles": true, "altChunk": true, "subDoc": true,
	"externalData": true, "externalReferences": true, "externalReference": true, "oleLink": true, "ddeLink": true, "controls": true, "oleObjects": true,
	"webPublishItems": true, "queryTableParts": true, "dataConsolidate": true, "binData": true, "binaryData": true, "scriptAnchor": true,
	"sheetBackgroundPicture": true, "pivotSource": true, "sldSyncPr": true, "connection": true}

// isFormula says whether an element's text is a formula or a reference.
func isFormula(name string) bool {
	return name == "f" || name == "definedName" || strings.Contains(strings.ToLower(name), "formula") && name != "formulas"
}

// cellNames are the attributes, by element, that hold a formula or a
// reference, "" for any element.
var cellNames = map[string]map[string]bool{
	"":                {"formula": true, "textlink": true, "macro": true},
	"f":               {"r1": true, "r2": true, "ref": true},
	"cfvo":            {"val": true},
	"worksheetSource": {"ref": true, "name": true},
}

// otherBookRe is another workbook in a reference.
var otherBookRe = regexp.MustCompile(`\[[^\[\]]*\][^"]*!`)

// leftOutOfXML says whether an element is left out: ooxmlLeftOut, and what
// a control in a drawing reads.
func leftOutOfXML(name string) bool { return ooxmlLeftOut[name] || strings.HasPrefix(name, "Fmla") }

var hyperlinkNames = map[string]bool{"hyperlink": true, "hlinkClick": true, "hlinkHover": true, "hlinkMouseOver": true}

const relSpace = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"

func isRelSpace(s string) bool {
	return s == relSpace || s == "http://purl.oclc.org/ooxml/officeDocument/relationships"
}

// relsOf is the part that holds name's relationships.
func relsOf(name string) string {
	return path.Join(path.Dir(name), "_rels", path.Base(name)+".rels")
}

// readLinks reads the relationships that are kept: those to a part that is
// kept, and those of hyperlinks.
func (p *pkg) readLinks() error {
	for _, rels := range p.order {
		if p.parts[rels].kind != partXML || !strings.HasSuffix(strings.ToLower(rels), ".rels") {
			continue
		}
		in, err := p.read(rels)
		if err != nil {
			return err
		}
		dir := path.Dir(path.Dir(rels))
		source := path.Join(dir, strings.TrimSuffix(path.Base(rels), path.Ext(rels)))
		kept := map[string]link{}
		again := false
		err = walkXML(in, nil, rules{start: func(n *node) bool {
			if n.name != "Relationship" {
				return true
			}
			id, _ := n.get("Id")
			l := link{}
			l.typ, _ = n.get("Type")
			l.target, _ = n.get("Target")
			mode, _ := n.get("TargetMode")
			l.kind = l.typ[strings.LastIndex(l.typ, "/")+1:]
			l.external = strings.EqualFold(mode, "External")
			l.hyperlink = strings.EqualFold(l.kind, "hyperlink")
			if _, twice := kept[id]; twice || id == "" {
				again = true
			}
			ok := schemaRe.MatchString(l.typ)
			switch {
			case l.hyperlink:
				ok = ok && plainLink(l.target)
			case l.external, strings.EqualFold(l.kind, "aFChunk"), strings.EqualFold(l.kind, "subDocument"), strings.EqualFold(l.kind, "attachedTemplate"):
				ok = false
			default:
				ok = ok && p.inside(source, l.target) != ""
			}
			if ok {
				kept[id] = l
			}
			return true
		}})
		if err != nil {
			return err
		}
		if again {
			return errDamaged
		}
		p.links[rels] = kept
	}
	return nil
}

// writeLinks is a relationships part with those kept.
func (p *pkg) writeLinks(rels string) []byte {
	var w bytes.Buffer
	w.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	for _, id := range sortedIDs(p.links[rels]) {
		l := p.links[rels][id]
		w.WriteString("<Relationship")
		writeAttr(&w, xml.Name{Local: "Id"}, id)
		writeAttr(&w, xml.Name{Local: "Type"}, l.typ)
		writeAttr(&w, xml.Name{Local: "Target"}, l.target)
		if l.external {
			writeAttr(&w, xml.Name{Local: "TargetMode"}, "External")
		}
		w.WriteString("/>")
	}
	w.WriteString("</Relationships>")
	return w.Bytes()
}

func (p *pkg) openXMLRules(name string, in []byte) (rules, error) {
	links := p.links[relsOf(name)]
	types := name == "[Content_Types].xml"
	unplain, fields, err := readAhead(in)
	if err != nil {
		return rules{}, err
	}
	return rules{
		start: func(n *node) bool {
			if leftOutOfXML(n.name) {
				return false
			}
			if unplain[n.at] {
				return false
			}
			if types && n.name == "Override" {
				at, _ := n.get("PartName")
				if p.inside("", strings.TrimPrefix(at, "/")) == "" {
					return false
				}
			}
			n.keep(func(a attr) bool {
				switch {
				case isRelSpace(a.space), a.name == "relid":
					l, ok := links[a.value]
					return ok && a.name != "href" && (!l.hyperlink || hyperlinkNames[n.name])
				case a.name == "prefixMappings":
					return mappingsRe.MatchString(a.value)
				case addressNames[strings.ToLower(a.name)]:
					return listRe.MatchString(a.value) || strings.HasPrefix(a.value, "#") || n.name == "hyperlink" && a.name == "location" && !isAddress(a.value)
				case types && (a.name == "PartName" || a.name == "ContentType"):
					return true
				case schemaNames[a.name] && schemaRe.MatchString(a.value):
					return true
				case cellNames[""][a.name], cellNames[n.name][a.name]:
					return plainFormula(a.value, false)
				case n.name == "worksheetSource" && a.name == "sheet":
					return plainSheet(a.value) && !isAddress(a.value)
				case a.name == "instr":
					return plainField(a.value)
				case a.name == "formatCode":
					return true
				case a.name == "style" && strings.ContainsAny(a.value, "\\@"), otherBookRe.MatchString(a.value):
					return false
				}
				return !isAddress(a.value)
			})
			return true
		},
		text: func(n *node, s string, at int) string {
			if fields[at] {
				return ""
			}
			return s
		},
	}, nil
}

// readAhead reads a part once before it is written: which elements are a
// formula that is not plain and are left out, so that a cell keeps the
// value it last had, and which pieces of text are of a field's instruction that is
// not kept, by their places. A formula written once for many cells counts
// for all of them. An instruction may be written in
// pieces, in any element between a field's beginning and its result.
func readAhead(in []byte) (unplain, fields map[int]bool, err error) {
	type field struct {
		pieces []int
		text   strings.Builder
		result bool
		nested bool
	}
	unplain, fields = map[int]bool{}, map[int]bool{}
	var open []*field
	formula, shared := strings.Builder{}, ""
	sharers, bad := map[string][]int{}, map[string]bool{}
	settle := func(f *field) {
		if f.nested || !plainField(f.text.String()) {
			for _, i := range f.pieces {
				fields[i] = true
			}
		}
	}
	err = walkXML(in, nil, rules{
		start: func(n *node) bool {
			if leftOutOfXML(n.name) {
				return false
			}
			if isFormula(n.name) {
				formula.Reset()
				if shared, _ = n.get("si"); shared != "" {
					sharers[shared] = append(sharers[shared], n.at)
				}
			}
			switch n.name {
			case "fldChar":
				switch t, _ := n.get("fldCharType"); t {
				case "begin":
					if len(open) > 0 && !open[len(open)-1].result {
						open[len(open)-1].nested = true
					}
					open = append(open, &field{})
				case "separate":
					if len(open) > 0 {
						open[len(open)-1].result = true
					}
				case "end":
					if len(open) > 0 {
						settle(open[len(open)-1])
						open = open[:len(open)-1]
					}
				}
			}
			return true
		},
		text: func(n *node, s string, at int) string {
			if isFormula(n.name) {
				formula.WriteString(s)
			}
			if len(open) > 0 && !open[len(open)-1].result {
				f := open[len(open)-1]
				f.pieces = append(f.pieces, at)
				f.text.WriteString(s)
			} else if strings.HasSuffix(strings.ToLower(n.name), "instrtext") {
				fields[at] = true
			}
			return s
		},
		end: func(n *node) {
			if isFormula(n.name) && !plainFormula(formula.String(), false) {
				unplain[n.at] = true
				if shared != "" {
					bad[shared] = true
				}
			}
		},
	})
	for _, f := range open {
		settle(f)
	}
	for si := range bad {
		for _, f := range sharers[si] {
			unplain[f] = true
		}
	}
	return unplain, fields, err
}

// fieldNames are the fields that show something of the document itself, or
// are a hyperlink.
var fieldNames = wordSet(`PAGE NUMPAGES SECTION SECTIONPAGES PAGEREF REF NOTEREF STYLEREF SEQ TOC TC TA TOA INDEX XE HYPERLINK
	DATE TIME CREATEDATE SAVEDATE PRINTDATE EDITTIME AUTHOR TITLE SUBJECT KEYWORDS COMMENTS FILENAME LASTSAVEDBY REVNUM NUMWORDS NUMCHARS
	DOCPROPERTY SYMBOL LISTNUM AUTONUM AUTONUMLGL AUTONUMOUT BIBLIOGRAPHY CITATION FORMTEXT FORMCHECKBOX FORMDROPDOWN ADVANCE BIDIOUTLINE
	MERGEFIELD EQ`)

// plainField says whether a field's instruction is one of fieldNames, and
// names no file.
func plainField(s string) bool {
	words := strings.Fields(s)
	if len(words) == 0 {
		return true
	}
	first := strings.ToUpper(words[0])
	if !fieldNames[first] {
		return false
	}
	if first == "HYPERLINK" {
		return true
	}
	return !isAddress(s) && !strings.ContainsAny(s, "/")
}

// formulaFunctions are the functions a formula without a value may use.
var formulaFunctions = wordSet(`ABS ACOS AND ASIN ATAN ATAN2 AVERAGE AVERAGEA AVERAGEIF AVERAGEIFS CEILING CHAR CHOOSE CODE COLUMN COLUMNS
	CONCAT CONCATENATE COS COUNT COUNTA COUNTBLANK COUNTIF COUNTIFS DATE DATEDIF DATEVALUE DAY DAYS DEGREES EDATE EOMONTH EVEN EXACT EXP FACT
	FALSE FIND FIXED FLOOR FV HLOOKUP HOUR IF IFERROR IFNA IFS INDEX INT IRR ISBLANK ISERR ISERROR ISEVEN ISNA ISNUMBER ISODD ISTEXT LARGE LEFT
	LEN LN LOG LOG10 LOOKUP LOWER MATCH MAX MAXA MAXIFS MEDIAN MID MIN MINA MINIFS MINUTE MOD MODE MONTH NA NETWORKDAYS NOT NOW NPER NPV ODD OR
	PERCENTILE PI PMT POWER PPMT PRODUCT PROPER PV QUARTILE QUOTIENT RADIANS RAND RANK RATE REPLACE REPT RIGHT ROUND ROUNDDOWN ROUNDUP ROW ROWS
	SEARCH SECOND SIGN SIN SLN SMALL SQRT STDEV STDEVP SUBSTITUTE SUBTOTAL SUM SUMIF SUMIFS SUMPRODUCT SUMSQ SWITCH TAN TEXT TEXTJOIN TIME TODAY
	TRANSPOSE TRIM TRUE TRUNC UNIQUE UPPER VALUE VAR VARP VLOOKUP WEEKDAY WEEKNUM WORKDAY XLOOKUP XOR YEAR
	N T OFFSET XIRR XNPV MIRR AGGREGATE ASINH ACOSH ATANH SINH COSH TANH CORREL COVAR DB DDB DOLLAR EFFECT FORECAST FREQUENCY GCD GEOMEAN
	GROWTH HARMEAN INTERCEPT IPMT LCM LINEST LOGEST MMULT MROUND NOMINAL NORMDIST NORMINV NORMSDIST NORMSINV PERCENTRANK RANDBETWEEN RSQ SLOPE
	STANDARDIZE TREND TRIMMEAN WEEKNUM YEARFRAC FILTER SORT SORTBY SEQUENCE ISFORMULA CEILING.MATH FLOOR.MATH MODE.SNGL NETWORKDAYS.INTL
	WORKDAY.INTL NORM.DIST NORM.INV NORM.S.DIST NORM.S.INV PERCENTILE.INC PERCENTILE.EXC QUARTILE.INC QUARTILE.EXC RANK.EQ RANK.AVG
	STDEV.S STDEV.P VAR.S VAR.P COVARIANCE.S COVARIANCE.P`)

var (
	// textRe is a text in a formula, and nameRe a name in quotes: a sheet's.
	textRe = regexp.MustCompile(`"(?:[^"]|"")*"`)
	nameRe = regexp.MustCompile(`'(?:[^']|'')*'`)
	errRe  = regexp.MustCompile(`#(REF!|N/A|VALUE!|NAME\?|DIV/0!|NUM!|NULL!)`)
	// cellRe is a cell of this file as OpenDocument writes it, and columnRe
	// a column of one of its tables as Excel does.
	cellRe   = regexp.MustCompile(`\[[$:\p{L}\p{N}_ ]*\.[$.:\p{L}\p{N}_ ]*\]`)
	columnRe = regexp.MustCompile(`[\p{L}_][\p{L}\p{N}_.]*\[(?:[^\[\]]|\[[^\[\]]*\])*\]`)
	numberRe = regexp.MustCompile(`\[[\s\p{N}]*\]`)
	// testRe are OpenDocument's own tests of a cell.
	testRe = regexp.MustCompile(`(?i)\b(cell-content[a-z-]*|is-true-formula|formula-is|(not-)?between|begins-with|ends-with|(not-)?contains-text|(top|bottom)-(elements|percent))\s*\(`)
	// grammarRe is how OpenDocument marks whose way of writing a formula is
	// in. Only its own are read.
	grammarRe = regexp.MustCompile(`^\s*(of|oooc|ooow):`)
	// restRe is what is left of a plain formula without its texts, the
	// names in quotes and what is in brackets.
	restRe     = regexp.MustCompile(`^[\p{L}\p{N}\s_.$:;,()+\-*/^&=<>%{}!?@~]*$`)
	ignoreCall = strings.NewReplacer("_xlfn.", "", "_xlws.", "")
)

// plainFormula says whether a formula, or a reference to cells, reads only
// its own file: what is in it is of the kinds listed here, and it calls
// only formulaFunctions. With cells it is OpenDocument's, which writes a
// cell in brackets, where Excel writes a column of a table, which is kept,
// or another workbook.
func plainFormula(s string, cells bool) bool {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, s)
	s = textRe.ReplaceAllString(s, " 0 ")
	ok := true
	s = nameRe.ReplaceAllStringFunc(s, func(name string) string {
		ok = ok && plainSheet(name)
		return "Q"
	})
	s = errRe.ReplaceAllString(s, "0")
	if cells {
		s = grammarRe.ReplaceAllString(s, "")
		s = testRe.ReplaceAllString(cellRe.ReplaceAllString(s, " 0 "), "(")
		// Excel's mark of a sheet, and its grammar's.
		ok = ok && !strings.Contains(s, "!") && !strings.Contains(s, ":=")
	} else {
		at := columnRe.FindAllStringIndex(s, -1)
		for _, a := range at {
			c, after := s[a[0]:a[1]], s[a[1]:]
			next, _ := utf8.DecodeRuneInString(after)
			ok = ok && !strings.ContainsAny(c, `/\`) && !numberRe.MatchString(c) &&
				(after == "" || !unicode.IsLetter(next) && !unicode.IsNumber(next) && !strings.ContainsRune("_$!", next))
		}
		s = columnRe.ReplaceAllString(s, " 0 ")
	}
	return ok && restRe.MatchString(s) && !isAddress(s) && plainCalls(ignoreCall.Replace(s))
}

// plainCalls says whether each bracket opened in s is of one of
// formulaFunctions, or of no function.
func plainCalls(s string) bool {
	for i, r := range s {
		if r != '(' {
			continue
		}
		before := strings.TrimRight(s[:i], " ")
		name := before[strings.LastIndexAny(before, " (),;:+-*/^&=<>%{}!?@~$")+1:]
		if name != "" && !formulaFunctions[strings.ToUpper(name)] {
			return false
		}
	}
	return true
}

// plainSheet says whether a name can be a sheet's: the rest name a file, a
// program or an address.
func plainSheet(name string) bool {
	return !strings.ContainsAny(name, `:/\[]?*|`) && !strings.Contains(name, "#$")
}

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}
