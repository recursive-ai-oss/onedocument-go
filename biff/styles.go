package biff

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// fontRecord is a Font record ([MS-XLS] 2.4.122).
type fontRecord struct {
	name                  string
	height, color, weight int // height in twips; color an index of the palette
	italic, strike        bool
	outline, shadow       bool
	vertical, underline   int
	family, charset       int
}

// xfRecord is a cell or style format ([MS-XLS] 2.4.353).
type xfRecord struct {
	font, format             int
	parent                   int
	style, locked, hidden    bool
	quote                    bool
	horizontal, vertical     int
	wrap, shrink, justify    bool
	rotation, indent, order  int
	border                   [5]borderRecord // left, right, top, bottom, diagonal
	diagonalDown, diagonalUp bool
	pattern, fore, back      int
	// ext holds, by the type of an XFExt property, the attributes of a
	// colour that stands for the one the record names.
	ext map[int][]string
}

type borderRecord struct{ style, color int }

type styleRecord struct {
	xf, builtin, level int
	name               string
}

// noColor is a colour index that stands for no colour of its own.
const noColor = 0x7FFF

// defaultPalette holds the colours of the indexes 8 to 63 of a workbook
// without a Palette record ([MS-XLS] 2.5.161).
var defaultPalette = [56]uint32{
	0x000000, 0xFFFFFF, 0xFF0000, 0x00FF00, 0x0000FF, 0xFFFF00, 0xFF00FF, 0x00FFFF,
	0x800000, 0x008000, 0x000080, 0x808000, 0x800080, 0x008080, 0xC0C0C0, 0x808080,
	0x9999FF, 0x993366, 0xFFFFCC, 0xCCFFFF, 0x660066, 0xFF8080, 0x0066CC, 0xCCCCFF,
	0x000080, 0xFF00FF, 0xFFFF00, 0x00FFFF, 0x800080, 0x800000, 0x008080, 0x0000FF,
	0x00CCFF, 0xCCFFFF, 0xCCFFCC, 0xFFFF99, 0x99CCFF, 0xFF99CC, 0xCC99FF, 0xFFCC99,
	0x3366FF, 0x33CCCC, 0x99CC00, 0xFFCC00, 0xFF9900, 0xFF6600, 0x666699, 0x969696,
	0x003366, 0x339966, 0x003300, 0x333300, 0x993300, 0x993366, 0x333399, 0x333333,
}

// rgb is the colour of an index: false for the colours of the system and the
// automatic colour.
func (b *book) rgb(index int) (string, bool) {
	var v uint32
	switch {
	case index >= 0 && index < 8:
		v = defaultPalette[index]
	case index >= 8 && index < 64:
		if index-8 < len(b.palette) {
			v = b.palette[index-8]
		} else {
			v = defaultPalette[index-8]
		}
	default:
		return "", false
	}
	return fmt.Sprintf("FF%06X", v), true
}

func (b *book) color(w *xmlWriter, element string, index int) {
	if rgb, ok := b.rgb(index); ok {
		w.empty(element, "rgb", rgb)
	}
}

// fontAt returns the font of an index: there is no font 4 ([MS-XLS] 2.5.129).
func (b *book) fontAt(index int) int {
	if index > 4 {
		index--
	}
	if index < 0 || index >= len(b.fonts) {
		return 0
	}
	return index
}

var underlines = map[int]string{1: "single", 2: "double", 0x21: "singleAccounting", 0x22: "doubleAccounting"}

