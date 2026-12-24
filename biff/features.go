package biff

import (
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
)

// maxItems bounds the rules, links and validations of one sheet, which each
// take a record.
const maxItems = 1 << 17

func utf16Of(s string) []uint16 { return utf16.Encode([]rune(s)) }

func cellName(row, col int) string { return calc.ColumnName(col+1) + itoa(row+1) }

func rangeName(r1, r2, c1, c2 int) string {
	if r1 == r2 && c1 == c2 {
		return cellName(r1, c1)
	}
	return cellName(r1, c1) + ":" + cellName(r2, c2)
}

// ref8 reads a range of two rows and two columns.
func (f *fields) ref8() (string, pos, bool) {
	r1, r2, c1, c2 := f.u16(), f.u16(), f.u16(), f.u16()
	if f.bad || r1 > r2 || c1 > c2 || c2 > maxCol {
		return "", pos{}, false
	}
	return rangeName(r1, r2, c1, c2), pos{r1, c1}, true
}

// sqref reads a list of ranges and returns it with the first cell.
func (f *fields) sqref() (string, calc.Cell) {
	var out []string
	first := calc.Cell{Row: 1, Column: 1}
	for n := f.u16(); n > 0 && f.left() >= 8 && !f.bad; n-- {
		if r, p, ok := f.ref8(); ok {
			if len(out) == 0 {
				first = calc.Cell{Row: p.row + 1, Column: p.col + 1}
			}
			out = append(out, r)
		}
	}
	return strings.Join(out, " "), first
}

// -- conditional formats ([MS-XLS] 2.4.56, 2.4.42, 2.4.43)

type conditional struct {
	sqref  string
	origin calc.Cell
	rules  []string
}

func (sb *sheetBuilder) condFmt(typ uint16, f *fields) {
	if typ == recCondFmt12 {
		f.skip(12)
	}
	f.skip(12) // the number of rules, flags and the bounds
	sqref, first := f.sqref()
	if len(sb.s.conditional) < maxItems {
		sb.s.conditional = append(sb.s.conditional, conditional{sqref: sqref, origin: first})
	}
}

// current is the conditional format the rules that follow belong to.
func (sb *sheetBuilder) current() *conditional {
	n := len(sb.s.conditional)
	if n == 0 || sb.s.conditional[n-1].sqref == "" || sb.rules >= maxItems {
		return nil
	}
	sb.rules++
	return &sb.s.conditional[n-1]
}

var operators = []string{"", "between", "notBetween", "equal", "notEqual", "greaterThan", "lessThan",
	"greaterThanOrEqual", "lessThanOrEqual"}

// rule writes a rule that compares a cell or evaluates a formula.
func (sb *sheetBuilder) rule(c *conditional, kind, operator int, dxf int, first, second []byte, priority int, stop bool) {
	var w xmlWriter
	attrs := []string{"type", "expression", "dxfId", "", "priority", itoa(priority), "stopIfTrue", flag(stop)}
	if kind == 1 {
		attrs[1] = "cellIs"
		attrs = append(attrs, "operator", nameAt(operators, operator))
	}
	if dxf >= 0 {
		attrs[3] = itoa(dxf)
	}
	w.open("cfRule", attrs...)
	for _, rgce := range [2][]byte{first, second} {
		if len(rgce) == 0 {
			continue
		}
		text, err := sb.b.text(rgce, nil, tokens.RuleUse, c.origin)
		if err != nil || text == "" {
			return
		}
		w.elem("formula", text)
	}
	w.close("cfRule")
	c.rules = append(c.rules, string(w.b))
}

func (sb *sheetBuilder) cf(f *fields) {
	c := sb.current()
	if c == nil {
		return
	}
	kind, operator, n1, n2 := f.u8(), f.u8(), f.u16(), f.u16()
	if f.bad || n1+n2 > f.left() {
		sb.b.defect("xls.conditional-format", "a conditional formatting rule is cut short")
		return
	}
	dxf := sb.b.differential(f.take(f.left() - n1 - n2))
	sb.priority++
	sb.rule(c, kind, operator, dxf, f.take(n1), f.take(n2), sb.priority, false)
}

