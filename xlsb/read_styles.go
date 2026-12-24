package xlsb

import (
	"strconv"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/numfmt"
)

// fontRecord is a BrtFont (2.4.690).
type fontRecord struct {
	height, flags, weight, script int
	underline, family, charset    int
	color                         []string
	hasColor                      bool
	scheme                        int
	name                          string
}

func readFont(f *fields) fontRecord {
	r := fontRecord{height: f.u16(), flags: f.u16(), weight: f.u16(), script: f.u16(), underline: f.u8(),
		family: f.u8(), charset: f.u8()}
	f.u8()
	r.color, r.hasColor = f.color()
	r.scheme, r.name = f.u8(), f.wide()
	return r
}

// fontXML writes the children of a font or rPr element.
func fontXML(w *xmlWriter, f fontRecord, nameElement string) {
	// A run names its font first, under another element name.
	if nameElement == "rFont" && f.name != "" {
		w.empty(nameElement, "val", f.name)
	}
	fontStyle(w, f)
	if f.height != 0 {
		w.empty("sz", "val", num(float64(f.height)/20))
	}
	if f.hasColor {
		w.empty("color", f.color...)
	}
	if nameElement == "name" && f.name != "" {
		w.empty(nameElement, "val", f.name)
	}
	if f.family != 0 {
		w.empty("family", "val", itoa(f.family))
	}
	if f.charset != 1 {
		w.empty("charset", "val", itoa(f.charset))
	}
	if s := nameAt(schemes, f.scheme); s != "" {
		w.empty("scheme", "val", s)
	}
}

func fontStyle(w *xmlWriter, f fontRecord) {
	if f.weight >= 600 {
		w.empty("b")
	}
	for _, e := range [...]struct {
		mask int
		name string
	}{{0x02, "i"}, {0x08, "strike"}, {0x10, "outline"}, {0x20, "shadow"}, {0x40, "condense"}, {0x80, "extend"}} {
		if f.flags&e.mask != 0 {
			w.empty(e.name)
		}
	}
	if u := underlines[f.underline]; u != "" {
		w.empty("u", "val", u)
	}
	if s := nameAt(scripts, f.script); s != "" {
		w.empty("vertAlign", "val", s)
	}
}

func fillXML(w *xmlWriter, f *fields) {
	pattern := f.u32()
	fore, back := &xmlWriter{}, &xmlWriter{}
	f.colorElem(fore, "fgColor")
	f.colorElem(back, "bgColor")
	kind := f.u32()
	degree, left, right, top, bottom := f.f64(), f.f64(), f.f64(), f.f64(), f.f64()
	stops := f.u32()
	w.open("fill")
	if pattern == 0x28 {
		if kind == 1 {
			w.open("gradientFill", "type", "path", "left", num(left), "right", num(right), "top", num(top), "bottom", num(bottom))
		} else {
			w.open("gradientFill", "degree", num(degree))
		}
		for range stops {
			color := &xmlWriter{}
			f.colorElem(color, "color")
			position := f.f64()
			if f.bad {
				break
			}
			w.open("stop", "position", num(position))
			w.b = append(w.b, color.b...)
			w.close("stop")
		}
		w.close("gradientFill")
	} else {
		name := nameAt(fillPatterns, pattern)
		if name == "" {
			name = "none"
		}
		if len(fore.b)+len(back.b) == 0 {
			w.empty("patternFill", "patternType", name)
		} else {
			w.open("patternFill", "patternType", name)
			w.b = append(append(w.b, fore.b...), back.b...)
			w.close("patternFill")
		}
	}
	w.close("fill")
}

func borderLine(w *xmlWriter, name string, style int, color []string, hasColor bool) {
	s := ""
	if style > 0 {
		s = nameAt(borderStyles, style)
	}
	if !hasColor || s == "" {
		w.empty(name, "style", s)
		return
	}
	w.open(name, "style", s)
	w.empty("color", color...)
	w.close(name)
}

func borderXML(w *xmlWriter, f *fields) {
	bits := f.u8()
	type line struct {
		style    int
		color    []string
		hasColor bool
	}
	var lines [5]line
	for i := range lines {
		lines[i].style = f.u8()
		f.u8()
		lines[i].color, lines[i].hasColor = f.color()
	}
	w.open("border", "diagonalDown", flag(bits&1 != 0), "diagonalUp", flag(bits&2 != 0))
	// The records list top and bottom first; the schema left and right.
	for _, i := range [...]int{2, 3, 0, 1, 4} {
		borderLine(w, []string{"top", "bottom", "left", "right", "diagonal"}[i], lines[i].style, lines[i].color, lines[i].hasColor)
	}
	w.close("border")
}

