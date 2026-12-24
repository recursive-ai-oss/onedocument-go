package odt

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/odf"
)

// points writes a length given in twips.
func points(t document.Twips) string {
	return strconv.FormatFloat(float64(t)/20, 'f', -1, 64) + "pt"
}

// attrs writes the properties of one namespace prefix set as attributes, in a
// fixed order.
func (p props) attrs(w *strings.Builder) {
	for _, k := range slices.Sorted(maps.Keys(p)) {
		w.WriteString(" " + k + `="` + escape(p[k]) + `"`)
	}
}

// defaultValues are what a property means when nothing sets it: a value equal
// to it need not be written.
var defaultValues = props{
	"fo:font-weight": "normal", "style:font-weight-asian": "normal", "style:font-weight-complex": "normal",
	"fo:font-style": "normal", "style:font-style-asian": "normal", "style:font-style-complex": "normal",
	"fo:text-transform": "none", "fo:font-variant": "normal", "style:text-line-through-style": "none",
	"style:text-line-through-type": "single", "style:text-outline": "false", "fo:text-shadow": "none",
	"style:font-relief": "none", "text:display": "true", "style:text-underline-style": "none",
	"style:text-underline-type": "single", "style:text-underline-width": "auto", "style:text-underline-color": "font-color",
	"fo:background-color": "transparent", "style:text-position": "0% 100%", "fo:letter-spacing": "normal",
	"style:text-scale": "100%",

	"fo:text-align": "start", "fo:margin-left": "0pt", "fo:margin-right": "0pt", "fo:text-indent": "0pt",
	"fo:margin-top": "0pt", "fo:margin-bottom": "0pt", "fo:line-height": "100%", "fo:keep-with-next": "auto",
	"fo:keep-together": "auto", "fo:break-before": "auto", "style:writing-mode": "lr-tb",
	"style:contextual-spacing": "false",
}

// differences returns the properties of want that the parent does not give.
func differences(want, parent props) props {
	out := props{}
	for k, v := range want {
		have, ok := parent[k]
		if !ok {
			have = defaultValues[k]
		}
		if have != v {
			out[k] = v
		}
	}
	return out
}

func choose(on bool, yes, no string) string {
	if on {
		return yes
	}
	return no
}

var underlineStyles = map[string][3]string{ // style, type, width
	"single": {"solid", "", ""}, "words": {"solid", "", ""}, "double": {"solid", "double", ""},
	"thick": {"solid", "", "bold"}, "dotted": {"dotted", "", ""}, "dottedHeavy": {"dotted", "", "bold"},
	"dash": {"dash", "", ""}, "dashedHeavy": {"dash", "", "bold"}, "dashLong": {"long-dash", "", ""},
	"dashLongHeavy": {"long-dash", "", "bold"}, "dotDash": {"dot-dash", "", ""}, "dashDotHeavy": {"dot-dash", "", "bold"},
	"dotDotDash": {"dot-dot-dash", "", ""}, "dashDotDotHeavy": {"dot-dot-dash", "", "bold"},
	"wave": {"wave", "", ""}, "wavyHeavy": {"wave", "", "bold"}, "wavyDouble": {"wave", "double", ""},
}

var highlights = map[string]string{
	"black": "000000", "blue": "0000FF", "cyan": "00FFFF", "green": "00FF00", "magenta": "FF00FF", "red": "FF0000",
	"yellow": "FFFF00", "white": "FFFFFF", "darkBlue": "000080", "darkCyan": "008080", "darkGreen": "008000",
	"darkMagenta": "800080", "darkRed": "800000", "darkYellow": "808000", "darkGray": "808080", "lightGray": "C0C0C0",
}

func hexColour(c document.Color) (string, bool) {
	if len(c) != 6 {
		return "", false
	}
	if _, err := strconv.ParseUint(string(c), 16, 32); err != nil {
		return "", false
	}
	return "#" + strings.ToLower(string(c)), true
}

// fontName declares a font face for a family and returns its name.
func (x *exporter) fontName(family string) string {
	x.fonts[family] = true
	return family
}