// differential reads a DXFN structure ([MS-XLS] 2.5.97) into a differential
// format of the style sheet, and gives its number, or -1.
func (b *book) differential(data []byte) int {
	f := fields{b: data}
	flags := f.u32()
	more := f.u16()
	var numFmt, font, fill, border xmlWriter
	if flags&(1<<25) != 0 {
		if more&1 != 0 {
			f.u16()
			code := b.str(&f, 2)
			id := 164 + len(b.formatOrder)
			for b.formats[id] != "" {
				id++
			}
			numFmt.empty("numFmt", "numFmtId", itoa(id), "formatCode", b.writable(code))
		} else {
			f.u8()
			id := f.u8()
			code := b.formats[id]
			if code == "" {
				code = builtinFormat(id)
			}
			numFmt.empty("numFmt", "numFmtId", itoa(id), "formatCode", b.writable(code))
		}
	}
	if flags&(1<<26) != 0 {
		d := f.fixed(118)
		at := func(i int) uint32 { return le.Uint32(d[i:]) }
		height, options := int32(at(64)), at(68)
		not := at(88)
		font.open("font")
		if at(100) == 0 {
			font.empty("b", "val", bit(le.Uint16(d[72:]) >= 600))
		}
		if not&2 == 0 {
			font.empty("i", "val", bit(options&2 != 0))
		}
		if not&0x80 == 0 {
			font.empty("strike", "val", bit(options&0x80 != 0))
		}
		if at(96) == 0 {
			font.empty("u", "val", cmpOr(underlines[int(d[76])], "none"))
		}
		if height > 0 {
			font.empty("sz", "val", num(float64(height)/20))
		}
		b.color(&font, "color", int(int32(at(80))))
		font.close("font")
	}
	if flags&(1<<27) != 0 {
		f.skip(8)
	}
	if flags&(1<<28) != 0 {
		l, m := f.u32(), f.u32()
		border.open("border")
		for i, side := range []struct {
			name  string
			color int
		}{{"left", l >> 16 & 0x7F}, {"right", l >> 23 & 0x7F}, {"top", m & 0x7F}, {"bottom", m >> 7 & 0x7F}} {
			if flags&(1<<(10+i)) == 0 {
				b.writeBorder(&border, side.name, borderRecord{l >> (4 * i) & 15, side.color}, nil)
			}
		}
		border.close("border")
	}
	if flags&(1<<29) != 0 {
		v := f.u32()
		pattern, fore, back := v>>10&0x3F, v>>16&0x7F, v>>23&0x7F
		if flags&(1<<16) != 0 {
			pattern = 1
		}
		if flags&(1<<17) != 0 {
			fore = noColor
		}
		if flags&(1<<18) != 0 {
			back = noColor
		}
		fill.open("fill")
		if pattern <= 1 {
			// The colour of a solid highlight is the background colour of a
			// differential format in SpreadsheetML (ECMA-376 Part 1, 18.8.20).
			solid := fore
			if _, ok := b.rgb(solid); !ok {
				solid = back
			}
			fill.open("patternFill", "patternType", "solid")
			b.color(&fill, "fgColor", solid)
			b.color(&fill, "bgColor", solid)
		} else {
			fill.open("patternFill", "patternType", nameAt(patterns, pattern))
			b.color(&fill, "fgColor", fore)
			b.color(&fill, "bgColor", back)
		}
		fill.close("patternFill")
		fill.close("fill")
	}
	if f.bad {
		b.defect("xls.differential-format", "a differential format is cut short")
		return -1
	}
	if len(b.dxfs) >= maxXFs {
		return -1
	}
	var w xmlWriter
	w.open("dxf")
	for _, part := range [][]byte{font.b, numFmt.b, fill.b, border.b} {
		w.b = append(w.b, part...)
	}
	w.close("dxf")
	b.dxfs = append(b.dxfs, string(w.b))
	return len(b.dxfs) - 1
}

// builtinFormat is the code of a built-in number format ([MS-XLS] 2.4.126).
func builtinFormat(id int) string {
	switch id {
	case 1:
		return "0"
	case 2:
		return "0.00"
	case 3:
		return "#,##0"
	case 4:
		return "#,##0.00"
	case 9:
		return "0%"
	case 10:
		return "0.00%"
	case 11:
		return "0.00E+00"
	case 14:
		return "m/d/yyyy"
	case 49:
		return "@"
	}
	return "General"
}

