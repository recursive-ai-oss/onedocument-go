package rtfread

import "slices"

func defaultChar() CharProps { return CharProps{Font: -1, Size: 24, Scale: 100, Style: -1} }

func defaultPara() ParaProps { return ParaProps{Outline: -1} }

// DefaultChar is the character formatting of \plain.
func DefaultChar() CharProps { return defaultChar() }

// DefaultPara is the paragraph formatting of \pard.
func DefaultPara() ParaProps { return defaultPara() }

var underlines = map[string]string{"ul": "single", "uld": "dotted", "uldb": "double", "ulw": "words", "ulwave": "wave",
	"uldash": "dash", "uldashd": "dotDash", "uldashdd": "dotDotDash", "ulth": "thick", "ulthd": "dottedHeavy",
	"ulthdash": "dashedHeavy", "ulthdashd": "dashDotHeavy", "ulthdashdd": "dashDotDotHeavy", "ulhwave": "wavyHeavy",
	"ulldash": "dashLong", "ulthldash": "dashLongHeavy", "ululdbwave": "wavyDouble"}

// toggle is the value of a word that is on by itself and off with 0.
func toggle(has bool, n int) bool { return !has || n != 0 }

// char applies a character formatting word and reports whether it is one.
func char(c *CharProps, name string, has bool, n int) bool {
	on := toggle(has, n)
	if u, ok := underlines[name]; ok {
		if on {
			c.Underline = u
		} else {
			c.Underline = ""
		}
		return true
	}
	value := func(def int) int {
		if has {
			return n
		}
		return def
	}
	switch name {
	case "plain":
		rev := *c
		*c = defaultChar()
		c.Inserted, c.InsAuthor, c.InsTime = rev.Inserted, rev.InsAuthor, rev.InsTime
		c.Deleted, c.DelAuthor, c.DelTime = rev.Deleted, rev.DelAuthor, rev.DelTime
	case "b":
		c.Bold = on
	case "i":
		c.Italic = on
	case "ulnone":
		c.Underline = ""
	case "ulc":
		c.UnderlineColor = n
	case "strike":
		c.Strike = on
	case "striked":
		c.DoubleStrike = on
	case "caps":
		c.Caps = on
	case "scaps":
		c.SmallCaps = on
	case "v":
		c.Hidden = on
	case "outl":
		c.Outline = on
	case "shad":
		c.Shadow = on
	case "embo":
		c.Emboss = on
	case "impr":
		c.Imprint = on
	case "super":
		c.Vertical = 0
		if on {
			c.Vertical = 1
		}
	case "sub":
		c.Vertical = 0
		if on {
			c.Vertical = -1
		}
	case "nosupersub":
		c.Vertical = 0
	case "up":
		c.Position = clamp(value(6), 0, 3168)
	case "dn":
		c.Position = -clamp(value(6), 0, 3168)
	case "expnd":
		c.Spacing = clamp(n, -6336, 6336) * 5
	case "expndtw":
		c.Spacing = clamp(n, -31680, 31680)
	case "charscalex":
		c.Scale = clamp(value(100), 1, 600)
	case "kerning":
		c.Kern = clamp(n, 0, 3276)
	case "fs":
		c.Size = clamp(value(24), 1, 3276)
	case "f":
		c.Font = n
	case "cf":
		c.Color = n
	case "highlight":
		c.Highlight = n
	case "cb", "chcbpat":
		c.Back = n
	case "lang":
		c.Lang = n
	case "cs":
		c.Style = n
	case "rtlch":
		c.RTL = true
	case "ltrch":
		c.RTL = false
	case "revised":
		c.Inserted = on
	case "deleted":
		c.Deleted = on
	case "revauth":
		c.InsAuthor = n
	case "revauthdel":
		c.DelAuthor = n
	case "revdttm":
		c.InsTime = uint32(n)
	case "revdttmdel":
		c.DelTime = uint32(n)
	default:
		return false
	}
	return true
}

func clamp(n, lo, hi int) int { return min(max(n, lo), hi) }

// twips keeps a measurement within what a page can use.
func twips(n int) int { return clamp(n, -31680, 31680) }

var alignments = map[string]string{"ql": "", "qr": "right", "qc": "center", "qj": "both", "qd": "distribute"}

var tabKinds = map[string]string{"tqr": "right", "tqc": "center", "tqdec": "decimal"}

var tabLeaders = map[string]string{"tldot": "dot", "tlmdot": "middleDot", "tlhyph": "hyphen", "tlul": "underscore",
	"tlth": "heavy", "tleq": "none"}

const maxTabs = 64

