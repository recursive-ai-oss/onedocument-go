package biff

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

const (
	// autoColor is the automatic colour of a font; system colours 64 and 65
	// are those of borders and fills without one ([MS-XLS] 2.5.161).
	autoColor    = 0x7FFF
	systemFore   = 64
	systemBack   = 65
	firstCellXF  = 15
	maxCellXFs   = 4050
	firstNamedID = 16
)

// palette is the 56 colours a BIFF8 workbook has to choose from.
type palette struct {
	colors  [56]uint32
	used    [56]bool
	nearest bool // a colour was replaced by the nearest one
}

// index returns the number of an RGB colour, giving it a place in the palette
// while there is one.
func (p *palette) index(rgb uint32) int {
	rgb &= 0xFFFFFF
	for i, c := range p.colors {
		if c == rgb && p.used[i] {
			return i + 8
		}
	}
	for i, c := range p.colors {
		if c == rgb {
			p.used[i] = true
			return i + 8
		}
	}
	// The last places first: the first ones hold the colours in common use.
	for i := len(p.colors) - 1; i >= 0; i-- {
		if !p.used[i] {
			p.used[i], p.colors[i] = true, rgb
			return i + 8
		}
	}
	p.nearest = true
	best, distance := 0, 1<<30
	for i, c := range p.colors {
		d := 0
		for shift := 0; shift < 24; shift += 8 {
			x := int(c>>shift&0xFF) - int(rgb>>shift&0xFF)
			d += x * x
		}
		if d < distance {
			best, distance = i, d
		}
	}
	return best + 8
}

// styleWriter gathers the fonts, formats and colours of the records of a style
// sheet.
type styleWriter struct {
	styles  *spreadsheet.Styles
	loss    *diag.LossReport
	palette palette

	fonts   []string // the data of the Font records
	formats []string // the codes of the Format records, numbered from 164
	xfs     [][]byte
	names   []string // the named styles after Normal
	cells   int      // the number of cell formats
}

func newStyleWriter(wb *spreadsheet.Workbook, loss *diag.LossReport) *styleWriter {
	w := &styleWriter{styles: wb.Styles(), loss: loss}
	w.palette.colors = defaultPalette
	// A workbook with a palette of its own keeps its places.
	for i := range w.palette.colors {
		if argb, ok := w.styles.ResolveColor(spreadsheet.Color{Kind: spreadsheet.IndexedColor, Value: uint32(i + 8)}); ok {
			w.palette.colors[i] = argb & 0xFFFFFF
		}
	}
	return w
}

func (w *styleWriter) approximate(code, message string) {
	if !slices.ContainsFunc(w.loss.Losses(), func(l diag.Loss) bool { return l.Code == code }) {
		w.loss.Add(code, diag.Approximated, diag.Location{}, message)
	}
}

// color returns the number of a colour, or none for a colour of no value.
func (w *styleWriter) color(c spreadsheet.Color, none int) int {
	if c.Kind == spreadsheet.IndexedColor {
		switch {
		case c.Value >= 8 && c.Value < 64 && c.Tint == 0:
			w.palette.used[c.Value-8] = true
			return int(c.Value)
		case c.Value >= 64:
			return int(c.Value)
		}
	}
	argb, ok := w.styles.ResolveColor(c)
	if !ok {
		return none
	}
	n := w.palette.index(argb)
	if w.palette.nearest {
		w.approximate("xls.colors", "more colours than the palette of 56 holds are written as the nearest ones")
	}
	return n
}