// value is a threshold of a colour scale, data bar or icon set (2.5.33).
func (sb *sheetBuilder) threshold(f *fields, c *conditional, gte bool) string {
	kinds := []string{"", "num", "min", "max", "percent", "percentile", "", "formula"}
	kind := f.u8()
	n := f.u16()
	value := ""
	if n > 0 {
		text, err := sb.b.text(f.take(min(n, f.left())), nil, tokens.RuleUse, c.origin)
		if err == nil {
			value = text
		}
	} else if kind != 2 && kind != 3 {
		value = num(f.f64())
	}
	var w xmlWriter
	atLeast := ""
	if !gte {
		atLeast = "0"
	}
	w.empty("cfvo", "type", nameAt(kinds, kind), "val", value, "gte", atLeast)
	return string(w.b)
}

// scaleColor reads a CFColor (2.5.28).
func (b *book) scaleColor(f *fields) string {
	kind, v := f.u32(), f.fixed(4)
	tint := f.f64()
	var attrs []string
	switch kind {
	case 1:
		if rgb, ok := b.rgb(int(le.Uint32(v))); ok {
			attrs = []string{"rgb", rgb}
		}
	case 2:
		attrs = []string{"rgb", hexByte([]byte{0xFF, v[0], v[1], v[2]})}
	case 3:
		attrs = []string{"theme", itoa(int(le.Uint32(v)))}
	}
	if attrs == nil {
		attrs = []string{"auto", "1"}
	}
	if tint != 0 {
		attrs = append(attrs, "tint", num(tint))
	}
	var w xmlWriter
	w.empty("color", attrs...)
	return string(w.b)
}

var iconSets = []string{"3Arrows", "3ArrowsGray", "3Flags", "3TrafficLights1", "3TrafficLights2", "3Signs",
	"3Symbols", "3Symbols2", "4Arrows", "4ArrowsGray", "4RedToBlack", "4Rating", "4TrafficLights", "5Arrows",
	"5ArrowsGray", "5Rating", "5Quarters"}

// cf12 reads a rule of the kinds Excel 2007 added (2.4.43).
func (sb *sheetBuilder) cf12(f *fields) {
	c := sb.current()
	if c == nil {
		return
	}
	f.skip(12)
	kind, operator, n1, n2 := f.u8(), f.u8(), f.u16(), f.u16()
	var format []byte
	if size := f.u32(); size == 0 {
		f.skip(2)
	} else {
		format = f.take(min(size, f.left()))
	}
	first, second := f.take(min(n1, f.left())), f.take(min(n2, f.left()))
	f.skip(min(f.u16(), f.left()))
	stop := f.u8()&2 != 0
	priority := f.u16()
	f.skip(2)
	f.skip(min(f.u8(), f.left()))
	var w xmlWriter
	open := func(name string) {
		w.open("cfRule", "type", name, "priority", itoa(priority), "stopIfTrue", flag(stop))
	}
	switch kind {
	case 1, 2:
		dxf := -1
		if len(format) > 0 {
			dxf = sb.b.differential(format)
		}
		sb.rule(c, kind, operator, dxf, first, second, priority, stop)
		return
	case 3:
		f.skip(3)
		points, colors := f.u8(), f.u8()
		f.skip(1)
		open("colorScale")
		w.open("colorScale")
		for i := 0; i < points && !f.bad; i++ {
			w.b = append(w.b, sb.threshold(f, c, true)...)
			f.skip(8)
		}
		for i := 0; i < colors && !f.bad; i++ {
			f.skip(8)
			w.b = append(w.b, sb.b.scaleColor(f)...)
		}
		w.close("colorScale")
	case 4:
		f.skip(3)
		options, low, high := f.u8(), f.u8(), f.u8()
		color := sb.b.scaleColor(f)
		open("dataBar")
		show := ""
		if options&2 == 0 {
			show = "0"
		}
		w.open("dataBar", "minLength", opt(low, 10), "maxLength", opt(high, 90), "showValue", show)
		for range 2 {
			w.b = append(w.b, sb.threshold(f, c, true)...)
		}
		w.b = append(w.b, color...)
		w.close("dataBar")
	case 6:
		f.skip(3)
		points, set, options := f.u8(), f.u8(), f.u8()
		open("iconSet")
		show := ""
		if options&1 != 0 {
			show = "0"
		}
		w.open("iconSet", "iconSet", nameAt(iconSets, set), "showValue", show, "reverse", flag(options&4 != 0))
		for i := 0; i < points && !f.bad; i++ {
			at := *f
			at.skip(1)
			n := at.u16()
			if n > 0 {
				at.skip(min(n, at.left()))
			} else if k := f.peek(); k != 2 && k != 3 {
				at.skip(8)
			}
			gte := at.u8() != 0
			w.b = append(w.b, sb.threshold(f, c, gte)...)
			f.skip(5)
		}
		w.close("iconSet")
	default:
		sb.b.lose("xls.conditional-format", "a kind of conditional formatting is left out")
		return
	}
	if f.bad {
		sb.b.defect("xls.conditional-format", "a conditional formatting rule is cut short")
		return
	}
	w.close("cfRule")
	c.rules = append(c.rules, string(w.b))
}

