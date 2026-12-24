package odp

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"

	"recursiveai.org/go/onedocument/diag"
)

// text is where paragraphs are read from and written to.
type text struct {
	t *tree
	// shape is what the box itself states, and the paragraph style of
	// draw:text-style-name.
	shape, box cascade
	// outline names the presentation style whose levels are the styles of a
	// list: "Default-outline" for "Default-outline2".
	outline string
	// plain leaves out links.
	plain bool
}

// run is a stretch of text of one formatting.
type run struct {
	field string // "" for text, "br" for a break, else the field's type
	text  string
	props string
}

type paragraph struct {
	t     *text
	runs  []run
	space bool // the last character collapses the white space after it
	soft  bool // the last character is a collapsed space
}

func (p *paragraph) add(field, s, props string) {
	if last := len(p.runs) - 1; field == "" && last >= 0 && p.runs[last].field == "" && p.runs[last].props == props {
		p.runs[last].text += s
		return
	}
	p.runs = append(p.runs, run{field, s, props})
}

// words adds character data, white space collapsed (Part 3, 6.1.2).
func (p *paragraph) words(s, props string) {
	var b strings.Builder
	for _, c := range s {
		switch c {
		case ' ', '\t', '\r', '\n':
			if !p.space {
				b.WriteByte(' ')
				p.soft = true
			}
			p.space = true
		default:
			b.WriteRune(c)
			p.space, p.soft = false, false
		}
	}
	if b.Len() > 0 {
		p.add("", b.String(), props)
	}
}

func (p *paragraph) explicit(field, s, props string) {
	p.add(field, s, props)
	p.space, p.soft = false, false
}

func (r *reader) grow(n int) error {
	if r.chars += n; r.chars > maxChars {
		return limits.Exceeded("MaxPartSize", maxChars, diag.Location{Part: odf.ContentPart})
	}
	return nil
}

func tooDeep() error {
	return limits.Exceeded("MaxXMLDepth", maxDepth, diag.Location{Part: odf.ContentPart})
}

