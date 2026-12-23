package sheetml

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xml2003/internal/common"
)

type textFormat struct {
	bold, italic, strike bool
	underline, vertAlign string
	color                string // rrggbb
	face                 string
	size                 float64
}

type textRun struct {
	format textFormat
	text   strings.Builder
}

// richText writes the content of a string from the HTML inside a Data element:
// B, I, U, S, Sub, Sup and Font elements around text.
func (b *book) richText(data markup.Node, style int) string {
	var runs []*textRun
	length := 0
	var walk func(n markup.Node, f textFormat)
	walk = func(n markup.Node, f textFormat) {
		for c := n.FirstChild(); !c.IsZero(); c = c.Next() {
			switch c.Kind() {
			case markup.TextNode, markup.CDATANode:
				t := c.Text()
				if len(runs) == 0 || runs[len(runs)-1].format != f {
					runs = append(runs, &textRun{format: f})
				}
				runs[len(runs)-1].text.WriteString(t)
				length += len(t)
			case markup.ElementNode:
				g := f
				switch c.LocalName() {
				case "B":
					g.bold = true
				case "I":
					g.italic = true
				case "U":
					g.underline = "single"
				case "S":
					g.strike = true
				case "Sub":
					g.vertAlign = "subscript"
				case "Sup":
					g.vertAlign = "superscript"
				case "Font":
					for a := range c.Attrs() {
						switch a.Name.Local {
						case "Color":
							if rgb, ok, _ := colorValue(a.Value); ok {
								g.color = hex6(rgb)
							}
						case "Face":
							g.face = a.Value
						case "Size":
							if v, ok := common.Float(a.Value); ok && v > 0 && v <= 409 {
								g.size = v
							}
						}
					}
				case "Span":
				default:
					b.c.Unmapped(c)
				}
				walk(c, g)
			}
		}
	}
	walk(data, textFormat{})

	base := b.styles.into.Style(style).Font
	plain := length <= maxCellText
	if plain {
		rich := false
		for _, r := range runs {
			rich = rich || r.format != textFormat{}
		}
		if !rich {
			var all strings.Builder
			for _, r := range runs {
				all.WriteString(r.text.String())
			}
			return textElement(all.String())
		}
	}
	var x strings.Builder
	room := maxCellText
	for _, r := range runs {
		text := r.text.String()
		if cut := clip(text, room); len(cut) < len(text) {
			b.c.Repaired(data, "text-too-long", "the text of a cell is cut at 32,767 characters")
			text = cut
		}
		for _, c := range text {
			room--
			if c > 0xFFFF {
				room--
			}
		}
		if text == "" {
			continue
		}
		x.WriteString("<r>")
		if f := r.format; f != (textFormat{}) {
			writeRunProperties(&x, base, f)
		}
		x.WriteString(textElement(text) + "</r>")
	}
	if x.Len() == 0 {
		return textElement("")
	}
	return x.String()
}

func hex6(rgb uint32) string {
	s := strings.ToUpper(strconv.FormatUint(uint64(rgb), 16))
	return strings.Repeat("0", 6-len(s)) + s
}

// writeRunProperties writes the properties of a run, which replace those of
// the cell, so they start from the cell's font.
func writeRunProperties(x *strings.Builder, base spreadsheet.Font, f textFormat) {
	x.WriteString("<rPr>")
	face := base.Name
	if f.face != "" {
		face = f.face
	}
	if face != "" {
		x.WriteString("<rFont")
		common.Attr(x, "val", face)
		x.WriteString("/>")
	}
	if f.bold || base.Bold {
		x.WriteString("<b/>")
	}
	if f.italic || base.Italic {
		x.WriteString("<i/>")
	}
	if f.strike || base.Strike {
		x.WriteString("<strike/>")
	}
	color := f.color
	if color == "" && base.Color.Kind != 0 {
		// Styles of this format hold only literal colours.
		color = hex6(base.Color.Value & 0xFFFFFF)
	}
	if color != "" {
		x.WriteString(`<color rgb="FF` + color + `"/>`)
	}
	size := base.SizePoints
	if f.size != 0 {
		size = f.size
	}
	if size != 0 {
		x.WriteString(`<sz val="` + number(size) + `"/>`)
	}
	underline := base.Underline
	if f.underline != "" {
		underline = f.underline
	}
	if underline != "" {
		x.WriteString(`<u val="` + underline + `"/>`)
	}
	script := base.VertAlign
	if f.vertAlign != "" {
		script = f.vertAlign
	}
	if script != "" {
		x.WriteString(`<vertAlign val="` + script + `"/>`)
	}
	x.WriteString("</rPr>")
}

