package sheetml

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xml2003/internal/common"
)

// attr reads an attribute of the spreadsheet namespace, which Excel writes
// with the ss prefix.
func attr(n markup.Node, name string) string {
	v, _ := n.Attr(Namespace, name)
	return v
}

func xattr(n markup.Node, name string) string {
	v, _ := n.Attr(nsExcel, name)
	return v
}

// rawStyle is a Style as written: the attributes of its elements, which a
// style inherits one by one from its parent.
type rawStyle struct {
	node                                          markup.Node
	parent, name                                  string
	font, interior, alignment, number, protection map[string]string
	borders                                       map[string]map[string]string
}

func attributes(n markup.Node) map[string]string {
	m := map[string]string{}
	for a := range n.Attrs() {
		if a.Name.Space == Namespace || a.Name.Space == nsExcel || a.Name.Space == "" && a.Prefix == "" {
			m[a.Name.Local] = a.Value
		}
	}
	return m
}

func readStyle(n markup.Node) *rawStyle {
	s := &rawStyle{node: n, parent: attr(n, "Parent"), name: attr(n, "Name"), borders: map[string]map[string]string{}}
	for e := range n.Elements() {
		switch e.LocalName() {
		case "Font":
			s.font = attributes(e)
		case "Interior":
			s.interior = attributes(e)
		case "Alignment":
			s.alignment = attributes(e)
		case "NumberFormat":
			s.number = attributes(e)
		case "Protection":
			s.protection = attributes(e)
		case "Borders":
			for b := range e.Elements() {
				if b.LocalName() == "Border" {
					s.borders[attr(b, "Position")] = attributes(b)
				}
			}
		}
	}
	return s
}

func overlay(base, over map[string]string) map[string]string {
	if len(base) == 0 {
		return over
	}
	out := map[string]string{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		out[k] = v
	}
	return out
}

// maxParents bounds a chain of styles that inherit from one another.
const maxParents = 32

// maxStyles bounds the styles of a workbook, Excel's own bound.
const maxStyles = 65_000

type styles struct {
	c   *common.Conversion
	raw map[string]*rawStyle
	// index holds the format index of each style already added, apart for
	// cells that hold a date.
	index map[styleKey]int
	into  *spreadsheet.Styles
}

type styleKey struct {
	id   string
	date bool
}

func (s *styles) read(n markup.Node) {
	for e := range n.Elements() {
		if e.LocalName() != "Style" {
			s.c.Unmapped(e)
			continue
		}
		id := attr(e, "ID")
		switch {
		case id == "":
			s.c.Repaired(e, "style-id", "a style without an id cannot be used")
		case s.raw[id] != nil:
			s.c.Repaired(e, "duplicate-style", "two styles have one id; the first is kept")
		case len(s.raw) >= maxStyles:
			s.c.Repaired(e, "too-many-styles", "styles past 65,000 are left out")
			return
		default:
			s.raw[id] = readStyle(e)
		}
	}
}

// resolved is the style with what it inherits.
func (s *styles) resolved(id string) *rawStyle {
	var chain []*rawStyle
	seen := map[string]bool{}
	defaulted := false
	for next := id; next != ""; {
		r := s.raw[next]
		if r == nil {
			if next != "Default" {
				var at markup.Node
				if len(chain) > 0 {
					at = chain[len(chain)-1].node
				}
				s.c.Repaired(at, "unknown-style", "a style that does not exist is named: "+common.Shorten(next))
			}
			break
		}
		if seen[next] || len(chain) >= maxParents {
			s.c.Repaired(r.node, "style-loop", "styles inherit from one another without end")
			break
		}
		seen[next] = true
		defaulted = defaulted || next == "Default"
		chain = append(chain, r)
		next = r.parent
	}
	// The Default style is the parent of a style that names none.
	if r := s.raw["Default"]; r != nil && !defaulted && id != "" {
		chain = append(chain, r)
	}
	out := &rawStyle{borders: map[string]map[string]string{}}
	for i := len(chain) - 1; i >= 0; i-- {
		r := chain[i]
		out.font = overlay(out.font, r.font)
		out.interior = overlay(out.interior, r.interior)
		out.alignment = overlay(out.alignment, r.alignment)
		out.number = overlay(out.number, r.number)
		out.protection = overlay(out.protection, r.protection)
		for k, v := range r.borders {
			out.borders[k] = v
		}
	}
	return out
}