// textProps is the resolved formatting of a run in OpenDocument's terms.
func (x *exporter) textProps(f document.RunFormat) props {
	p := props{
		"fo:font-weight":                choose(f.Bold, "bold", "normal"),
		"fo:font-style":                 choose(f.Italic, "italic", "normal"),
		"fo:text-transform":             choose(f.Caps, "uppercase", "none"),
		"fo:font-variant":               choose(f.SmallCaps, "small-caps", "normal"),
		"style:text-line-through-style": choose(f.Strike || f.DoubleStrike, "solid", "none"),
		"style:text-outline":            choose(f.Outline, "true", "false"),
		"fo:text-shadow":                choose(f.Shadow, "1pt 1pt", "none"),
		"style:font-relief":             choose(f.Emboss, "embossed", choose(f.Imprint, "engraved", "none")),
		"text:display":                  choose(f.Hidden, "none", "true"),
		"style:font-weight-asian":       choose(f.Bold, "bold", "normal"),
		"style:font-style-asian":        choose(f.Italic, "italic", "normal"),
		"style:font-weight-complex":     choose(f.BoldComplex, "bold", "normal"),
		"style:font-style-complex":      choose(f.ItalicComplex, "italic", "normal"),
		"style:text-position": choose(f.VerticalAlign == document.Superscript, "super 58%",
			choose(f.VerticalAlign == document.Subscript, "sub 58%", "0% 100%")),
		"fo:letter-spacing": "normal",
		"style:text-scale":  "100%",
	}
	p["style:text-line-through-type"] = choose(f.DoubleStrike, "double", "single")
	if f.Spacing != 0 {
		p["fo:letter-spacing"] = points(f.Spacing)
	}
	if f.Scale > 0 {
		p["style:text-scale"] = strconv.Itoa(f.Scale) + "%"
	}
	if f.ASCII != "" {
		p["style:font-name"] = x.fontName(f.ASCII)
	}
	if f.EastAsia != "" {
		p["style:font-name-asian"] = x.fontName(f.EastAsia)
	}
	if f.ComplexScript != "" {
		p["style:font-name-complex"] = x.fontName(f.ComplexScript)
	}
	if f.Size > 0 {
		p["fo:font-size"] = strconv.FormatFloat(f.Size.Points(), 'f', -1, 64) + "pt"
		p["style:font-size-asian"] = p["fo:font-size"]
	}
	if f.SizeComplex > 0 {
		p["style:font-size-complex"] = strconv.FormatFloat(f.SizeComplex.Points(), 'f', -1, 64) + "pt"
	}
	if c, ok := hexColour(f.Color); ok {
		p["fo:color"] = c
	}
	underline(p, f.Underline, f.UnderlineColor)
	fill, ok := hexColour(f.Fill)
	if c, lit := highlights[f.Highlight]; lit {
		fill, ok = "#"+strings.ToLower(c), true
	}
	p["fo:background-color"] = "transparent"
	if ok {
		p["fo:background-color"] = fill
	}
	language(p, f.Language)
	return p
}

func underline(p props, style string, color document.Color) {
	names, ok := underlineStyles[style]
	if !ok {
		p["style:text-underline-style"] = "none"
		return
	}
	p["style:text-underline-style"] = names[0]
	p["style:text-underline-type"] = choose(names[1] != "", names[1], "single")
	p["style:text-underline-width"] = choose(names[2] != "", names[2], "auto")
	p["style:text-underline-color"] = "font-color"
	if c, ok := hexColour(color); ok {
		p["style:text-underline-color"] = c
	}
}

func language(p props, tag string) {
	lang, country, _ := strings.Cut(tag, "-")
	if len(lang) < 2 || len(lang) > 3 || strings.ToLower(lang) != lang {
		return
	}
	p["fo:language"] = lang
	if len(country) == 2 {
		p["fo:country"] = country
	}
}