// parseSqref reads the R1C1 ranges of an x:Range, separated by commas.
func (b *book) ranges(n markup.Node) []spreadsheet.Range {
	var out []spreadsheet.Range
	text := strings.TrimSpace(n.Child(nsExcel, "Range").Text())
	for _, p := range splitList(text) {
		r1, c1, r2, c2, _, ok := reference(strings.TrimSpace(p), calc.Cell{Row: 1, Column: 1}, maxRows, maxCols)
		if !ok || len(out) >= 8192 {
			b.c.Repaired(n, "bad-range", "a range that cannot be read is left out")
			continue
		}
		out = append(out, spreadsheet.Cells(spreadsheet.Ref{Row: r1, Column: c1}, spreadsheet.Ref{Row: r2, Column: c2}))
	}
	return out
}

// condition reads a formula of a rule, which is relative to the first cell of
// the ranges.
func (b *book) condition(n markup.Node, name string, first spreadsheet.Ref) string {
	e := n.Child(nsExcel, name)
	text := e.Text()
	if e.IsZero() || text == "" {
		return ""
	}
	f, _ := b.formula(e, "="+strings.TrimPrefix(text, "="), calc.Cell{Row: first.Row, Column: first.Column})
	return f
}

var operators = map[string]string{"Between": "between", "NotBetween": "notBetween", "Equal": "equal",
	"NotEqual": "notEqual", "Greater": "greaterThan", "Less": "lessThan", "GreaterOrEqual": "greaterThanOrEqual",
	"LessOrEqual": "lessThanOrEqual"}

var validationTypes = map[string]string{"AnyValue": "", "List": "list", "Whole": "whole", "Decimal": "decimal",
	"Date": "date", "Time": "time", "TextLength": "textLength", "Custom": "custom"}

func (b *book) validation(out *spreadsheet.Sheet, n markup.Node) {
	if b.rules++; b.rules > maxRules {
		b.c.Omit(n, "unmapped", "validations and conditional formats past 10,000 are left out")
		return
	}
	ranges := b.ranges(n)
	if len(ranges) == 0 {
		return
	}
	child := func(name string) markup.Node { return n.Child(nsExcel, name) }
	text := func(name string) string { return child(name).Text() }
	has := func(name string) bool { return !child(name).IsZero() }
	kind, ok := validationTypes[strings.TrimSpace(text("Type"))]
	if !ok && has("Type") {
		b.c.Repaired(n, "bad-value", "a validation of an unknown type is left out")
		return
	}
	v := spreadsheet.Validation{Ranges: ranges, Type: kind, AllowBlank: has("UseBlank"), ShowPrompt: !has("InputHide"),
		ShowError: !has("ErrorHide"), HideDropDown: has("ComboHide"), PromptTitle: clip(text("InputTitle"), 32),
		Prompt: clip(text("InputMessage"), 255), ErrorTitle: clip(text("ErrorTitle"), 32),
		Error: clip(text("ErrorMessage"), 255)}
	v.ErrorStyle = map[string]string{"Stop": "stop", "Warn": "warning", "Info": "information"}[strings.TrimSpace(text("ErrorStyle"))]
	if kind != "list" && kind != "custom" && kind != "" {
		v.Operator = operators[strings.TrimSpace(text("Qualifier"))]
		if v.Operator == "" {
			v.Operator = "between"
		}
	}
	first := ranges[0].From
	v.Formula1 = b.condition(n, "Value", first)
	if v.Formula1 == "" {
		v.Formula1 = b.condition(n, "Min", first)
	}
	v.Formula2 = b.condition(n, "Max", first)
	if err := out.AddValidation(v); err != nil {
		b.c.Repaired(n, "bad-validation", "a validation Excel does not accept is left out")
	}
}