// of returns the format index of a style id. A cell that holds a date and
// whose style shows it as a number is given a date format.
func (s *styles) of(id string, date bool) int {
	key := styleKey{id, date}
	if i, ok := s.index[key]; ok {
		return i
	}
	st := s.style(s.resolved(id))
	if date && (st.NumberFormat == "" || st.NumberFormat == "General") {
		st.NumberFormat = "m/d/yyyy h:mm"
	}
	i := 0
	if !plain(st) {
		var err error
		if i, err = s.into.Add(st); err != nil {
			var at markup.Node
			if r := s.raw[id]; r != nil {
				at = r.node
			}
			s.c.Repaired(at, "bad-style", "a style cannot be stored and is left out")
			i = 0
		}
	}
	s.index[key] = i
	return i
}

// plain reports whether a style says no more than the workbook's default,
// which is what Excel's Default style does.
func plain(st spreadsheet.Style) bool {
	f := st.Font
	if (f.Name == "" || f.Name == "Calibri") && (f.SizePoints == 0 || f.SizePoints == 11) {
		f.Name, f.SizePoints = "", 0
	}
	if f.Color == spreadsheet.RGB(0) {
		f.Color = spreadsheet.Color{}
	}
	f.Family, f.Charset = 0, 0
	st.Font = f
	if st.NumberFormat == "General" {
		st.NumberFormat = ""
	}
	return st == spreadsheet.Style{}
}

// namedFormats gives the format codes of the names the format takes from the
// VBA Format function.
var namedFormats = map[string]string{
	"General": "General", "General Number": "General", "General Date": "m/d/yyyy h:mm",
	"Long Date": "[$-F800]dddd\\,\\ mmmm\\ dd\\,\\ yyyy", "Medium Date": "d-mmm-yy", "Short Date": "mm-dd-yy",
	"Long Time": "[$-F400]h:mm:ss AM/PM", "Medium Time": "h:mm AM/PM", "Short Time": "h:mm",
	"Currency":      "$#,##0.00_);[Red]($#,##0.00)",
	"Euro Currency": "[$€-2]\\ #,##0.00_);[Red]([$€-2]\\ #,##0.00)",
	"Fixed":         "0.00", "Standard": "#,##0.00", "Percent": "0.00%", "Scientific": "0.00E+00",
	"Yes/No": `"Yes";"Yes";"No"`, "True/False": `"True";"True";"False"`, "On/Off": `"On";"On";"Off"`,
}

var patterns = map[string]string{
	"Solid": "solid", "Gray75": "darkGray", "Gray50": "mediumGray", "Gray25": "lightGray", "Gray125": "gray125",
	"Gray0625": "gray0625", "HorzStripe": "darkHorizontal", "VertStripe": "darkVertical",
	"ReverseDiagStripe": "darkDown", "DiagStripe": "darkUp", "DiagCross": "darkGrid",
	"ThickDiagCross": "darkTrellis", "ThinHorzStripe": "lightHorizontal", "ThinVertStripe": "lightVertical",
	"ThinReverseDiagStripe": "lightDown", "ThinDiagStripe": "lightUp", "ThinHorzCross": "lightGrid",
	"ThinDiagCross": "lightTrellis",
}

var horizontal = map[string]string{"Left": "left", "Center": "center", "Right": "right", "Fill": "fill",
	"Justify": "justify", "CenterAcrossSelection": "centerContinuous", "Distributed": "distributed",
	"JustifyDistributed": "distributed"}

var vertical = map[string]string{"Top": "top", "Center": "center", "Justify": "justify", "Distributed": "distributed",
	"JustifyDistributed": "distributed"}

var underlines = map[string]string{"Single": "single", "Double": "double",
	"SingleAccounting": "singleAccounting", "DoubleAccounting": "doubleAccounting"}

var scripts = map[string]string{"Superscript": "superscript", "Subscript": "subscript"}

