package spreadsheet

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/builtinstyle"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
)

// Font is a font of a style. In a [Style] the zero Font stands for the
// workbook's default font; in a [DifferentialStyle] each zero field is left as
// it is.
type Font struct {
	Name string
	// SizePoints is the size in points.
	SizePoints float64
	Bold       bool
	Italic     bool
	Strike     bool
	Outline    bool
	Shadow     bool
	Condense   bool
	Extend     bool
	// Underline is "", "single", "double", "singleAccounting" or
	// "doubleAccounting".
	Underline string
	// VertAlign is "", "superscript" or "subscript".
	VertAlign string
	Color     Color
	Family    int
	Charset   int
	// Scheme is "", "major" or "minor": the theme font this one follows.
	Scheme string
}

// Fill is the background of a cell: a pattern, or a gradient.
type Fill struct {
	// Pattern is a pattern type of ECMA-376 Part 1, 18.18.55, such as "solid";
	// "" is no fill. A solid fill shows Foreground.
	Pattern    string
	Foreground Color
	Background Color
	Gradient   *Gradient
}

// Gradient is a fill that shades from colour to colour.
type Gradient struct {
	// Type is "linear", or "path" for a fill from a rectangle outwards.
	Type string
	// Degree is the angle of a linear gradient.
	Degree                   float64
	Left, Right, Top, Bottom float64
	Stops                    []GradientStop
}

// GradientStop is the colour at a position from 0 to 1.
type GradientStop struct {
	Position float64
	Color    Color
}

// BorderLine is one edge of a border. Style is a line style of ECMA-376 Part
// 1, 18.18.3, such as "thin"; "" is no line.
type BorderLine struct {
	Style string
	Color Color
}

// Border is the lines around a cell. Vertical and Horizontal are used inside
// ranges by differential and table styles.
type Border struct {
	Left, Right, Top, Bottom BorderLine
	Diagonal                 BorderLine
	Vertical, Horizontal     BorderLine
	DiagonalUp, DiagonalDown bool
}

// Alignment places the content of a cell.
type Alignment struct {
	// Horizontal is "", "left", "center", "right", "fill", "justify",
	// "centerContinuous" or "distributed".
	Horizontal string
	// Vertical is "" (bottom), "top", "center", "justify" or "distributed".
	Vertical        string
	WrapText        bool
	ShrinkToFit     bool
	JustifyLastLine bool
	Indent          int
	// Rotation is 0 to 180 degrees (91 to 180 run downwards), or 255 for
	// stacked text.
	Rotation     int
	ReadingOrder int
}

// Style is everything about how a cell looks and behaves. The zero Style is
// the workbook's default.
type Style struct {
	// Name is the named cell style the style is based on; "" is Normal.
	Name string
	// NumberFormat is a format code; "" is General.
	NumberFormat string
	Font         Font
	Fill         Fill
	Border       Border
	Alignment    Alignment
	// Unlocked and FormulaHidden take effect on a protected sheet.
	Unlocked      bool
	FormulaHidden bool
	// QuotePrefix marks text typed with a leading apostrophe.
	QuotePrefix bool
}

// DifferentialStyle is what a conditional format or table style changes: the
// parts that are not nil or zero.
type DifferentialStyle struct {
	NumberFormat string
	Font         *Font
	Fill         *Fill
	Border       *Border
	Alignment    *Alignment
}

func fontElem(f Font, name, nameTag string) *elem {
	e := el(name)
	on := func(tag string, v bool) {
		if v {
			e.add(el(tag))
		}
	}
	val := func(tag, v string) {
		if v != "" {
			e.add(el(tag, "val", v))
		}
	}
	// rPr and font take their children in any order; this is Excel's.
	if nameTag == "rFont" {
		val(nameTag, f.Name)
	}
	on("b", f.Bold)
	on("i", f.Italic)
	on("strike", f.Strike)
	on("condense", f.Condense)
	on("extend", f.Extend)
	on("outline", f.Outline)
	on("shadow", f.Shadow)
	if f.Underline == "single" {
		e.add(el("u"))
	} else {
		val("u", f.Underline)
	}
	val("vertAlign", f.VertAlign)
	if f.SizePoints > 0 {
		val("sz", strconv.FormatFloat(f.SizePoints, 'f', -1, 64))
	}
	e.add(colorElem("color", f.Color))
	if nameTag != "rFont" {
		val(nameTag, f.Name)
	}
	if f.Family != 0 {
		val("family", strconv.Itoa(f.Family))
	}
	if f.Charset != 0 {
		val("charset", strconv.Itoa(f.Charset))
	}
	val("scheme", f.Scheme)
	return e
}