// cssFormat reads the CSS of a condition's x:Format.
func (b *book) cssFormat(n markup.Node) *spreadsheet.DifferentialStyle {
	css, _ := n.Attr(nsExcel, "Style")
	if css == "" {
		return nil
	}
	var font spreadsheet.Font
	var fill spreadsheet.Fill
	var border spreadsheet.Border
	for _, declaration := range strings.Split(css, ";") {
		name, value, ok := strings.Cut(declaration, ":")
		if !ok {
			continue
		}
		name, value = strings.ToLower(strings.TrimSpace(name)), strings.TrimSpace(value)
		color := func(v string) spreadsheet.Color {
			if rgb, ok, _ := colorValue(v); ok {
				return spreadsheet.RGB(rgb)
			}
			return spreadsheet.Color{}
		}
		switch name {
		case "color":
			font.Color = color(value)
		case "font-weight":
			font.Bold = value == "700" || value == "bold"
		case "font-style":
			font.Italic = value == "italic"
		case "text-underline-style":
			font.Underline = underlines[strings.ToUpper(value[:min(1, len(value))])+value[min(1, len(value)):]]
		case "text-line-through":
			font.Strike = value != "none"
		case "background", "background-color":
			if f := strings.Fields(value); len(f) > 0 {
				fill.Background = color(f[0])
			}
		case "border", "border-top", "border-bottom", "border-left", "border-right":
			var line spreadsheet.BorderLine
			for _, f := range strings.Fields(value) {
				switch {
				case f == "solid":
					line.Style = "thin"
				case f == "dashed", f == "dotted", f == "double":
					line.Style = f
				case f == "hairline":
					line.Style = "hair"
				case strings.HasPrefix(f, "#"):
					line.Color = color(f)
				}
			}
			if line.Style == "" {
				continue
			}
			if name == "border" {
				border.Top, border.Bottom, border.Left, border.Right = line, line, line, line
			}
			switch name {
			case "border-top":
				border.Top = line
			case "border-bottom":
				border.Bottom = line
			case "border-left":
				border.Left = line
			case "border-right":
				border.Right = line
			}
		case "mso-background-source", "mso-pattern":
			if v := strings.ToLower(value); v != "auto" && v != "auto none" && v != "black none" {
				b.c.Omit(n, "conditionalFormats", "patterns of conditional formats are left out")
			}
		default:
			b.c.Omit(n, "conditionalFormats", "some formatting of conditional formats is left out")
		}
	}
	var d spreadsheet.DifferentialStyle
	if font != (spreadsheet.Font{}) {
		d.Font = &font
	}
	if fill != (spreadsheet.Fill{}) {
		d.Fill = &fill
	}
	if border != (spreadsheet.Border{}) {
		d.Border = &border
	}
	return &d
}

func (b *book) conditional(out *spreadsheet.Sheet, n markup.Node) {
	ranges := b.ranges(n)
	if len(ranges) == 0 {
		return
	}
	var rules []spreadsheet.ConditionalRule
	for c := range n.Elements() {
		if !c.Is(nsExcel, "Condition") {
			continue
		}
		if b.rules++; b.rules > maxRules {
			b.c.Omit(c, "unmapped", "validations and conditional formats past 10,000 are left out")
			break
		}
		r := spreadsheet.ConditionalRule{Type: "expression", Style: b.cssFormat(c.Child(nsExcel, "Format"))}
		if q := strings.TrimSpace(c.Child(nsExcel, "Qualifier").Text()); q != "" {
			r.Type, r.Operator = "cellIs", operators[q]
			if r.Operator == "" {
				b.c.Repaired(c, "bad-value", "a condition with an unknown comparison is left out")
				continue
			}
		}
		for _, name := range []string{"Value1", "Value2"} {
			if f := b.condition(c, name, ranges[0].From); f != "" {
				r.Formulas = append(r.Formulas, f)
			}
		}
		if len(r.Formulas) > 0 {
			rules = append(rules, r)
		}
	}
	if len(rules) == 0 {
		return
	}
	if err := out.AddConditionalFormat(ranges, rules...); err != nil {
		b.c.Repaired(n, "bad-format", "a conditional format cannot be stored and is left out")
	}
}

