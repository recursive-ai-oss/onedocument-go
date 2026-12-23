package odp

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/odf/internal/odftext"
	"recursiveai.org/go/onedocument/presentation"

	"recursiveai.org/go/onedocument/diag"
)

// plainText writes text without formatting, white space as Part 3, 6.1.2
// keeps it.
func plainText(s string) string {
	var t odftext.Tokens
	t.Chars("", s)
	return t.Encode()
}

// entry is a paragraph that is ready to be placed in lists.
type entry struct {
	level int
	// listed says that the paragraph is written inside a list; mark is the
	// style of its level, without the level's number.
	listed     bool
	kind, mark string
	xml        string
}

// text writes the paragraphs of a text body, with their lists.
func (w *writer) text(at place, sh *presentation.Shape, t presentation.Text) (string, error) {
	ctx := at.colors()
	var entries []entry
	for _, p := range t.Paragraphs {
		level := max(0, min(p.Properties.Level.Or(0), 8))
		e := entry{level: level}
		b := p.Properties.Bullet
		bulleted := b.Set && b.Value.Kind != drawing.BulletNone
		e.listed = bulleted || level > 0
		if e.listed {
			e.kind, e.mark = w.mark(p.Properties, ctx)
		}
		var tokens odftext.Tokens
		for _, r := range p.Runs {
			span := at.pool.add("text", "", w.textProps(r.Properties, ctx))
			if w.chars += len(r.Text) + 64; w.chars > maxChars {
				return "", limits.Exceeded("MaxPartSize", maxChars, diag.Location{})
			}
			link := ""
			if h := r.Node.Child(nsA, "rPr").Child(nsA, "hlinkClick"); !h.IsZero() && sh != nil {
				l := w.p.ResolveLink(at.on, h)
				switch {
				case l.Slide != nil:
					link = "#" + w.slideNames[l.Slide]
				case l.URL != "" && safeScheme(l.URL):
					link = l.URL
				default:
					w.lose("links", "a link that does not lead to a slide or an address is left out")
				}
			}
			if link != "" {
				tokens.Markup(`<text:a xlink:type="simple" xlink:href="` + escape(link) + `">`)
			}
			switch {
			case r.Kind == drawing.BreakRun:
				tokens.Spanned(span, "<text:line-break/>")
			case r.Field == "slidenum":
				tokens.Spanned(span, "<text:page-number>"+escape(r.Text)+"</text:page-number>")
			case strings.HasPrefix(r.Field, "datetime"):
				tokens.Spanned(span, "<text:date>"+escape(r.Text)+"</text:date>")
			default:
				// A vertical tab is how some programs hold a break in a run.
				tokens.Chars(span, strings.ReplaceAll(r.Text, "\v", "\n"))
			}
			if link != "" {
				tokens.Markup("</text:a>")
			}
		}
		props := w.paragraphProps(p.Properties, true)
		if len(p.Runs) == 0 {
			// An empty paragraph keeps the size of its end.
			props += w.textProps(p.End, ctx)
		}
		e.xml = `<text:p text:style-name="` + at.pool.add("paragraph", "", props) + `">` + tokens.Encode() + "</text:p>"
		entries = append(entries, e)
	}

	var out strings.Builder
	for i := 0; i < len(entries); {
		if !entries[i].listed {
			out.WriteString(entries[i].xml)
			i++
			continue
		}
		// The paragraphs that one list style can serve.
		var marks [9]string
		var kinds [9]string
		j := i
		for ; j < len(entries) && entries[j].listed; j++ {
			e := entries[j]
			if marks[e.level] != "" && marks[e.level] != e.mark {
				break
			}
			marks[e.level], kinds[e.level] = e.mark, e.kind
		}
		var style strings.Builder
		for level, mark := range marks {
			if mark != "" {
				n := strconv.Itoa(level + 1)
				style.WriteString("<" + kinds[level] + ` text:level="` + n + `"` + mark + "</" + kinds[level] + ">")
			}
		}
		name := at.pool.add("list", "", style.String())
		depth := 0
		for ; i < j; i++ {
			e := entries[i]
			want := e.level + 1
			for depth > want {
				out.WriteString("</text:list-item></text:list>")
				depth--
			}
			if depth == want {
				out.WriteString("</text:list-item><text:list-item>")
			}
			for depth < want {
				if depth == 0 {
					out.WriteString(`<text:list text:style-name="` + name + `">`)
				} else {
					out.WriteString("<text:list>")
				}
				out.WriteString("<text:list-item>")
				depth++
			}
			out.WriteString(e.xml)
		}
		for ; depth > 0; depth-- {
			out.WriteString("</text:list-item></text:list>")
		}
	}
	return out.String(), nil
}