// font returns the number of a font, adding it if it is new. There is no font
// 4 ([MS-XLS] 2.5.129).
func (w *styleWriter) font(f spreadsheet.Font) int {
	var b body
	height := int(f.SizePoints*20 + 0.5)
	if f.SizePoints == 0 {
		height = 220
	}
	flags := 0
	for _, p := range []struct {
		on   bool
		mask int
	}{{f.Italic, 2}, {f.Strike, 8}, {f.Outline, 0x10}, {f.Shadow, 0x20}} {
		if p.on {
			flags |= p.mask
		}
	}
	weight := 400
	if f.Bold {
		weight = 700
	}
	vertical := 0
	switch f.VertAlign {
	case "superscript":
		vertical = 1
	case "subscript":
		vertical = 2
	}
	underline := 0
	for k, v := range underlines {
		if v == f.Underline {
			underline = k
		}
	}
	charset := f.Charset
	if charset == 0 {
		charset = 1
	}
	name := f.Name
	if name == "" {
		name = "Calibri"
	}
	b.u16(min(max(height, 20), 8191), flags, w.color(f.Color, autoColor), weight, vertical)
	b.u8(underline, f.Family, charset, 0)
	b.short(string([]rune(name)[:min(len([]rune(name)), 31)]))
	i := slices.Index(w.fonts, string(b))
	if i < 0 {
		if len(w.fonts) >= 510 {
			w.approximate("xls.fonts", "fonts past the 510th are written as the first")
			return 0
		}
		i = len(w.fonts)
		w.fonts = append(w.fonts, string(b))
	}
	if i >= 4 {
		i++
	}
	return i
}

// fontAt returns the number of the font that font i of the style sheet was
// written as.
func (w *styleWriter) fontAt(i int) int {
	if f, ok := w.styles.Font(i); ok {
		return w.font(f)
	}
	return 0
}

// formatFits reports whether a format record can hold the code, and records
// the loss when it cannot: a code cut short would be another format.
func (w *styleWriter) formatFits(code string) bool {
	if limits.FormatFits(code, limits.BinaryNumberFormatLength) {
		return true
	}
	w.approximate("xls.number-format", "a number format code of more than 255 characters is left out")
	return false
}

// format returns the number of a number format.
func (w *styleWriter) format(code string) int {
	if code == "" || strings.EqualFold(code, "General") {
		return 0
	}
	if id, ok := numfmt.BuiltInID(code, nil); ok {
		return id
	}
	if !w.formatFits(code) {
		return 0
	}
	i := slices.Index(w.formats, code)
	if i < 0 {
		i = len(w.formats)
		w.formats = append(w.formats, code)
	}
	return 164 + i
}

func indexOf(list []string, v string, def int) int {
	if i := slices.Index(list, v); i >= 0 {
		return i
	}
	return def
}

// xf is the data of an XF record ([MS-XLS] 2.4.353).
func (w *styleWriter) xf(st spreadsheet.Style, style bool, parent int) []byte {
	var b body
	kind := 0
	if !st.Unlocked {
		kind |= 1
	}
	if st.FormulaHidden {
		kind |= 2
	}
	if style {
		kind |= 4
		parent = 0xFFF
	}
	if st.QuotePrefix {
		kind |= 8
	}
	b.u16(w.font(st.Font), w.format(st.NumberFormat), kind|parent<<4)
	a := st.Alignment
	align := indexOf(horizontals, a.Horizontal, 0) | indexOf(verticals, a.Vertical, 2)<<4
	if a.WrapText {
		align |= 8
	}
	if a.JustifyLastLine {
		align |= 0x80
	}
	indent := min(a.Indent, 15) | min(a.ReadingOrder, 2)<<6
	if a.ShrinkToFit {
		indent |= 0x10
	}
	// The flags say which groups of a cell format are its own.
	apply := 0xFC
	if style {
		apply = 0
	}
	b.u8(align, a.Rotation, indent, apply)

	bd := st.Border
	line := func(l spreadsheet.BorderLine) (int, int) {
		s := indexOf(borderStyles, l.Style, 0)
		if s == 0 {
			return 0, 0
		}
		return s, w.color(l.Color, systemFore)
	}
	ls, lc := line(bd.Left)
	rs, rc := line(bd.Right)
	ts, tc := line(bd.Top)
	bs, bc := line(bd.Bottom)
	var ds, dc int
	diagonal := 0
	if bd.DiagonalDown {
		diagonal |= 1
	}
	if bd.DiagonalUp {
		diagonal |= 2
	}
	if diagonal != 0 {
		ds, dc = line(bd.Diagonal)
	}
	b.u32(ls | rs<<4 | ts<<8 | bs<<12 | lc<<16 | rc<<23 | diagonal<<30)

	pattern, fore, back := indexOf(patterns, st.Fill.Pattern, 0), systemFore, systemBack
	if g := st.Fill.Gradient; g != nil {
		w.approximate("xls.gradient", "a gradient fill is written as a solid one")
		if len(g.Stops) > 0 {
			pattern, fore = 1, w.color(g.Stops[0].Color, systemFore)
		}
	} else if pattern > 0 {
		fore, back = w.color(st.Fill.Foreground, systemFore), w.color(st.Fill.Background, systemBack)
	}
	b.u32(tc | bc<<7 | dc<<14 | ds<<21 | pattern<<26)
	b.u16(fore | back<<7)
	return b
}