// lookup reads a value of a fixed set; the values that mean the default are
// not in the table.
func (s *styles) lookup(at markup.Node, m map[string]string, v string) string {
	out, ok := m[v]
	if !ok {
		switch v {
		case "", "None", "Automatic", "Bottom":
		default:
			s.c.Repaired(at, "bad-value", "an unknown value of a style is left out: "+common.Shorten(v))
		}
	}
	return out
}

func flag(v string) bool { return v == "1" || strings.EqualFold(v, "true") }

func (s *styles) color(at markup.Node, v string) spreadsheet.Color {
	rgb, ok, known := colorValue(v)
	if !known {
		s.c.Repaired(at, "bad-color", "a colour is not one and is left out")
	}
	if !ok {
		return spreadsheet.Color{}
	}
	return spreadsheet.RGB(rgb)
}

// colorNames are the colour names of HTML, which the format allows in place
// of a number.
var colorNames = func() map[string]string {
	m := map[string]string{}
	for _, n := range strings.Fields("aliceBlue antiqueWhite aqua aquamarine azure beige bisque black " +
		"blanchedAlmond blue blueViolet brown burlyWood cadetBlue chartreuse chocolate coral cornflowerBlue " +
		"cornsilk crimson cyan darkBlue darkCyan darkGoldenrod darkGray darkGreen darkKhaki darkMagenta " +
		"darkOliveGreen darkOrange darkOrchid darkRed darkSalmon darkSeaGreen darkSlateBlue darkSlateGray " +
		"darkTurquoise darkViolet deepPink deepSkyBlue dimGray dodgerBlue firebrick floralWhite forestGreen " +
		"fuchsia gainsboro ghostWhite gold goldenrod gray green greenYellow honeydew hotPink indianRed indigo " +
		"ivory khaki lavender lavenderBlush lawnGreen lemonChiffon lightBlue lightCoral lightCyan " +
		"lightGoldenrodYellow lightGray lightGreen lightPink lightSalmon lightSeaGreen lightSkyBlue " +
		"lightSlateGray lightSteelBlue lightYellow lime limeGreen linen magenta maroon mediumAquamarine " +
		"mediumBlue mediumOrchid mediumPurple mediumSeaGreen mediumSlateBlue mediumSpringGreen mediumTurquoise " +
		"mediumVioletRed midnightBlue mintCream mistyRose moccasin navajoWhite navy oldLace olive oliveDrab " +
		"orange orangeRed orchid paleGoldenrod paleGreen paleTurquoise paleVioletRed papayaWhip peachPuff peru " +
		"pink plum powderBlue purple red rosyBrown royalBlue saddleBrown salmon sandyBrown seaGreen seaShell " +
		"sienna silver skyBlue slateBlue slateGray snow springGreen steelBlue tan teal thistle tomato turquoise " +
		"violet wheat white whiteSmoke yellow yellowGreen") {
		m[strings.ToLower(n)] = n
	}
	return m
}()

// colorValue reads "#rrggbb" or a colour name. ok is false for the automatic
// colour, known for anything that is a colour.
func colorValue(v string) (rgb uint32, ok, known bool) {
	v = strings.TrimSpace(v)
	switch strings.ToLower(v) {
	case "", "automatic", "auto", "windowtext", "none":
		return 0, false, true
	}
	if h, found := strings.CutPrefix(v, "#"); found {
		x, err := strconv.ParseUint(h, 16, 32)
		if err != nil || len(h) != 6 {
			return 0, false, false
		}
		return uint32(x), true, true
	}
	if name, found := colorNames[strings.ToLower(v)]; found {
		if c, ok := drawing.PresetColor(name).Resolve(drawing.ColorContext{}); ok {
			return uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B), true, true
		}
	}
	return 0, false, false
}

func borderStyle(line, weight string) string {
	w, _ := strconv.Atoi(weight)
	w = min(max(w, 0), 3)
	heavy := w >= 2
	switch line {
	case "Continuous":
		return []string{"hair", "thin", "medium", "thick"}[w]
	case "Double":
		return "double"
	case "Dot":
		return "dotted"
	case "Dash":
		if heavy {
			return "mediumDashed"
		}
		return "dashed"
	case "DashDot":
		if heavy {
			return "mediumDashDot"
		}
		return "dashDot"
	case "DashDotDot":
		if heavy {
			return "mediumDashDotDot"
		}
		return "dashDotDot"
	case "SlantDashDot":
		return "slantDashDot"
	}
	return ""
}

