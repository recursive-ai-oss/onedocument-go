package equation

import (
	"strconv"

	"recursiveai.org/go/onedocument/markup"
)

// Settings are the math settings of a document (m:mathPr, ECMA-376 Part 1,
// 22.1.2.62). Lengths are in twips. [DefaultSettings] is what Word takes where
// nothing is said.
type Settings struct {
	MathFont string
	// BreakBinary puts a line break "before" or "after" a binary operator, or
	// repeats it ("repeat"). BreakSubtraction is what a repeated minus becomes
	// at the end of one line and the start of the next: "--", "-+" or "+-".
	BreakBinary, BreakSubtraction string
	// SmallFractions makes the fractions of display equations smaller.
	SmallFractions bool
	// DisplayDefaults places display equations by the settings here; without it
	// they follow their paragraph.
	DisplayDefaults         bool
	LeftMargin, RightMargin int
	// Justification is "left", "right", "center" or "centerGroup".
	Justification string
	// WrapIndent indents the lines a broken equation goes on with, unless
	// WrapRight puts them at the right.
	WrapIndent int
	WrapRight  bool
	// IntegralLimits and NaryLimits are "undOvr" or "subSup".
	IntegralLimits, NaryLimits string
	// The space before and after an equation, between those of a paragraph and
	// between the lines of one.
	PreSpacing, PostSpacing, InterSpacing, IntraSpacing int
}

// DefaultSettings returns the settings of a document that states none.
func DefaultSettings() Settings {
	return Settings{MathFont: "Cambria Math", BreakBinary: "before", BreakSubtraction: "--", DisplayDefaults: true,
		Justification: "centerGroup", WrapIndent: 1440, IntegralLimits: "subSup", NaryLimits: "undOvr"}
}

const maxTwips = 31680

// ParseSettings reads an m:mathPr element; the zero Node gives the defaults.
func ParseSettings(n markup.Node) Settings {
	s := DefaultSettings()
	for c := range n.Elements() {
		if c.Name().Space != nsM {
			continue
		}
		switch c.LocalName() {
		case "mathFont":
			if v := val(c); v != "" {
				s.MathFont = v
			}
		case "brkBin":
			s.BreakBinary = oneOf(val(c), "before", "after", "repeat")
		case "brkBinSub":
			s.BreakSubtraction = oneOf(val(c), "--", "-+", "+-")
		case "smallFrac":
			s.SmallFractions = on(c, false)
		case "dispDef":
			s.DisplayDefaults = on(c, true)
		case "lMargin":
			s.LeftMargin = number(c, maxTwips)
		case "rMargin":
			s.RightMargin = number(c, maxTwips)
		case "defJc":
			s.Justification = oneOf(val(c), "centerGroup", "left", "right", "center")
		case "wrapIndent":
			s.WrapIndent = number(c, maxTwips)
		case "wrapRight":
			s.WrapRight = on(c, false)
		case "intLim":
			s.IntegralLimits = oneOf(val(c), "subSup", "undOvr")
		case "naryLim":
			s.NaryLimits = oneOf(val(c), "undOvr", "subSup")
		case "preSp":
			s.PreSpacing = number(c, maxTwips)
		case "postSp":
			s.PostSpacing = number(c, maxTwips)
		case "interSp":
			s.InterSpacing = number(c, maxTwips)
		case "intraSp":
			s.IntraSpacing = number(c, maxTwips)
		}
	}
	return s
}

var settingsOrder = []string{"mathFont", "brkBin", "brkBinSub", "smallFrac", "dispDef", "lMargin", "rMargin", "defJc",
	"preSp", "postSp", "interSp", "intraSp", "wrapIndent", "wrapRight", "intLim", "naryLim"}

func (s Settings) values() map[string]string {
	flag := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	n := strconv.Itoa
	return map[string]string{"mathFont": s.MathFont, "brkBin": s.BreakBinary, "brkBinSub": s.BreakSubtraction,
		"smallFrac": flag(s.SmallFractions), "dispDef": flag(s.DisplayDefaults), "lMargin": n(s.LeftMargin),
		"rMargin": n(s.RightMargin), "defJc": s.Justification, "preSp": n(s.PreSpacing), "postSp": n(s.PostSpacing),
		"interSp": n(s.InterSpacing), "intraSp": n(s.IntraSpacing), "wrapIndent": n(s.WrapIndent),
		"wrapRight": flag(s.WrapRight), "intLim": s.IntegralLimits, "naryLim": s.NaryLimits}
}

// Apply changes an m:mathPr element to say s. Only settings that differ from
// what the element says now are written; everything else stays.
func (s Settings) Apply(mathPr markup.Node) error {
	now, want := ParseSettings(mathPr).values(), s.values()
	for _, name := range settingsOrder {
		if now[name] == want[name] {
			continue
		}
		if err := setChild(mathPr, settingsOrder, name, want[name], true); err != nil {
			return err
		}
	}
	return nil
}