// build lays the XF records out: the format of the style Normal, fourteen for
// the outline styles, the default cell format, the other named styles and the
// other cell formats.
func (w *styleWriter) build() {
	normal, _ := w.styles.NamedStyle("Normal")
	// The font of Normal is font 0, which column widths are measured in.
	w.font(w.styles.Style(0).Font)
	first := w.xf(normal, true, 0)
	for range firstCellXF {
		w.xfs = append(w.xfs, first)
	}
	w.names = w.styles.NamedStyles()
	if len(w.names) > 1000 {
		w.names = w.names[:1000]
		w.approximate("xls.styles", "named styles past the 1000th are left out")
	}
	w.cells = max(w.styles.Len(), 1)
	if w.cells > maxCellXFs-len(w.names)-firstNamedID {
		w.cells = maxCellXFs - len(w.names) - firstNamedID
		w.approximate("xls.styles", "cell formats past the most a workbook holds are left out")
	}
	parent := func(name string) int {
		if i := slices.IndexFunc(w.names, func(n string) bool { return strings.EqualFold(n, name) }); i >= 0 {
			return firstNamedID + i
		}
		return 0
	}
	cell := func(i int) []byte {
		st := w.styles.Style(i)
		return w.xf(st, false, parent(st.Name))
	}
	w.xfs = append(w.xfs, cell(0))
	for _, name := range w.names {
		st, _ := w.styles.NamedStyle(name)
		w.xfs = append(w.xfs, w.xf(st, true, 0))
	}
	for i := 1; i < w.cells; i++ {
		w.xfs = append(w.xfs, cell(i))
	}
}

// cellXF returns the XF record of a cell format of the workbook.
func (w *styleWriter) cellXF(style int) int {
	if style <= 0 || style >= w.cells {
		return firstCellXF
	}
	return firstCellXF + len(w.names) + style
}

var builtinStyleNames = map[string]int{"comma": 3, "currency": 4, "percent": 5, "comma [0]": 6, "currency [0]": 7,
	"hyperlink": 8, "followed hyperlink": 9}

// write appends the Font, Format, XF, Style and Palette records. It is called
// when everything that uses a colour or a font has been written.
func (w *styleWriter) write(r *records) {
	for _, f := range w.fonts {
		r.put(recFont, []byte(f))
	}
	for i, code := range w.formats {
		var b body
		b.u16(164 + i)
		b.long(code)
		r.put(recFormat, b)
	}
	for _, x := range w.xfs {
		r.put(recXF, x)
	}
	var normal body
	normal.u16(0x8000)
	normal.u8(0, 0xFF)
	r.put(recStyle, normal)
	for i, name := range w.names {
		var b body
		if id, ok := builtinStyleNames[strings.ToLower(name)]; ok {
			b.u16(0x8000 | (firstNamedID + i))
			b.u8(id, 0xFF)
		} else {
			b.u16(firstNamedID + i)
			b.long(name)
		}
		r.put(recStyle, b)
	}
}

func (w *styleWriter) writePalette(r *records) {
	var b body
	b.u16(len(w.palette.colors))
	for _, c := range w.palette.colors {
		b.u8(int(c>>16), int(c>>8), int(c), 0)
	}
	r.put(recPalette, b)
}