// mark returns the element and the rest of the list level of a paragraph.
func (w *writer) mark(p drawing.ParagraphProperties, ctx drawing.ColorContext) (string, string) {
	indent := p.Indent.Or(0)
	width := max(-indent, 0)
	before := max(p.MarginLeft.Or(0)-width, 0)
	place := `<style:list-level-properties text:space-before="` + cm(before) + `" text:min-label-width="` + cm(width) + `"/>`
	var look strings.Builder
	if c := p.BulletColor; c.Set && !c.Value.FollowText {
		if v, _, ok := hex(c.Value.Color, ctx); ok {
			look.WriteString(attribute("fo:color", v))
		}
	}
	if f := p.BulletFont; f.Set && !f.Value.FollowText && !strings.HasPrefix(f.Value.Font.Typeface, "+") {
		look.WriteString(attribute("fo:font-family", f.Value.Font.Typeface))
	}
	size := "100%"
	if s := p.BulletSize; s.Set && !s.Value.FollowText && s.Value.Percent != 0 {
		size = strconv.Itoa(int(s.Value.Percent)/1000) + "%"
	}
	rest := place + `<style:text-properties fo:font-size="` + size + `"` + look.String() + "/>"

	b := p.Bullet.Value
	if !p.Bullet.Set {
		b.Kind = drawing.BulletNone
	}
	switch b.Kind {
	case drawing.BulletCharacter:
		return "text:list-level-style-bullet", attribute("text:bullet-char", b.Char) + ">" + rest
	case drawing.BulletPicture:
		w.lose("picture-bullets", "a picture used as a bullet becomes a plain bullet")
		return "text:list-level-style-bullet", ` text:bullet-char="•">` + rest
	case drawing.BulletNumber:
		format, prefix, suffix := "", "", ""
		for number, name := range numberKinds {
			if ending, ok := strings.CutPrefix(b.Numbers, name); ok {
				for pair, e := range numberEndings {
					if e == ending {
						format, prefix, suffix = number, pair[0], pair[1]
					}
				}
			}
		}
		if format == "" {
			w.lose("numbering", "a way of numbering that OpenDocument lacks becomes the closest one")
			format, suffix = "1", "."
		}
		out := ` style:num-format="` + format + `"` + attribute("style:num-prefix", prefix) + attribute("style:num-suffix", suffix)
		if start := b.StartAt.Or(1); start != 1 {
			out += ` text:start-value="` + strconv.Itoa(max(start, 1)) + `"`
		}
		return "text:list-level-style-number", out + ">" + rest
	}
	return "text:list-level-style-number", ` style:num-format="">` + place
}

// paragraphProps returns the style:paragraph-properties of a paragraph.
func (w *writer) paragraphProps(p drawing.ParagraphProperties, margins bool) string {
	var a strings.Builder
	if p.Align.Set {
		v := map[string]string{"ctr": "center", "r": "end", "just": "justify", "justLow": "justify", "dist": "justify",
			"thaiDist": "justify"}[p.Align.Value]
		if v == "" {
			v = "start"
		}
		a.WriteString(` fo:text-align="` + v + `"`)
	}
	if margins {
		if p.MarginLeft.Set {
			a.WriteString(` fo:margin-left="` + cm(p.MarginLeft.Value) + `"`)
		}
		if p.MarginRight.Set {
			a.WriteString(` fo:margin-right="` + cm(p.MarginRight.Value) + `"`)
		}
		if p.Indent.Set {
			a.WriteString(` fo:text-indent="` + cm(p.Indent.Value) + `"`)
		}
	}
	// Spacing by percentage of a line has no counterpart before and after a
	// paragraph; it is taken of the size of the text.
	size := float64(p.DefaultRun.Size.Or(1800))
	space := func(name string, s drawing.Opt[drawing.Spacing]) {
		if !s.Set {
			return
		}
		points := float64(s.Value.Points) / 100
		if !s.Value.Exact {
			points = size / 100 * 1.2 * float64(s.Value.Percent) / 100000
		}
		a.WriteString(" " + name + `="` + cm(drawing.EMU(math.Round(points*12700))) + `"`)
	}
	space("fo:margin-top", p.SpaceBefore)
	space("fo:margin-bottom", p.SpaceAfter)
	if s := p.LineSpacing; s.Set {
		if s.Value.Exact {
			a.WriteString(` fo:line-height="` + cm(drawing.EMU(s.Value.Points)*127) + `"`)
		} else {
			a.WriteString(` fo:line-height="` + strconv.FormatFloat(float64(s.Value.Percent)/1000, 'f', -1, 64) + `%"`)
		}
	}
	if p.RightToLeft.Or(false) {
		a.WriteString(` style:writing-mode="rl-tb"`)
	}
	return "<style:paragraph-properties" + a.String() + "/>"
}

