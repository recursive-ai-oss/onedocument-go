package equation

import (
	"slices"
	"strconv"

	"recursiveai.org/go/onedocument/markup"
)

// Choice is a property whose absence means something of its own, such as the
// character of an accent. Set reports whether the element is there; an element
// may give an empty Value.
type Choice struct {
	Value string
	Set   bool
}

// Choose is a Choice that is set.
func Choose(v string) Choice { return Choice{v, true} }

// Or returns the value, or def when nothing is set.
func (c Choice) Or(def string) string {
	if c.Set {
		return c.Value
	}
	return def
}

// Column describes Count neighbouring columns of a matrix that are aligned
// alike: "left", "center" or "right".
type Column struct {
	Count         int
	Justification string
}

// Properties are those of an object. Each kind of item uses the fields named
// for it and leaves the others at their defaults, which are Word's where Word
// differs from the standard ([MS-OI29500]).
type Properties struct {
	// Char is the character of an accent, an n-ary operator or a group
	// character. Unset they are U+0302, U+222B and U+23DF.
	Char Choice
	// BeginChar, SeparatorChar and EndChar are those of a delimiter, unset "(",
	// "|" and ")". An empty value draws nothing.
	BeginChar, SeparatorChar, EndChar Choice
	// Position is "top" or "bot", of a bar or group character; unset is "bot".
	Position Choice
	// VerticalJustification says which of a group character and its base stands
	// on the baseline: "top" or "bot". Unset it is the base.
	VerticalJustification Choice
	// BaseJustification is the row of a matrix or equation array that stands on
	// the baseline: "top", "center" or "bottom". Unset it is "center".
	BaseJustification Choice
	// FractionType is "bar" (the default), "skw", "lin" or "noBar".
	FractionType string
	// Grow lets delimiters (default true) and n-ary operators (default false)
	// grow with what they hold.
	Grow bool
	// Shape of a delimiter is "centered" (about the math axis, the default) or
	// "match".
	Shape string
	// LimitLocation of an n-ary operator is "undOvr" or "subSup", "" to follow
	// the document.
	LimitLocation                  string
	HideSubscript, HideSuperscript bool
	HideDegree                     bool
	OperatorEmulator, Differential bool
	// NoBreak keeps a box on one line; Word's default is true.
	NoBreak bool
	// The edges and strikes of a border box.
	HideTop, HideBottom, HideLeft, HideRight               bool
	StrikeHorizontal, StrikeVertical                       bool
	StrikeBottomLeftToTopRight, StrikeTopLeftToBottomRight bool
	// The spacing of matrices and equation arrays. A rule is 0 (single), 1 (one
	// and a half), 2 (double), 3 (exactly, in twips) or 4 (a multiple: of lines
	// in half lines, of columns in half ems).
	RowSpacingRule, RowSpacing int
	ColumnGapRule, ColumnGap   int
	// ColumnSpacing is the smallest width of a matrix column, in twips.
	ColumnSpacing    int
	HidePlaceholders bool
	Columns          []Column
	// MaxDistribution and ObjectDistribution spread an equation array.
	MaxDistribution, ObjectDistribution bool
	// Show draws the content of a phantom, true by default.
	Show, ZeroWidth, ZeroAscent, ZeroDescent, Transparent bool
	// AlignScripts puts the two scripts of a sub-superscript under each other.
	AlignScripts bool
}

func on(n markup.Node, def bool) bool {
	if n.IsZero() {
		return def
	}
	switch v, ok := n.Attr(nsM, "val"); {
	case !ok:
		return true
	default:
		return v != "0" && v != "false" && v != "off"
	}
}

func choice(n markup.Node) Choice {
	if n.IsZero() {
		return Choice{}
	}
	return Choice{val(n), true}
}

func number(n markup.Node, limit int) int {
	v, _ := strconv.Atoi(val(n))
	return max(0, min(v, limit))
}

func oneOf(v, def string, more ...string) string {
	if slices.Contains(more, v) {
		return v
	}
	return def
}

func defaultProperties(k Kind) Properties {
	return Properties{FractionType: "bar", Grow: k == Delimiter, Shape: "centered", NoBreak: true, Show: true}
}

// maxColumns bounds the columns a matrix may describe.
const maxColumns = 64

// propertyElement is the name of the element that holds the properties.
func (i Item) propertyElement() string {
	if i.kind == Unknown || i.kind == Run {
		return ""
	}
	return i.kind.String() + "Pr"
}