func parseFont(n markup.Node) Font {
	var f Font
	for c := range n.Elements() {
		if c.Name().Space != nsMain {
			continue
		}
		on := func() bool { return attrBool(c, "val", true) }
		switch c.LocalName() {
		case "name", "rFont":
			f.Name = attr(c, "val")
		case "sz":
			f.SizePoints = attrFloat(c, "val", 0)
		case "b":
			f.Bold = on()
		case "i":
			f.Italic = on()
		case "strike":
			f.Strike = on()
		case "outline":
			f.Outline = on()
		case "shadow":
			f.Shadow = on()
		case "condense":
			f.Condense = on()
		case "extend":
			f.Extend = on()
		case "u":
			f.Underline = attr(c, "val")
			if f.Underline == "" {
				f.Underline = "single"
			} else if f.Underline == "none" {
				f.Underline = ""
			}
		case "vertAlign":
			if v := attr(c, "val"); v != "baseline" {
				f.VertAlign = v
			}
		case "color":
			f.Color = parseColor(c)
		case "family":
			f.Family = attrInt(c, "val", 0)
		case "charset":
			f.Charset = attrInt(c, "val", 0)
		case "scheme":
			if v := attr(c, "val"); v != "none" {
				f.Scheme = v
			}
		}
	}
	return f
}

func fillElem(f Fill, differential bool) *elem {
	e := el("fill")
	if g := f.Gradient; g != nil {
		x := el("gradientFill")
		if g.Type == "path" {
			x.set("type", "path")
		}
		num := func(name string, v float64) {
			if v != 0 {
				x.set(name, strconv.FormatFloat(v, 'f', -1, 64))
			}
		}
		num("degree", g.Degree)
		num("left", g.Left)
		num("right", g.Right)
		num("top", g.Top)
		num("bottom", g.Bottom)
		for _, s := range g.Stops {
			x.add(el("stop", "position", strconv.FormatFloat(s.Position, 'f', -1, 64)).add(colorElem("color", s.Color)))
		}
		return e.add(x)
	}
	pattern := f.Pattern
	fg, bg := f.Foreground, f.Background
	if differential {
		// Excel reads the colour of a solid differential fill from bgColor.
		if pattern == "solid" {
			fg, bg = bg, fg
		}
	} else if pattern == "" {
		pattern = "none"
	}
	p := el("patternFill").opt("patternType", pattern)
	p.add(colorElem("fgColor", fg), colorElem("bgColor", bg))
	return e.add(p)
}

func parseFill(n markup.Node, differential bool) Fill {
	var f Fill
	if p := n.Child(nsMain, "patternFill"); !p.IsZero() {
		f.Pattern = attr(p, "patternType")
		f.Foreground = parseColor(p.Child(nsMain, "fgColor"))
		f.Background = parseColor(p.Child(nsMain, "bgColor"))
		if differential && (f.Pattern == "solid" || f.Pattern == "" && f.Background.Kind != NoColor) {
			f.Pattern = "solid"
			f.Foreground, f.Background = f.Background, f.Foreground
		}
		if f.Pattern == "none" {
			f.Pattern = ""
		}
		return f
	}
	if x := n.Child(nsMain, "gradientFill"); !x.IsZero() {
		g := &Gradient{Type: attr(x, "type"), Degree: attrFloat(x, "degree", 0),
			Left: attrFloat(x, "left", 0), Right: attrFloat(x, "right", 0),
			Top: attrFloat(x, "top", 0), Bottom: attrFloat(x, "bottom", 0)}
		if g.Type == "" {
			g.Type = "linear"
		}
		for s := range x.Elements() {
			if s.Is(nsMain, "stop") {
				g.Stops = append(g.Stops, GradientStop{attrFloat(s, "position", 0), parseColor(s.Child(nsMain, "color"))})
			}
		}
		f.Gradient = g
	}
	return f
}

func borderElem(b Border, differential bool) *elem {
	e := el("border").flag("diagonalUp", b.DiagonalUp).flag("diagonalDown", b.DiagonalDown)
	line := func(name string, l BorderLine) {
		x := el(name).opt("style", l.Style)
		x.add(colorElem("color", l.Color))
		if differential && l == (BorderLine{}) {
			return
		}
		e.add(x)
	}
	line("left", b.Left)
	line("right", b.Right)
	line("top", b.Top)
	line("bottom", b.Bottom)
	line("diagonal", b.Diagonal)
	if differential {
		line("vertical", b.Vertical)
		line("horizontal", b.Horizontal)
	}
	return e
}

func parseBorder(n markup.Node) Border {
	b := Border{DiagonalUp: attrBool(n, "diagonalUp", false), DiagonalDown: attrBool(n, "diagonalDown", false)}
	line := func(c markup.Node) BorderLine {
		l := BorderLine{Style: attr(c, "style"), Color: parseColor(c.Child(nsMain, "color"))}
		if l.Style == "none" {
			l.Style = ""
		}
		return l
	}
	for c := range n.Elements() {
		switch c.LocalName() {
		case "left", "start":
			b.Left = line(c)
		case "right", "end":
			b.Right = line(c)
		case "top":
			b.Top = line(c)
		case "bottom":
			b.Bottom = line(c)
		case "diagonal":
			b.Diagonal = line(c)
		case "vertical":
			b.Vertical = line(c)
		case "horizontal":
			b.Horizontal = line(c)
		}
	}
	return b
}