// textProps returns the style:text-properties of a run.
func (w *writer) textProps(r drawing.RunProperties, ctx drawing.ColorContext) string {
	var a strings.Builder
	add := func(name, value string) { a.WriteString(" " + name + `="` + escape(value) + `"`) }
	if r.Size.Set {
		size := strconv.FormatFloat(float64(r.Size.Value)/100, 'f', -1, 64) + "pt"
		add("fo:font-size", size)
		add("style:font-size-asian", size)
		add("style:font-size-complex", size)
	}
	choose := func(on bool, yes string) string {
		if on {
			return yes
		}
		return "normal"
	}
	if r.Bold.Set {
		for _, n := range []string{"fo:font-weight", "style:font-weight-asian", "style:font-weight-complex"} {
			add(n, choose(r.Bold.Value, "bold"))
		}
	}
	if r.Italic.Set {
		for _, n := range []string{"fo:font-style", "style:font-style-asian", "style:font-style-complex"} {
			add(n, choose(r.Italic.Value, "italic"))
		}
	}
	if u := r.Underline; u.Set {
		if u.Value == "none" {
			add("style:text-underline-style", "none")
		} else {
			style := "solid"
			switch {
			case strings.HasPrefix(u.Value, "dotted"):
				style = "dotted"
			case strings.HasPrefix(u.Value, "dash"):
				style = "dash"
			case strings.HasPrefix(u.Value, "wavy"):
				style = "wave"
			}
			add("style:text-underline-style", style)
			add("style:text-underline-width", "auto")
			add("style:text-underline-color", "font-color")
			if u.Value == "dbl" || u.Value == "wavyDbl" {
				add("style:text-underline-type", "double")
			}
		}
	}
	if s := r.Strike; s.Set {
		if s.Value == "noStrike" {
			add("style:text-line-through-style", "none")
		} else {
			add("style:text-line-through-style", "solid")
			if s.Value == "dblStrike" {
				add("style:text-line-through-type", "double")
			}
		}
	}
	switch r.Caps.Or("") {
	case "small":
		add("fo:font-variant", "small-caps")
	case "all":
		add("fo:text-transform", "uppercase")
	}
	if r.Spacing.Set && r.Spacing.Value != 0 {
		add("fo:letter-spacing", strconv.FormatFloat(float64(r.Spacing.Value)/100, 'f', -1, 64)+"pt")
	}
	if b := r.Baseline; b.Set && b.Value != 0 {
		add("style:text-position", strconv.Itoa(int(b.Value)/1000)+"% 58%")
	}
	switch r.Fill.Kind {
	case drawing.SolidFill:
		if v, _, ok := hex(r.Fill.Color, ctx); ok {
			add("fo:color", v)
		}
	case drawing.GradientFill, drawing.PatternFill, drawing.PictureFill, drawing.NoFill:
		w.lose("text-fills", "text that is not filled with one color takes the default color")
	}
	if v, _, ok := hex(r.Highlight, ctx); ok && r.Highlight.IsSet() {
		add("fo:background-color", v)
	}
	for _, f := range [...]struct {
		font drawing.Opt[drawing.TextFont]
		name string
	}{{r.Latin, "fo:font-family"}, {r.EastAsian, "style:font-family-asian"}, {r.ComplexScript, "style:font-family-complex"}} {
		face := f.font.Value.Typeface
		if strings.HasPrefix(face, "+") {
			face = ""
		}
		if f.font.Set && face != "" {
			if strings.ContainsAny(face, " ,") {
				face = "'" + strings.ReplaceAll(face, "'", "") + "'"
			}
			add(f.name, face)
		}
	}
	if lang := r.Language.Or(""); lang != "" {
		language, country, _ := strings.Cut(lang, "-")
		add("fo:language", language)
		if country != "" {
			add("fo:country", country)
		}
	}
	return "<style:text-properties" + a.String() + "/>"
}