var filterOperators = map[string]string{"Equals": "equal", "DoesNotEqual": "notEqual", "GreaterThan": "greaterThan",
	"GreaterThanOrEqual": "greaterThanOrEqual", "LessThan": "lessThan", "LessThanOrEqual": "lessThanOrEqual"}

// autoFilter writes the autoFilter element of x:AutoFilter, with the criteria
// of its columns. The rows the filter hides are hidden in the file already.
func (b *book) autoFilter(x *strings.Builder, n markup.Node) {
	if n.IsZero() {
		return
	}
	r1, c1, r2, c2, _, ok := reference(xattr(n, "Range"), calc.Cell{Row: 1, Column: 1}, maxRows, maxCols)
	if !ok {
		b.c.Repaired(n, "bad-range", "a filter whose range cannot be read is left out")
		return
	}
	x.WriteString(`<autoFilter ref="` + area{r1, c1, r2, c2}.ref() + `"`)
	var columns strings.Builder
	next := 0
	for e := range n.Elements() {
		if !e.Is(nsExcel, "AutoFilterColumn") {
			continue
		}
		index := next
		if v, _, ok := common.Int(xattr(e, "Index")); ok {
			index = int(min(max(v-1, 0), maxCols))
		}
		if index < next || index > c2-c1 {
			b.c.Repaired(e, "bad-index", "a filter column outside the filter is left out")
			continue
		}
		var inner string
		value := xattr(e, "Value")
		switch kind := xattr(e, "Type"); kind {
		case "Top", "Bottom", "TopPercent", "BottomPercent":
			v, good := common.Float(value)
			if !good {
				v = 10
			}
			inner = "<top10"
			if strings.HasPrefix(kind, "Bottom") {
				inner += ` top="0"`
			}
			if strings.HasSuffix(kind, "Percent") {
				inner += ` percent="1"`
			}
			inner += ` val="` + number(v) + `"/>`
		case "Blanks":
			inner = `<filters blank="1"/>`
		case "NonBlanks":
			inner = `<customFilters><customFilter operator="notEqual" val=" "/></customFilters>`
		case "All":
			continue
		default:
			conditions, and := e, false
			if a := e.Child(nsExcel, "AutoFilterAnd"); !a.IsZero() {
				conditions, and = a, true
			} else if o := e.Child(nsExcel, "AutoFilterOr"); !o.IsZero() {
				conditions = o
			}
			var list []string
			custom := func(operator, value string) {
				var t strings.Builder
				t.WriteString("<customFilter")
				if op := filterOperators[operator]; op != "" {
					common.Attr(&t, "operator", op)
				}
				common.Attr(&t, "val", value)
				list = append(list, t.String()+"/>")
			}
			for f := range conditions.Elements() {
				if f.Is(nsExcel, "AutoFilterCondition") && len(list) < 2 {
					custom(xattr(f, "Operator"), xattr(f, "Value"))
				}
			}
			if _, given := e.Attr(nsExcel, "Value"); given && len(list) == 0 {
				custom("Equals", value)
			}
			if len(list) == 0 {
				b.c.Omit(e, "filters", "filter criteria of an unknown kind are left out")
				continue
			}
			inner = "<customFilters"
			if and {
				inner += ` and="1"`
			}
			inner += ">" + strings.Join(list, "") + "</customFilters>"
		}
		columns.WriteString(`<filterColumn colId="` + strconv.Itoa(index) + `">` + inner + "</filterColumn>")
		next = index + 1
	}
	if columns.Len() == 0 {
		x.WriteString("/>")
		return
	}
	x.WriteString(">" + columns.String() + "</autoFilter>")
}