func (s *styles) style(r *rawStyle) spreadsheet.Style {
	var st spreadsheet.Style
	at := r.node

	f := r.font
	st.Font.Name = f["FontName"]
	if v, ok := common.Float(f["Size"]); ok && v > 0 && v <= 409 {
		st.Font.SizePoints = v
	}
	st.Font.Bold, st.Font.Italic = flag(f["Bold"]), flag(f["Italic"])
	st.Font.Strike = flag(f["StrikeThrough"])
	st.Font.Outline, st.Font.Shadow = flag(f["Outline"]), flag(f["Shadow"])
	st.Font.Underline = s.lookup(at, underlines, f["Underline"])
	st.Font.VertAlign = s.lookup(at, scripts, f["VerticalAlign"])
	st.Font.Color = s.color(at, f["Color"])
	if v, _, ok := common.Int(f["CharSet"]); ok && v >= 0 && v <= 255 {
		st.Font.Charset = int(v)
	}
	st.Font.Family = map[string]int{"Roman": 1, "Swiss": 2, "Modern": 3, "Script": 4, "Decorative": 5}[f["Family"]]

	switch p := r.interior["Pattern"]; p {
	case "", "None":
	case "Solid":
		st.Fill.Pattern = "solid"
		st.Fill.Foreground = s.color(at, r.interior["Color"])
	default:
		// Color fills behind and PatternColor draws the pattern.
		st.Fill.Pattern = s.lookup(at, patterns, p)
		st.Fill.Foreground = s.color(at, r.interior["PatternColor"])
		st.Fill.Background = s.color(at, r.interior["Color"])
	}

	for position, b := range r.borders {
		line := spreadsheet.BorderLine{Style: borderStyle(b["LineStyle"], b["Weight"]),
			Color: s.color(at, b["Color"])}
		if line.Style == "" {
			continue
		}
		switch position {
		case "Left":
			st.Border.Left = line
		case "Right":
			st.Border.Right = line
		case "Top":
			st.Border.Top = line
		case "Bottom":
			st.Border.Bottom = line
		case "DiagonalLeft", "DiagonalRight":
			// DiagonalLeft starts at the top left. Both share one line.
			if position == "DiagonalLeft" {
				st.Border.DiagonalDown = true
			} else {
				st.Border.DiagonalUp = true
			}
			if st.Border.Diagonal.Style == "" || position == "DiagonalLeft" {
				st.Border.Diagonal = line
			}
		default:
			s.c.Repaired(at, "bad-value", "a border of an unknown position is left out")
		}
	}

	a := r.alignment
	st.Alignment.Horizontal = s.lookup(at, horizontal, a["Horizontal"])
	st.Alignment.Vertical = s.lookup(at, vertical, a["Vertical"])
	st.Alignment.JustifyLastLine = a["Horizontal"] == "JustifyDistributed"
	st.Alignment.WrapText, st.Alignment.ShrinkToFit = flag(a["WrapText"]), flag(a["ShrinkToFit"])
	if v, _, ok := common.Int(a["Indent"]); ok && v > 0 {
		st.Alignment.Indent = int(min(v, 250))
	}
	if v, _, ok := common.Int(a["Rotate"]); ok && v >= -90 && v <= 90 {
		// ECMA-376 Part 1, 18.8.1: 91 to 180 turn downwards by the value
		// less 90.
		if v < 0 {
			v = 90 - v
		}
		st.Alignment.Rotation = int(v)
	}
	if flag(a["VerticalText"]) {
		st.Alignment.Rotation = 255
	}
	st.Alignment.ReadingOrder = map[string]int{"LeftToRight": 1, "RightToLeft": 2}[a["ReadingOrder"]]

	if code := r.number["Format"]; code != "" {
		if named, ok := namedFormats[code]; ok {
			code = named
		}
		switch {
		case !limits.FormatFits(code, limits.NumberFormatLength):
			s.c.Omit(at, "number-format", "a number format of more than 254 characters is left out")
		case code != "General":
			st.NumberFormat = code
		}
	}
	st.Unlocked = r.protection["Protected"] == "0"
	st.FormulaHidden = flag(r.protection["HideFormula"])
	return st
}