// table writes a table in a frame (Part 3, 9).
func (w *writer) table(out *strings.Builder, at place, sh *presentation.Shape) error {
	t, ok := sh.Table()
	if !ok {
		return nil
	}
	ctx := at.colors()
	rows, columns := t.Rows(), t.Columns()
	if rows*columns > maxCells {
		return limits.Exceeded("MaxCells", maxCells, diag.Location{})
	}
	var body strings.Builder
	width := drawing.EMU(0)
	for c := range columns {
		v := t.ColumnWidth(c)
		width += v
		name := at.pool.add("table-column", "", `<style:table-column-properties style:column-width="`+cm(v)+`"/>`)
		body.WriteString(`<table:table-column table:style-name="` + name + `"/>`)
	}
	height := drawing.EMU(0)
	for r := range rows {
		v := t.RowHeight(r)
		height += v
		name := at.pool.add("table-row", "", `<style:table-row-properties style:row-height="`+cm(v)+`"/>`)
		body.WriteString(`<table:table-row table:style-name="` + name + `">`)
		for col := range columns {
			c := t.Cell(r, col)
			if c == nil {
				body.WriteString("<table:table-cell/>")
				continue
			}
			on := func(name string) bool {
				v, _ := c.Node().Attr("", name)
				return v == "1" || v == "true"
			}
			if on("hMerge") || on("vMerge") {
				body.WriteString("<table:covered-table-cell/>")
				continue
			}
			style := at.res.Cell(c)
			fill := w.fill(style.Fill, ctx, nil, true)
			cell := ""
			if v, _, ok := hex(style.Fill.Color, ctx); ok && style.Fill.Kind == drawing.SolidFill {
				cell = ` fo:background-color="` + v + `"`
			}
			pr := c.Node().Child(nsA, "tcPr")
			margin := func(name string, def drawing.EMU) string {
				if s, ok := pr.Attr("", name); ok {
					if v, err := strconv.ParseInt(s, 10, 32); err == nil {
						def = drawing.EMU(v)
					}
				}
				return cm(def)
			}
			anchor, _ := pr.Attr("", "anchor")
			vertical := map[string]string{"ctr": "middle", "b": "bottom"}[anchor]
			padding := ` fo:padding-left="` + margin("marL", 91440) + `" fo:padding-right="` + margin("marR", 91440) +
				`" fo:padding-top="` + margin("marT", 45720) + `" fo:padding-bottom="` + margin("marB", 45720) + `"`
			borders := ""
			for _, side := range [...]struct {
				name string
				line drawing.Line
			}{{"left", style.Left}, {"right", style.Right}, {"top", style.Top}, {"bottom", style.Bottom}} {
				l := side.line.Resolve(ctx)
				if l.Fill.Kind != drawing.SolidFill {
					continue
				}
				if v, _, ok := hex(l.Fill.Color, ctx); ok {
					borders += " fo:border-" + side.name + `="` + cm(l.Width.Or(12700)) + " solid " + v + `"`
				}
			}
			graphic := `<loext:graphic-properties` + fill + attribute("draw:textarea-vertical-align", vertical) + padding + "/>"
			properties := graphic + "<style:table-cell-properties" + cell + padding + borders + attribute("style:vertical-align", vertical) + "/>"
			name := at.pool.add("table-cell", "", properties)
			body.WriteString(`<table:table-cell table:style-name="` + name + `"`)
			down, across := c.Span()
			if across > 1 {
				body.WriteString(` table:number-columns-spanned="` + strconv.Itoa(across) + `"`)
			}
			if down > 1 {
				body.WriteString(` table:number-rows-spanned="` + strconv.Itoa(down) + `"`)
			}
			text, err := w.text(at, sh, at.res.CellText(c))
			if err != nil {
				return err
			}
			body.WriteString(">" + text + "</table:table-cell>")
		}
		body.WriteString("</table:table-row>")
	}
	a := at.res.Shape(sh)
	box, _, ok := transform(at, sh, a)
	if !ok {
		box = presentation.Rect{X: 914400, Y: 914400}
	}
	if box.Width <= 0 || box.Height <= 0 {
		box.Width, box.Height = width, height
	}
	props := drawing.ParseTableProperties(t.Node().Child(nsA, "tblPr"))
	flags := ""
	if props.FirstRow {
		flags += ` table:use-first-row-styles="true"`
	}
	if props.BandedRows {
		flags += ` table:use-banding-rows-styles="true"`
	}
	out.WriteString("<draw:frame" + attribute("draw:name", sh.Name()) + position(box) + "><table:table" + flags + ">" +
		body.String() + "</table:table>" + titles(sh) + "</draw:frame>")
	return nil
}