func alignmentElem(a Alignment) *elem {
	if a == (Alignment{}) {
		return nil
	}
	e := el("alignment").opt("horizontal", a.Horizontal).opt("vertical", a.Vertical)
	if a.Rotation != 0 {
		e.num("textRotation", a.Rotation)
	}
	e.flag("wrapText", a.WrapText)
	if a.Indent != 0 {
		e.num("indent", a.Indent)
	}
	e.flag("justifyLastLine", a.JustifyLastLine).flag("shrinkToFit", a.ShrinkToFit)
	if a.ReadingOrder != 0 {
		e.num("readingOrder", a.ReadingOrder)
	}
	return e
}

func parseAlignment(n markup.Node) Alignment {
	return Alignment{
		Horizontal: strings.TrimPrefix(attr(n, "horizontal"), "general"), Vertical: attr(n, "vertical"),
		WrapText: attrBool(n, "wrapText", false), ShrinkToFit: attrBool(n, "shrinkToFit", false),
		JustifyLastLine: attrBool(n, "justifyLastLine", false), Indent: attrInt(n, "indent", 0),
		Rotation: attrInt(n, "textRotation", 0), ReadingOrder: attrInt(n, "readingOrder", 0),
	}
}

// xf is one cell format or cell style format (ECMA-376 Part 1, 18.8.45).
type xf struct {
	numFmt, font, fill, border, parent int
	align                              Alignment
	unlocked, hidden, quote            bool
	hasAlign, hasProtection            bool
	// unread reports content this package does not model.
	unread bool
}

func parseXf(n markup.Node) xf {
	x := xf{numFmt: attrInt(n, "numFmtId", 0), font: attrInt(n, "fontId", 0), fill: attrInt(n, "fillId", 0),
		border: attrInt(n, "borderId", 0), parent: attrInt(n, "xfId", 0), quote: attrBool(n, "quotePrefix", false),
		unread: attrBool(n, "pivotButton", false)}
	for c := range n.Elements() {
		switch {
		case c.Is(nsMain, "alignment"):
			x.align, x.hasAlign = parseAlignment(c), true
		case c.Is(nsMain, "protection"):
			x.unlocked, x.hidden, x.hasProtection = !attrBool(c, "locked", true), attrBool(c, "hidden", false), true
		default:
			x.unread = true
		}
	}
	return x
}

// MaxCellFormats is the most cell formats a workbook can be given, as in
// Excel.
const MaxCellFormats = 65430

// Styles is the style sheet of a workbook. Cells refer to its cell formats by
// number.
type Styles struct {
	wb *Workbook
	x  *xpart
	// stored reports that x has a part.
	stored bool
	err    error

	numFmts map[int]string
	fonts   []Font
	fills   []Fill
	borders []Border
	xfs     []xf
	named   []xf           // cellStyleXfs
	names   map[int]string // cellStyleXfs index to name
	palette []uint32

	// added remembers the format given to each style that was asked for.
	added map[styleKey]int
	// Indexes over what is above, built as they are first needed, so that
	// adding many styles does not compare each with all before it: the entries
	// of each collection, the number formats by their codes, fonts, fills and
	// borders by their XML, and the cell formats by what they are made of.
	entries map[string]int
	codes   map[string]int
	nextFmt int
	keys    map[string]map[string]int
	made    map[madeOf][]int
	indexed int
	// The differential formats, as of one version of the part.
	dxfs   []markup.Node
	dxfsAt uint64

	mu     sync.Mutex
	parsed map[int]*numfmt.Format
}

func newStyleSheet() *elem {
	return el("styleSheet").add(
		el("fonts", "count", "1").add(fontElem(Font{Name: "Calibri", SizePoints: 11, Family: 2, Color: Theme(1, 0), Scheme: "minor"}, "font", "name")),
		el("fills", "count", "2").add(fillElem(Fill{}, false), fillElem(Fill{Pattern: "gray125"}, false)),
		el("borders", "count", "1").add(borderElem(Border{}, false)),
		el("cellStyleXfs", "count", "1").add(el("xf", "numFmtId", "0", "fontId", "0", "fillId", "0", "borderId", "0")),
		el("cellXfs", "count", "1").add(el("xf", "numFmtId", "0", "fontId", "0", "fillId", "0", "borderId", "0", "xfId", "0")),
		el("cellStyles", "count", "1").add(el("cellStyle", "name", "Normal", "xfId", "0", "builtinId", "0")),
		el("dxfs", "count", "0"),
	)
}