// styleTextProps is what a named style itself sets for its text.
func (x *exporter) styleTextProps(r document.RunProperties) props {
	p := props{}
	flag := func(o document.Opt[bool], key, yes, no string) {
		if v, ok := o.Get(); ok {
			p[key] = choose(v, yes, no)
		}
	}
	flag(r.Bold, "fo:font-weight", "bold", "normal")
	flag(r.Bold, "style:font-weight-asian", "bold", "normal")
	flag(r.BoldComplex, "style:font-weight-complex", "bold", "normal")
	flag(r.Italic, "fo:font-style", "italic", "normal")
	flag(r.Italic, "style:font-style-asian", "italic", "normal")
	flag(r.ItalicComplex, "style:font-style-complex", "italic", "normal")
	flag(r.Caps, "fo:text-transform", "uppercase", "none")
	flag(r.SmallCaps, "fo:font-variant", "small-caps", "normal")
	flag(r.Strike, "style:text-line-through-style", "solid", "none")
	flag(r.Outline, "style:text-outline", "true", "false")
	flag(r.Shadow, "fo:text-shadow", "1pt 1pt", "none")
	flag(r.Hidden, "text:display", "none", "true")
	if v, ok := r.DoubleStrike.Get(); ok && v {
		p["style:text-line-through-style"], p["style:text-line-through-type"] = "solid", "double"
	}
	if v, ok := r.Emboss.Get(); ok && v {
		p["style:font-relief"] = "embossed"
	}
	if v, ok := r.Imprint.Get(); ok && v {
		p["style:font-relief"] = "engraved"
	}
	if f, ok := r.ASCII.Name.Get(); ok && f != "" {
		p["style:font-name"] = x.fontName(f)
	}
	if f, ok := r.EastAsia.Name.Get(); ok && f != "" {
		p["style:font-name-asian"] = x.fontName(f)
	}
	if f, ok := r.ComplexScript.Name.Get(); ok && f != "" {
		p["style:font-name-complex"] = x.fontName(f)
	}
	if v, ok := r.Size.Get(); ok && v > 0 {
		p["fo:font-size"] = strconv.FormatFloat(v.Points(), 'f', -1, 64) + "pt"
		p["style:font-size-asian"] = p["fo:font-size"]
	}
	if v, ok := r.SizeComplex.Get(); ok && v > 0 {
		p["style:font-size-complex"] = strconv.FormatFloat(v.Points(), 'f', -1, 64) + "pt"
	}
	if v, ok := r.Color.Get(); ok {
		if c, ok := hexColour(v.Value); ok {
			p["fo:color"] = c
		}
	}
	if v, ok := r.Underline.Get(); ok {
		underline(p, v.Style, v.Color.Value)
	}
	if v, ok := r.VerticalAlign.Get(); ok {
		p["style:text-position"] = choose(v == document.Superscript, "super 58%", choose(v == document.Subscript, "sub 58%", "0% 100%"))
	}
	if v, ok := r.Spacing.Get(); ok {
		p["fo:letter-spacing"] = points(v)
	}
	if v, ok := r.Language.Get(); ok {
		language(p, v)
	}
	return p
}

var alignments = map[string]string{
	"left": "start", "start": "start", "center": "center", "right": "end", "end": "end", "both": "justify", "distribute": "justify",
}

func lineSpacing(p props, l document.LineSpacing) {
	switch l.Rule {
	case document.LineExactly:
		p["fo:line-height"] = points(document.Twips(l.Value))
	case document.LineAtLeast:
		p["style:line-height-at-least"] = points(document.Twips(l.Value))
	default:
		if l.Value > 0 {
			p["fo:line-height"] = strconv.FormatFloat(float64(l.Value)/2.4, 'f', -1, 64) + "%"
		}
	}
}

func borderValue(b document.Border) string {
	if !b.Visible() {
		return "none"
	}
	style := "solid"
	switch b.Style {
	case "double":
		style = "double"
	case "dotted":
		style = "dotted"
	case "dashed", "dashSmallGap", "dotDash", "dotDotDash":
		style = "dashed"
	}
	color, ok := hexColour(b.Color.Value)
	if !ok {
		color = "#000000"
	}
	width := b.Width.Points()
	if width <= 0 {
		width = 0.5
	}
	return strconv.FormatFloat(width, 'f', -1, 64) + "pt " + style + " " + color
}

func borderProps(p props, side string, b document.Border) {
	if !b.Visible() {
		return
	}
	p["fo:border-"+side] = borderValue(b)
	p["fo:padding-"+side] = strconv.Itoa(max(0, b.Space)) + "pt"
}

// paragraphProps is the resolved formatting of a paragraph in OpenDocument's
// terms.
func paragraphProps(f document.ParagraphFormat) props {
	p := props{
		"fo:text-align":            alignments[f.Alignment.String()],
		"fo:margin-left":           points(f.IndentStart),
		"fo:margin-right":          points(f.IndentEnd),
		"fo:text-indent":           points(f.FirstLineIndent),
		"fo:margin-top":            points(f.SpaceBefore),
		"fo:margin-bottom":         points(f.SpaceAfter),
		"fo:keep-with-next":        choose(f.KeepNext, "always", "auto"),
		"fo:keep-together":         choose(f.KeepLines, "always", "auto"),
		"fo:break-before":          choose(f.PageBreakBefore, "page", "auto"),
		"style:writing-mode":       choose(f.RightToLeft, "rl-tb", "lr-tb"),
		"style:contextual-spacing": choose(f.ContextualSpacing, "true", "false"),
		"fo:line-height":           "100%",
	}
	if p["fo:text-align"] == "" {
		p["fo:text-align"] = "start"
	}
	lineSpacing(p, f.LineSpacing)
	if f.LineSpacing.Rule == document.LineAtLeast {
		delete(p, "fo:line-height")
	}
	if f.WidowControl {
		p["fo:widows"], p["fo:orphans"] = "2", "2"
	}
	if c, ok := hexColour(f.Fill); ok {
		p["fo:background-color"] = c
	}
	borderProps(p, "top", f.BorderTop)
	borderProps(p, "left", f.BorderLeft)
	borderProps(p, "bottom", f.BorderBottom)
	borderProps(p, "right", f.BorderRight)
	return p
}

