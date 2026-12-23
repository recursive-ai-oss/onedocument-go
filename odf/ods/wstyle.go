package ods

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/odf/internal/numstyle"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// styleWriter turns the styles of a workbook into those of a file, each once.
type styleWriter struct {
	styles *spreadsheet.Styles
	loss   func(code, message string)

	cells    []string        // table-cell style names by index of the workbook, "" not yet made
	auto     strings.Builder // automatic styles of content.xml
	common   strings.Builder // office:styles
	data     map[string]string
	faces    map[string]bool
	named    map[string]string // style names of the named styles
	texts    map[spreadsheet.Font]string
	sizes    map[string]string // column, row and table styles by their content
	diffs    int
	approxed bool
}

// element writes an element from names and values; a value of "" leaves its
// attribute out.
func element(name, inner string, attrs ...string) string {
	var b strings.Builder
	b.WriteByte('<')
	b.WriteString(name)
	for i := 0; i+1 < len(attrs); i += 2 {
		if attrs[i+1] != "" {
			b.WriteString(" " + attrs[i] + `="` + escape(attrs[i+1]) + `"`)
		}
	}
	if inner == "" {
		b.WriteString("/>")
		return b.String()
	}
	b.WriteString(">" + inner + "</" + name + ">")
	return b.String()
}

func (w *styleWriter) color(c spreadsheet.Color) string {
	if c.Kind == 0 {
		return ""
	}
	argb, ok := w.styles.ResolveColor(c)
	if !ok {
		return ""
	}
	return "#" + hex8(argb)[2:]
}

// dataStyle returns the name of the number style of a format code, written
// into out once.
func (w *styleWriter) dataStyle(code string, out *strings.Builder, prefix string) string {
	if code == "" || code == "General" {
		return ""
	}
	key := prefix + code
	if name, ok := w.data[key]; ok {
		return name
	}
	name := prefix + itoa(len(w.data)+1)
	xml, exact := numstyle.Styles(name, code)
	if xml == "" {
		name = ""
	}
	if !exact && !w.approxed {
		w.approxed = true
		w.loss("number-formats", "a number format is written without all that it says")
	}
	out.WriteString(xml)
	w.data[key] = name
	return name
}

var borderStyles = map[string]string{"hair": "0.06pt fine-dashed", "thin": "0.74pt solid", "medium": "1.76pt solid",
	"thick": "2.49pt solid", "double": "2.49pt double", "dashed": "0.74pt dashed", "dotted": "0.74pt dotted",
	"mediumDashed": "1.76pt dashed", "dashDot": "0.74pt dash-dot", "mediumDashDot": "1.76pt dash-dot",
	"dashDotDot": "0.74pt dash-dot-dot", "mediumDashDotDot": "1.76pt dash-dot-dot", "slantDashDot": "1.76pt dash-dot"}

func (w *styleWriter) border(l spreadsheet.BorderLine) string {
	s, ok := borderStyles[l.Style]
	if !ok {
		return ""
	}
	c := w.color(l.Color)
	if c == "" {
		c = "#000000"
	}
	return s + " " + c
}

// textProperties writes the attributes of a font. all states what is off as
// well as what is on, over a font to differ from.
func (w *styleWriter) textProperties(f spreadsheet.Font) string {
	var name, size, weight, slant, underline, double, strike, position, outline, shadow string
	if f.Name != "" {
		w.faces[f.Name] = true
		name = f.Name
	}
	if f.SizePoints > 0 {
		size = strconv.FormatFloat(f.SizePoints, 'f', -1, 64) + "pt"
	}
	if f.Bold {
		weight = "bold"
	}
	if f.Italic {
		slant = "italic"
	}
	if f.Underline != "" && f.Underline != "none" {
		underline = "solid"
		if strings.HasPrefix(f.Underline, "double") {
			double = "double"
		}
	}
	if f.Strike {
		strike = "solid"
	}
	switch f.VertAlign {
	case "superscript":
		position = "super 58%"
	case "subscript":
		position = "sub 58%"
	}
	if f.Outline {
		outline = "true"
	}
	if f.Shadow {
		shadow = "1pt 1pt"
	}
	return element("style:text-properties", "", "style:font-name", name, "fo:font-size", size, "fo:font-weight", weight,
		"fo:font-style", slant, "fo:color", w.color(f.Color), "style:text-underline-style", underline,
		"style:text-underline-type", double, "style:text-line-through-style", strike, "style:text-position", position,
		"style:text-outline", outline, "fo:text-shadow", shadow)
}