func (f *fields) peek() int {
	if len(f.b) == 0 {
		return 0
	}
	return int(f.b[0])
}

// -- data validation (2.4.95)

func (sb *sheetBuilder) validation(f *fields) {
	if len(sb.s.validations) >= maxItems {
		return
	}
	b := sb.b
	flags := f.u32()
	var text [4]string
	for i := range text {
		text[i] = strings.TrimSuffix(b.str(f, 2), "\x00")
	}
	formula := func() []byte {
		n := f.u16()
		f.skip(2)
		return f.take(min(n, f.left()))
	}
	first, second := formula(), formula()
	sqref, origin := f.sqref()
	if f.bad || sqref == "" {
		b.defect("xls.data-validation", "a data validation is cut short")
		return
	}
	kinds := []string{"", "whole", "decimal", "list", "date", "time", "textLength", "custom"}
	compare := []string{"", "notBetween", "equal", "notEqual", "greaterThan", "lessThan", "greaterThanOrEqual",
		"lessThanOrEqual"}
	var w xmlWriter
	suppress := flag(flags&0x200 != 0)
	w.open("dataValidation", "type", nameAt(kinds, flags&15), "errorStyle", nameAt([]string{"", "warning", "information"}, flags>>4&7),
		"operator", nameAt(compare, flags>>20&15), "allowBlank", flag(flags&0x100 != 0), "showDropDown", suppress,
		"showInputMessage", flag(flags&0x40000 != 0), "showErrorMessage", flag(flags&0x80000 != 0),
		"promptTitle", text[0], "errorTitle", text[1], "prompt", text[2], "error", text[3], "sqref", sqref)
	for i, rgce := range [2][]byte{first, second} {
		if len(rgce) == 0 {
			continue
		}
		var spelled string
		// A list typed into the rule is one string with NULs between the items.
		if flags&0x80 != 0 && i == 0 && len(rgce) >= 3 && rgce[0] == 0x17 {
			items := fields{b: rgce[1:]}
			var list string
			if b.version >= 8 {
				n := items.u8()
				list = items.noCch(n)
			}
			spelled = `"` + strings.ReplaceAll(strings.ReplaceAll(list, `"`, `""`), "\x00", ",") + `"`
		} else {
			spelled, _ = b.text(rgce, nil, tokens.RuleUse, origin)
		}
		if spelled != "" {
			w.elem("formula"+itoa(i+1), spelled)
		}
	}
	w.close("dataValidation")
	sb.s.validations = append(sb.s.validations, string(w.b))
}

// -- hyperlinks (2.4.140)

type link struct{ ref, target, location, display, tooltip string }

var (
	urlMoniker  = [16]byte{0xE0, 0xC9, 0xEA, 0x79, 0xF9, 0xBA, 0xCE, 0x11, 0x8C, 0x82, 0x00, 0xAA, 0x00, 0x4B, 0xA9, 0x0B}
	fileMoniker = [16]byte{0x03, 0x03, 0, 0, 0, 0, 0, 0, 0xC0, 0, 0, 0, 0, 0, 0, 0x46}
)