// inline reads the content of a paragraph or span. look is the cascade of the
// text, link the attributes of the hyperlink around it.
func (p *paragraph) inline(n markup.Node, look cascade, link string, depth int) error {
	if depth > maxDepth {
		return tooDeep()
	}
	r := p.t.t.r
	props := r.runProps(look, link)
	for c := n.FirstChild(); !c.IsZero(); c = c.Next() {
		switch c.Kind() {
		case markup.TextNode, markup.CDATANode:
			s := c.Text()
			if err := r.grow(len(s) + len(props)); err != nil {
				return err
			}
			p.words(s, props)
			continue
		case markup.ElementNode:
		default:
			continue
		}
		switch {
		case c.Is(odf.NSText, "span"):
			style := r.s.chain("text", attr(c, odf.NSText, "style-name"), p.t.t.master)
			if err := p.inline(c, join(style, look), link, depth+1); err != nil {
				return err
			}
		case c.Is(odf.NSText, "a"):
			inner := link
			if !p.t.plain {
				var err error
				if inner, err = p.t.t.link(attr(c, odf.NSXLink, "href"), ""); err != nil {
					return err
				}
			}
			if err := p.inline(c, look, inner, depth+1); err != nil {
				return err
			}
		case c.Is(odf.NSText, "s"):
			count := 1
			if v, err := strconv.Atoi(attr(c, odf.NSText, "c")); err == nil {
				count = min(max(v, 0), maxChars+1)
			}
			if err := r.grow(count); err != nil {
				return err
			}
			p.explicit("", strings.Repeat(" ", count), props)
		case c.Is(odf.NSText, "tab"):
			p.explicit("", "\t", props)
		case c.Is(odf.NSText, "line-break"):
			p.explicit("br", "", props)
		case c.Is(odf.NSText, "page-number"):
			p.explicit("slidenum", c.Text(), props)
		case c.Is(odf.NSText, "date"), c.Is(odf.NSText, "time"), c.Is(odf.NSPresentation, "date-time"):
			p.explicit("datetime1", c.Text(), props)
		case c.Is(odf.NSOffice, "annotation"), c.Is(odf.NSPresentation, "footer"), c.Is(odf.NSPresentation, "header"):
		case c.NamespaceURI() == odf.NSDraw:
			r.lose("inline-shapes", "a shape inside a line of text was left out")
		default:
			// An element that is not known here keeps its text (Part 3, 6.1).
			if err := p.inline(c, look, link, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// plain is the text of a paragraph without formatting.
func (r *reader) plain(n markup.Node, depth int) (string, error) {
	p := &paragraph{t: &text{t: &tree{r: r}, plain: true}, space: true}
	if err := p.inline(n, nil, "", depth); err != nil {
		return "", err
	}
	var b strings.Builder
	for _, run := range p.runs {
		if run.field == "br" {
			b.WriteByte('\n')
		}
		b.WriteString(run.text)
	}
	s := b.String()
	if p.soft {
		s = strings.TrimSuffix(s, " ")
	}
	return s, nil
}

// item is the place of a paragraph in a list.
type item struct {
	list   string
	header bool
	start  string // text:start-value of the item
}

// paragraphs writes the a:p elements of the paragraphs and lists of a holder.
func (t *text) paragraphs(out *strings.Builder, holder markup.Node, level int, list string, in *item, depth int) (int, error) {
	if depth > maxDepth {
		return 0, tooDeep()
	}
	count := 0
	for c := range holder.Elements() {
		switch {
		case c.Is(odf.NSText, "p"), c.Is(odf.NSText, "h"):
			if err := t.paragraph(out, c, max(level, 0), in); err != nil {
				return 0, err
			}
			count++
			// Only the first paragraph of an item carries its number.
			if in != nil {
				in = &item{list: in.list, header: true}
			}
		case c.Is(odf.NSText, "list"):
			name := attr(c, odf.NSText, "style-name")
			if name == "" {
				name = list
			}
			for li := range c.Elements() {
				next := &item{list: name, header: li.LocalName() == "list-header", start: attr(li, odf.NSText, "start-value")}
				n, err := t.paragraphs(out, li, level+1, name, next, depth+1)
				if err != nil {
					return 0, err
				}
				count += n
			}
		case c.Is(odf.NSText, "section"), c.Is(odf.NSText, "numbered-paragraph"):
			n, err := t.paragraphs(out, c, level, list, in, depth+1)
			if err != nil {
				return 0, err
			}
			count += n
		}
	}
	return count, nil
}

func (t *text) paragraph(out *strings.Builder, n markup.Node, level int, in *item) error {
	if err := t.t.r.c.stop.Step(); err != nil {
		return err
	}
	r := t.t.r
	master := t.t.master
	level = min(level, 8)
	var levels cascade
	if level > 0 && t.outline != "" {
		levels = r.s.chain("presentation", t.outline+strconv.Itoa(level+1), master)
	}
	style := attr(n, odf.NSText, "style-name")
	look := join(r.s.chain("paragraph", style, master), t.box, levels, t.shape,
		r.s.defaults("graphic"), r.s.defaults("paragraph"))
	p := &paragraph{t: t, space: true}
	if err := p.inline(n, look, "", 0); err != nil {
		return err
	}
	if last := len(p.runs) - 1; p.soft && last >= 0 {
		p.runs[last].text = strings.TrimSuffix(p.runs[last].text, " ")
		if p.runs[last].text == "" {
			p.runs = p.runs[:last]
		}
	}

	out.WriteString("<a:p>" + r.paragraphProps(t, look, level, in))
	for _, run := range p.runs {
		switch run.field {
		case "":
			out.WriteString("<a:r>" + run.props + "<a:t>" + escape(run.text) + "</a:t></a:r>")
		case "br":
			out.WriteString("<a:br>" + run.props + "</a:br>")
		default:
			out.WriteString(`<a:fld id="{B6F15528-21DE-4FAA-801E-634DDDAF4B2B}" type="` + run.field + `">` +
				run.props + "<a:t>" + escape(run.text) + "</a:t></a:fld>")
		}
	}
	if len(p.runs) == 0 {
		out.WriteString(strings.Replace(strings.Replace(r.runProps(look, ""), "<a:rPr", "<a:endParaRPr", 1), "</a:rPr>", "</a:endParaRPr>", 1))
	}
	out.WriteString("</a:p>")
	return nil
}

// fontSize is the size of the text in hundredths of a point; a percentage is of
// the size further down the cascade.
func fontSize(look cascade) (int64, bool) {
	factor := 1.0
	for _, n := range look {
		v, ok := cascade{n}.get("text-properties", odf.NSFO, "font-size")
		if !ok {
			continue
		}
		if pc, ok := percent(v); ok {
			factor *= float64(pc) / 100000
			continue
		}
		if pt, ok := odf.ParseLength(v); ok {
			size := float64(pt * factor * 100)
			return int64(max(100, min(size, 400000)) + 0.5), true
		}
	}
	return 0, false
}

// runProps is the a:rPr of a cascade.
func (r *reader) runProps(look cascade, link string) string {
	var a, inner strings.Builder
	get := func(space, local string) string { return look.text(space, local) }
	if lang := get(odf.NSFO, "language"); lang != "" && lang != "none" && lang != "zxx" {
		if country := get(odf.NSFO, "country"); country != "" && country != "none" {
			lang += "-" + country
		}
		a.WriteString(` lang="` + escape(lang) + `"`)
	}
	if size, ok := fontSize(look); ok {
		a.WriteString(` sz="` + itoa(size) + `"`)
	}
	flag := func(name string, v string, on bool) {
		if v != "" {
			a.WriteString(" " + name + `="` + map[bool]string{true: "1", false: "0"}[on] + `"`)
		}
	}
	weight := get(odf.NSFO, "font-weight")
	n, _ := strconv.Atoi(weight)
	flag("b", weight, weight == "bold" || n >= 600)
	italic := get(odf.NSFO, "font-style")
	flag("i", italic, italic == "italic" || italic == "oblique")
	if v := get(odf.NSStyle, "text-underline-style"); v != "" {
		u := "sng"
		switch {
		case v == "none":
			u = "none"
		case get(odf.NSStyle, "text-underline-type") == "double":
			u = "dbl"
		case v == "dotted":
			u = "dotted"
		case v == "dash" || v == "long-dash":
			u = "dash"
		case v == "wave":
			u = "wavy"
		}
		a.WriteString(` u="` + u + `"`)
	}
	if v := get(odf.NSStyle, "text-line-through-style"); v != "" {
		s := "sngStrike"
		switch {
		case v == "none":
			s = "noStrike"
		case get(odf.NSStyle, "text-line-through-type") == "double":
			s = "dblStrike"
		}
		a.WriteString(` strike="` + s + `"`)
	}
	switch {
	case get(odf.NSFO, "font-variant") == "small-caps":
		a.WriteString(` cap="small"`)
	case get(odf.NSFO, "text-transform") == "uppercase":
		a.WriteString(` cap="all"`)
	}
	if v := get(odf.NSFO, "letter-spacing"); v != "" && v != "normal" {
		if pt, ok := odf.ParseLength(v); ok {
			a.WriteString(` spc="` + itoa(int64(max(-400000, min(float64(pt*100), 400000)))) + `"`)
		}
	}
	if v := strings.Fields(get(odf.NSStyle, "text-position")); len(v) > 0 {
		base := int64(0)
		switch v[0] {
		case "super":
			base = 30000
		case "sub":
			base = -25000
		default:
			base, _ = percent(v[0])
		}
		if base != 0 {
			a.WriteString(` baseline="` + itoa(base) + `"`)
		}
	}
	if c, ok := rgb(get(odf.NSFO, "color")); ok {
		inner.WriteString(solidXML(c, -1))
	}
	if c, ok := rgb(get(odf.NSFO, "background-color")); ok {
		inner.WriteString("<a:highlight>" + colorXML(c, -1) + "</a:highlight>")
	}
	for _, f := range [...]struct{ element, name, family string }{
		{"latin", "font-name", "font-family"},
		{"ea", "font-name-asian", "font-family-asian"},
		{"cs", "font-name-complex", "font-family-complex"},
	} {
		// A font is named through a font face or by its family.
		face := ""
		for _, st := range look {
			one := cascade{st}
			if v := one.text(odf.NSStyle, f.name); v != "" {
				face = r.s.faces[v]
			} else if f.element == "latin" {
				face = unquote(one.text(odf.NSFO, f.family))
			} else {
				face = unquote(one.text(odf.NSStyle, f.family))
			}
			if face != "" {
				break
			}
		}
		if face != "" {
			inner.WriteString("<a:" + f.element + ` typeface="` + escape(face) + `"/>`)
		}
	}
	inner.WriteString(link)
	if inner.Len() == 0 {
		return "<a:rPr" + a.String() + "/>"
	}
	return "<a:rPr" + a.String() + ">" + inner.String() + "</a:rPr>"
}

func (r *reader) paragraphProps(t *text, look cascade, level int, in *item) string {
	get := func(space, local string) string { return look.para(space, local) }
	var a, inner strings.Builder
	level8 := min(max(level, 0), 8)
	if level8 > 0 {
		a.WriteString(` lvl="` + itoa(int64(level8)) + `"`)
	}
	rtl := strings.HasPrefix(get(odf.NSStyle, "writing-mode"), "rl")
	switch get(odf.NSFO, "text-align") {
	case "center":
		a.WriteString(` algn="ctr"`)
	case "end", "right":
		a.WriteString(` algn="r"`)
	case "justify":
		a.WriteString(` algn="just"`)
	case "start", "left":
		a.WriteString(` algn="l"`)
	}
	if rtl {
		a.WriteString(` rtl="1"`)
	}
	margin := func(side string) (int64, bool) {
		for _, st := range look {
			one := cascade{st}
			if v := one.para(odf.NSFO, "margin-"+side); v != "" {
				return lengthEMU(v)
			}
			if v := one.para(odf.NSFO, "margin"); v != "" {
				return lengthEMU(v)
			}
		}
		return 0, false
	}
	marL, hasL := margin("left")
	indent, hasI := lengthEMU(get(odf.NSFO, "text-indent"))

	bullet, listL, listI, listed := r.bullet(t, look, level8, in)
	if listed {
		if !hasL {
			marL, hasL = listL, true
		}
		if !hasI {
			indent, hasI = listI, true
		}
	}
	const far = 51206400
	if hasL {
		a.WriteString(` marL="` + itoa(max(0, min(marL, far))) + `"`)
	}
	if v, ok := margin("right"); ok {
		a.WriteString(` marR="` + itoa(max(0, min(v, far))) + `"`)
	}
	if hasI {
		a.WriteString(` indent="` + itoa(max(-far, min(indent, far))) + `"`)
	}
	points := func(emu int64) string {
		return `<a:spcPts val="` + itoa(max(0, min(emu/127, 158400))) + `"/>`
	}
	if v := get(odf.NSFO, "line-height"); v != "" {
		if pc, ok := percent(v); ok {
			inner.WriteString(`<a:lnSpc><a:spcPct val="` + itoa(max(0, min(pc, 13200000))) + `"/></a:lnSpc>`)
		} else if e, ok := lengthEMU(v); ok {
			inner.WriteString("<a:lnSpc>" + points(e) + "</a:lnSpc>")
		}
	}
	if v, ok := margin("top"); ok {
		inner.WriteString("<a:spcBef>" + points(v) + "</a:spcBef>")
	}
	if v, ok := margin("bottom"); ok {
		inner.WriteString("<a:spcAft>" + points(v) + "</a:spcAft>")
	}
	inner.WriteString(bullet)
	if inner.Len() == 0 {
		return "<a:pPr" + a.String() + "/>"
	}
	return "<a:pPr" + a.String() + ">" + inner.String() + "</a:pPr>"
}

// numbering schemes of PresentationML by style:num-format, prefix and suffix.
var (
	numberKinds   = map[string]string{"1": "arabic", "a": "alphaLc", "A": "alphaUc", "i": "romanLc", "I": "romanUc"}
	numberEndings = map[[2]string]string{{"", "."}: "Period", {"", ")"}: "ParenR", {"(", ")"}: "ParenBoth", {"", ""}: "Plain"}
)

// bullet returns the mark of a paragraph, and the left margin and indent its
// list level gives it (Part 3, 16.30).
func (r *reader) bullet(t *text, look cascade, level int, in *item) (xml string, marL, indent int64, listed bool) {
	const none = "<a:buNone/>"
	if in == nil {
		return none, 0, 0, false
	}
	var style markup.Node
	var st odf.Style
	var ok bool
	if t.t.master {
		st, ok = r.s.set.FindMaster(odf.ListFamily, in.list)
	} else {
		st, ok = r.s.set.Find(odf.ListFamily, in.list)
	}
	if ok {
		style = st.Node
	} else {
		for _, n := range look {
			if l := n.Child(odf.NSStyle, "graphic-properties").Child(odf.NSText, "list-style"); !l.IsZero() {
				style = l
				break
			}
		}
	}
	for lv := range style.Elements() {
		if attr(lv, odf.NSText, "level") != strconv.Itoa(level+1) {
			continue
		}
		props := lv.Child(odf.NSStyle, "list-level-properties")
		width := emu(attr(props, odf.NSText, "min-label-width"))
		marL, indent = emu(attr(props, odf.NSText, "space-before"))+width, -width
		if align := props.Child(odf.NSStyle, "list-level-label-alignment"); !align.IsZero() {
			marL, indent = emu(attr(align, odf.NSFO, "margin-left")), emu(attr(align, odf.NSFO, "text-indent"))
		}
		if in.header {
			return none, marL, indent, true
		}
		var deco strings.Builder
		mark := lv.Child(odf.NSStyle, "text-properties")
		if c, ok := rgb(attr(mark, odf.NSFO, "color")); ok {
			deco.WriteString("<a:buClr>" + colorXML(c, -1) + "</a:buClr>")
		}
		if pc, ok := percent(attr(mark, odf.NSFO, "font-size")); ok && pc != 100000 {
			deco.WriteString(`<a:buSzPct val="` + itoa(max(25000, min(pc, 400000))) + `"/>`)
		}
		font := unquote(attr(mark, odf.NSFO, "font-family"))
		if font == "" {
			font = r.s.faces[attr(mark, odf.NSStyle, "font-name")]
		}
		if font != "" {
			deco.WriteString(`<a:buFont typeface="` + escape(font) + `"/>`)
		}
		switch lv.LocalName() {
		case "list-level-style-bullet":
			c := []rune(attr(lv, odf.NSText, "bullet-char"))
			if len(c) == 0 {
				return none, marL, indent, true
			}
			return deco.String() + `<a:buChar char="` + escape(string(c[0])) + `"/>`, marL, indent, true
		case "list-level-style-image":
			r.lose("picture-bullets", "a picture used as a bullet was left out")
			return none, marL, indent, true
		default:
			kind := numberKinds[attr(lv, odf.NSStyle, "num-format")]
			if attr(lv, odf.NSStyle, "num-format") == "" {
				return none, marL, indent, true
			}
			ending, known := numberEndings[[2]string{attr(lv, odf.NSStyle, "num-prefix"), attr(lv, odf.NSStyle, "num-suffix")}]
			if kind == "" || !known {
				r.lose("numbering", "a way of numbering that PowerPoint lacks became the closest one")
				if kind == "" {
					kind = "arabic"
				}
				if !known {
					ending = "Period"
				}
			}
			start := in.start
			if start == "" {
				start = attr(lv, odf.NSText, "start-value")
			}
			at := ""
			if v, err := strconv.Atoi(start); err == nil && v > 1 && v <= 32767 {
				at = ` startAt="` + itoa(int64(v)) + `"`
			}
			return deco.String() + `<a:buAutoNum type="` + kind + ending + `"` + at + "/>", marL, indent, true
		}
	}
	return none, 0, 0, false
}

// Schemes a link may have; a file must not make a click run code or open a
// local file.
func safeScheme(url string) bool {
	scheme, _, found := strings.Cut(url, ":")
	if !found {
		return false
	}
	switch strings.ToLower(scheme) {
	case "http", "https", "mailto", "ftp", "ftps", "tel":
		return true
	}
	return false
}

// link returns the a:hlinkClick of a target, "" when it is left out. action is
// a jump of a shape's event listener.
func (t *tree) link(href, action string) (string, error) {
	r := t.r
	jump := map[string]string{"next-page": "nextslide", "previous-page": "previousslide", "first-page": "firstslide",
		"last-page": "lastslide"}[action]
	switch {
	case jump != "":
		return `<a:hlinkClick r:id="" action="ppaction://hlinkshowjump?jump=` + jump + `"/>`, nil
	case href == "" || t.part == nil:
		return "", nil
	case strings.HasPrefix(href, "#"):
		s := r.byName[href[1:]]
		if s == nil || t.master {
			r.lose("links", "a link to a place inside the file was left out")
			return "", nil
		}
		id, err := t.r.relate(t.part, "slide", s.part)
		if err != nil {
			return "", err
		}
		return `<a:hlinkClick r:id="` + id + `" action="ppaction://hlinksldjump"/>`, nil
	case !safeScheme(href):
		r.lose("links", "a link of a kind that is not kept was left out")
		return "", nil
	}
	id, ok := t.links[href]
	if !ok {
		rels, err := t.part.Relationships()
		if err != nil {
			return "", err
		}
		id = rels.AddExternal(nsR+"/hyperlink", href).ID
		if t.links == nil {
			t.links = map[string]string{}
		}
		t.links[href] = id
	}
	return `<a:hlinkClick r:id="` + id + `"/>`, nil
}