// writeFont writes the properties of a font; name is the element of its name,
// which differs between a font and a run.
func (b *book) writeFont(w *xmlWriter, font fontRecord, name string) {
	if font.weight >= 600 {
		w.empty("b")
	}
	for _, p := range []struct {
		on      bool
		element string
	}{{font.italic, "i"}, {font.strike, "strike"}, {font.outline, "outline"}, {font.shadow, "shadow"}} {
		if p.on {
			w.empty(p.element)
		}
	}
	if u := underlines[font.underline]; u != "" {
		w.empty("u", "val", u)
	}
	switch font.vertical {
	case 1:
		w.empty("vertAlign", "val", "superscript")
	case 2:
		w.empty("vertAlign", "val", "subscript")
	}
	if font.height > 0 {
		w.empty("sz", "val", num(float64(font.height)/20))
	}
	b.color(w, "color", font.color)
	if font.name != "" {
		w.empty(name, "val", font.name)
	}
	if font.family > 0 && font.family <= 5 {
		w.empty("family", "val", itoa(font.family))
	}
	if font.charset > 1 {
		w.empty("charset", "val", itoa(font.charset))
	}
}

var (
	horizontals = []string{"", "left", "center", "right", "fill", "justify", "centerContinuous", "distributed"}
	verticals   = []string{"top", "center", "", "justify", "distributed"}
	patterns    = []string{"none", "solid", "mediumGray", "darkGray", "lightGray", "darkHorizontal", "darkVertical",
		"darkDown", "darkUp", "darkGrid", "darkTrellis", "lightHorizontal", "lightVertical", "lightDown", "lightUp",
		"lightGrid", "lightTrellis", "gray125", "gray0625"}
	borderStyles = []string{"", "thin", "medium", "dashed", "dotted", "thick", "double", "hair", "mediumDashed",
		"dashDot", "mediumDashDot", "dashDotDot", "mediumDashDotDot", "slantDashDot"}
)

func nameAt(list []string, i int) string {
	if i >= 0 && i < len(list) {
		return list[i]
	}
	return ""
}

func (b *book) writeBorder(w *xmlWriter, name string, l borderRecord, ext []string) {
	style := nameAt(borderStyles, l.style)
	if style == "" {
		w.empty(name)
		return
	}
	w.open(name, "style", style)
	b.extColor(w, "color", ext, l.color)
	w.close(name)
}

// table gathers distinct elements of the style sheet.
type table struct {
	list  []string
	index map[string]int
}

func (t *table) id(x string) int {
	if i, ok := t.index[x]; ok {
		return i
	}
	if t.index == nil {
		t.index = map[string]int{}
	}
	t.index[x] = len(t.list)
	t.list = append(t.list, x)
	return len(t.list) - 1
}

func (w *xmlWriter) list(name string, items []string) {
	if len(items) == 0 {
		return
	}
	w.open(name, "count", itoa(len(items)))
	for _, x := range items {
		w.b = append(w.b, x...)
	}
	w.close(name)
}

