// Package mathtable reads the MATH table of an OpenType font, which says how
// equations are set in it (OpenType specification, "MATH - The mathematical
// typesetting table"). Package mathbox sets equations with it.
//
//	data, err := os.ReadFile("fonts/math.ttf")
//	if err != nil {
//		return err
//	}
//	table, err := mathtable.Parse(data)
//	if err != nil {
//		return err
//	}
//	fmt.Println(table != nil)
package mathtable

import (
	"encoding/binary"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onefont"
)

// Constant names a value of the MathConstants table of an OpenType font, in the
// order of the table.
type Constant int

// The constants of the MathConstants table.
const (
	ScriptPercentScaleDown Constant = iota
	ScriptScriptPercentScaleDown
	DelimitedSubFormulaMinHeight
	DisplayOperatorMinHeight
	MathLeading
	AxisHeight
	AccentBaseHeight
	FlattenedAccentBaseHeight
	SubscriptShiftDown
	SubscriptTopMax
	SubscriptBaselineDropMin
	SuperscriptShiftUp
	SuperscriptShiftUpCramped
	SuperscriptBottomMin
	SuperscriptBaselineDropMax
	SubSuperscriptGapMin
	SuperscriptBottomMaxWithSubscript
	SpaceAfterScript
	UpperLimitGapMin
	UpperLimitBaselineRiseMin
	LowerLimitGapMin
	LowerLimitBaselineDropMin
	StackTopShiftUp
	StackTopDisplayStyleShiftUp
	StackBottomShiftDown
	StackBottomDisplayStyleShiftDown
	StackGapMin
	StackDisplayStyleGapMin
	StretchStackTopShiftUp
	StretchStackBottomShiftDown
	StretchStackGapAboveMin
	StretchStackGapBelowMin
	FractionNumeratorShiftUp
	FractionNumeratorDisplayStyleShiftUp
	FractionDenominatorShiftDown
	FractionDenominatorDisplayStyleShiftDown
	FractionNumeratorGapMin
	FractionNumDisplayStyleGapMin
	FractionRuleThickness
	FractionDenominatorGapMin
	FractionDenomDisplayStyleGapMin
	SkewedFractionHorizontalGap
	SkewedFractionVerticalGap
	OverbarVerticalGap
	OverbarRuleThickness
	OverbarExtraAscender
	UnderbarVerticalGap
	UnderbarRuleThickness
	UnderbarExtraDescender
	RadicalVerticalGap
	RadicalDisplayStyleVerticalGap
	RadicalRuleThickness
	RadicalExtraAscender
	RadicalKernBeforeDegree
	RadicalKernAfterDegree
	RadicalDegreeBottomRaisePercent
	// NumConstants is the number of constants.
	NumConstants
)

var constantNames = [NumConstants]string{
	"ScriptPercentScaleDown", "ScriptScriptPercentScaleDown", "DelimitedSubFormulaMinHeight", "DisplayOperatorMinHeight",
	"MathLeading", "AxisHeight", "AccentBaseHeight", "FlattenedAccentBaseHeight", "SubscriptShiftDown", "SubscriptTopMax",
	"SubscriptBaselineDropMin", "SuperscriptShiftUp", "SuperscriptShiftUpCramped", "SuperscriptBottomMin",
	"SuperscriptBaselineDropMax", "SubSuperscriptGapMin", "SuperscriptBottomMaxWithSubscript", "SpaceAfterScript",
	"UpperLimitGapMin", "UpperLimitBaselineRiseMin", "LowerLimitGapMin", "LowerLimitBaselineDropMin", "StackTopShiftUp",
	"StackTopDisplayStyleShiftUp", "StackBottomShiftDown", "StackBottomDisplayStyleShiftDown", "StackGapMin",
	"StackDisplayStyleGapMin", "StretchStackTopShiftUp", "StretchStackBottomShiftDown", "StretchStackGapAboveMin",
	"StretchStackGapBelowMin", "FractionNumeratorShiftUp", "FractionNumeratorDisplayStyleShiftUp",
	"FractionDenominatorShiftDown", "FractionDenominatorDisplayStyleShiftDown", "FractionNumeratorGapMin",
	"FractionNumDisplayStyleGapMin", "FractionRuleThickness", "FractionDenominatorGapMin",
	"FractionDenomDisplayStyleGapMin", "SkewedFractionHorizontalGap", "SkewedFractionVerticalGap", "OverbarVerticalGap",
	"OverbarRuleThickness", "OverbarExtraAscender", "UnderbarVerticalGap", "UnderbarRuleThickness",
	"UnderbarExtraDescender", "RadicalVerticalGap", "RadicalDisplayStyleVerticalGap", "RadicalRuleThickness",
	"RadicalExtraAscender", "RadicalKernBeforeDegree", "RadicalKernAfterDegree", "RadicalDegreeBottomRaisePercent",
}