// Styles returns the style sheet, reading it on first use. A workbook without
// one gets the default sheet, which is added to the file when it is changed.
func (w *Workbook) Styles() *Styles {
	w.stylesOnce.Do(func() {
		s := &Styles{wb: w}
		w.styles = s
		if part := w.relatedPart(relStyles); part != nil {
			x, err := w.xml(part)
			if err == nil && !x.root().Is(nsMain, "styleSheet") {
				err = diag.NewError(diag.ErrFormat, "xlsx.styles-wrong-root", diag.Location{Part: part.Name()},
					"the part is not a style sheet")
			}
			if err == nil {
				s.x, s.stored = x, true
			} else {
				w.defect("xlsx.styles-unreadable", diag.Dropped, part.Name(), err.Error())
				// The part stays as it is; styles cannot be added.
				s.err = err
			}
		}
		if s.x == nil {
			doc, err := markup.Parse(newStyleSheet().document("", nsMain))
			if err != nil {
				panic("spreadsheet: " + err.Error())
			}
			s.x = &xpart{doc: doc}
		}
		s.read()
	})
	return w.styles
}

// list returns the elements of one collection of the style sheet.
func (s *Styles) list(collection, item string) []markup.Node {
	var out []markup.Node
	for c := range s.x.root().Child(nsMain, collection).Elements() {
		if c.Is(nsMain, item) {
			out = append(out, c)
		}
	}
	return out
}

func (s *Styles) read() {
	s.numFmts = map[int]string{}
	for _, n := range s.list("numFmts", "numFmt") {
		id, code := attrInt(n, "numFmtId", -1), attr(n, "formatCode")
		if id < 0 || code == "" {
			s.defect("xlsx.number-format", diag.Dropped, "a number format without an id or a code is ignored")
			continue
		}
		s.numFmts[id] = code
	}
	for _, n := range s.list("fonts", "font") {
		s.fonts = append(s.fonts, parseFont(n))
	}
	for _, n := range s.list("fills", "fill") {
		s.fills = append(s.fills, parseFill(n, false))
	}
	for _, n := range s.list("borders", "border") {
		s.borders = append(s.borders, parseBorder(n))
	}
	for _, n := range s.list("cellXfs", "xf") {
		s.xfs = append(s.xfs, parseXf(n))
	}
	for _, n := range s.list("cellStyleXfs", "xf") {
		s.named = append(s.named, parseXf(n))
	}
	outside := func(i, n int) bool { return n > 0 && (i < 0 || i >= n) }
	for _, x := range s.xfs {
		if outside(x.font, len(s.fonts)) || outside(x.fill, len(s.fills)) || outside(x.border, len(s.borders)) {
			s.defect("xlsx.style-reference", diag.Repaired, "a cell format names a font, fill or border that is not there")
			break
		}
	}
	s.names = map[int]string{}
	for _, n := range s.list("cellStyles", "cellStyle") {
		if attrInt(n, "builtinId", -1) != 0 {
			s.names[attrInt(n, "xfId", 0)] = styleName(n)
		}
	}
	s.palette = nil
	indexed := s.x.root().Child(nsMain, "colors").Child(nsMain, "indexedColors")
	for n := range indexed.Elements() {
		if v, err := strconv.ParseUint(attr(n, "rgb"), 16, 32); err == nil && len(s.palette) < 256 {
			s.palette = append(s.palette, uint32(v)&0xFFFFFF)
		}
	}
}

// defect records something wrong in the style sheet. A new workbook's own
// style sheet has no part.
func (s *Styles) defect(code string, sev diag.Severity, msg string) {
	if s.stored {
		s.wb.defect(code, sev, s.x.part.Name(), msg)
	}
}

// Len returns the number of cell formats.
func (s *Styles) Len() int { return len(s.xfs) }

// styleName is the name of a cell style element. A built-in style goes by its
// built-in name, as in Excel, whatever the file calls it.
func styleName(n markup.Node) string {
	if name, ok := builtinstyle.Name(attrInt(n, "builtinId", -1), attrInt(n, "iLevel", 0)); ok {
		return name
	}
	return attr(n, "name")
}

// NamedStyles returns the names of the named cell styles, Normal aside. A
// built-in style is listed by its built-in name ("Good"), whatever the file
// calls it.
func (s *Styles) NamedStyles() []string {
	var out []string
	for _, n := range s.list("cellStyles", "cellStyle") {
		if attrInt(n, "builtinId", -1) != 0 {
			out = append(out, styleName(n))
		}
	}
	return out
}

// Style returns cell format i as it takes effect. A number that names no
// format gives format 0.
func (s *Styles) Style(i int) Style {
	if i < 0 || i >= len(s.xfs) {
		i = 0
	}
	if len(s.xfs) == 0 {
		return Style{}
	}
	x := s.xfs[i]
	// The apply flags are not consulted: Excel shows what the cell format
	// names, and a cell format without alignment has the default one, not the
	// named style's. Protection it leaves out comes from the named style.
	if x.parent >= 0 && x.parent < len(s.named) && !x.hasProtection {
		p := s.named[x.parent]
		x.unlocked, x.hidden = p.unlocked, p.hidden
	}
	return s.style(x, s.names[x.parent])
}