// para applies a paragraph formatting word and reports whether it is one.
// next holds the kind and leader of the tab stop being defined.
func para(p *ParaProps, next *Tab, name string, has bool, n int) bool {
	if a, ok := alignments[name]; ok {
		p.Align = a
		return true
	}
	if k, ok := tabKinds[name]; ok {
		next.Align = k
		return true
	}
	if l, ok := tabLeaders[name]; ok {
		next.Leader = l
		return true
	}
	switch name {
	case "pard":
		*p = defaultPara()
		*next = Tab{}
	case "s":
		p.Style = n
	case "li", "lin":
		p.Left = twips(n)
	case "ri", "rin":
		p.Right = twips(n)
	case "fi":
		p.First = twips(n)
	case "sb":
		p.Before = twips(n)
	case "sa":
		p.After = twips(n)
	case "sbauto":
		p.BeforeAuto = toggle(has, n)
	case "saauto":
		p.AfterAuto = toggle(has, n)
	case "sl":
		p.Line = twips(n)
	case "slmult":
		p.LineMultiple = n == 1
	case "keep":
		p.Keep = true
	case "keepn":
		p.KeepNext = true
	case "pagebb":
		p.PageBefore = true
	case "widctlpar":
		p.Widow, p.NoWidow = true, false
	case "nowidctlpar":
		p.Widow, p.NoWidow = false, true
	case "contextualspace":
		p.Contextual = true
	case "rtlpar":
		p.RTL = true
	case "ltrpar":
		p.RTL = false
	case "outlinelevel":
		p.Outline = -1
		if n >= 0 && n < 9 {
			p.Outline = n
		}
	case "cbpat":
		p.Fill = n
	case "ls":
		p.List = n
	case "ilvl":
		p.Level = clamp(n, 0, 8)
	case "intbl":
		p.InTable = true
	case "itap":
		p.Itap = clamp(n, 0, maxTableDepth)
	case "tx", "tb":
		if len(p.Tabs) < maxTabs {
			t := *next
			t.Pos = twips(n)
			if name == "tb" {
				t.Align = "bar"
			}
			if t.Align == "" {
				t.Align = "left"
			}
			// The slice is shared with the states of outer groups.
			p.Tabs = append(slices.Clip(p.Tabs), t)
		}
		*next = Tab{}
	default:
		return false
	}
	return true
}

var borderStyles = map[string]string{"brdrs": "single", "brdrth": "thick", "brdrsh": "single", "brdrdb": "double",
	"brdrdot": "dotted", "brdrdash": "dashed", "brdrhair": "single", "brdrdashsm": "dashSmallGap", "brdrdashd": "dotDash",
	"brdrdashdd": "dotDotDash", "brdrtriple": "triple", "brdrwavy": "wave", "brdrwavydb": "doubleWave",
	"brdrinset": "inset", "brdroutset": "outset", "brdremboss": "threeDEmboss", "brdrengrave": "threeDEngrave",
	"brdrtnthsg": "thinThickSmallGap", "brdrthtnsg": "thickThinSmallGap", "brdrnone": "", "brdrnil": "", "brdrtbl": ""}

// border applies a word that describes the border being defined.
func border(b *Border, name string, n int) bool {
	if s, ok := borderStyles[name]; ok {
		b.Style = s
		if name == "brdrhair" {
			b.Width = 5
		}
		return true
	}
	switch name {
	case "brdrw":
		b.Width = clamp(n, 0, 1440)
	case "brsp":
		b.Space = clamp(n, 0, 620)
	case "brdrcf":
		b.Color = n
	default:
		return false
	}
	return true
}

var numberFormats = map[int]string{0: "decimal", 1: "upperRoman", 2: "lowerRoman", 3: "upperLetter", 4: "lowerLetter",
	5: "ordinal", 6: "cardinalText", 7: "ordinalText", 10: "ideographDigital", 11: "japaneseCounting", 12: "aiueo",
	13: "iroha", 14: "decimalFullWidth", 15: "decimalHalfWidth", 16: "japaneseLegal", 18: "decimalEnclosedCircle",
	20: "aiueoFullWidth", 21: "irohaFullWidth", 22: "decimalZero", 23: "bullet", 24: "ganada", 25: "chosung",
	26: "decimalEnclosedFullstop", 27: "decimalEnclosedParen", 45: "hebrew1", 46: "arabicAlpha", 47: "hebrew2",
	48: "arabicAbjad", 255: "none"}

// NumberFormat returns the \levelnfc number of a number format.
func NumberFormat(format string) (int, bool) {
	for n, f := range numberFormats {
		if f == format {
			return n, true
		}
	}
	return 0, false
}