// Properties returns the properties of an object.
func (i Item) Properties() Properties {
	p := defaultProperties(i.kind)
	if i.kind == Unknown || i.kind == Run {
		return p
	}
	var columns int
	for c := range child(i.node, i.propertyElement()).Elements() {
		if c.Name().Space != nsM {
			continue
		}
		switch c.LocalName() {
		case "chr":
			p.Char = choice(c)
		case "begChr":
			p.BeginChar = choice(c)
		case "sepChr":
			p.SeparatorChar = choice(c)
		case "endChr":
			p.EndChar = choice(c)
		case "pos":
			p.Position = choice(c)
		case "vertJc":
			p.VerticalJustification = choice(c)
		case "baseJc":
			p.BaseJustification = choice(c)
		case "type":
			p.FractionType = oneOf(val(c), "bar", "skw", "lin", "noBar")
		case "grow":
			p.Grow = on(c, true)
		case "shp":
			p.Shape = oneOf(val(c), "centered", "match")
		case "limLoc":
			p.LimitLocation = oneOf(val(c), "", "undOvr", "subSup")
		case "subHide":
			p.HideSubscript = on(c, false)
		case "supHide":
			p.HideSuperscript = on(c, false)
		case "degHide":
			p.HideDegree = on(c, false)
		case "opEmu":
			p.OperatorEmulator = on(c, false)
		case "noBreak":
			p.NoBreak = on(c, true)
		case "diff":
			p.Differential = on(c, false)
		case "hideTop":
			p.HideTop = on(c, false)
		case "hideBot":
			p.HideBottom = on(c, false)
		case "hideLeft":
			p.HideLeft = on(c, false)
		case "hideRight":
			p.HideRight = on(c, false)
		case "strikeH":
			p.StrikeHorizontal = on(c, false)
		case "strikeV":
			p.StrikeVertical = on(c, false)
		case "strikeBLTR":
			p.StrikeBottomLeftToTopRight = on(c, false)
		case "strikeTLBR":
			p.StrikeTopLeftToBottomRight = on(c, false)
		case "rSpRule":
			p.RowSpacingRule = number(c, 4)
		case "rSp":
			p.RowSpacing = number(c, 31680)
		case "cGpRule":
			p.ColumnGapRule = number(c, 4)
		case "cGp":
			p.ColumnGap = number(c, 31680)
		case "cSp":
			p.ColumnSpacing = number(c, 31680)
		case "plcHide":
			p.HidePlaceholders = on(c, false)
		case "maxDist":
			p.MaxDistribution = on(c, false)
		case "objDist":
			p.ObjectDistribution = on(c, false)
		case "show":
			p.Show = on(c, true)
		case "zeroWid":
			p.ZeroWidth = on(c, false)
		case "zeroAsc":
			p.ZeroAscent = on(c, false)
		case "zeroDesc":
			p.ZeroDescent = on(c, false)
		case "transp":
			p.Transparent = on(c, false)
		case "alnScr":
			p.AlignScripts = on(c, false)
		case "mcs":
			for mc := range c.Elements() {
				if !mc.Is(nsM, "mc") || columns >= maxColumns {
					continue
				}
				pr := child(mc, "mcPr")
				n := max(1, number(child(pr, "count"), maxColumns))
				columns += n
				p.Columns = append(p.Columns, Column{n, oneOf(val(child(pr, "mcJc")), "center", "left", "right")})
			}
		}
	}
	return p
}

// RunProperties are those of a run.
type RunProperties struct {
	// Literal takes operators as ordinary characters, and Normal shows the text
	// as it is, not as mathematics.
	Literal, Normal bool
	// Script is "roman" (the default), "script", "fraktur", "double-struck",
	// "sans-serif" or "monospace".
	Script string
	// Style is "p" (plain), "b", "i" (the default) or "bi"; StyleSet tells that
	// the run states it.
	Style    string
	StyleSet bool
	// Break is a manual line break before the run's operator. AlignAt, from 1,
	// puts the new line under that operator of the first, 0 for none.
	Break   bool
	AlignAt int
	// Align makes the run an alignment point.
	Align bool

	// What follows is from the run's w:rPr, where it has one. Size is in half
	// points, 0 for none; Color is RRGGBB or "".
	Size         int
	Bold, Italic bool
	Color, Font  string
}

// RunProperties returns the properties of a run.
func (i Item) RunProperties() RunProperties {
	p := RunProperties{Script: "roman", Style: "i"}
	for c := range i.node.Elements() {
		if !(c.LocalName() == "rPr") {
			continue
		}
		switch c.Name().Space {
		case nsM:
			p.Literal = on(child(c, "lit"), false)
			p.Normal = on(child(c, "nor"), false)
			p.Script = oneOf(val(child(c, "scr")), "roman", "script", "fraktur", "double-struck", "sans-serif", "monospace")
			if s := child(c, "sty"); !s.IsZero() {
				p.Style, p.StyleSet = oneOf(val(s), "i", "p", "b", "bi"), true
			}
			if b := child(c, "brk"); !b.IsZero() {
				p.Break = true
				v, _ := b.Attr(nsM, "alnAt")
				n, _ := strconv.Atoi(v)
				p.AlignAt = max(0, min(n, 255))
			}
			p.Align = on(child(c, "aln"), false)
		case nsW:
			for w := range c.Elements() {
				v, _ := w.Attr(nsW, "val")
				switch w.Name().Local {
				case "sz":
					n, _ := strconv.Atoi(v)
					p.Size = max(0, min(n, 3276))
				case "b":
					p.Bold = v != "0" && v != "false" && v != "off"
				case "i":
					p.Italic = v != "0" && v != "false" && v != "off"
				case "color":
					if _, err := strconv.ParseUint(v, 16, 32); err == nil && len(v) == 6 {
						p.Color = v
					}
				case "rFonts":
					p.Font, _ = w.Attr(nsW, "ascii")
				}
			}
		}
	}
	return p
}
