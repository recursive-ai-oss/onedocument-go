package xlsb

import (
	"bytes"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// -- colours and fonts

// color appends the BrtColor (2.4.337) a color element stands for; a zero
// node is no colour.
func (b *body) color(n markup.Node) {
	if n.IsZero() {
		b.u32(0, 0)
		return
	}
	tint := int(math.Round(max(-1, min(1, attrFloat(n, "tint", 0))) * 32767))
	kind, index, rgb := 0x01, 0, []byte{0, 0, 0, 0}
	if v := attr(n, "rgb"); v != "" {
		argb, err := strconv.ParseUint(v, 16, 32)
		if err == nil {
			if len(v) <= 6 {
				argb |= 0xFF000000
			}
			kind, index = 0x05, 0xFF
			rgb = []byte{byte(argb >> 16), byte(argb >> 8), byte(argb), byte(argb >> 24)}
		}
	} else if v := attr(n, "theme"); v != "" {
		kind, index, rgb = 0x07, attrInt(n, "theme", 0), []byte{0, 0, 0, 0xFF}
	} else if v := attr(n, "indexed"); v != "" {
		kind, index, rgb = 0x03, attrInt(n, "indexed", 0), []byte{0, 0, 0, 0xFF}
	}
	b.u8(kind, index)
	b.u16(tint)
	*b = append(*b, rgb...)
}

// enabled reports whether a toggle child such as b is present and on.
func enabled(n markup.Node, name string) bool {
	c := child(n, name)
	if c.IsZero() {
		return false
	}
	return attrBool(c, "val", true)
}

func val(n markup.Node, name string) string { return attr(child(n, name), "val") }

func underlineNumber(n markup.Node) int {
	u := child(n, "u")
	if u.IsZero() {
		return 0
	}
	name := attr(u, "val")
	for k, v := range underlines {
		if v == name {
			return k
		}
	}
	if name == "none" {
		return 0
	}
	return 1
}

// fontBody encodes a font or rPr element as a BrtFont.
func fontBody(n markup.Node) body {
	var b body
	flags := 0
	for _, e := range [...]struct {
		mask int
		name string
	}{{0x02, "i"}, {0x08, "strike"}, {0x10, "outline"}, {0x20, "shadow"}, {0x40, "condense"}, {0x80, "extend"}} {
		if enabled(n, e.name) {
			flags |= e.mask
		}
	}
	weight := 400
	if enabled(n, "b") {
		weight = 700
	}
	name := val(n, "name")
	if name == "" {
		name = val(n, "rFont")
	}
	if name == "" {
		name = "Calibri"
	}
	b.u16(int(math.Round(attrFloat(child(n, "sz"), "val", 11)*20)), flags, weight, max(0, numberOf(scripts, val(n, "vertAlign"), 0)))
	b.u8(underlineNumber(n), attrInt(child(n, "family"), "val", 0), attrInt(child(n, "charset"), "val", 1), 0)
	b.color(child(n, "color"))
	b.u8(numberOf(schemes, val(n, "scheme"), 0))
	b.wide(name)
	return b
}

// -- strings

// rich encodes the content of an si, is or text element as a RichStr
// ([MS-XLSB] 2.5.122). With runs set, the string has at least one run, as
// comments require.
func (e *exporter) rich(n markup.Node, runs bool) body {
	var text []uint16
	type run struct{ at, font int }
	var list []run
	var phonetic []uint16
	type ph struct{ first, base, length int }
	var phs []ph
	if !n.IsZero() {
		for c := range n.Elements() {
			switch {
			case c.Is(nsMain, "t"):
				text = append(text, utf16.Encode([]rune(unescape(c.Text())))...)
			case c.Is(nsMain, "r"):
				at := len(text)
				if pr := child(c, "rPr"); !pr.IsZero() {
					if font, ok := e.styles.font(fontBody(pr)); ok {
						list = append(list, run{at, font})
					}
				} else if len(list) > 0 {
					list = append(list, run{at, 0})
				}
				text = append(text, utf16.Encode([]rune(unescape(child(c, "t").Text())))...)
			case c.Is(nsMain, "rPh"):
				base := attrInt(c, "sb", 0)
				phs = append(phs, ph{len(phonetic), base, max(0, attrInt(c, "eb", base)-base)})
				phonetic = append(phonetic, utf16.Encode([]rune(unescape(child(c, "t").Text())))...)
			}
		}
	}
	if runs && len(list) == 0 {
		list = []run{{0, 0}}
	}
	var b body
	bits := 0
	if len(list) > 0 {
		bits |= 1
	}
	if len(phs) > 0 {
		bits |= 2
	}
	b.u8(bits)
	b.u32(len(text))
	for _, u := range text {
		b.u16(int(u))
	}
	if len(list) > 0 {
		b.u32(len(list))
		for _, r := range list {
			b.u16(r.at, r.font)
		}
	}
	if len(phs) > 0 {
		pr := child(n, "phoneticPr")
		b.u32(len(phonetic))
		for _, u := range phonetic {
			b.u16(int(u))
		}
		b.u32(len(phs))
		settings := numberOf(phoneticTypes, attr(pr, "type"), 1) | numberOf(phoneticAlign, attr(pr, "alignment"), 1)<<2
		for _, p := range phs {
			b.u16(p.first, p.base, p.length, attrInt(pr, "fontId", 0), settings)
		}
	}
	return b
}

func (e *exporter) sharedStrings(root markup.Node) records {
	items := children(root, "si")
	var r records
	var head body
	head.u32(len(items), len(items))
	r.put(rtBeginSst, head)
	for _, si := range items {
		r.put(rtSSTItem, e.rich(si, false))
	}
	r.add(rtEndSst)
	return r
}

// -- styles

type styleTable struct {
	root  markup.Node
	fonts [][]byte
	// added is set when rich text needed fonts the table did not have.
	added bool
}

func (s *styleTable) font(b body) (int, bool) {
	if s.root.IsZero() {
		return 0, false
	}
	if i := slices.IndexFunc(s.fonts, func(f []byte) bool { return bytes.Equal(f, b) }); i >= 0 {
		return i, true
	}
	if len(s.fonts) >= 0xFFFF {
		return 0, false
	}
	s.fonts = append(s.fonts, b)
	s.added = true
	return len(s.fonts) - 1, true
}

func (e *exporter) readStyles(p *opc.Part) error {
	root, err := e.parse(p)
	if err != nil {
		return err
	}
	e.styles.root = root
	for _, f := range children(child(root, "fonts"), "font") {
		e.styles.fonts = append(e.styles.fonts, fontBody(f))
	}
	for _, name := range [...]string{"tableStyles", "extLst"} {
		if n := child(root, name); !n.IsZero() && !n.FirstElement().IsZero() {
			e.lose("xlsb."+strings.ToLower(name), p.Name(), "", "custom table styles and style extensions are not written")
		}
	}
	return nil
}

func block(r *records, begin, end int, items []body, typ int) {
	if len(items) == 0 {
		return
	}
	var b body
	b.u32(len(items))
	r.put(begin, b)
	for _, item := range items {
		r.put(typ, item)
	}
	r.add(end)
}

func fillBody(n markup.Node) body {
	var b body
	if g := child(n, "gradientFill"); !g.IsZero() {
		kind := 0
		if attr(g, "type") == "path" {
			kind = 1
		}
		b.u32(0x28)
		b.color(markup.Node{})
		b.color(markup.Node{})
		b.u32(kind)
		for _, name := range [...]string{"degree", "left", "right", "top", "bottom"} {
			b.f64(attrFloat(g, name, 0))
		}
		stops := children(g, "stop")
		b.u32(len(stops))
		for _, s := range stops {
			b.color(child(s, "color"))
			b.f64(attrFloat(s, "position", 0))
		}
		return b
	}
	p := child(n, "patternFill")
	b.u32(numberOf(fillPatterns, attr(p, "patternType"), 0))
	b.color(child(p, "fgColor"))
	b.color(child(p, "bgColor"))
	b.u32(0)
	b.f64(0, 0, 0, 0, 0)
	b.u32(0)
	return b
}

func borderSide(n markup.Node, name, other string) markup.Node {
	s := child(n, name)
	if s.IsZero() && other != "" {
		s = child(n, other)
	}
	return s
}

func borderBody(n markup.Node) body {
	var b body
	bits := 0
	if attrBool(n, "diagonalDown", false) {
		bits |= 1
	}
	if attrBool(n, "diagonalUp", false) {
		bits |= 2
	}
	b.u8(bits)
	// Strict files call left and right start and end.
	for _, s := range [...]markup.Node{child(n, "top"), child(n, "bottom"), borderSide(n, "left", "start"),
		borderSide(n, "right", "end"), child(n, "diagonal")} {
		b.u8(numberOf(borderStyles, attr(s, "style"), 0), 0)
		b.color(child(s, "color"))
	}
	return b
}

func xfBody(n markup.Node, parent int, dropped map[int]bool) body {
	a, p := child(n, "alignment"), child(n, "protection")
	flags := numberOf(horizontals, attr(a, "horizontal"), 0) | numberOf(verticals, attr(a, "vertical"), 2)<<3 |
		(attrInt(a, "readingOrder", 0)&3)<<10
	for _, e := range [...]struct {
		n    markup.Node
		name string
		def  bool
		mask int
	}{{a, "wrapText", false, 0x40}, {a, "justifyLastLine", false, 0x80}, {a, "shrinkToFit", false, 0x100},
		{p, "locked", true, 0x1000}, {p, "hidden", false, 0x2000}, {n, "pivotButton", false, 0x4000},
		{n, "quotePrefix", false, 0x8000}} {
		if attrBool(e.n, e.name, e.def) {
			flags |= e.mask
		}
	}
	used := 0
	for i, name := range applyAttributes {
		// A cell format says which parts it applies; a style's, which it
		// does not.
		if _, ok := n.Attr("", name); ok && attrBool(n, name, false) == (parent != 0xFFFF) {
			used |= 1 << i
		}
	}
	var b body
	format := attrInt(n, "numFmtId", 0)
	if dropped[format] {
		format = 0
	}
	b.u16(parent, format, attrInt(n, "fontId", 0), attrInt(n, "fillId", 0), attrInt(n, "borderId", 0))
	b.u8(attrInt(a, "textRotation", 0), min(attrInt(a, "indent", 0), 250))
	b.u16(flags, used)
	return b
}

func (e *exporter) dxfBody(part string, n markup.Node) body {
	var props []body
	prop := func(kind int, data ...byte) {
		var p body
		p.u16(kind, len(data)+4)
		props = append(props, append(p, data...))
	}
	color := func(c markup.Node) []byte {
		var b body
		b.color(c)
		return b
	}
	on := func(b bool) byte {
		if b {
			return 1
		}
		return 0
	}
	if fill := child(child(n, "fill"), "patternFill"); !fill.IsZero() {
		if v := attr(fill, "patternType"); v != "" {
			prop(propPattern, byte(numberOf(fillPatterns, v, 0)))
		}
		if c := child(fill, "fgColor"); !c.IsZero() {
			prop(propForeColor, color(c)...)
		}
		if c := child(fill, "bgColor"); !c.IsZero() {
			prop(propBackColor, color(c)...)
		}
	}
	if font := child(n, "font"); !font.IsZero() {
		for c := range font.Elements() {
			switch c.LocalName() {
			case "color":
				prop(propTextColor, color(c)...)
			case "b":
				if attrBool(c, "val", true) {
					prop(propBold, 0xBC, 0x02)
				} else {
					prop(propBold, 0x90, 0x01)
				}
			case "i":
				prop(propItalic, on(attrBool(c, "val", true)))
			case "strike":
				prop(propStrike, on(attrBool(c, "val", true)))
			case "u":
				prop(propUnderline, byte(underlineNumber(font)))
			case "vertAlign":
				prop(propScript, byte(max(0, numberOf(scripts, attr(c, "val"), 0))))
			case "sz":
				var v body
				v.u32(int(math.Round(attrFloat(c, "val", 11) * 20)))
				prop(propSize, v...)
			case "name":
				var v body
				u := utf16.Encode([]rune(attr(c, "val")))
				v.u16(len(u))
				for _, x := range u {
					v.u16(int(x))
				}
				prop(propFontName, v...)
			}
		}
	}
	if border := child(n, "border"); !border.IsZero() {
		for _, e := range [...]struct {
			kind        int
			name, other string
		}{{propTop, "top", ""}, {propBottom, "bottom", ""}, {propLeft, "left", "start"}, {propRight, "right", "end"},
			{propDiagonal, "diagonal", ""}, {propVertical, "vertical", ""}, {propHorizontal, "horizontal", ""}} {
			if s := borderSide(border, e.name, e.other); !s.IsZero() {
				data := body(color(child(s, "color")))
				data.u16(numberOf(borderStyles, attr(s, "style"), 0))
				prop(e.kind, data...)
			}
		}
		if attrBool(border, "diagonalUp", false) {
			prop(propDiagUp, 1)
		}
		if attrBool(border, "diagonalDown", false) {
			prop(propDiagDown, 1)
		}
	}
	if a := child(n, "alignment"); !a.IsZero() {
		if v := attr(a, "horizontal"); v != "" {
			prop(propHAlign, byte(numberOf(horizontals, v, 0)))
		}
		if v := attr(a, "vertical"); v != "" {
			prop(propVAlign, byte(numberOf(verticals, v, 2)))
		}
		for _, e := range [...]struct {
			kind int
			name string
		}{{propRotation, "textRotation"}, {propReading, "readingOrder"}} {
			if attr(a, e.name) != "" {
				prop(e.kind, byte(attrInt(a, e.name, 0)))
			}
		}
		if attr(a, "wrapText") != "" {
			prop(propWrap, on(attrBool(a, "wrapText", false)))
		}
		if attr(a, "shrinkToFit") != "" {
			prop(propShrink, on(attrBool(a, "shrinkToFit", false)))
		}
		if attr(a, "indent") != "" {
			v := attrInt(a, "indent", 0)
			prop(propIndent, byte(v), byte(v>>8))
		}
	}
	if num := child(n, "numFmt"); !num.IsZero() && e.formatFits(part, unescape(attr(num, "formatCode"))) {
		u := utf16.Encode([]rune(unescape(attr(num, "formatCode"))))
		// A count and the characters, with no byte of flags between them:
		// with one, Excel shows ######## (seen in Excel 16.0).
		var data body
		data.u16(len(u))
		for _, x := range u {
			data.u16(int(x))
		}
		prop(propFormat, data...)
		id := attrInt(num, "numFmtId", 0)
		prop(propFormatID, byte(id), byte(id>>8))
	}
	if p := child(n, "protection"); !p.IsZero() {
		if attr(p, "locked") != "" {
			prop(propLocked, on(attrBool(p, "locked", true)))
		}
		if attr(p, "hidden") != "" {
			prop(propHidden, on(attrBool(p, "hidden", false)))
		}
	}
	var b body
	b.u16(0, 0, len(props))
	for _, p := range props {
		b = append(b, p...)
	}
	return b
}

// formatFits reports whether a number format record can hold the code, and
// records the loss when it cannot ([MS-XLSB] BrtFmt): a code cut short would be
// another format.
func (e *exporter) formatFits(part, code string) bool {
	if limits.FormatFits(code, limits.BinaryNumberFormatLength) {
		return true
	}
	e.lose("xlsb.number-format", part, "", "a number format code of more than 255 characters is left out")
	return false
}

func (e *exporter) writeStyles(part string) records {
	root := e.styles.root
	var r records
	r.add(rtBeginStyleSheet)
	var items []body
	// The formats left out: what uses one of them gets General.
	dropped := map[int]bool{}
	for _, f := range children(child(root, "numFmts"), "numFmt") {
		id, code := attrInt(f, "numFmtId", 0), unescape(attr(f, "formatCode"))
		if !e.formatFits(part, code) {
			dropped[id] = true
			continue
		}
		var b body
		b.u16(id)
		b.wide(code)
		items = append(items, b)
	}
	block(&r, rtBeginFmts, rtEndFmts, items, rtFmt)
	items = items[:0]
	for _, f := range e.styles.fonts {
		items = append(items, f)
	}
	block(&r, rtBeginFonts, rtEndFonts, items, rtFont)
	items = nil
	for _, f := range children(child(root, "fills"), "fill") {
		items = append(items, fillBody(f))
	}
	block(&r, rtBeginFills, rtEndFills, items, rtFill)
	items = nil
	for _, f := range children(child(root, "borders"), "border") {
		items = append(items, borderBody(f))
	}
	block(&r, rtBeginBorders, rtEndBorders, items, rtBorder)
	items = nil
	for _, x := range children(child(root, "cellStyleXfs"), "xf") {
		items = append(items, xfBody(x, 0xFFFF, dropped))
	}
	block(&r, rtBeginStyleXFs, rtEndStyleXFs, items, rtXF)
	items = nil
	for _, x := range children(child(root, "cellXfs"), "xf") {
		items = append(items, xfBody(x, attrInt(x, "xfId", 0), dropped))
	}
	block(&r, rtBeginCellXFs, rtEndCellXFs, items, rtXF)
	items = nil
	for _, s := range children(child(root, "cellStyles"), "cellStyle") {
		var b body
		bits := 0
		if attr(s, "builtinId") != "" {
			bits |= 1
		}
		if attrBool(s, "hidden", false) {
			bits |= 2
		}
		if attrBool(s, "customBuiltin", false) {
			bits |= 4
		}
		b.u32(attrInt(s, "xfId", 0))
		b.u16(bits)
		b.u8(attrInt(s, "builtinId", 0), attrInt(s, "iLevel", 0))
		b.wide(unescape(attr(s, "name")))
		items = append(items, b)
	}
	block(&r, rtBeginStyles, rtEndStyles, items, rtStyle)
	items = nil
	for _, d := range children(child(root, "dxfs"), "dxf") {
		items = append(items, e.dxfBody(part, d))
	}
	block(&r, rtBeginDXFs, rtEndDXFs, items, rtDXF)
	if palette := children(child(child(root, "colors"), "indexedColors"), "rgbColor"); len(palette) > 0 {
		r.add(rtBeginPalette)
		items = nil
		for _, c := range palette {
			v, _ := strconv.ParseUint(attr(c, "rgb"), 16, 32)
			items = append(items, body{byte(v >> 16), byte(v >> 8), byte(v), 0xFF})
		}
		block(&r, rtBeginIndexed, rtEndIndexed, items, rtIndexedColor)
		r.add(rtEndPalette)
	}
	r.add(rtEndStyleSheet)
	return r
}

// -- tables

type tableDef struct {
	id, sheet  int
	name       string
	columns    []string
	ref        rfx
	headerRows int
	part       *opc.Part
}

func parseRFX(s string) (rfx, bool) {
	g, err := spreadsheet.ParseRange(s)
	if err != nil {
		return rfx{}, false
	}
	return rfx{g.From.Row - 1, g.To.Row - 1, g.From.Column - 1, g.To.Column - 1}, true
}

func (e *exporter) readTables() error {
	for i, s := range e.sheets {
		if s.part == nil {
			continue
		}
		rels, err := s.part.Relationships()
		if err != nil {
			continue
		}
		for rel := range rels.All() {
			p := rels.Part(rel)
			if p == nil {
				continue
			}
			if kind, _ := xmlKind(p.ContentType()); kind != kindTable {
				continue
			}
			root, err := e.parse(p)
			if err != nil {
				return err
			}
			t := &tableDef{id: attrInt(root, "id", 0), sheet: i, name: attr(root, "displayName"), part: p,
				headerRows: attrInt(root, "headerRowCount", 1)}
			t.ref, _ = parseRFX(attr(root, "ref"))
			for _, c := range children(child(root, "tableColumns"), "tableColumn") {
				t.columns = append(t.columns, unescape(attr(c, "name")))
			}
			e.tables = append(e.tables, t)
		}
	}
	return nil
}

func dxfNumber(n markup.Node, name string) int { return attrInt(n, name, 0xFFFFFFFF) }

func (e *exporter) tablePart(p *opc.Part, root markup.Node) records {
	for _, t := range e.tables {
		if t.part == p {
			e.table, e.current = t, t.sheet
		}
	}
	ref, _ := parseRFX(attr(root, "ref"))
	headerRows, totals := attrInt(root, "headerRowCount", 1), attrInt(root, "totalsRowCount", 0)
	flags := 0
	if totals > 0 || attrBool(root, "totalsRowShown", true) {
		flags = 1
	}
	var r records
	var b body
	b.rfx(ref)
	b.u32(numberOf([]string{"worksheet", "", "xml", "queryTable"}, attr(root, "tableType"), 0), attrInt(root, "id", 0),
		headerRows, totals, flags)
	for _, name := range [...]string{"headerRowDxfId", "dataDxfId", "totalsRowDxfId", "headerRowBorderDxfId",
		"tableBorderDxfId", "totalsRowBorderDxfId"} {
		b.u32(dxfNumber(root, name))
	}
	b.u32(attrInt(root, "connectionId", 0))
	for _, name := range [...]string{"name", "displayName", "comment", "headerRowCellStyle", "dataCellStyle", "totalsRowCellStyle"} {
		b.nullable(unescape(attr(root, name)))
	}
	r.put(rtBeginList, b)
	r = append(r, e.autoFilter(child(root, "autoFilter"), p.Name())...)
	columns := children(child(root, "tableColumns"), "tableColumn")
	var head body
	head.u32(len(columns))
	r.put(rtBeginListCols, head)
	for i, c := range columns {
		var b body
		b.u32(attrInt(c, "id", i+1), numberOf(totalsRowFuncs, attr(c, "totalsRowFunction"), 0),
			dxfNumber(c, "headerRowDxfId"), dxfNumber(c, "dataDxfId"), dxfNumber(c, "totalsRowDxfId"), attrInt(c, "queryTableFieldId", 0))
		for _, name := range [...]string{"uniqueName", "name", "totalsRowLabel"} {
			b.nullable(unescape(attr(c, name)))
		}
		for range 3 {
			b.nullable("")
		}
		r.put(rtBeginListCol, b)
		for _, f := range [...]struct {
			element string
			typ     int
			row     int
		}{{"calculatedColumnFormula", rtListCCFmla, ref.r1 + headerRows}, {"totalsRowFormula", rtListTrFmla, ref.r2}} {
			n := child(c, f.element)
			if n.IsZero() {
				continue
			}
			rgce, extra, err := e.tokens(unescape(n.Text()), tokens.CellUse, f.row, ref.c1+i)
			if err != nil {
				e.lose("xlsb.formula", p.Name(), "", "a table formula is not written: "+err.Error())
				continue
			}
			var b body
			if attrBool(n, "array", false) {
				b.u8(1)
			} else {
				b.u8(0)
			}
			b.parsed(rgce, extra)
			r.put(f.typ, b)
		}
		r.add(rtEndListCol)
	}
	r.add(rtEndListCols)
	if s := child(root, "tableStyleInfo"); !s.IsZero() {
		bits := 0
		for i, name := range [...]string{"showFirstColumn", "showLastColumn", "showRowStripes", "showColumnStripes"} {
			if attrBool(s, name, false) {
				bits |= 1 << i
			}
		}
		var b body
		b.u16(bits)
		b.nullable(attr(s, "name"))
		r.put(rtTableStyle, b)
	}
	r.add(rtEndList)
	return r
}

// -- comments, chart sheets and links

func (e *exporter) comments(root markup.Node) records {
	var r records
	r.add(rtBeginComments)
	r.add(rtBeginAuthors)
	for _, a := range children(child(root, "authors"), "author") {
		var b body
		b.wide(unescape(a.Text()))
		r.put(rtCommentAuthor, b)
	}
	r.add(rtEndAuthors)
	r.add(rtBeginComList)
	for _, c := range children(child(root, "commentList"), "comment") {
		ref, ok := parseRFX(attr(c, "ref"))
		if !ok {
			e.loss.Add("xlsb.comment", diag.Omitted, diag.Location{Cell: attr(c, "ref")}, "a comment has no cell")
			continue
		}
		var b body
		b.u32(attrInt(c, "authorId", 0))
		b.rfx(ref)
		b = append(b, make([]byte, 16)...)
		r.put(rtBeginComment, b)
		r.put(rtCommentText, e.rich(child(c, "text"), true))
		r.add(rtEndComment)
	}
	r.add(rtEndComList)
	r.add(rtEndComments)
	return r
}

func margins(n markup.Node) body {
	var b body
	for _, name := range [...]string{"left", "right", "top", "bottom", "header", "footer"} {
		b.f64(attrFloat(n, name, 0))
	}
	return b
}

func relRecord(r *records, typ int, n markup.Node) {
	if n.IsZero() {
		return
	}
	var b body
	b.wide(relID(n))
	r.put(typ, b)
}

func (e *exporter) chartsheet(p *opc.Part, root markup.Node) records {
	var r records
	r.add(rtBeginSheet)
	if views := children(child(root, "sheetViews"), "sheetView"); len(views) > 0 {
		r.add(rtBeginCsViews)
		for _, v := range views {
			var b body
			flags := 0
			if attrBool(v, "tabSelected", false) {
				flags = 1
			}
			b.u16(flags)
			b.u32(attrInt(v, "zoomScale", 100), attrInt(v, "workbookViewId", 0))
			r.put(rtBeginCsView, b)
			r.add(rtEndCsView)
		}
		r.add(rtEndCsViews)
	}
	if m := child(root, "pageMargins"); !m.IsZero() {
		r.put(rtMargins, margins(m))
	}
	relRecord(&r, rtDrawing, child(root, "drawing"))
	relRecord(&r, rtLegacyDrawing, child(root, "legacyDrawing"))
	for c := range root.Elements() {
		switch name := c.LocalName(); name {
		case "sheetViews", "pageMargins", "drawing", "legacyDrawing", "sheetPr":
		default:
			e.lose("xlsb."+strings.ToLower(name), p.Name(), "", "the chart sheet's "+name+" is not written")
		}
	}
	r.add(rtEndSheet)
	return r
}

func (e *exporter) externalLink(p *opc.Part, root markup.Node) records {
	link := child(root, "externalBook")
	var r records
	if link.IsZero() {
		e.lose("xlsb.external-link", p.Name(), "", "DDE and OLE links are not written")
	}
	var b body
	b.u16(0)
	b.wide(relID(link))
	b.nullable("")
	r.put(rtBeginSupBook, b)
	sheets := children(child(link, "sheetNames"), "sheetName")
	var tabs body
	tabs.u32(len(sheets))
	for _, s := range sheets {
		tabs.wide(attr(s, "val"))
	}
	r.put(rtSupTabs, tabs)
	for _, n := range children(child(link, "definedNames"), "definedName") {
		var b body
		b.wide(attr(n, "name"))
		r.put(rtSupNameStart, b)
		r.add(587)
	}
	for _, data := range children(child(link, "sheetDataSet"), "sheetData") {
		var b body
		b.u32(attrInt(data, "sheetId", 0))
		b.u8(0)
		r.put(363, b)
		for _, row := range children(data, "row") {
			var b body
			b.u32(attrInt(row, "r", 1) - 1)
			r.put(366, b)
			for _, c := range children(row, "cell") {
				ref, ok := parseRFX(attr(c, "r"))
				if !ok {
					continue
				}
				var b body
				b.u32(ref.c1)
				v := child(c, "v")
				switch text := v.Text; {
				case v.IsZero():
					r.put(367, b)
				case attr(c, "t") == "b":
					b.u8(boolInt(text() == "1"))
					r.put(369, b)
				case attr(c, "t") == "e":
					code, _ := errorCode(text())
					b.u8(int(code))
					r.put(370, b)
				case attr(c, "t") == "str":
					b.wide(unescape(text()))
					r.put(371, b)
				default:
					x, _ := strconv.ParseFloat(text(), 64)
					b.f64(x)
					r.put(368, b)
				}
			}
		}
		r.add(364)
	}
	r.add(rtEndSupBook)
	return r
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// errorCode returns the byte of an error value, and false for one the format
// cannot hold, which becomes #VALUE!.
func errorCode(text string) (byte, bool) {
	for c := calc.ErrorNull; c <= calc.ErrorExternal; c++ {
		if c.String() == text {
			return tokens.ErrorByte(c)
		}
	}
	return 0x0F, false
}
