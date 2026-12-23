package sheets

import (
	"math"

	"recursiveai.org/go/onedocument/internal/textset"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onefont"
)

// measureNormal measures the font of the normal style, which columns are
// counted in (ECMA-376 Part 1, 18.3.1.13) and default rows take their height
// from.
func (b *builder) measureNormal() {
	percent := 100
	if b.config.display > 0 {
		percent = max(100, min(b.config.display, 500))
	}
	dpi := (96*percent + 50) / 100
	// Without a font the figures of 11 point Calibri stand, and the first
	// text reports what is missing.
	b.screen, b.space = screen{dpi: dpi, digit: (7*dpi + 48) / 96, print: 47}, 3*layout.Point
	st := *b.font(b.normal, "")
	ten, err := b.measure("0000000000", &st)
	if err != nil || ten <= 0 {
		return
	}
	// The screen's digit is the design width rounded to pixels.
	b.screen.digit = max(1, min(int(math.Round(ten.Points()*float64(dpi)/720)), 1000))
	if with, err := b.measure("0 0", &st); err == nil {
		b.space = with - ten/5
	}
	// The printer sets the font at a whole number of dots to the em.
	size := st.Size
	st.Size = layout.Length(dots(size, 600)) * device
	if ten, err := b.measure("0000000000", &st); err == nil && ten > 0 {
		b.screen.print = max(1, min(int((ten/10+device/2)/device), 10000))
	}
}

// dots is a font size as a whole number of pixels at dpi to the inch.
func dots(size layout.Length, dpi int) int {
	return int((int64(size)*int64(dpi) + int64(36*layout.Point)) / int64(72*layout.Point))
}

// defaultHeight is the height of a row that has none of its own.
func (b *builder) defaultHeight(p *plan) layout.Length {
	// Excel writes the height it fitted here and fits it again when it opens
	// the file; only a height set by hand stands.
	format := p.s.Node().Child(nsMain, "sheetFormatPr")
	if h := number(format, "defaultRowHeight", 0); h > 0 && flag(format, "customHeight", false) {
		return layout.Pt(min(h, 409.5))
	}
	return b.fittedHeight()
}

// fittedHeight is the height Excel fits a row of the normal font to: the
// ascent, descent and line gap that Windows gives the font, each in whole
// pixels of the screen, and two pixels of margin; then printed to the nearest
// dot.
func (b *builder) fittedHeight() layout.Length {
	size := b.normal.SizePoints
	if !(size > 0) {
		size = 11
	}
	em := dots(layout.Pt(min(size, 409)), b.screen.dpi)
	name := b.normal.Name
	if name == "" {
		name = "Calibri"
	}
	// The metrics of a font that only stands in for the workbook's say nothing
	// about its rows: Calibri's figures stand then.
	var m onefont.Metrics
	if s, ok := b.config.fonts.Substitute(name, b.normal.Bold, b.normal.Italic); !ok || s.Kind == layout.MetricCompatible {
		m = textset.FontMetrics(b.config.fonts, name, b.normal.Bold, b.normal.Italic)
	}
	upem, ascent, descent := int(m.UnitsPerEm), int(m.WinAscent), int(m.WinDescent)
	if ascent+descent <= 0 {
		ascent, descent = int(m.Ascender), -int(m.Descender)
	}
	if upem <= 0 || ascent+descent <= 0 {
		m.Ascender, m.Descender, m.LineGap = 1536, -512, 452
		upem, ascent, descent = 2048, 1950, 550
	}
	gap := max(0, int(m.LineGap)-((ascent+descent)-int(m.Ascender-m.Descender)))
	pixels := func(units int) int { return (max(0, min(units, 8*upem))*em + upem/2) / upem }
	px := pixels(ascent) + pixels(descent) + pixels(gap) + 2
	// No row is higher than 409.5 points.
	px = min(px, 4095*b.screen.dpi/720)
	return layout.Length((int64(px)*600+int64(b.screen.dpi/2))/int64(b.screen.dpi)) * device
}