// xfXML writes a BrtXF (2.4.889). cell says whether it is a cell format, which
// names a cell style, or a cell style's own.
func xfXML(w *xmlWriter, f *fields, cell bool) {
	parent, format, font, fill, border := f.u16(), f.u16(), f.u16(), f.u16(), f.u16()
	rotation, indent, bits, used := f.u8(), f.u8(), f.u16(), f.u16()
	if f.bad {
		format, font, fill, border, rotation, indent, bits, used = 0, 0, 0, 0, 0, 0, 0x1000, 0
	}
	attrs := []string{"numFmtId", itoa(format), "fontId", itoa(font), "fillId", itoa(fill), "borderId", itoa(border)}
	if cell {
		if parent == 0xFFFF {
			parent = 0
		}
		attrs = append(attrs, "xfId", itoa(parent))
	}
	for i, name := range applyAttributes {
		if used&(1<<i) != 0 {
			attrs = append(attrs, name, bit(cell))
		}
	}
	attrs = append(attrs, "quotePrefix", flag(bits&0x8000 != 0), "pivotButton", flag(bits&0x4000 != 0))
	alignment := []string{"horizontal", nameAt(horizontals, bits&7), "vertical", nameAt(verticals, bits>>3&7),
		"textRotation", opt(rotation, 0), "wrapText", flag(bits&0x40 != 0), "indent", opt(indent, 0),
		"justifyLastLine", flag(bits&0x80 != 0), "shrinkToFit", flag(bits&0x100 != 0), "readingOrder", opt(bits>>10&3, 0)}
	// General at the bottom is the default.
	if alignment[1] == "general" {
		alignment[1] = ""
	}
	if alignment[3] == "bottom" {
		alignment[3] = ""
	}
	aligned := false
	for i := 1; i < len(alignment); i += 2 {
		aligned = aligned || alignment[i] != ""
	}
	unlocked, hidden := bits&0x1000 == 0, bits&0x2000 != 0
	if !aligned && !unlocked && !hidden {
		w.empty("xf", attrs...)
		return
	}
	w.open("xf", attrs...)
	if aligned {
		w.empty("alignment", alignment...)
	}
	if unlocked || hidden {
		w.empty("protection", "locked", bit(!unlocked), "hidden", flag(hidden))
	}
	w.close("xf")
}

var applyAttributes = []string{"applyNumberFormat", "applyFont", "applyAlignment", "applyBorder", "applyFill", "applyProtection"}

// The XFProp types (2.5.159) this package reads and writes.
const (
	propPattern    = 0x00
	propForeColor  = 0x01
	propBackColor  = 0x02
	propTextColor  = 0x05
	propTop        = 0x06
	propBottom     = 0x07
	propLeft       = 0x08
	propRight      = 0x09
	propDiagonal   = 0x0A
	propVertical   = 0x0B
	propHorizontal = 0x0C
	propDiagUp     = 0x0D
	propDiagDown   = 0x0E
	propHAlign     = 0x0F
	propVAlign     = 0x10
	propRotation   = 0x11
	propIndent     = 0x12
	propReading    = 0x13
	propWrap       = 0x14
	propShrink     = 0x16
	propFontName   = 0x18
	propBold       = 0x19
	propUnderline  = 0x1A
	propScript     = 0x1B
	propItalic     = 0x1C
	propStrike     = 0x1D
	propSize       = 0x24
	propFormat     = 0x26
	propFormatID   = 0x29
	propLocked     = 0x2B
	propHidden     = 0x2C
)