func (s *Styles) style(x xf, name string) Style {
	st := Style{Name: name, Alignment: x.align, Unlocked: x.unlocked, FormulaHidden: x.hidden, QuotePrefix: x.quote}
	if code := s.code(x.numFmt); code != "General" {
		st.NumberFormat = code
	}
	at := func(i, n int) int {
		if i < 0 || i >= n {
			return 0
		}
		return i
	}
	if len(s.fonts) > 0 {
		st.Font = s.fonts[at(x.font, len(s.fonts))]
	}
	if x.fill >= 0 && x.fill < len(s.fills) {
		st.Fill = s.fills[x.fill]
		if g := st.Fill.Gradient; g != nil {
			c := *g
			c.Stops = slices.Clone(g.Stops)
			st.Fill.Gradient = &c
		}
	}
	if x.border >= 0 && x.border < len(s.borders) {
		st.Border = s.borders[x.border]
	}
	return st
}

// NumberFormats returns the number formats the style sheet defines, by their
// ids. Built-in formats that it does not spell out are not among them (see
// [numfmt.BuiltInCode]).
func (s *Styles) NumberFormats() map[int]string { return maps.Clone(s.numFmts) }

// CellFormat is a cell format as the style sheet stores it (ECMA-376 Part 1,
// 18.8.45): the ids of what it names. ParentID is the named cell style it is
// based on.
type CellFormat struct {
	NumberFormatID, FontID, FillID, BorderID, ParentID int
}

// CellFormat returns cell format i as stored, and reports false when there is
// none. [Styles.Style] gives what it resolves to.
func (s *Styles) CellFormat(i int) (CellFormat, bool) {
	if i < 0 || i >= len(s.xfs) {
		return CellFormat{}, false
	}
	x := s.xfs[i]
	return CellFormat{x.numFmt, x.font, x.fill, x.border, x.parent}, true
}

// StyleCounts is how many of each thing a style sheet holds.
type StyleCounts struct {
	Fonts, Fills, Borders int
	// CellFormats are the formats cells refer to, StyleFormats those of the
	// named cell styles, and DifferentialFormats those of conditional formats
	// and table styles.
	CellFormats, StyleFormats, DifferentialFormats int
}

// Counts returns the sizes of the style sheet's collections.
func (s *Styles) Counts() StyleCounts {
	return StyleCounts{Fonts: len(s.fonts), Fills: len(s.fills), Borders: len(s.borders), CellFormats: len(s.xfs),
		StyleFormats: len(s.named), DifferentialFormats: len(s.list("dxfs", "dxf"))}
}

// TableStyle is a table or pivot table style the workbook defines itself
// (ECMA-376 Part 1, 18.8.40).
type TableStyle struct {
	Name string
	// Tables and Pivots say what the style is offered for.
	Tables, Pivots bool
	Elements       []TableStyleElement
}

// TableStyleElement formats one region of a table with a differential format.
type TableStyleElement struct {
	// Type is the region, such as "wholeTable" or "firstRowStripe" (18.18.77).
	Type string
	// Differential is the index [Styles.Differential] takes, -1 for none.
	Differential int
	// Size is the number of rows or columns in a stripe, 1 elsewhere.
	Size int
}

// TableStyles returns the styles the style sheet defines, in its order. The
// built-in ones are not among them (see [TableStyleNames]).
func (s *Styles) TableStyles() []TableStyle {
	var out []TableStyle
	for _, n := range s.list("tableStyles", "tableStyle") {
		t := TableStyle{Name: attr(n, "name"), Tables: attrBool(n, "table", true), Pivots: attrBool(n, "pivot", true)}
		for e := range n.Elements() {
			if e.Is(nsMain, "tableStyleElement") {
				t.Elements = append(t.Elements, TableStyleElement{attr(e, "type"), attrInt(e, "dxfId", -1), attrInt(e, "size", 1)})
			}
		}
		out = append(out, t)
	}
	return out
}

// DefaultTableStyle returns the name of the table style the workbook gives new
// tables, "" when it names none.
func (s *Styles) DefaultTableStyle() string {
	return attr(s.x.root().Child(nsMain, "tableStyles"), "defaultTableStyle")
}

// code returns the format code of a number format id.
func (s *Styles) code(id int) string {
	if code, ok := s.numFmts[id]; ok {
		return code
	}
	if code, ok := numfmt.BuiltInCode(id, nil); ok {
		return code
	}
	return "General"
}

