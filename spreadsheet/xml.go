package spreadsheet

import (
	"bytes"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

const (
	nsMain  = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	nsRel   = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	nsDML   = "http://schemas.openxmlformats.org/drawingml/2006/main"
	nsSD    = "http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing"
	nsChart = "http://schemas.openxmlformats.org/drawingml/2006/chart"
	nsX14   = "http://schemas.microsoft.com/office/spreadsheetml/2009/9/main"
	nsXM    = "http://schemas.microsoft.com/office/excel/2006/main"
	nsTC    = "http://schemas.microsoft.com/office/spreadsheetml/2018/threadedcomments"

	strictMain = "http://purl.oclc.org/ooxml/spreadsheetml/main"
	strictRel  = "http://purl.oclc.org/ooxml/officeDocument/relationships"
)

// Relationship types, in their Transitional spelling.
const (
	relOffice        = nsRel + "/officeDocument"
	relWorksheet     = nsRel + "/worksheet"
	relChartsheet    = nsRel + "/chartsheet"
	relDialogsheet   = nsRel + "/dialogsheet"
	relMacrosheet    = "http://schemas.microsoft.com/office/2006/relationships/xlMacrosheet"
	relSharedStrings = nsRel + "/sharedStrings"
	relStyles        = nsRel + "/styles"
	relTheme         = nsRel + "/theme"
	relTable         = nsRel + "/table"
	relComments      = nsRel + "/comments"
	relVML           = nsRel + "/vmlDrawing"
	relDrawing       = nsRel + "/drawing"
	relHyperlink     = nsRel + "/hyperlink"
	relCalcChain     = nsRel + "/calcChain"
	relPivotTable    = nsRel + "/pivotTable"
	relPivotCache    = nsRel + "/pivotCacheDefinition"
	relChart         = nsRel + "/chart"
	relThreaded      = "http://schemas.microsoft.com/office/2017/10/relationships/threadedComment"
	relPerson        = "http://schemas.microsoft.com/office/2017/10/relationships/person"
	relVBA           = "http://schemas.microsoft.com/office/2006/relationships/vbaProject"
)

const (
	ctPrefix        = "application/vnd.openxmlformats-officedocument.spreadsheetml."
	ctWorksheet     = ctPrefix + "worksheet+xml"
	ctSharedStrings = ctPrefix + "sharedStrings+xml"
	ctStyles        = ctPrefix + "styles+xml"
	ctTable         = ctPrefix + "table+xml"
	ctComments      = ctPrefix + "comments+xml"
	ctVML           = "application/vnd.openxmlformats-officedocument.vmlDrawing"
	ctThreaded      = "application/vnd.ms-excel.threadedcomments+xml"
	ctPersons       = "application/vnd.ms-excel.person+xml"
)

// relType spells a relationship type the way the package does. The Strict
// conformance class has no VML, and Excel refuses a VML drawing related by a
// Strict type.
func relType(p *opc.Package, typ string) string {
	if p.Strict() && typ != relVML {
		if rest, ok := strings.CutPrefix(typ, nsRel+"/"); ok {
			return strictRel + "/" + rest
		}
	}
	return typ
}

// elem is an element to be written into a part. A name without a prefix takes
// the prefix of the part's own namespace.
type elem struct {
	name  string
	attrs []string // name, value, ...
	kids  []*elem
	text  string
	raw   string // content that is already XML
}

func el(name string, attrs ...string) *elem { return &elem{name: name, attrs: attrs} }

func (e *elem) set(name, value string) *elem {
	e.attrs = append(e.attrs, name, value)
	return e
}

func (e *elem) flag(name string, on bool) *elem {
	if on {
		e.set(name, "1")
	}
	return e
}

func (e *elem) opt(name, value string) *elem {
	if value != "" {
		e.set(name, value)
	}
	return e
}

func (e *elem) num(name string, v int) *elem { return e.set(name, strconv.Itoa(v)) }

func (e *elem) add(kids ...*elem) *elem {
	for _, k := range kids {
		if k != nil {
			e.kids = append(e.kids, k)
		}
	}
	return e
}

func textElem(name, text string) *elem { return &elem{name: name, text: text} }

func (e *elem) render(b []byte, prefix string) []byte {
	name := e.name
	if prefix != "" && !strings.Contains(name, ":") {
		name = prefix + ":" + name
	}
	b = append(append(b, '<'), name...)
	for i := 0; i+1 < len(e.attrs); i += 2 {
		b = append(append(append(b, ' '), e.attrs[i]...), '=', '"')
		b = append(append(b, markup.Escape(e.attrs[i+1])...), '"')
	}
	if len(e.kids) == 0 && e.text == "" && e.raw == "" {
		return append(b, '/', '>')
	}
	if e.text != "" && (strings.TrimSpace(e.text) != e.text) && !strings.Contains(e.name, ":") {
		b = append(b, ` xml:space="preserve"`...)
	}
	b = append(b, '>')
	b = append(b, markup.Escape(e.text)...)
	b = append(b, e.raw...)
	for _, k := range e.kids {
		b = k.render(b, prefix)
	}
	return append(append(append(b, '<', '/'), name...), '>')
}

func (e *elem) xml(prefix string) string { return string(e.render(nil, prefix)) }

// document returns a whole part with e as its root, declaring the given
// namespace as the default one.
func (e *elem) document(namespaces ...string) []byte {
	root := *e
	var decl []string
	for i := 0; i+1 < len(namespaces); i += 2 {
		name := "xmlns"
		if namespaces[i] != "" {
			name += ":" + namespaces[i]
		}
		decl = append(decl, name, namespaces[i+1])
	}
	root.attrs = append(decl, root.attrs...)
	return root.render([]byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`+"\r\n"), "")
}

// The order of the children of the elements this package adds to, from the
// schemas of ECMA-376 Part 1.
var (
	worksheetOrder = strings.Fields("sheetPr dimension sheetViews sheetFormatPr cols sheetData sheetCalcPr " +
		"sheetProtection protectedRanges scenarios autoFilter sortState dataConsolidate customSheetViews mergeCells " +
		"phoneticPr conditionalFormatting dataValidations hyperlinks printOptions pageMargins pageSetup headerFooter " +
		"rowBreaks colBreaks customProperties cellWatches ignoredErrors smartTags drawing legacyDrawing " +
		"legacyDrawingHF drawingHF picture oleObjects controls webPublishItems tableParts extLst")
	workbookOrder = strings.Fields("fileVersion fileSharing workbookPr workbookProtection bookViews sheets " +
		"functionGroups externalReferences definedNames calcPr oleSize customWorkbookViews pivotCaches smartTagPr " +
		"smartTagTypes webPublishing fileRecoveryPr webPublishObjects extLst")
	styleOrder = strings.Fields("numFmts fonts fills borders cellStyleXfs cellXfs cellStyles dxfs tableStyles colors extLst")
)

// childAt returns the child of parent that a new child named name goes before,
// or the zero Node when it goes last.
func childAfter(parent markup.Node, order []string, name string) markup.Node {
	rank := slices.Index(order, name)
	for c := range parent.Elements() {
		// An AlternateContent stands where what it holds would.
		at := c
		if c.Is(markup.CompatibilityNamespace, "AlternateContent") {
			at = c.FirstElement().FirstElement()
		}
		if at.Name().Space == nsMain && slices.Index(order, at.LocalName()) > rank {
			return c
		}
	}
	return markup.Node{}
}

// insert adds e below parent at the position the order gives it.
func insert(parent markup.Node, order []string, e *elem) (markup.Node, error) {
	x := e.xml(parent.Prefix())
	if next := childAfter(parent, order, e.name); !next.IsZero() {
		return next.InsertXMLBefore(x)
	}
	return parent.AppendXML(x)
}

// ensure returns the child of parent with the given name, adding it if needed.
func ensure(parent markup.Node, order []string, name string) (markup.Node, error) {
	if c := parent.Child(nsMain, name); !c.IsZero() {
		return c, nil
	}
	return insert(parent, order, el(name))
}

func appendElem(parent markup.Node, e *elem) (markup.Node, error) {
	return parent.AppendXML(e.xml(parent.Prefix()))
}

// removeChild removes every child of parent with the given name.
func removeChild(parent markup.Node, name string) bool {
	found := false
	for c := range parent.Elements() {
		if c.Is(nsMain, name) {
			c.Remove()
			found = true
		}
	}
	return found
}

// replaceChild puts e in the place of the children with its name.
func replaceChild(parent markup.Node, order []string, e *elem) (markup.Node, error) {
	if old := parent.Child(nsMain, e.name); !old.IsZero() {
		return old.ReplaceXML(e.xml(parent.Prefix()))
	}
	return insert(parent, order, e)
}

// relPrefix returns a prefix bound to the relationships namespace at the root
// of n's document, declaring one if there is none.
func relPrefix(n markup.Node, strict bool) string {
	root := n.Document().Root()
	for a := range root.Attrs() {
		if a.Name.Space == markup.XMLNSNamespace && markup.Canonical(a.Value) == nsRel && a.Prefix == "xmlns" {
			return a.Name.Local
		}
	}
	uri := nsRel
	if strict {
		uri = strictRel
	}
	for _, p := range []string{"r", "rel", "r1", "r2", "r3"} {
		if root.SetAttr(markup.XMLNSNamespace, p, uri) == nil {
			return p
		}
	}
	return "r"
}

func attr(n markup.Node, name string) string {
	v, _ := n.Attr("", name)
	return v
}

func attrInt(n markup.Node, name string, def int) int {
	if v, ok := n.Attr("", name); ok {
		if i, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return i
		}
	}
	return def
}

func attrFloat(n markup.Node, name string, def float64) float64 {
	if v, ok := n.Attr("", name); ok {
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return f
		}
	}
	return def
}

func attrBool(n markup.Node, name string, def bool) bool {
	if v, ok := n.Attr("", name); ok {
		return isTrue(v)
	}
	return def
}

func isTrue(v string) bool { return v == "1" || v == "true" || v == "on" }

// setAttr sets an attribute, or removes it when the value is "".
func setAttr(n markup.Node, name, value string) {
	if value == "" {
		n.RemoveAttr("", name)
		return
	}
	n.SetAttr("", name, value)
}

// textOf returns the character data directly inside n.
func textOf(n markup.Node) string {
	var b strings.Builder
	for c := n.FirstChild(); !c.IsZero(); c = c.Next() {
		if k := c.Kind(); k == markup.TextNode || k == markup.CDATANode {
			b.Write(nodeText(c))
		}
	}
	return b.String()
}

// nodeText returns the value of a text or CDATA node.
func nodeText(n markup.Node) []byte {
	// The reader decodes references and line ends exactly as XML asks.
	r := markup.NewReader(bytes.NewReader(append(append([]byte("<t>"), n.XML()...), "</t>"...)))
	var out []byte
	for {
		ev, err := r.Next()
		if err != nil {
			return out
		}
		if ev == markup.CharData {
			out = append(out, r.Text()...)
		}
	}
}

// toUTF8 returns a part as UTF-8 without a byte order mark, so that it can be
// edited by splicing.
func toUTF8(data []byte) []byte {
	var big bool
	switch {
	case bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}):
		return data[3:]
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}):
		data = data[2:]
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		data, big = data[2:], true
	case len(data) > 1 && data[0] == '<' && data[1] == 0:
	case len(data) > 1 && data[0] == 0 && data[1] == '<':
		big = true
	default:
		return data
	}
	u := make([]uint16, len(data)/2)
	for i := range u {
		a, b := uint16(data[2*i]), uint16(data[2*i+1])
		if big {
			u[i] = a<<8 | b
		} else {
			u[i] = b<<8 | a
		}
	}
	out := make([]byte, 0, len(data))
	for _, r := range utf16.Decode(u) {
		out = utf8.AppendRune(out, r)
	}
	return fixEncoding(out)
}

// fixEncoding removes a UTF-16 label from the XML declaration of text that is
// now UTF-8.
func fixEncoding(data []byte) []byte {
	if !bytes.HasPrefix(data, []byte("<?xml")) {
		return data
	}
	end := bytes.Index(data, []byte("?>"))
	if end < 0 {
		return data
	}
	decl := string(data[:end])
	for _, label := range []string{"UTF-16LE", "UTF-16BE", "UTF-16", "utf-16le", "utf-16be", "utf-16"} {
		if strings.Contains(decl, label) {
			decl = strings.Replace(decl, label, "UTF-8", 1)
			return append([]byte(decl), data[end:]...)
		}
	}
	return data
}

// xpart is a part held as a tree. An edited one is written from the tree.
type xpart struct {
	part *opc.Part
	doc  *markup.Document
}

func (x *xpart) root() markup.Node { return x.doc.Root() }

// touch makes the part be written from the tree.
func (x *xpart) touch() { x.part.SetSource(x) }

// WriteTo writes the tree.
func (x *xpart) WriteTo(w io.Writer) (int64, error) { return x.doc.WriteTo(w) }

// unescape decodes the references in the value of an attribute.
func unescape(raw []byte) string {
	if bytes.IndexByte(raw, '&') < 0 && !bytes.ContainsAny(raw, "\t\r\n") {
		return string(raw)
	}
	s := string(raw)
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\t', '\r', '\n':
			b.WriteByte(' ')
			continue
		case '&':
		default:
			b.WriteByte(c)
			continue
		}
		end := strings.IndexByte(s[i:], ';')
		if end < 0 {
			b.WriteByte(c)
			continue
		}
		switch name := s[i+1 : i+end]; name {
		case "amp":
			b.WriteByte('&')
		case "lt":
			b.WriteByte('<')
		case "gt":
			b.WriteByte('>')
		case "quot":
			b.WriteByte('"')
		case "apos":
			b.WriteByte('\'')
		default:
			num, base := strings.TrimPrefix(name, "#"), 10
			if h, ok := strings.CutPrefix(num, "x"); ok {
				num, base = h, 16
			}
			if r, err := strconv.ParseUint(num, base, 32); err == nil {
				b.WriteRune(rune(r))
			}
		}
		i += end
	}
	return b.String()
}