// String returns the name the OpenType specification gives the constant.
func (c Constant) String() string {
	if c < 0 || c >= NumConstants {
		return ""
	}
	return constantNames[c]
}

// Variant is a ready made larger or wider form of a glyph. Advance is its size
// in the direction it grows, in font units.
type Variant struct {
	Glyph   onefont.GlyphID
	Advance int32
}

// Part is one piece of a glyph assembly. Start and End are the lengths of the
// connectors at its two ends and Advance its whole length, in font units. An
// extender may be left out or repeated.
type Part struct {
	Glyph               onefont.GlyphID
	Start, End, Advance int32
	Extender            bool
}

// Stretch says how a glyph grows in one direction. Parts run from bottom to top
// or from left to right.
type Stretch struct {
	Variants []Variant
	Parts    []Part
}

// Table is the MATH table of an OpenType font. Values are in font units.
type Table struct {
	Constants           [NumConstants]int32
	MinConnectorOverlap int32

	italics, accents     map[onefont.GlyphID]int32
	vertical, horizontal map[onefont.GlyphID]Stretch
}

// ItalicsCorrection returns the italics correction of a glyph, 0 without one.
func (t *Table) ItalicsCorrection(g onefont.GlyphID) int32 { return t.italics[g] }

// TopAccentAttachment returns where over a glyph an accent is centred, and
// whether the table says so.
func (t *Table) TopAccentAttachment(g onefont.GlyphID) (int32, bool) {
	v, ok := t.accents[g]
	return v, ok
}

// Vertical returns how a glyph grows in height.
func (t *Table) Vertical(g onefont.GlyphID) Stretch { return t.vertical[g] }

// Horizontal returns how a glyph grows in width.
func (t *Table) Horizontal(g onefont.GlyphID) Stretch { return t.horizontal[g] }

// maxRecords bounds the variants and parts of all glyphs together, since many
// glyphs may name the same records.
const maxRecords = 1 << 17

type tableReader struct {
	data    []byte
	bad     bool
	records int
}

func (r *tableReader) u16(at int) int {
	if at < 0 || at > len(r.data)-2 {
		r.bad = true
		return 0
	}
	return int(binary.BigEndian.Uint16(r.data[at:]))
}

func (r *tableReader) i16(at int) int32 { return int32(int16(r.u16(at))) }

// coverage lists the glyphs of a coverage table in coverage order.
func (r *tableReader) coverage(at int) []onefont.GlyphID {
	var out []onefont.GlyphID
	n := r.u16(at + 2)
	switch r.u16(at) {
	case 1:
		for i := 0; i < n && !r.bad; i++ {
			out = append(out, onefont.GlyphID(r.u16(at+4+2*i)))
		}
	case 2:
		for i := 0; i < n && !r.bad; i++ {
			first, last := r.u16(at+4+6*i), r.u16(at+6+6*i)
			for g := first; g <= last; g++ {
				if len(out) >= 1<<16 {
					r.bad = true
					return out
				}
				out = append(out, onefont.GlyphID(g))
			}
		}
	default:
		r.bad = true
	}
	return out
}

