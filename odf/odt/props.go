package odt

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
)

// props is a set of formatting properties of OpenDocument, keyed by prefixed
// attribute name, such as "fo:font-size".
type props map[string]string

var propPrefixes = map[string]string{
	odf.NSFO: "fo", odf.NSStyle: "style", odf.NSText: "text", odf.NSSVG: "svg", odf.NSTable: "table", odf.NSDraw: "draw",
}

// add lays the attributes of a properties element over p.
func (p props) add(n markup.Node) {
	if n.IsZero() {
		return
	}
	var named, family bool
	for a := range n.Attrs() {
		if prefix := propPrefixes[a.Name.Space]; prefix != "" {
			key, value := prefix+":"+a.Name.Local, a.Value
			// A relative size is of the size inherited so far.
			if strings.HasPrefix(key, "fo:font-size") || strings.HasPrefix(key, "style:font-size") {
				if pct, ok := percent(value); ok {
					base, ok := odf.ParseLength(p[key])
					if !ok {
						base = 12
					}
					value = strconv.FormatFloat(base*pct/100, 'f', -1, 64) + "pt"
				}
			}
			p[key] = value
			named = named || key == "style:font-name"
			family = family || key == "fo:font-family"
		}
	}
	// A nearer style that names a font family directly overrides a face.
	if family && !named {
		delete(p, "style:font-name")
	}
}

func percent(s string) (float64, bool) {
	s, ok := strings.CutSuffix(strings.TrimSpace(s), "%")
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil && v >= -10000 && v <= 10000
}

func twips(length string) (int, bool) {
	pt, ok := odf.ParseLength(length)
	if !ok {
		return 0, false
	}
	return int(math.Round(max(-31680, min(31680, pt)) * 20)), true
}

func emu(length string) int64 {
	pt, _ := odf.ParseLength(length)
	return int64(math.Round(max(0, min(pt, 40000)) * 12700))
}

// colour is a #rrggbb colour as six upper-case digits.
func colour(s string) (string, bool) {
	s, ok := strings.CutPrefix(s, "#")
	if !ok || len(s) != 6 {
		return "", false
	}
	if _, err := strconv.ParseUint(s, 16, 32); err != nil {
		return "", false
	}
	return strings.ToUpper(s), true
}

// xw builds XML.
type xw struct{ strings.Builder }

// tag writes an empty element with the attributes given as name, value pairs.
func (w *xw) tag(name string, attrs ...string) {
	w.open(name, attrs...)
	s := w.String()
	w.Reset()
	w.WriteString(s[:len(s)-1])
	w.WriteString("/>")
}

func (w *xw) open(name string, attrs ...string) {
	w.WriteByte('<')
	w.WriteString(name)
	for i := 0; i+1 < len(attrs); i += 2 {
		w.WriteByte(' ')
		w.WriteString(attrs[i])
		w.WriteString(`="`)
		w.WriteString(markup.Escape(attrs[i+1]))
		w.WriteByte('"')
	}
	w.WriteByte('>')
}

func (w *xw) end(name string) {
	w.WriteString("</")
	w.WriteString(name)
	w.WriteByte('>')
}

func element(name string, attrs ...string) string {
	var b strings.Builder
	b.WriteByte('<')
	b.WriteString(name)
	for i := 0; i+1 < len(attrs); i += 2 {
		b.WriteByte(' ')
		b.WriteString(attrs[i])
		b.WriteString(`="`)
		b.WriteString(markup.Escape(attrs[i+1]))
		b.WriteByte('"')
	}
	b.WriteString("/>")
	return b.String()
}

func toggle(name string, on bool) string {
	if on {
		return "<w:" + name + "/>"
	}
	return `<w:` + name + ` w:val="0"/>`
}

// toggles are the properties that Word combines between a paragraph style and
// a character style by exclusive or (ECMA-376 Part 1, 17.7.3).
var toggles = []string{"fo:font-weight", "fo:font-style", "style:text-line-through-style", "fo:font-variant",
	"fo:text-transform", "text:display", "style:font-relief", "style:text-outline", "fo:text-shadow"}