// styleParagraphProps is what a named style itself sets for a paragraph.
func styleParagraphProps(f document.ParagraphProperties) props {
	p := props{}
	length := func(o document.Opt[document.Twips], key string) {
		if v, ok := o.Get(); ok {
			p[key] = points(v)
		}
	}
	length(f.IndentStart, "fo:margin-left")
	length(f.IndentEnd, "fo:margin-right")
	length(f.FirstLine, "fo:text-indent")
	if v, ok := f.Hanging.Get(); ok {
		p["fo:text-indent"] = points(-v)
	}
	length(f.SpaceBefore, "fo:margin-top")
	length(f.SpaceAfter, "fo:margin-bottom")
	if v, ok := f.Alignment.Get(); ok {
		if a := alignments[v.String()]; a != "" {
			p["fo:text-align"] = a
		}
	}
	flag := func(o document.Opt[bool], key, yes, no string) {
		if v, ok := o.Get(); ok {
			p[key] = choose(v, yes, no)
		}
	}
	flag(f.KeepNext, "fo:keep-with-next", "always", "auto")
	flag(f.KeepLines, "fo:keep-together", "always", "auto")
	flag(f.PageBreakBefore, "fo:break-before", "page", "auto")
	flag(f.RightToLeft, "style:writing-mode", "rl-tb", "lr-tb")
	flag(f.ContextualSpacing, "style:contextual-spacing", "true", "false")
	if v, ok := f.LineSpacing.Get(); ok {
		lineSpacing(p, v)
	}
	if v, ok := f.Shading.Get(); ok {
		if c, ok := hexColour(v.Fill.Value); ok {
			p["fo:background-color"] = c
		}
	}
	return p
}

// tabStops writes style:tab-stops. Word measures them from the margin and
// OpenDocument from the indent.
func tabStops(tabs []document.TabStop, indent document.Twips) string {
	var b strings.Builder
	for _, t := range tabs {
		kind := map[string]string{"left": "", "start": "", "center": "center", "right": "right", "end": "right", "decimal": "char"}
		k, ok := kind[t.Alignment]
		if !ok {
			continue
		}
		attrs := []string{"style:position", points(t.Position - indent)}
		if k != "" {
			attrs = append(attrs, "style:type", k)
		}
		if k == "char" {
			attrs = append(attrs, "style:char", ".")
		}
		if l := map[string]string{"dot": "dotted", "middleDot": "dotted", "underscore": "solid", "hyphen": "dash", "heavy": "solid"}[t.Leader]; l != "" {
			attrs = append(attrs, "style:leader-style", l, "style:leader-text", map[string]string{"dotted": ".", "solid": "_", "dash": "-"}[l])
		}
		b.WriteString(element("style:tab-stop", attrs...))
	}
	if b.Len() == 0 {
		return ""
	}
	return "<style:tab-stops>" + b.String() + "</style:tab-stops>"
}

// styleXML writes the properties elements of a style.
func styleXML(paragraph props, tabs string, text props) string {
	var b strings.Builder
	if len(paragraph) > 0 || tabs != "" {
		b.WriteString("<style:paragraph-properties")
		paragraph.attrs(&b)
		b.WriteString(">" + tabs + "</style:paragraph-properties>")
	}
	if len(text) > 0 {
		b.WriteString("<style:text-properties")
		text.attrs(&b)
		b.WriteString("/>")
	}
	return b.String()
}

// pool holds the automatic styles of one part, each written once.
type pool struct {
	prefix string
	names  map[string]string
	count  map[string]int
	xml    strings.Builder
}

func newPool(prefix string) *pool {
	return &pool{prefix: prefix, names: map[string]string{}, count: map[string]int{}}
}

// style returns the name of the automatic style with this content.
func (a *pool) style(family, letter, attributes, inner string) string {
	key := family + "\x00" + attributes + "\x00" + inner
	if name, ok := a.names[key]; ok {
		return name
	}
	a.count[letter]++
	name := a.prefix + letter + strconv.Itoa(a.count[letter])
	a.names[key] = name
	a.xml.WriteString(`<style:style style:name="` + name + `" style:family="` + family + `"` + attributes + ">" + inner + "</style:style>")
	return name
}

