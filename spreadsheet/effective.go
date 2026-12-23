package spreadsheet

import (
	"context"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// EffectiveFormat is how a cell looks: its cell format, with the style of the
// table it is in and the conditional formats of its sheet applied.
type EffectiveFormat struct {
	// Style is the format to show the cell in. A colour scale is in it as a
	// solid fill.
	Style Style
	// DataBar and Icon are what a rule draws in the cell, or nil.
	DataBar *CellBar
	Icon    *CellIcon
	// HideValue says that the bar or icon is shown without the value.
	HideValue bool
}

// CellBar is the data bar of one cell. Start, End and Axis are fractions of
// the width of the cell from its left.
type CellBar struct {
	// Start and End bound the bar, Start <= End.
	Start, End float64
	// Axis is where the line between negative and positive values is, or -1
	// when there is none.
	Axis      float64
	Color     Color
	AxisColor Color
	// Border is the colour of the bar's outline; the zero Color is no outline.
	Border Color
	// Gradient shades the bar towards white at its far end.
	Gradient bool
	// Negative says that the bar stands for a negative value and grows to the
	// left.
	Negative bool
}

// CellIcon is the icon of one cell: number Index, from 0, of the set named
// Set, such as "3TrafficLights1" (ECMA-376 Part 1, 18.18.42).
type CellIcon struct {
	Set   string
	Index int
}

// FormatOption configures [Sheet.EffectiveFormats].
type FormatOption interface{ applyFormat(*EffectiveFormats) }

type formatOption func(*EffectiveFormats)

func (o formatOption) applyFormat(f *EffectiveFormats) { o(f) }

// WithToday sets the date and time that rules about dates, TODAY and NOW see.
// Without it those rules do not apply: the clock is never read.
func WithToday(t time.Time) FormatOption {
	return formatOption(func(f *EffectiveFormats) { f.now = t })
}

// WithFormatContext stops the evaluation of rules when ctx ends.
func WithFormatContext(ctx context.Context) FormatOption {
	return formatOption(func(f *EffectiveFormats) { f.ctx = ctx })
}

// Bounds on the work of the rules of one sheet.
const (
	maxEffectiveRules  = 4096
	maxEffectiveRanges = 16_384
	maxRuleWork        = 1 << 29 // cells read and ranges looked at
	evaluationWork     = 64      // one formula, in the same unit
	maxStyledTables    = 1024
	maxPoints          = 8 // thresholds of a scale or icon set
)

// EffectiveFormats answers how the cells of a sheet look. It keeps what it has
// computed about the sheet, so it is for one goroutine and for as long as the
// workbook is not changed.
type EffectiveFormats struct {
	s      *Sheet
	ctx    context.Context
	now    time.Time
	tables []*tableLook
	rules  []*effectiveRule
	eval   *calc.Evaluator
	reader *ruleReader
	work   int
	err    error
	normal Font
}

// EffectiveFormats prepares to answer how cells of the sheet look. Formulas of
// rules are evaluated on the values the cells hold; nothing is recalculated.
//
// Table styles, those built into Excel and those of the workbook, apply under
// the cell format: what the format sets itself stays (ECMA-376 Part 1, 18.8).
// Conditional formats apply over both, in the order of their priority: each
// takes what no earlier rule has set, and a true rule with stopIfTrue ends the
// list (18.3.1.10). Pivot tables take their style the same way.
func (s *Sheet) EffectiveFormats(options ...FormatOption) *EffectiveFormats {
	f := &EffectiveFormats{s: s, ctx: context.Background()}
	for _, o := range options {
		o.applyFormat(f)
	}
	if !s.ok() {
		return f
	}
	f.normal = s.wb.Styles().Style(0).Font
	f.tables = s.tableLooks()
	f.loadRules()
	return f
}

// Err reports that rules were left out: the sheet has more of them, or they
// ask for more work, than the limits allow ([diag.ErrLimit]), or the context
// ended.
func (f *EffectiveFormats) Err() error { return f.err }

// Areas returns the ranges that table styles and conditional formats reach.
// Cells outside them look as their cell format says.
func (f *EffectiveFormats) Areas() []Range {
	var out []Range
	for _, t := range f.tables {
		out = append(out, t.g)
	}
	for _, r := range f.rules {
		out = append(out, r.ranges...)
	}
	return out
}

// Affects reports whether a table style or conditional format reaches ref.
func (f *EffectiveFormats) Affects(ref Ref) bool {
	for _, t := range f.tables {
		if t.g.Contains(ref) {
			return true
		}
	}
	for _, r := range f.rules {
		if f.err != nil {
			break
		}
		if r.covers(f, ref) {
			return true
		}
	}
	return false
}

// At returns how the cell at ref looks.
func (f *EffectiveFormats) At(ref Ref) EffectiveFormat {
	if f.s == nil || !ref.Valid() || !f.s.ok() {
		return EffectiveFormat{}
	}
	out := EffectiveFormat{Style: f.s.CellAt(ref.Row, ref.Column).Style()}
	for _, t := range f.tables {
		if t.g.Contains(ref) {
			t.apply(&out.Style, ref, f.normal)
			break
		}
	}
	f.applyRules(&out, ref)
	return out
}

func (f *EffectiveFormats) spend(n int) bool {
	if f.work += n; f.work > maxRuleWork {
		f.fail(diag.NewError(diag.ErrLimit, "xlsx.conditional-format-work", diag.Location{},
			"the conditional formats ask for more work than the limit allows"))
		return false
	}
	return true
}

func (f *EffectiveFormats) fail(err error) {
	if f.err == nil {
		f.err = err
	}
}

// overlay is what a differential format sets; its zero fields set nothing.
type overlay struct {
	bold, italic, strike *bool
	underline            *string
	color                Color
	numberFormat         string
	fill                 *Fill
	// sides are left, right, top, bottom, and the vertical and horizontal
	// lines inside a region.
	sides [6]*BorderLine
}

const (
	sideLeft = iota
	sideRight
	sideTop
	sideBottom
	sideVertical
	sideHorizontal
)

var sideNames = map[string]int{"left": sideLeft, "start": sideLeft, "right": sideRight, "end": sideRight,
	"top": sideTop, "bottom": sideBottom, "vertical": sideVertical, "horizontal": sideHorizontal}

// parseOverlay reads a dxf element (ECMA-376 Part 1, 18.8.14). It keeps the
// difference between a property that is off and one that is not mentioned.
func parseOverlay(dxf markup.Node) overlay {
	var o overlay
	for c := range dxf.Elements() {
		switch {
		case c.Is(nsMain, "font"):
			font := parseFont(c)
			for p := range c.Elements() {
				switch p.LocalName() {
				case "b":
					o.bold = &font.Bold
				case "i":
					o.italic = &font.Italic
				case "strike":
					o.strike = &font.Strike
				case "u":
					o.underline = &font.Underline
				}
			}
			o.color = font.Color
		case c.Is(nsMain, "numFmt"):
			o.numberFormat = attr(c, "formatCode")
		case c.Is(nsMain, "fill"):
			fill := parseFill(c, true)
			p := c.Child(nsMain, "patternFill")
			if fill.Gradient != nil || fill.Pattern != "" || attr(p, "patternType") == "none" {
				o.fill = &fill
			}
		case c.Is(nsMain, "border"):
			for p := range c.Elements() {
				side, ok := sideNames[p.LocalName()]
				if style := attr(p, "style"); ok && style != "" {
					o.sides[side] = &BorderLine{Style: style, Color: parseColor(p.Child(nsMain, "color"))}
				}
			}
		}
	}
	return o
}

// under adds to o what p sets and o does not.
func (o *overlay) under(p overlay) {
	if o.bold == nil {
		o.bold = p.bold
	}
	if o.italic == nil {
		o.italic = p.italic
	}
	if o.strike == nil {
		o.strike = p.strike
	}
	if o.underline == nil {
		o.underline = p.underline
	}
	if o.color.Kind == NoColor {
		o.color = p.color
	}
	if o.numberFormat == "" {
		o.numberFormat = p.numberFormat
	}
	if o.fill == nil {
		o.fill = p.fill
	}
	for i := range o.sides {
		if o.sides[i] == nil {
			o.sides[i] = p.sides[i]
		}
	}
}

// over sets on a style what the overlay of a rule sets.
func (o overlay) over(st *Style) {
	set := func(to *bool, v *bool) {
		if v != nil {
			*to = *v
		}
	}
	set(&st.Font.Bold, o.bold)
	set(&st.Font.Italic, o.italic)
	set(&st.Font.Strike, o.strike)
	if o.underline != nil {
		st.Font.Underline = *o.underline
	}
	if o.color.Kind != NoColor {
		st.Font.Color = o.color
	}
	if o.numberFormat != "" {
		st.NumberFormat = o.numberFormat
	}
	if o.fill != nil {
		st.Fill = *o.fill
	}
	for i, to := range []*BorderLine{&st.Border.Left, &st.Border.Right, &st.Border.Top, &st.Border.Bottom} {
		if l := o.sides[i]; l != nil {
			*to = *l
		}
	}
}

func contains(ranges []Range, ref Ref) bool {
	return slices.ContainsFunc(ranges, func(g Range) bool { return g.Contains(ref) })
}

// fraction is v between 0 and 1; a value that is no number is 0.
func fraction(v float64) float64 {
	if !(v > 0) {
		return 0
	}
	return min(v, 1)
}

func isNone(s string) bool { return s == "" || strings.EqualFold(s, "none") }