// values reads MathItalicsCorrectionInfo or MathTopAccentAttachment.
func (r *tableReader) values(at int) map[onefont.GlyphID]int32 {
	out := map[onefont.GlyphID]int32{}
	glyphs := r.coverage(at + r.u16(at))
	for i := range min(r.u16(at+2), len(glyphs)) {
		out[glyphs[i]] = r.i16(at + 4 + 4*i)
	}
	return out
}

func (r *tableReader) take() bool {
	r.records++
	if r.records > maxRecords {
		r.bad = true
	}
	return !r.bad
}

func (r *tableReader) construction(at int) Stretch {
	var s Stretch
	for i := range r.u16(at + 2) {
		if !r.take() {
			return s
		}
		s.Variants = append(s.Variants, Variant{onefont.GlyphID(r.u16(at + 4 + 4*i)), int32(r.u16(at + 6 + 4*i))})
	}
	if off := r.u16(at); off != 0 {
		a := at + off
		for i := range r.u16(a + 4) {
			if !r.take() {
				return s
			}
			p := a + 6 + 10*i
			s.Parts = append(s.Parts, Part{onefont.GlyphID(r.u16(p)), int32(r.u16(p + 2)), int32(r.u16(p + 4)),
				int32(r.u16(p + 6)), r.u16(p+8)&1 != 0})
		}
	}
	return s
}

// Parse reads the bytes of a MATH table (OpenType specification, "MATH
// - The mathematical typesetting table"). It fails with [diag.ErrFormat] for a
// table that is cut short or names more than it may.
func Parse(data []byte) (*Table, error) {
	r := &tableReader{data: data}
	bad := func() (*Table, error) {
		return nil, diag.NewError(diag.ErrFormat, "math.table", diag.Location{}, "the MATH table is damaged")
	}
	if r.u16(0) != 1 {
		return bad()
	}
	t := &Table{vertical: map[onefont.GlyphID]Stretch{}, horizontal: map[onefont.GlyphID]Stretch{}}
	constants, info, variants := r.u16(4), r.u16(6), r.u16(8)
	if constants == 0 {
		return bad()
	}
	t.Constants[0], t.Constants[1] = r.i16(constants), r.i16(constants+2)
	t.Constants[2], t.Constants[3] = int32(r.u16(constants+4)), int32(r.u16(constants+6))
	at := constants + 8
	for c := MathLeading; c < RadicalDegreeBottomRaisePercent; c++ {
		t.Constants[c] = r.i16(at)
		at += 4
	}
	t.Constants[RadicalDegreeBottomRaisePercent] = r.i16(at)
	if info != 0 {
		if off := r.u16(info); off != 0 {
			t.italics = r.values(info + off)
		}
		if off := r.u16(info + 2); off != 0 {
			t.accents = r.values(info + off)
		}
	}
	if variants != 0 {
		t.MinConnectorOverlap = int32(r.u16(variants))
		vc, hc := r.u16(variants+6), r.u16(variants+8)
		var vg, hg []onefont.GlyphID
		if off := r.u16(variants + 2); off != 0 {
			vg = r.coverage(variants + off)
		}
		if off := r.u16(variants + 4); off != 0 {
			hg = r.coverage(variants + off)
		}
		for i := 0; i < min(vc, len(vg)) && !r.bad; i++ {
			t.vertical[vg[i]] = r.construction(variants + r.u16(variants+10+2*i))
		}
		for i := 0; i < min(hc, len(hg)) && !r.bad; i++ {
			t.horizontal[hg[i]] = r.construction(variants + r.u16(variants+10+2*vc+2*i))
		}
	}
	if r.bad {
		return bad()
	}
	return t, nil
}

var mathTag = onefont.MakeTag("MATH")

// Read returns the MATH table of a face, or nil and no error for a
// font without one.
func Read(face *onefont.Face) (*Table, error) {
	if face == nil || !face.HasTable(mathTag) {
		return nil, nil
	}
	return Parse(face.Table(mathTag))
}