var displayNames = map[string]string{
	"Normal": "Standard", "normal": "Standard", "header": "Header", "footer": "Footer", "caption": "Caption",
	"footnote text": "Footnote", "endnote text": "Endnote", "Hyperlink": "Internet link", "Quote": "Quotations",
}

// odfStyleName is the display name a Word style has in OpenDocument, where the
// common styles have names of their own.
func odfStyleName(name string) string {
	if n, ok := displayNames[name]; ok {
		return n
	}
	if n, ok := strings.CutPrefix(name, "heading "); ok {
		return "Heading " + n
	}
	return name
}

type namedStyle struct {
	name            string // style:name
	paragraph, text props  // effective, with what the parents give
}

// namedStyles writes office:styles from the styles of the document.
func (x *exporter) namedStyles() string {
	styles := x.d.Styles()
	type entry struct {
		s       document.Style
		display string
	}
	var list []entry
	byID := map[string]int{}
	used := map[string]bool{}
	defaultID := ""
	if s, ok := styles.Default(document.ParagraphStyle); ok {
		defaultID = s.ID
	}
	for s := range styles.All() {
		if t := s.Type; t != document.ParagraphStyle && t != document.CharacterStyle {
			continue
		}
		display := odfStyleName(s.Name)
		if s.ID == defaultID {
			display = "Standard"
		} else if s.Type == document.CharacterStyle && s.Name == "Default Paragraph Font" {
			continue
		}
		key := s.Type.String() + "\x00"
		for base, i := display, 1; used[key+display]; i++ {
			display = base + " " + strconv.Itoa(i)
		}
		used[key+display] = true
		byID[s.ID] = len(list)
		list = append(list, entry{s, display})
	}
	dp, dr := styles.Defaults()
	x.defaultParagraph, x.defaultText = styleParagraphProps(dp), x.styleTextProps(dr)
	var b strings.Builder
	b.WriteString(`<style:default-style style:family="paragraph">` +
		styleXML(x.defaultParagraph, "", x.defaultText) + "</style:default-style>")
	// Each style's properties are read once, however many are based on it.
	type stated struct{ paragraph, text props }
	read := make([]*stated, len(list))
	properties := func(i int) *stated {
		if read[i] == nil {
			s := list[i].s
			read[i] = &stated{styleParagraphProps(s.ParagraphProperties()), x.styleTextProps(s.RunProperties())}
		}
		return read[i]
	}
	for _, e := range list {
		s := e.s
		n := namedStyle{name: odf.EncodeName(e.display), paragraph: maps.Clone(x.defaultParagraph), text: maps.Clone(x.defaultText)}
		// The chain of parents, furthest first; a loop ends it.
		var chain []int
		var parents []string
		seen := map[string]bool{}
		for i := byID[s.ID]; !seen[list[i].s.ID] && len(chain) < 64; {
			seen[list[i].s.ID] = true
			chain = append(chain, i)
			parents = append(parents, list[i].display)
			next, ok := byID[list[i].s.BasedOn]
			if !ok || list[next].s.Type != s.Type {
				break
			}
			i = next
		}
		if s.Type == document.CharacterStyle {
			n.paragraph, n.text = props{}, props{}
		}
		for i := len(chain) - 1; i >= 0; i-- {
			maps.Copy(n.paragraph, properties(chain[i]).paragraph)
			maps.Copy(n.text, properties(chain[i]).text)
		}
		family, own := "paragraph", styleParagraphProps(s.ParagraphProperties())
		if s.Type == document.CharacterStyle {
			family, own = "text", props{}
		}
		attrs := []string{"style:name", n.name, "style:family", family}
		if n.name != e.display {
			attrs = append(attrs, "style:display-name", e.display)
		}
		// A loop of parents is not carried over.
		if len(chain) > 1 && !seen[list[chain[len(chain)-1]].s.BasedOn] {
			attrs = append(attrs, "style:parent-style-name", odf.EncodeName(parents[1]))
		}
		if family == "paragraph" {
			if i, ok := byID[s.Next]; ok && list[i].s.Type == s.Type {
				attrs = append(attrs, "style:next-style-name", odf.EncodeName(list[i].display))
			}
			if level, ok := s.ParagraphProperties().OutlineLevel.Get(); ok && level >= 0 && level < 9 {
				attrs = append(attrs, "style:default-outline-level", strconv.Itoa(level+1))
			}
		}
		w := xw{}
		w.open("style:style", attrs...)
		b.WriteString(w.String() + styleXML(own, "", x.styleTextProps(s.RunProperties())) + "</style:style>")
		x.styles[family+"\x00"+s.ID] = n
	}
	if defaultID != "" {
		x.defaultStyle = defaultID
	}
	return b.String()
}