// styleSheet writes styles.xml and fills b.cellStyle, which gives the cell
// format of each XF index.
func (b *book) styleSheet() []byte {
	var fills, borders table
	fills.id(`<fill><patternFill patternType="none"/></fill>`)
	fills.id(`<fill><patternFill patternType="gray125"/></fill>`)
	borders.id(`<border><left/><right/><top/><bottom/><diagonal/></border>`)

	var fonts []string
	for _, font := range b.fonts {
		var w xmlWriter
		w.open("font")
		b.writeFont(&w, font, "name")
		w.close("font")
		fonts = append(fonts, string(w.b))
	}
	if len(fonts) == 0 {
		fonts = []string{`<font><sz val="10"/><name val="Arial"/></font>`}
	}

	xf := func(x *xfRecord, parent int) string {
		var fill, border xmlWriter
		fill.open("fill")
		fill.open("patternFill", "patternType", cmpOr(nameAt(patterns, x.pattern), "none"))
		if x.pattern > 0 {
			b.extColor(&fill, "fgColor", x.ext[extForeground], x.fore)
			b.extColor(&fill, "bgColor", x.ext[extBackground], x.back)
		}
		fill.close("patternFill")
		fill.close("fill")
		fillID := 0
		if x.pattern > 0 {
			fillID = fills.id(string(fill.b))
		}
		down, up := x.diagonalDown && x.border[4].style > 0, x.diagonalUp && x.border[4].style > 0
		border.open("border", "diagonalUp", flag(up), "diagonalDown", flag(down))
		for i, name := range []string{"left", "right", "top", "bottom"} {
			b.writeBorder(&border, name, x.border[i], x.ext[borderExtensions[i]])
		}
		diagonal := x.border[4]
		if !down && !up {
			diagonal = borderRecord{}
		}
		b.writeBorder(&border, "diagonal", diagonal, x.ext[borderExtensions[4]])
		border.close("border")
		borderID := 0
		if x.border != ([5]borderRecord{}) || len(x.ext) > 0 {
			borderID = borders.id(string(border.b))
		}

		fontID := b.fontAt(x.font)
		if c := x.ext[extText]; c != nil && fontID < len(b.fonts) {
			var f xmlWriter
			font := b.fonts[fontID]
			font.color = noColor
			f.open("font")
			b.writeFont(&f, font, "name")
			f.empty("color", c...)
			f.close("font")
			if fontID = slices.Index(fonts, string(f.b)); fontID < 0 {
				fontID = len(fonts)
				fonts = append(fonts, string(f.b))
			}
		}

		var w xmlWriter
		attrs := []string{"numFmtId", itoa(x.format), "fontId", itoa(fontID), "fillId", itoa(fillID), "borderId", itoa(borderID)}
		if parent >= 0 {
			attrs = append(attrs, "xfId", itoa(parent), "quotePrefix", flag(x.quote),
				"applyNumberFormat", "1", "applyFont", "1", "applyFill", "1", "applyBorder", "1",
				"applyAlignment", "1", "applyProtection", "1")
		}
		w.open("xf", attrs...)
		rotation := x.rotation
		if rotation > 180 && rotation != 255 {
			rotation = 0
		}
		order := x.order
		if order > 2 {
			order = 0
		}
		w.empty("alignment", "horizontal", nameAt(horizontals, x.horizontal), "vertical", nameAt(verticals, x.vertical),
			"wrapText", flag(x.wrap), "textRotation", opt(rotation, 0), "indent", opt(x.indent, 0),
			"shrinkToFit", flag(x.shrink), "justifyLastLine", flag(x.justify), "readingOrder", opt(order, 0))
		if !x.locked || x.hidden {
			w.empty("protection", "locked", bit(x.locked), "hidden", flag(x.hidden))
		}
		w.close("xf")
		return string(w.b)
	}

	// The style formats, then the cell formats. The cell format that cells have
	// when nothing else is said is number 15 ([MS-XLS] 2.4.353); it is the
	// first one here.
	var styleXfs, cellXfs []string
	styleIndex := map[int]int{}
	for i := range b.xfs {
		if b.xfs[i].style {
			styleIndex[i] = len(styleXfs)
			styleXfs = append(styleXfs, xf(&b.xfs[i], -1))
		}
	}
	if len(styleXfs) == 0 {
		styleXfs = []string{`<xf numFmtId="0" fontId="0" fillId="0" borderId="0"/>`}
	}
	b.cellStyle = make([]int, len(b.xfs))
	first := -1
	if len(b.xfs) > 15 && !b.xfs[15].style && b.version >= 5 {
		first = 15
	} else {
		for i := range b.xfs {
			if !b.xfs[i].style {
				first = i
				break
			}
		}
	}
	add := func(i int) {
		x := &b.xfs[i]
		b.cellStyle[i] = len(cellXfs)
		cellXfs = append(cellXfs, xf(x, styleIndex[x.parent]))
	}
	if first >= 0 {
		add(first)
	} else {
		cellXfs = []string{`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>`}
	}
	for i := range b.xfs {
		if i != first && !b.xfs[i].style {
			add(i)
		}
	}

	w := newXML("styleSheet")
	if len(b.formatOrder) > 0 {
		var formats []string
		for _, id := range b.formatOrder {
			var f xmlWriter
			f.empty("numFmt", "numFmtId", itoa(id), "formatCode", b.formats[id])
			formats = append(formats, string(f.b))
		}
		w.list("numFmts", formats)
	}
	w.list("fonts", fonts)
	w.list("fills", fills.list)
	w.list("borders", borders.list)
	w.list("cellStyleXfs", styleXfs)
	w.list("cellXfs", cellXfs)

	var styles []string
	seen := map[string]bool{}
	for _, s := range b.styles {
		id, ok := styleIndex[s.xf]
		if !ok {
			continue
		}
		name, builtin := s.name, ""
		if name == "" {
			builtin = itoa(s.builtin)
			name = builtinStyle(s.builtin, s.level)
		}
		if seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		var x xmlWriter
		level := ""
		if s.name == "" && (s.builtin == 1 || s.builtin == 2) {
			level = itoa(s.level)
		}
		x.empty("cellStyle", "name", name, "xfId", itoa(id), "builtinId", builtin, "iLevel", level)
		styles = append(styles, string(x.b))
	}
	w.list("cellStyles", styles)
	w.list("dxfs", b.dxfs)
	w.close("styleSheet")
	return w.b
}