// differential is the DXFN structure of a differential format ([MS-XLS]
// 2.5.97).
func (w *styleWriter) differential(d spreadsheet.DifferentialStyle) []byte {
	// The low flags name the properties that are left alone; the ones from bit
	// 25 name the blocks that follow.
	flags := 0x001FFFFF
	var more int
	var number, font, border, fill body
	if d.NumberFormat != "" && w.formatFits(d.NumberFormat) {
		flags &^= 1 << 19
		flags |= 1 << 25
		if id, ok := numfmt.BuiltInID(d.NumberFormat, nil); ok {
			number.u8(0, id)
		} else {
			more |= 1
			var s body
			s.long(d.NumberFormat)
			number.u16(len(s) + 2)
			number.bytes(s)
		}
	}
	if f := d.Font; f != nil {
		flags |= 1 << 26
		font.zero(64)
		height, color := -1, -1
		if f.SizePoints > 0 {
			height = int(f.SizePoints*20 + 0.5)
		}
		if f.Color.Kind != spreadsheet.NoColor {
			color = w.color(f.Color, -1)
		}
		options, unchanged := 0, 0
		if f.Italic {
			options |= 2
		} else {
			unchanged |= 2
		}
		if f.Strike {
			options |= 0x80
		} else {
			unchanged |= 0x80
		}
		if f.Outline {
			options |= 8
		} else {
			unchanged |= 8
		}
		if f.Shadow {
			options |= 0x10
		} else {
			unchanged |= 0x10
		}
		weight, noWeight := 400, 1
		if f.Bold {
			weight, noWeight = 700, 0
		}
		underline, noUnderline := 0, 1
		for k, v := range underlines {
			if v == f.Underline {
				underline, noUnderline = k, 0
			}
		}
		font.u32(height, options)
		font.u16(weight, 0)
		font.u8(underline, 0, 0, 0)
		font.u32(color, 0, unchanged, 1, noUnderline, noWeight, 0, -1, -1)
		font.u16(1)
	}
	if bd := d.Border; bd != nil {
		flags |= 1 << 28
		var styles, colors [4]int
		for i, l := range []spreadsheet.BorderLine{bd.Left, bd.Right, bd.Top, bd.Bottom} {
			styles[i] = indexOf(borderStyles, l.Style, 0)
			if styles[i] != 0 {
				flags &^= 1 << (10 + i)
				colors[i] = w.color(l.Color, systemFore)
			}
		}
		border.u32(styles[0]|styles[1]<<4|styles[2]<<8|styles[3]<<12|colors[0]<<16|colors[1]<<23, colors[2]|colors[3]<<7)
	}
	if x := d.Fill; x != nil {
		flags |= 1 << 29
		pattern := indexOf(patterns, x.Pattern, 0)
		fg, bg := x.Foreground, x.Background
		if pattern == 0 && (fg.Kind != spreadsheet.NoColor || bg.Kind != spreadsheet.NoColor) {
			pattern = 1
		}
		// The background colour of a solid differential fill is the one that
		// shows (ECMA-376 Part 1, 18.8.20); both are written.
		if pattern == 1 {
			if bg.Kind != spreadsheet.NoColor {
				fg = bg
			}
			bg = fg
		}
		fore, back := systemFore, systemBack
		if fg.Kind != spreadsheet.NoColor {
			fore = w.color(fg, systemFore)
			flags &^= 1 << 17
		}
		if bg.Kind != spreadsheet.NoColor {
			back = w.color(bg, systemBack)
			flags &^= 1 << 18
		}
		flags &^= 1 << 16
		fill.u32(pattern<<10 | fore<<16 | back<<23)
	}
	if d.Alignment != nil {
		w.approximate("xls.differential-alignment", "the alignment of a differential format is not written")
	}
	var b body
	b.u32(flags)
	b.u16(more)
	b.bytes(number)
	b.bytes(font)
	b.bytes(border)
	b.bytes(fill)
	return b
}