// dxfXML writes the differential format of a BrtDXF (2.4.359).
func dxfXML(w *xmlWriter, f *fields) {
	f.u16()
	f.u16()
	count := f.u16()
	props := map[int][]byte{}
	for range count {
		kind, size := f.u16(), f.u16()
		data := f.take(size - 4)
		if f.bad {
			break
		}
		props[kind] = data
	}
	byteOf := func(kind int) (int, bool) {
		if d := props[kind]; len(d) > 0 {
			return int(d[0]), true
		}
		return 0, false
	}
	colorOf := func(w *xmlWriter, name string, data []byte) {
		c := fields{b: data}
		c.colorElem(w, name)
	}
	font, alignment, protection, fill, border := &xmlWriter{}, []string{}, []string{}, &xmlWriter{}, &xmlWriter{}
	toggle := func(kind int, name string) {
		if v, ok := byteOf(kind); ok {
			val := ""
			if v == 0 {
				val = "0"
			}
			font.empty(name, "val", val)
		}
	}
	if d := props[propBold]; len(d) >= 2 {
		val := ""
		if int(d[0])|int(d[1])<<8 < 600 {
			val = "0"
		}
		font.empty("b", "val", val)
	}
	toggle(propItalic, "i")
	toggle(propStrike, "strike")
	if v, ok := byteOf(propUnderline); ok {
		name := underlines[v]
		if name == "" {
			name = "none"
		}
		font.empty("u", "val", name)
	}
	if v, ok := byteOf(propScript); ok {
		name := nameAt(scripts, v)
		if name == "" {
			name = "baseline"
		}
		font.empty("vertAlign", "val", name)
	}
	if d := props[propSize]; len(d) >= 4 {
		c := fields{b: d}
		font.empty("sz", "val", num(float64(c.u32())/20))
	}
	if d := props[propTextColor]; d != nil {
		colorOf(font, "color", d)
	}
	if d := props[propFontName]; len(d) >= 2 {
		c := fields{b: d}
		font.empty("name", "val", decodeUTF16(c.wideBytes(c.u16())))
	}

	formatID, code := "", ""
	if d := props[propFormatID]; len(d) >= 2 {
		formatID = itoa(int(d[0]) | int(d[1])<<8)
	}
	if d := props[propFormat]; len(d) >= 2 {
		// Excel writes a count and the characters. The string of [MS-XLS] has a byte
		// of flags between them, which the length tells apart.
		c := fields{b: d}
		n, wide := c.u16(), 1
		if len(d) != 2+2*n {
			wide = c.u8() & 1
		}
		if wide != 0 {
			code = decodeUTF16(c.wideBytes(n))
		} else {
			r := []rune{}
			for _, b := range c.take(n) {
				r = append(r, rune(b))
			}
			code = string(r)
		}
	}

	pattern := ""
	if v, ok := byteOf(propPattern); ok {
		pattern = nameAt(fillPatterns, v)
	}
	var colors xmlWriter
	if d := props[propForeColor]; d != nil {
		colorOf(&colors, "fgColor", d)
	}
	if d := props[propBackColor]; d != nil {
		colorOf(&colors, "bgColor", d)
	}
	if pattern != "" || len(colors.b) > 0 {
		fill.open("patternFill", "patternType", pattern)
		fill.b = append(fill.b, colors.b...)
		fill.close("patternFill")
	}

	for _, e := range [...]struct {
		kind int
		name string
	}{{propLeft, "left"}, {propRight, "right"}, {propTop, "top"}, {propBottom, "bottom"}, {propDiagonal, "diagonal"},
		{propVertical, "vertical"}, {propHorizontal, "horizontal"}} {
		if d := props[e.kind]; len(d) >= 10 {
			c := fields{b: d}
			color, has := c.color()
			borderLine(border, e.name, c.u16(), color, has)
		}
	}

	if v, ok := byteOf(propHAlign); ok {
		alignment = append(alignment, "horizontal", nameAt(horizontals, v))
	}
	if v, ok := byteOf(propVAlign); ok {
		alignment = append(alignment, "vertical", nameAt(verticals, v))
	}
	if v, ok := byteOf(propRotation); ok {
		alignment = append(alignment, "textRotation", itoa(v))
	}
	if v, ok := byteOf(propWrap); ok {
		alignment = append(alignment, "wrapText", strconv.Itoa(v&1))
	}
	if v, ok := byteOf(propIndent); ok {
		alignment = append(alignment, "indent", itoa(v))
	}
	if v, ok := byteOf(propShrink); ok {
		alignment = append(alignment, "shrinkToFit", strconv.Itoa(v&1))
	}
	if v, ok := byteOf(propReading); ok {
		alignment = append(alignment, "readingOrder", itoa(v))
	}
	if v, ok := byteOf(propLocked); ok {
		protection = append(protection, "locked", strconv.Itoa(v&1))
	}
	if v, ok := byteOf(propHidden); ok {
		protection = append(protection, "hidden", strconv.Itoa(v&1))
	}

	w.open("dxf")
	if len(font.b) > 0 {
		w.open("font")
		w.b = append(w.b, font.b...)
		w.close("font")
	}
	// ECMA-376 Part 1, 18.8.30: a numFmt states its code. A record may name a
	// built-in format by identifier alone.
	if code == "" && formatID != "" {
		id, _ := strconv.Atoi(formatID)
		code, _ = numfmt.BuiltInCode(id, nil)
	}
	if code != "" {
		if formatID == "" {
			formatID = "164"
		}
		w.empty("numFmt", "numFmtId", formatID, "formatCode", code)
	}
	if len(fill.b) > 0 {
		w.open("fill")
		w.b = append(w.b, fill.b...)
		w.close("fill")
	}
	if len(alignment) > 0 {
		w.empty("alignment", alignment...)
	}
	if len(border.b) > 0 {
		w.open("border", "diagonalUp", flag(len(props[propDiagUp]) > 0 && props[propDiagUp][0] != 0),
			"diagonalDown", flag(len(props[propDiagDown]) > 0 && props[propDiagDown][0] != 0))
		w.b = append(w.b, border.b...)
		w.close("border")
	}
	if len(protection) > 0 {
		w.empty("protection", protection...)
	}
	w.close("dxf")
}