var underlines = map[string][3]string{ // single, double, bold
	"solid": {"single", "double", "thick"}, "dotted": {"dotted", "dotted", "dottedHeavy"},
	"dash": {"dash", "dash", "dashedHeavy"}, "long-dash": {"dashLong", "dashLong", "dashLongHeavy"},
	"dot-dash": {"dotDash", "dotDash", "dashDotHeavy"}, "dot-dot-dash": {"dotDotDash", "dotDotDash", "dashDotDotHeavy"},
	"wave": {"wave", "wavyDouble", "wavyHeavy"},
}

// runProps writes the children of w:rPr, but for rStyle, in schema order.
// faces maps the names of font faces to families.
func runProps(p props, faces map[string]string) string {
	var w xw
	has := func(key string) (string, bool) { v, ok := p[key]; return v, ok }
	font := func(suffix string) string {
		if name, ok := p["style:font-name"+suffix]; ok {
			if f := faces[name]; f != "" {
				return f
			}
			return name
		}
		key := "style:font-family" + suffix
		if suffix == "" {
			key = "fo:font-family"
		}
		return strings.Trim(p[key], `'"`)
	}
	var fonts []string
	if f := font(""); f != "" {
		fonts = append(fonts, "w:ascii", f, "w:hAnsi", f)
	}
	if f := font("-asian"); f != "" {
		fonts = append(fonts, "w:eastAsia", f)
	}
	if f := font("-complex"); f != "" {
		fonts = append(fonts, "w:cs", f)
	}
	if fonts != nil {
		w.tag("w:rFonts", fonts...)
	}
	weight := func(key, name string) {
		if v, ok := has(key); ok {
			n, err := strconv.Atoi(v)
			w.WriteString(toggle(name, v == "bold" || err == nil && n >= 600))
		}
	}
	slant := func(key, name string) {
		if v, ok := has(key); ok {
			w.WriteString(toggle(name, v == "italic" || v == "oblique"))
		}
	}
	weight("fo:font-weight", "b")
	weight("style:font-weight-complex", "bCs")
	slant("fo:font-style", "i")
	slant("style:font-style-complex", "iCs")
	if v, ok := has("fo:text-transform"); ok {
		w.WriteString(toggle("caps", v == "uppercase"))
	}
	if v, ok := has("fo:font-variant"); ok {
		w.WriteString(toggle("smallCaps", v == "small-caps"))
	}
	if v, ok := has("style:text-line-through-style"); ok {
		double := p["style:text-line-through-type"] == "double"
		on := v != "none" && p["style:text-line-through-type"] != "none"
		w.WriteString(toggle("strike", on && !double))
		w.WriteString(toggle("dstrike", on && double))
	}
	if v, ok := has("style:text-outline"); ok {
		w.WriteString(toggle("outline", v == "true"))
	}
	if v, ok := has("fo:text-shadow"); ok {
		w.WriteString(toggle("shadow", v != "none"))
	}
	if v, ok := has("style:font-relief"); ok {
		w.WriteString(toggle("emboss", v == "embossed"))
		w.WriteString(toggle("imprint", v == "engraved"))
	}
	if v, ok := has("text:display"); ok {
		w.WriteString(toggle("vanish", v == "none"))
	}
	if p["style:use-window-font-color"] == "true" {
		w.tag("w:color", "w:val", "auto")
	} else if c, ok := colour(p["fo:color"]); ok {
		w.tag("w:color", "w:val", c)
	}
	if v, ok := has("fo:letter-spacing"); ok {
		n, _ := twips(v)
		w.tag("w:spacing", "w:val", strconv.Itoa(n))
	}
	if v, ok := percent(p["style:text-scale"]); ok && v >= 1 && v <= 600 {
		w.tag("w:w", "w:val", strconv.Itoa(int(v)))
	}
	vertical := ""
	if f := strings.Fields(p["style:text-position"]); len(f) > 0 {
		vertical = "baseline"
		if v, ok := percent(f[0]); f[0] == "super" || ok && v > 0 {
			vertical = "superscript"
		} else if f[0] == "sub" || ok && v < 0 {
			vertical = "subscript"
		}
	}
	size := func(key, name string) {
		if pt, ok := odf.ParseLength(p[key]); ok && pt > 0 && pt <= 1638 {
			w.tag(name, "w:val", strconv.Itoa(int(math.Round(pt*2))))
		}
	}
	size("fo:font-size", "w:sz")
	size("style:font-size-complex", "w:szCs")
	if v, ok := has("style:text-underline-style"); ok {
		val := "none"
		if names, known := underlines[v]; known && p["style:text-underline-type"] != "none" {
			switch width := p["style:text-underline-width"]; {
			case p["style:text-underline-type"] == "double":
				val = names[1]
			case width == "bold" || width == "thick":
				val = names[2]
			default:
				val = names[0]
			}
		}
		attrs := []string{"w:val", val}
		if c, ok := colour(p["style:text-underline-color"]); ok {
			attrs = append(attrs, "w:color", c)
		}
		w.tag("w:u", attrs...)
	}
	if v, ok := has("fo:background-color"); ok {
		fill, ok := colour(v)
		if !ok {
			fill = "auto"
		}
		w.tag("w:shd", "w:val", "clear", "w:color", "auto", "w:fill", fill)
	}
	if vertical != "" {
		w.tag("w:vertAlign", "w:val", vertical)
	}
	if lang := p["fo:language"]; lang != "" && lang != "none" {
		if c := p["fo:country"]; c != "" && c != "none" {
			lang += "-" + c
		}
		w.tag("w:lang", "w:val", lang)
	}
	return w.String()
}