func builtinStyle(id, level int) string {
	names := []string{"Normal", "RowLevel_", "ColLevel_", "Comma", "Currency", "Percent", "Comma [0]", "Currency [0]",
		"Hyperlink", "Followed Hyperlink"}
	switch {
	case id == 1 || id == 2:
		return names[id] + itoa(level+1)
	case id >= 0 && id < len(names):
		return names[id]
	}
	return "Style " + itoa(id)
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// -- the records of the style sheet

func (b *book) readFont(typ uint16, f *fields) {
	font := fontRecord{color: noColor}
	font.height = f.u16()
	flags := f.u16()
	font.italic, font.strike = flags&2 != 0, flags&8 != 0
	font.outline, font.shadow = flags&0x10 != 0, flags&0x20 != 0
	switch {
	case b.version >= 5:
		font.color = f.u16()
		font.weight = f.u16()
		font.vertical = f.u16()
		font.underline = f.u8()
		font.family = f.u8()
		font.charset = f.u8()
		f.skip(1)
	default:
		if flags&1 != 0 {
			font.weight = 700
		}
		if flags&4 != 0 {
			font.underline = 1
		}
		if typ == recFont34 {
			font.color = f.u16()
		}
	}
	font.name = b.str(f, 1)
	if len(b.fonts) < maxFonts {
		b.fonts = append(b.fonts, font)
	}
}

// readFormat reads a Format record ([MS-XLS] 2.4.126). BIFF2 to BIFF4 list all
// formats in order, the built-in ones included.
func (b *book) readFormat(f *fields) {
	var id int
	var code string
	switch {
	case b.version >= 5:
		id = f.u16()
		if b.version >= 8 {
			code = b.str(f, 2)
		} else {
			code = b.str(f, 1)
		}
	default:
		if b.version == 4 {
			f.skip(2)
		}
		code = b.str(f, 1)
		id = b.earlyFormats
		b.earlyFormats++
		if strings.EqualFold(code, "General") {
			b.formatMap[id] = 0
			return
		}
		b.formatMap[id] = 164 + id
		id += 164
	}
	if id < 0 || id > 0xFFFF || code == "" || len(b.formatOrder) >= maxXFs {
		return
	}
	if _, ok := b.formats[id]; !ok {
		b.formatOrder = append(b.formatOrder, id)
	}
	b.formats[id] = code
}

const (
	maxFonts = 4096
	maxXFs   = 65430
)

func (b *book) readXF(f *fields) {
	x := xfRecord{locked: true, vertical: 2, fore: noColor, back: noColor}
	for i := range x.border {
		x.border[i].color = noColor
	}
	protection := func(v int) {
		x.locked, x.hidden, x.style = v&1 != 0, v&2 != 0, v&4 != 0
	}
	align := func(v int) {
		x.horizontal, x.wrap = v&7, v&8 != 0
	}
	orientation := func(v int) {
		x.rotation = [4]int{0, 255, 90, 180}[v&3]
	}
	// The borders of BIFF3 and BIFF4 are four bytes: top, left, bottom, right.
	borders34 := func(v int) {
		for i, side := range []int{2, 0, 3, 1} {
			x.border[side] = borderRecord{v >> (8 * i) & 7, v >> (8*i + 3) & 31}
		}
	}
	area34 := func(v int) {
		x.pattern, x.fore, x.back = v&0x3F, v>>6&31, v>>11&31
	}
	switch b.version {
	case 8:
		x.font, x.format = f.u16(), f.u16()
		v := f.u16()
		protection(v)
		x.quote, x.parent = v&8 != 0, v>>4
		a := f.u8()
		align(a)
		x.vertical, x.justify = a>>4&7, a&0x80 != 0
		x.rotation = f.u8()
		c := f.u8()
		x.indent, x.shrink, x.order = c&15, c&0x10 != 0, c>>6
		f.skip(1)
		l := f.u32()
		for i := range 4 {
			x.border[i].style = l >> (4 * i) & 15
		}
		x.border[0].color, x.border[1].color = l>>16&0x7F, l>>23&0x7F
		x.diagonalDown, x.diagonalUp = l&(1<<30) != 0, l&(1<<31) != 0
		m := f.u32()
		x.border[2].color, x.border[3].color = m&0x7F, m>>7&0x7F
		x.border[4] = borderRecord{m >> 21 & 15, m >> 14 & 0x7F}
		x.pattern = m >> 26 & 0x3F
		n := f.u16()
		x.fore, x.back = n&0x7F, n>>7&0x7F
	case 5:
		x.font, x.format = f.u16(), f.u16()
		v := f.u16()
		protection(v)
		x.parent = v >> 4
		a := f.u8()
		align(a)
		x.vertical, x.justify = a>>4&7, a&0x80 != 0
		orientation(f.u8())
		area, l := f.u32(), f.u32()
		x.fore, x.back, x.pattern = area&0x7F, area>>7&0x7F, area>>16&0x3F
		x.border[3] = borderRecord{area >> 22 & 7, area >> 25 & 0x7F}
		x.border[2] = borderRecord{l & 7, l >> 9 & 0x7F}
		x.border[0] = borderRecord{l >> 3 & 7, l >> 16 & 0x7F}
		x.border[1] = borderRecord{l >> 6 & 7, l >> 23 & 0x7F}
	case 4:
		x.font, x.format = f.u8(), f.u8()
		v := f.u16()
		protection(v)
		x.parent = v >> 4
		a := f.u8()
		align(a)
		x.vertical = a >> 4 & 3
		orientation(a >> 6)
		f.skip(1)
		area34(f.u16())
		borders34(f.u32())
	case 3:
		x.font, x.format = f.u8(), f.u8()
		protection(f.u8())
		f.skip(1)
		v := f.u16()
		align(v)
		x.parent = v >> 4
		area34(f.u16())
		borders34(f.u32())
	default:
		x.font = f.u8()
		f.skip(1)
		b.attributes2(&x, f.u8(), f.u8())
	}
	if b.version < 5 {
		x.format = b.formatMap[x.format]
	}
	if len(b.xfs) < maxXFs {
		b.xfs = append(b.xfs, x)
	}
}

// attributes2 reads the two format bytes of BIFF2 that cells and XF records
// share: the number format with the protection, and the alignment with the
// borders and the shading.
func (b *book) attributes2(x *xfRecord, formatByte, style int) {
	x.format = formatByte & 0x3F
	x.locked, x.hidden = formatByte&0x40 != 0, formatByte&0x80 != 0
	x.horizontal = style & 7
	for i, mask := range []int{0x08, 0x10, 0x20, 0x40} {
		if style&mask != 0 {
			x.border[i] = borderRecord{1, 8}
		}
	}
	if style&0x80 != 0 {
		x.pattern, x.fore, x.back = 17, 8, 9
	}
}

func (b *book) readStyle(f *fields) {
	v := f.u16()
	s := styleRecord{xf: v & 0xFFF}
	if v&0x8000 != 0 {
		s.builtin, s.level = f.u8(), f.u8()
	} else if b.version >= 8 {
		s.name = b.str(f, 2)
	} else {
		s.name = b.str(f, 1)
	}
	if len(b.styles) < maxXFs {
		b.styles = append(b.styles, s)
	}
}

// The types of the XFExt properties that are read ([MS-XLS] 2.5.108).
const (
	extForeground = 0x04
	extBackground = 0x05
	extText       = 0x0D
	extIndent     = 0x0F
)

// borderExtensions are those of the borders, in the order of xfRecord.border.
var borderExtensions = [5]int{0x09, 0x0A, 0x07, 0x08, 0x0B}

func (b *book) extColor(w *xmlWriter, element string, ext []string, index int) {
	if ext != nil {
		w.empty(element, ext...)
		return
	}
	b.color(w, element, index)
}

// msoCRC is MsoCrc32Compute ([MS-OSHARED] 2.4.3), continued from crc.
func msoCRC(crc uint32, data []byte) uint32 {
	for _, c := range data {
		crc = crc<<8 ^ msoCRCTable[byte(crc>>24)^c]
	}
	return crc
}

var msoCRCTable = func() (t [256]uint32) {
	for i := range t {
		v := uint32(i) << 24
		for range 8 {
			if v&0x80000000 != 0 {
				v = v<<1 ^ 0xAF
			} else {
				v <<= 1
			}
		}
		t[i] = v & 0xFFFF
	}
	return t
}()

// readXFCRC notes whether the XF records are still those the XFExt records
// were written for ([MS-XLS] 2.4.354).
func (b *book) readXFCRC(f *fields) {
	f.skip(14)
	count, sum := f.u16(), f.u32()
	b.xfExtended = count == len(b.xfs) && uint32(sum) == b.xfSum
}

// readXFExt reads the formatting an XF has beyond what its record holds
// ([MS-XLS] 2.4.355).
func (b *book) readXFExt(f *fields) {
	f.skip(14)
	index := f.u16()
	f.skip(2)
	count := f.u16()
	if !b.xfExtended || index >= len(b.xfs) {
		return
	}
	x := &b.xfs[index]
	for range min(count, 64) {
		typ, size := f.u16(), f.u16()
		if size < 4 {
			return
		}
		data := f.fixed(size - 4)
		if typ == extIndent && len(data) >= 2 {
			x.indent = min(int(le.Uint16(data)), 250)
		}
		if typ < extForeground || typ > extText || typ == 0x06 || len(data) < 8 {
			continue
		}
		// A FullColorExt (2.5.155).
		var attrs []string
		switch le.Uint16(data) {
		case 2: // red, green, blue, alpha
			attrs = []string{"rgb", fmt.Sprintf("FF%02X%02X%02X", data[4], data[5], data[6])}
		case 3: // the index of a colour of the theme
			if v := le.Uint32(data[4:]); v < 12 {
				attrs = []string{"theme", itoa(int(v))}
			}
		}
		if attrs == nil {
			continue
		}
		if tint := int16(le.Uint16(data[2:])); tint != 0 {
			attrs = append(attrs, "tint", strconv.FormatFloat(max(float64(tint)/32767, -1), 'g', -1, 64))
		}
		if x.ext == nil {
			x.ext = map[int][]string{}
		}
		x.ext[typ] = attrs
	}
}