// format returns the parsed number format of cell format i.
func (s *Styles) format(i int) *numfmt.Format {
	if i < 0 || i >= len(s.xfs) {
		i = 0
	}
	id := 0
	if len(s.xfs) > 0 {
		id = s.xfs[i].numFmt
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.parsed[id]
	if !ok {
		var err error
		if f, err = numfmt.Parse(s.code(id)); err != nil {
			f = numfmt.MustParse("General")
		}
		if s.parsed == nil {
			s.parsed = map[int]*numfmt.Format{}
		}
		s.parsed[id] = f
	}
	return f
}

// appendTo adds an element to a collection, keeping its count, and marks the
// style sheet to be written.
func (s *Styles) appendTo(collection string, e *elem) error {
	if s.err != nil {
		return s.err
	}
	c, err := ensure(s.x.root(), styleOrder, collection)
	if err != nil {
		return err
	}
	if _, err := appendElem(c, e); err != nil {
		return err
	}
	n, ok := s.entries[collection]
	if ok {
		n++
	} else {
		for range c.Elements() {
			n++
		}
		if s.entries == nil {
			s.entries = map[string]int{}
		}
	}
	s.entries[collection] = n
	if err := c.SetAttr("", "count", strconv.Itoa(n)); err != nil {
		return err
	}
	return s.save()
}

// save makes the style sheet part of the file.
func (s *Styles) save() error {
	if !s.stored {
		part, err := s.wb.newPart("styles", ".xml", ctStyles, nil)
		if err != nil {
			return err
		}
		s.wb.main().Add(relType(s.wb.pkg, relStyles), part)
		s.x.part, s.stored = part, true
	}
	s.x.touch()
	return nil
}

// MaxNumberFormatLength is the longest number format code, in UTF-16 code
// units, that can be added to a workbook ([MS-OI29500], on ECMA-376 Part 1,
// 18.8.30). A longer code is refused; one a file already holds is kept.
const MaxNumberFormatLength = limits.NumberFormatLength

func (s *Styles) numberFormatID(code string) (int, error) {
	if code == "" || strings.EqualFold(code, "General") {
		return 0, nil
	}
	if _, err := numfmt.Parse(code); err != nil {
		return 0, err
	}
	if s.codes == nil {
		s.codes, s.nextFmt = map[string]int{}, 164
		for id, c := range s.numFmts {
			s.nextFmt = max(s.nextFmt, id+1)
			// The lowest, so that the answer does not depend on map order.
			if old, ok := s.codes[c]; !ok || id < old {
				s.codes[c] = id
			}
		}
	}
	if id, ok := s.codes[code]; ok {
		return id, nil
	}
	next := s.nextFmt
	if id, ok := numfmt.BuiltInID(code, nil); ok {
		if _, overridden := s.numFmts[id]; !overridden {
			return id, nil
		}
	}
	// A code the file already holds is used as it is, above; a new one must be
	// one the format allows.
	if !limits.FormatFits(code, MaxNumberFormatLength) {
		return 0, invalid("xlsx.number-format-length", "a number format code has at most "+strconv.Itoa(MaxNumberFormatLength)+" characters")
	}
	if err := s.appendTo("numFmts", el("numFmt").num("numFmtId", next).set("formatCode", code)); err != nil {
		return 0, err
	}
	s.numFmts[next] = code
	s.codes[code], s.nextFmt = next, next+1
	return next, nil
}

// intern returns the position of e in a collection of fonts, fills or
// borders, adding it if no element there reads the same.
func intern[T any](s *Styles, list *[]T, collection string, v T, render func(T) *elem) (int, error) {
	key := render(v).xml("")
	index := s.keys[collection]
	if index == nil {
		index = map[string]int{}
		for i, o := range *list {
			if k := render(o).xml(""); index[k] == 0 {
				index[k] = i + 1
			}
		}
		if s.keys == nil {
			s.keys = map[string]map[string]int{}
		}
		s.keys[collection] = index
	}
	if i := index[key]; i > 0 {
		return i - 1, nil
	}
	if err := s.appendTo(collection, render(v)); err != nil {
		return 0, err
	}
	*list = append(*list, v)
	index[key] = len(*list)
	return len(*list) - 1, nil
}

// cellFormat interns the number format, font, fill and border of a style.
func (s *Styles) cellFormat(st Style) (xf, error) {
	x := xf{align: st.Alignment, unlocked: st.Unlocked, hidden: st.FormulaHidden, quote: st.QuotePrefix}
	var err error
	if x.numFmt, err = s.numberFormatID(st.NumberFormat); err != nil {
		return x, err
	}
	if st.Font != (Font{}) {
		if x.font, err = intern(s, &s.fonts, "fonts", st.Font, func(f Font) *elem { return fontElem(f, "font", "name") }); err != nil {
			return x, err
		}
	}
	if st.Fill != (Fill{}) {
		x.fill, err = intern(s, &s.fills, "fills", st.Fill, func(f Fill) *elem { return fillElem(f, false) })
		if err != nil {
			return x, err
		}
	}
	x.border, err = intern(s, &s.borders, "borders", st.Border, func(b Border) *elem { return borderElem(b, false) })
	return x, err
}

func xfElem(x xf, parent *xf, cell bool) *elem {
	e := el("xf").num("numFmtId", x.numFmt).num("fontId", x.font).num("fillId", x.fill).num("borderId", x.border)
	if cell {
		e.num("xfId", x.parent)
	}
	var p xf
	if parent != nil {
		p = *parent
	}
	e.flag("quotePrefix", x.quote)
	e.flag("applyNumberFormat", x.numFmt != p.numFmt)
	e.flag("applyFont", x.font != p.font)
	e.flag("applyFill", x.fill != p.fill)
	e.flag("applyBorder", x.border != p.border)
	e.flag("applyAlignment", x.align != p.align)
	protected := x.unlocked != p.unlocked || x.hidden != p.hidden
	e.flag("applyProtection", protected)
	if x.align != (Alignment{}) {
		e.add(alignmentElem(x.align))
	} else if p.align != (Alignment{}) {
		e.add(el("alignment"))
	}
	if x.unlocked || x.hidden || protected {
		pr := el("protection")
		if x.unlocked {
			pr.set("locked", "0")
		}
		pr.flag("hidden", x.hidden)
		e.add(pr)
	}
	return e
}

// styleKey is a Style as a map key.
type styleKey struct {
	style    Style
	gradient string
}

// Add returns the number of a cell format that looks as st does, adding one if
// there is none.
func (s *Styles) Add(st Style) (int, error) {
	if s.err != nil {
		return 0, s.err
	}
	key := styleKey{style: st}
	if st.Fill.Gradient != nil {
		key.style.Fill.Gradient, key.gradient = nil, fillElem(st.Fill, false).xml("")
	}
	if i, ok := s.added[key]; ok {
		return i, nil
	}
	i, err := s.add(st)
	if err == nil {
		if s.added == nil {
			s.added = map[styleKey]int{}
		}
		s.added[key] = i
	}
	return i, err
}

func (s *Styles) add(st Style) (int, error) {
	parent := 0
	if st.Name != "" && !strings.EqualFold(st.Name, "Normal") {
		parent = -1
		for i, name := range s.names {
			if strings.EqualFold(name, st.Name) && (parent < 0 || i < parent) {
				parent = i
			}
		}
		if parent < 0 {
			return 0, invalid("xlsx.unknown-style", "there is no cell style named "+st.Name)
		}
	}
	want, err := s.cellFormat(st)
	if err != nil {
		return 0, err
	}
	want.parent = parent
	name := s.names[parent]
	if s.made == nil {
		s.made = map[madeOf][]int{}
	}
	for ; s.indexed < len(s.xfs); s.indexed++ {
		if x := s.xfs[s.indexed]; !x.unread {
			s.made[x.parts()] = append(s.made[x.parts()], s.indexed)
		}
	}
	for _, i := range s.made[want.parts()] {
		got := s.Style(i)
		if got.Alignment == want.align && got.Unlocked == want.unlocked && got.FormulaHidden == want.hidden &&
			got.QuotePrefix == want.quote && got.Name == name {
			return i, nil
		}
	}
	if len(s.xfs) >= MaxCellFormats {
		return 0, &diag.LimitError{Limit: "MaxCellFormats", Max: MaxCellFormats}
	}
	var p *xf
	if parent < len(s.named) {
		p = &s.named[parent]
	}
	if len(s.xfs) == 0 {
		// Format 0 is the default of every cell without one.
		if err := s.appendTo("cellXfs", xfElem(xf{}, nil, true)); err != nil {
			return 0, err
		}
		s.xfs = append(s.xfs, xf{})
	}
	e := xfElem(want, p, true)
	if err := s.appendTo("cellXfs", e); err != nil {
		return 0, err
	}
	want.hasAlign = want.align != (Alignment{}) || p != nil && p.align != (Alignment{})
	want.hasProtection = want.unlocked || want.hidden || p != nil && (p.unlocked || p.hidden)
	s.xfs = append(s.xfs, want)
	return len(s.xfs) - 1, nil
}

// madeOf is what a cell format names.
type madeOf struct{ parent, numFmt, font, fill, border int }

func (x xf) parts() madeOf { return madeOf{x.parent, x.numFmt, x.font, x.fill, x.border} }

// AddNamedStyle adds a named cell style, which [Style.Name] can then refer to.
func (s *Styles) AddNamedStyle(name string, st Style) error {
	if name == "" || len(name) > 255 || strings.EqualFold(name, "Normal") {
		return invalid("xlsx.style-name", "not a name for a new cell style")
	}
	for _, o := range s.names {
		if strings.EqualFold(o, name) {
			return invalid("xlsx.style-name", "there is already a cell style named "+name)
		}
	}
	x, err := s.cellFormat(st)
	if err != nil {
		return err
	}
	x.hasAlign, x.hasProtection = x.align != (Alignment{}), x.unlocked || x.hidden
	if err := s.appendTo("cellStyleXfs", xfElem(x, nil, false)); err != nil {
		return err
	}
	s.named = append(s.named, x)
	id := len(s.named) - 1
	if err := s.appendTo("cellStyles", el("cellStyle", "name", name).num("xfId", id)); err != nil {
		return err
	}
	s.names[id] = name
	return nil
}

// differentials returns the dxf elements, listed once until the part changes.
func (s *Styles) differentials() []markup.Node {
	v := s.x.root().Document().Version()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dxfs == nil || s.dxfsAt != v {
		s.dxfs, s.dxfsAt = s.list("dxfs", "dxf"), v
	}
	return s.dxfs
}

// Differential returns differential format i.
func (s *Styles) Differential(i int) (DifferentialStyle, bool) {
	list := s.differentials()
	if i < 0 || i >= len(list) {
		return DifferentialStyle{}, false
	}
	var d DifferentialStyle
	for c := range list[i].Elements() {
		switch {
		case c.Is(nsMain, "font"):
			f := parseFont(c)
			d.Font = &f
		case c.Is(nsMain, "numFmt"):
			d.NumberFormat = attr(c, "formatCode")
		case c.Is(nsMain, "fill"):
			f := parseFill(c, true)
			d.Fill = &f
		case c.Is(nsMain, "border"):
			b := parseBorder(c)
			d.Border = &b
		case c.Is(nsMain, "alignment"):
			a := parseAlignment(c)
			d.Alignment = &a
		}
	}
	return d, true
}

// AddDifferential adds a differential format and returns its number.
func (s *Styles) AddDifferential(d DifferentialStyle) (int, error) {
	e := el("dxf")
	if d.Font != nil {
		e.add(fontElem(*d.Font, "font", "name"))
	}
	if d.NumberFormat != "" {
		id, err := s.numberFormatID(d.NumberFormat)
		if err != nil {
			return 0, err
		}
		e.add(el("numFmt").num("numFmtId", id).set("formatCode", d.NumberFormat))
	}
	if d.Fill != nil {
		e.add(fillElem(*d.Fill, true))
	}
	if d.Alignment != nil {
		e.add(alignmentElem(*d.Alignment))
	}
	if d.Border != nil {
		e.add(borderElem(*d.Border, true))
	}
	n := len(s.list("dxfs", "dxf"))
	return n, s.appendTo("dxfs", e)
}

// StyleIndex returns the number of the cell's format: its own, or for a cell
// not yet used that of its row or column.
func (c Cell) StyleIndex() int {
	if x, _ := c.get(); x != nil {
		return int(x.style)
	}
	if !c.s.ok() {
		return 0
	}
	return int(c.inheritedStyle())
}

// SetStyleIndex gives the cell a format of the style sheet.
func (c Cell) SetStyleIndex(i int) error {
	if c.s == nil {
		return c.missing()
	}
	if i < 0 || i >= c.s.wb.Styles().Len() {
		return invalid("xlsx.unknown-style", "there is no cell format "+strconv.Itoa(i))
	}
	if err := c.s.Load(); err != nil {
		return err
	}
	r := c.s.data.row(c.ref.Row)
	found := false
	if r != nil {
		_, found = r.find(c.ref.Column)
	}
	if !found {
		// Formatting does not break an array formula apart.
		c.s.data.make(c.ref, uint32(i))
	}
	r = c.s.data.row(c.ref.Row)
	j, _ := r.find(c.ref.Column)
	r.cells[j].style = uint32(i)
	c.s.changed()
	return nil
}

// Style returns how the cell looks, as its format resolves.
func (c Cell) Style() Style {
	if c.s == nil {
		return Style{}
	}
	st, i := c.s.wb.Styles(), c.StyleIndex()
	if len(st.xfs) > 0 && (i < 0 || i >= len(st.xfs)) {
		c.s.badStyle.Do(func() {
			c.s.defect("xlsx.style-index", diag.Repaired, "a cell names a format that is not there", c.ref)
		})
	}
	return st.Style(i)
}

// SetStyle gives the cell the format that looks as st does, reusing one the
// workbook has. Changing one property of a cell reads as
//
//	st := c.Style()
//	st.Font.Bold = true
//	err := c.SetStyle(st)
func (c Cell) SetStyle(st Style) error {
	if c.s == nil {
		return c.missing()
	}
	if err := c.s.Load(); err != nil {
		return err
	}
	i, err := c.s.wb.Styles().Add(st)
	if err != nil {
		return err
	}
	return c.SetStyleIndex(i)
}

func (c Cell) format() *numfmt.Format { return c.s.wb.Styles().format(c.StyleIndex()) }