// border turns "0.5pt solid #000000" into a border element.
func border(name, value string, padding string) string {
	f := strings.Fields(value)
	if len(f) == 0 {
		return ""
	}
	style, width, color := "single", 4, "auto"
	for _, part := range f {
		if pt, ok := odf.ParseLength(part); ok {
			width = max(2, min(96, int(math.Round(pt*8))))
			continue
		}
		if c, ok := colour(part); ok {
			color = c
			continue
		}
		switch part {
		case "none", "hidden":
			style = "nil"
		case "double", "dotted":
			style = part
		case "dashed":
			style = "dashed"
		}
	}
	if style == "nil" {
		return element("w:"+name, "w:val", "nil")
	}
	space, _ := odf.ParseLength(padding)
	return element("w:"+name, "w:val", style, "w:sz", strconv.Itoa(width), "w:space",
		strconv.Itoa(max(0, min(31, int(math.Round(space))))), "w:color", color)
}

// side returns a property that may be given for one side or for all four.
func (p props) side(prefix, side string) (string, bool) {
	if v, ok := p[prefix+"-"+side]; ok {
		return v, true
	}
	v, ok := p[prefix]
	return v, ok
}

type tabStop struct {
	position           int
	kind, leader, char string
}

func readTabs(n markup.Node, into []tabStop) []tabStop {
	list := n.Child(odf.NSStyle, "tab-stops")
	if list.IsZero() {
		return into
	}
	var out []tabStop // a nearer list replaces the inherited one
	for t := range list.Elements() {
		pos, ok := t.Attr(odf.NSStyle, "position")
		n, good := twips(pos)
		if !ok || !good || len(out) == 64 {
			continue
		}
		s := tabStop{position: n, kind: "left"}
		switch v, _ := t.Attr(odf.NSStyle, "type"); v {
		case "center", "right":
			s.kind = v
		case "char":
			s.kind = "decimal"
		}
		switch v, _ := t.Attr(odf.NSStyle, "leader-style"); v {
		case "dotted":
			s.leader = "dot"
		case "solid":
			s.leader = "underscore"
		case "dash":
			s.leader = "hyphen"
		}
		out = append(out, s)
	}
	return out
}