// writable returns a format code as the workbook can hold it: one that is too
// long becomes General, and the loss is recorded.
func (im *importer) writable(part, code string) string {
	if limits.FormatFits(code, limits.NumberFormatLength) {
		return code
	}
	im.loss.Add("xlsb.number-format", diag.Omitted, diag.Location{Part: part}, "a number format code of more than 254 characters is replaced with General")
	return "General"
}

func (im *importer) styles(part string, data []byte) ([]byte, error) {
	sections := map[string]*xmlWriter{}
	counts := map[string]int{}
	add := func(name string) *xmlWriter {
		counts[name]++
		if sections[name] == nil {
			sections[name] = &xmlWriter{}
		}
		return sections[name]
	}
	styleXFs := false
	err := im.records(part, data, func(typ int, f *fields) error {
		switch typ {
		case rtFmt:
			id, code := f.u16(), im.writable(part, f.wide())
			add("numFmts").empty("numFmt", "numFmtId", itoa(id), "formatCode", code)
		case rtFont:
			font := readFont(f)
			im.fonts = append(im.fonts, font)
			w := add("fonts")
			w.open("font")
			fontXML(w, font, "name")
			w.close("font")
		case rtFill:
			fillXML(add("fills"), f)
		case rtBorder:
			borderXML(add("borders"), f)
		case rtBeginStyleXFs:
			styleXFs = true
		case rtEndStyleXFs, rtBeginCellXFs:
			styleXFs = false
		case rtXF:
			if styleXFs {
				xfXML(add("cellStyleXfs"), f, false)
			} else {
				xfXML(add("cellXfs"), f, true)
			}
		case rtStyle:
			xf, bits, builtin, level, name := f.u32(), f.u16(), f.u8(), f.u8(), f.wide()
			id, outline := "", ""
			if bits&1 != 0 {
				id = itoa(builtin)
				if builtin == 1 || builtin == 2 {
					outline = itoa(level)
				}
			}
			add("cellStyles").empty("cellStyle", "name", name, "xfId", itoa(xf), "builtinId", id, "iLevel", outline,
				"hidden", flag(bits&2 != 0), "customBuiltin", flag(bits&4 != 0))
		case rtDXF:
			dxfXML(add("dxfs"), f)
		case rtIndexedColor:
			c := f.take(4)
			if !f.bad {
				add("colors").empty("rgbColor", "rgb", hexByte([]byte{0xFF, c[0], c[1], c[2]}))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	w := newXML("styleSheet")
	for _, name := range [...]string{"numFmts", "fonts", "fills", "borders", "cellStyleXfs", "cellXfs", "cellStyles", "dxfs"} {
		if s := sections[name]; s != nil {
			w.open(name, "count", itoa(counts[name]))
			w.b = append(w.b, s.b...)
			w.close(name)
		}
	}
	if s := sections["colors"]; s != nil {
		w.open("colors")
		w.open("indexedColors")
		w.b = append(w.b, s.b...)
		w.close("indexedColors")
		w.close("colors")
	}
	w.close("styleSheet")
	return w.b, nil
}