func (w *styleWriter) cellProperties(s spreadsheet.Style) (cell, paragraph string) {
	var background, vertical, wrap, shrink, rotation, direction, protect, repeat, source, align, margin string
	if s.Fill.Pattern != "" && s.Fill.Pattern != "none" {
		c := s.Fill.Foreground
		if s.Fill.Pattern != "solid" {
			w.loss("fills", "a patterned fill is written as its color")
		}
		background = w.color(c)
	}
	if s.Fill.Gradient != nil {
		w.loss("fills", "a gradient fill is left out")
	}
	switch s.Alignment.Vertical {
	case "top":
		vertical = "top"
	case "center":
		vertical = "middle"
	case "", "bottom":
		vertical = "bottom"
	}
	if s.Alignment.WrapText {
		wrap = "wrap"
	}
	if s.Alignment.ShrinkToFit {
		shrink = "true"
	}
	switch r := s.Alignment.Rotation; {
	case r == 255:
		direction = "ttb"
	case r > 90 && r <= 180:
		rotation = itoa(450 - r)
	case r > 0 && r <= 90:
		rotation = itoa(r)
	}
	switch {
	case s.Unlocked && s.FormulaHidden:
		protect = "formula-hidden"
	case s.Unlocked:
		protect = "none"
	case s.FormulaHidden:
		protect = "protected formula-hidden"
	}
	switch s.Alignment.Horizontal {
	case "left":
		align, source = "start", "fix"
	case "right":
		align, source = "end", "fix"
	case "center", "centerContinuous":
		align, source = "center", "fix"
	case "justify", "distributed":
		align, source = "justify", "fix"
	case "fill":
		repeat = "true"
	}
	if s.Alignment.Indent > 0 {
		margin = itoa(min(s.Alignment.Indent, 250)*10) + "pt"
	}
	diagonalUp, diagonalDown := "", ""
	if s.Border.DiagonalUp {
		diagonalUp = w.border(s.Border.Diagonal)
	}
	if s.Border.DiagonalDown {
		diagonalDown = w.border(s.Border.Diagonal)
	}
	cell = element("style:table-cell-properties", "", "fo:background-color", background,
		"fo:border-left", w.border(s.Border.Left), "fo:border-right", w.border(s.Border.Right),
		"fo:border-top", w.border(s.Border.Top), "fo:border-bottom", w.border(s.Border.Bottom),
		"style:diagonal-bl-tr", diagonalUp, "style:diagonal-tl-br", diagonalDown,
		"style:vertical-align", vertical, "fo:wrap-option", wrap, "style:shrink-to-fit", shrink,
		"style:rotation-angle", rotation, "style:direction", direction, "style:cell-protect", protect,
		"style:repeat-content", repeat, "style:text-align-source", source)
	paragraph = element("style:paragraph-properties", "", "fo:text-align", align, "fo:margin-left", margin)
	return cell, paragraph
}

func (w *styleWriter) style(name, parent, display string, s spreadsheet.Style, out *strings.Builder, prefix string) {
	data := w.dataStyle(s.NumberFormat, out, prefix)
	cell, paragraph := w.cellProperties(s)
	out.WriteString(element("style:style", cell+paragraph+w.textProperties(s.Font), "style:name", name,
		"style:display-name", display, "style:family", cellFamily, "style:parent-style-name", parent,
		"style:data-style-name", data))
}