// paraProps writes the children of w:pPr that formatting gives: all but
// pStyle, numPr, outlineLvl, rPr and sectPr. They come in two halves, the
// first of which goes before numPr.
func paraProps(p props, tabs []tabStop) (before, after string) {
	var a, b xw
	if v, ok := p["fo:keep-with-next"]; ok {
		a.WriteString(toggle("keepNext", v == "always"))
	}
	if v, ok := p["fo:keep-together"]; ok {
		a.WriteString(toggle("keepLines", v == "always"))
	}
	if v, ok := p["fo:break-before"]; ok {
		a.WriteString(toggle("pageBreakBefore", v == "page"))
	}
	if p["fo:widows"] == "0" && p["fo:orphans"] == "0" {
		a.WriteString(toggle("widowControl", false))
	}
	var sides xw
	for _, s := range [][2]string{{"top", "top"}, {"left", "left"}, {"bottom", "bottom"}, {"right", "right"}} {
		if v, ok := p.side("fo:border", s[1]); ok {
			padding, _ := p.side("fo:padding", s[1])
			sides.WriteString(border(s[0], v, padding))
		}
	}
	if sides.Len() > 0 {
		b.WriteString("<w:pBdr>" + sides.String() + "</w:pBdr>")
	}
	if v, ok := p["fo:background-color"]; ok {
		fill, ok := colour(v)
		if !ok {
			fill = "auto"
		}
		b.tag("w:shd", "w:val", "clear", "w:color", "auto", "w:fill", fill)
	}
	indent := func(side string) (int, bool) {
		v, ok := p.side("fo:margin", side)
		if !ok {
			return 0, false
		}
		return twips(v)
	}
	if len(tabs) > 0 {
		// Positions are measured from the indent in OpenDocument and from the
		// margin in Word.
		left, _ := indent("left")
		sorted := slices.Clone(tabs)
		slices.SortStableFunc(sorted, func(a, b tabStop) int { return a.position - b.position })
		b.WriteString("<w:tabs>")
		for _, t := range sorted {
			attrs := []string{"w:val", t.kind}
			if t.leader != "" {
				attrs = append(attrs, "w:leader", t.leader)
			}
			b.tag("w:tab", append(attrs, "w:pos", strconv.Itoa(t.position+left))...)
		}
		b.WriteString("</w:tabs>")
	}
	if v, ok := p["style:writing-mode"]; ok {
		b.WriteString(toggle("bidi", strings.HasPrefix(v, "rl")))
	}
	var spacing []string
	if n, ok := indent("top"); ok {
		spacing = append(spacing, "w:before", strconv.Itoa(max(0, n)))
	}
	if n, ok := indent("bottom"); ok {
		spacing = append(spacing, "w:after", strconv.Itoa(max(0, n)))
	}
	if v, ok := percent(p["fo:line-height"]); ok && v > 0 {
		spacing = append(spacing, "w:line", strconv.Itoa(int(math.Round(v*2.4))), "w:lineRule", "auto")
	} else if n, ok := twips(p["fo:line-height"]); ok {
		spacing = append(spacing, "w:line", strconv.Itoa(n), "w:lineRule", "exact")
	} else if n, ok := twips(p["style:line-height-at-least"]); ok {
		spacing = append(spacing, "w:line", strconv.Itoa(n), "w:lineRule", "atLeast")
	} else if p["fo:line-height"] == "normal" {
		spacing = append(spacing, "w:line", "240", "w:lineRule", "auto")
	}
	if spacing != nil {
		b.tag("w:spacing", spacing...)
	}
	var ind []string
	if n, ok := indent("left"); ok {
		ind = append(ind, "w:left", strconv.Itoa(n))
	}
	if n, ok := indent("right"); ok {
		ind = append(ind, "w:right", strconv.Itoa(n))
	}
	if n, ok := twips(p["fo:text-indent"]); ok {
		if n < 0 {
			ind = append(ind, "w:hanging", strconv.Itoa(-n))
		} else {
			ind = append(ind, "w:firstLine", strconv.Itoa(n))
		}
	}
	if ind != nil {
		b.tag("w:ind", ind...)
	}
	if v, ok := p["style:contextual-spacing"]; ok {
		b.WriteString(toggle("contextualSpacing", v == "true"))
	}
	if v, ok := p["fo:text-align"]; ok {
		jc := map[string]string{"start": "left", "left": "left", "end": "right", "right": "right", "center": "center", "justify": "both"}[v]
		if jc != "" {
			b.tag("w:jc", "w:val", jc)
		}
	}
	return a.String(), b.String()
}