// terminated decodes a UTF-16 string up to its NUL.
func terminated(p []byte) string {
	var u []uint16
	for i := 0; i+1 < len(p); i += 2 {
		c := le.Uint16(p[i:])
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return string(utf16.Decode(u))
}

// sized reads a HyperlinkString: a count of characters and the characters.
func (f *fields) sized() string {
	n := f.u32()
	if n > f.left()/2 {
		f.bad = true
		return ""
	}
	return terminated(f.take(2 * n))
}

func (sb *sheetBuilder) hyperlink(f *fields) {
	ref, _, ok := f.ref8()
	if !ok || len(sb.s.links) >= maxItems {
		return
	}
	f.skip(16 + 4)
	l := link{ref: ref}
	if !sb.b.hyperlinkObject(f, &l) {
		return
	}
	if f.bad {
		sb.b.defect("xls.hyperlink", "a hyperlink is cut short")
		f.bad = false
		return
	}
	sb.s.links = append(sb.s.links, l)
}

// hyperlinkObject reads a hyperlink object ([MS-OSHARED] 2.3.7.1) from its
// flags on. It reports false for a link of a kind that is not known.
func (b *book) hyperlinkObject(f *fields, l *link) bool {
	flags := f.u32()
	if flags&0x10 != 0 {
		l.display = f.sized()
	}
	if flags&0x80 != 0 {
		f.sized()
	}
	if flags&1 != 0 {
		if flags&0x100 != 0 {
			l.target = f.sized()
		} else {
			switch class := [16]byte(f.fixed(16)); class {
			case urlMoniker:
				n := f.u32()
				l.target = terminated(f.take(min(n, f.left())))
			case fileMoniker:
				up := f.u16()
				n := f.u32()
				ansi := f.take(min(n, f.left()))
				if i := strings.IndexByte(string(ansi), 0); i >= 0 {
					ansi = ansi[:i]
				}
				l.target = b.decode(ansi)
				f.skip(24)
				if size := f.u32(); size > 0 {
					n := f.u32()
					f.skip(2)
					if n <= f.left() {
						l.target = terminated(f.take(n))
					}
				}
				l.target = strings.Repeat("../", min(up, 64)) + strings.ReplaceAll(l.target, `\`, "/")
			default:
				b.lose("xls.hyperlink", "a link of an unknown kind is left out")
				return false
			}
		}
	}
	// A URL moniker may hold more after its address: the location is what ends
	// the record.
	if flags&8 != 0 {
		l.location = f.sized()
	}
	return true
}

func (sb *sheetBuilder) tooltip(f *fields) {
	f.skip(2)
	ref, _, ok := f.ref8()
	if !ok {
		return
	}
	tip := terminated(f.rest())
	// The record follows the link of its range, at once or after the links of
	// the sheet. The search is bounded, so that many records cost little.
	for i := len(sb.s.links) - 1; i >= max(0, len(sb.s.links)-4096); i-- {
		if sb.s.links[i].ref == ref {
			sb.s.links[i].tooltip = tip
			break
		}
	}
}

// -- the automatic filter (2.4.29)

func (sb *sheetBuilder) autoFilter(f *fields) {
	if len(sb.s.filters) > maxCol {
		return
	}
	if column := sb.b.filterColumn(f); column != "" {
		sb.s.filters = append(sb.s.filters, column)
	}
}

// filterColumn reads the data of an AutoFilter record ([MS-XLS] 2.4.6) as a
// filterColumn element, "" when it holds none.
func (b *book) filterColumn(f *fields) string {
	column, flags := f.u16(), f.u16()
	type doper struct {
		kind, sign, length int
		value              string
	}
	var d [2]doper
	for i := range d {
		d[i].kind, d[i].sign = f.u8(), f.u8()
		v := fields{b: f.fixed(8)}
		switch d[i].kind {
		case 2:
			d[i].value = num(rk(uint32(v.u32())))
		case 4:
			d[i].value = num(v.f64())
		case 6:
			v.skip(4)
			d[i].length = v.u8()
		case 8:
			value, isError := v.u8(), v.u8()
			if isError != 0 {
				d[i].value = errorText(byte(value))
			} else {
				d[i].value = strings.ToUpper(map[bool]string{true: "true", false: "false"}[value != 0])
			}
		}
	}
	for i := range d {
		if d[i].kind == 6 {
			d[i].value = f.noCch(d[i].length)
		}
	}
	if f.bad {
		b.defect("xls.auto-filter", "a filter is cut short")
		return ""
	}
	var w xmlWriter
	w.open("filterColumn", "colId", itoa(column))
	switch {
	case flags&0x10 != 0:
		top := ""
		if flags&0x20 == 0 {
			top = "0"
		}
		w.empty("top10", "top", top, "percent", flag(flags&0x40 != 0), "val", itoa(flags>>7))
	case d[0].kind == 0x0C:
		w.empty("filters", "blank", "1")
	default:
		signs := []string{"", "lessThan", "", "lessThanOrEqual", "greaterThan", "notEqual", "greaterThanOrEqual"}
		var list xmlWriter
		n := 0
		for _, c := range d {
			switch c.kind {
			case 0:
				continue
			case 0x0E:
				list.empty("customFilter", "operator", "notEqual", "val", " ")
			default:
				list.empty("customFilter", "operator", nameAt(signs, c.sign), "val", c.value)
			}
			n++
		}
		if n == 0 {
			return ""
		}
		and := ""
		if n == 2 && flags&3 == 0 {
			and = "1"
		}
		w.open("customFilters", "and", and)
		w.b = append(w.b, list.b...)
		w.close("customFilters")
	}
	w.close("filterColumn")
	return string(w.b)
}

// -- page setup

type setup struct {
	margins                 [6]float64 // left, right, top, bottom, header, footer
	hasMargins              bool
	header, footer          string
	hCenter, vCenter        bool
	grid, headings          bool
	page                    []string // attributes of pageSetup
	rowBreaks, columnBreaks []int
}

func (sb *sheetBuilder) pageSetup(typ uint16, f *fields) {
	b, p := sb.b, &sb.s.setup
	margin := func(i int, v float64) {
		if !p.hasMargins {
			p.hasMargins, p.margins = true, [6]float64{0.75, 0.75, 1, 1, 0.5, 0.5}
		}
		p.margins[i] = v
	}
	switch typ {
	case recHeader, recFooter:
		text := ""
		if f.left() > 0 {
			size := 1
			if b.version >= 8 {
				size = 2
			}
			text = b.str(f, size)
		}
		if typ == recHeader {
			p.header = text
		} else {
			p.footer = text
		}
	case recHCenter:
		p.hCenter = f.u16() != 0
	case recVCenter:
		p.vCenter = f.u16() != 0
	case recPrintGrid:
		p.grid = f.u16() != 0
	case recPrintRowCol:
		p.headings = f.u16() != 0
	case recLeftMargin, recRightMargin, recTopMargin, recBottomMargin:
		if v := f.f64(); !f.bad {
			margin(int(typ-recLeftMargin), v)
		}
	case recSetup:
		paper, scale, start, width, height, flags := f.u16(), f.u16(), f.i16(), f.u16(), f.u16(), f.u16()
		f.skip(4)
		header, footer := f.f64(), f.f64()
		copies := f.u16()
		if f.bad && b.version >= 5 {
			return
		}
		if b.version >= 5 {
			margin(4, header)
			margin(5, footer)
		}
		f.bad = false
		p.page = []string{"fitToWidth", opt(width, 1), "fitToHeight", opt(height, 1),
			"pageOrder", nameAt([]string{"", "overThenDown"}, flags&1), "blackAndWhite", flag(flags&8 != 0),
			"draft", flag(flags&0x10 != 0), "firstPageNumber", opt(start, 1), "useFirstPageNumber", flag(flags&0x80 != 0)}
		if flags&4 == 0 { // the printer's settings are set
			orientation := "landscape"
			if flags&2 != 0 || flags&0x40 != 0 {
				orientation = "portrait"
			}
			if scale < 10 || scale > 400 {
				scale = 100
			}
			p.page = append(p.page, "paperSize", opt(paper, 1), "scale", opt(scale, 100), "orientation", orientation,
				"copies", opt(max(copies, 1), 1))
		}
	case recHBreaks, recVBreaks:
		n := f.u16()
		var list []int
		for ; n > 0 && f.left() >= 2 && len(list) < 1026; n-- {
			list = append(list, f.u16())
			if b.version >= 8 {
				f.skip(4)
			}
		}
		if typ == recHBreaks {
			p.rowBreaks = list
		} else {
			p.columnBreaks = list
		}
	}
}