// defaults writes the standard cell style and the named styles.
func (w *styleWriter) defaults() {
	w.style("Default", "", "", w.styles.Style(0), &w.common, "NC")
	names := w.styles.NamedStyles()
	taken := map[string]bool{"Default": true}
	for i := range w.styles.Len() {
		s := w.styles.Style(i)
		if s.Name == "" || s.Name == "Normal" || !slices.Contains(names, s.Name) {
			continue
		}
		if _, ok := w.named[s.Name]; ok {
			continue
		}
		name := encodeName(s.Name)
		if taken[name] {
			continue
		}
		taken[name] = true
		w.named[s.Name] = name
		display := ""
		if name != s.Name {
			display = s.Name
		}
		w.style(name, "Default", display, s, &w.common, "NC")
	}
}

// cell returns the name of the automatic style of a style of the workbook.
func (w *styleWriter) cell(id int) string {
	if id < 0 || id >= w.styles.Len() {
		id = 0
	}
	if len(w.cells) == 0 {
		w.cells = make([]string, max(1, w.styles.Len()))
	}
	if w.cells[id] == "" {
		name := "ce" + itoa(id)
		s := w.styles.Style(id)
		parent := "Default"
		if n, ok := w.named[s.Name]; ok {
			parent = n
		}
		w.style(name, parent, "", s, &w.auto, "N")
		w.cells[id] = name
	}
	return w.cells[id]
}

// differential writes the common style a conditional format applies
// (OpenDocument 1.3 Part 3, 19.466).
func (w *styleWriter) differential(d *spreadsheet.DifferentialStyle) string {
	w.diffs++
	name := "Conditional_5f_" + itoa(w.diffs)
	var cell, text, data string
	if d != nil {
		data = w.dataStyle(d.NumberFormat, &w.common, "NC")
		var background, left, right, top, bottom string
		if d.Fill != nil {
			// A differential fill states its color as the background.
			c := d.Fill.Background
			if c.Kind == 0 || c == spreadsheet.Indexed(64) {
				c = d.Fill.Foreground
			}
			background = w.color(c)
		}
		if d.Border != nil {
			left, right = w.border(d.Border.Left), w.border(d.Border.Right)
			top, bottom = w.border(d.Border.Top), w.border(d.Border.Bottom)
		}
		if background+left+right+top+bottom != "" {
			cell = element("style:table-cell-properties", "", "fo:background-color", background,
				"fo:border-left", left, "fo:border-right", right, "fo:border-top", top, "fo:border-bottom", bottom)
		}
		if d.Font != nil {
			text = w.textProperties(*d.Font)
		}
	}
	w.common.WriteString(element("style:style", cell+text, "style:name", name, "style:display-name", "Conditional_"+itoa(w.diffs),
		"style:family", cellFamily, "style:parent-style-name", "Default", "style:data-style-name", data))
	return name
}

// text returns the name of a text style for a run of rich text.
func (w *styleWriter) text(f spreadsheet.Font) string {
	if n, ok := w.texts[f]; ok {
		return n
	}
	n := "T" + itoa(len(w.texts)+1)
	w.texts[f] = n
	w.auto.WriteString(element("style:style", w.textProperties(f), "style:name", n, "style:family", "text"))
	return n
}

// sized returns the name of an automatic style of a family with these
// properties.
func (w *styleWriter) sized(family, prefix, properties, master string) string {
	key := family + "\x00" + master + "\x00" + properties
	if n, ok := w.sizes[key]; ok {
		return n
	}
	n := prefix + itoa(len(w.sizes)+1)
	w.sizes[key] = n
	w.auto.WriteString(element("style:style", properties, "style:name", n, "style:family", family,
		"style:master-page-name", master))
	return n
}

func dateKind(code string) (date, clock, percent bool) {
	if code == "" || code == "General" {
		return false, false, false
	}
	f, err := numfmt.Parse(code)
	if err != nil {
		return false, false, false
	}
	switch f.Category() {
	case numfmt.CategoryPercentage:
		return false, false, true
	case numfmt.CategoryDate, numfmt.CategoryDateTime:
		return true, false, false
	case numfmt.CategoryTime:
		return false, true, false
	}
	return false, false, false
}
