package presentation

import (
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

const relThemeOverride = relBase + "themeOverride"

// Theme returns the theme of the master, to read or to change. It is nil when
// the master has none.
func (m *Master) Theme() (*drawing.Theme, error) { return m.p.theme(m.ThemePart()) }

// Theme returns the theme of the notes master.
func (m *NotesMaster) Theme() (*drawing.Theme, error) { return m.p.theme(m.ThemePart()) }

// Theme returns the theme of the handout master.
func (m *HandoutMaster) Theme() (*drawing.Theme, error) { return m.p.theme(m.ThemePart()) }

func (p *Presentation) theme(part *opc.Part) (*drawing.Theme, error) {
	if part == nil {
		return nil, nil
	}
	d, err := p.xml(part)
	if err != nil {
		return nil, err
	}
	return drawing.ParseTheme(d)
}

// ColorMap returns the colour mapping in effect: that of the master, replaced
// by the override nearest the surface (ECMA-376 Part 1, 19.3.1.7).
func (s *surface) ColorMap() drawing.ColorMap {
	return colorMap(s.parents())
}

func colorMap(chain []*surface) drawing.ColorMap {
	for _, c := range chain {
		if m, ok := drawing.ColorMapOverride(c.Node().Child(nsP, "clrMapOvr")); ok {
			return m
		}
		if m := c.Node().Child(nsP, "clrMap"); !m.IsZero() {
			return drawing.ParseColorMap(m)
		}
	}
	return drawing.DefaultColorMap
}

// Resolution is what a surface inherits, read once: its theme and colour map,
// the placeholders of its layout and master and the text styles. It answers
// what shapes and text look like with all of that applied, which is what a
// renderer needs.
//
// A Resolution describes the presentation as it was when [Slide.Resolve] made
// it, apart from what the shapes asked about say themselves; make a new one
// after changing a layout, master or theme. It may be used by several
// goroutines at once.
type Resolution struct {
	chain        []*surface // the surface first
	matcher      matcher
	theme        drawing.ThemeStyles
	hasTheme     bool
	colors       drawing.ColorMap
	masterStyles map[string]drawing.ListStyle
	defaults     drawing.ListStyle
	tableStyles  drawing.TableStyleList
}

// Resolve reads what the surface inherits.
func (s *surface) Resolve() *Resolution {
	r := &Resolution{chain: s.parents(), matcher: s.matcher(), masterStyles: map[string]drawing.ListStyle{}}
	r.colors = colorMap(r.chain)
	p := s.p
	root := r.chain[len(r.chain)-1]
	switch root.kind {
	case masterSurface, notesMasterSurface, handoutMasterSurface:
		if t, err := p.theme(p.related(root.part, relTheme)); err == nil && t != nil {
			r.theme, r.hasTheme = t.Styles(), true
		}
	}
	// Overrides apply from the farthest to the nearest.
	for i := len(r.chain) - 1; i >= 0; i-- {
		if t, err := p.theme(p.related(r.chain[i].part, relThemeOverride)); err == nil && t != nil {
			r.theme, r.hasTheme = t.Override(r.theme), true
		}
	}
	switch root.kind {
	case masterSurface:
		styles := root.Node().Child(nsP, "txStyles")
		for _, name := range []string{"titleStyle", "bodyStyle", "otherStyle"} {
			r.masterStyles[name] = drawing.ParseListStyle(styles.Child(nsP, name))
		}
	case notesMasterSurface:
		// The one style of the notes master serves every placeholder.
		style := drawing.ParseListStyle(root.Node().Child(nsP, "notesStyle"))
		for _, name := range []string{"titleStyle", "bodyStyle", "otherStyle"} {
			r.masterStyles[name] = style
		}
	}
	r.defaults = drawing.ParseListStyle(p.DefaultTextStyle())
	list, _ := p.root(p.related(p.main, relTableStyles), nsA, "tblStyleLst")
	r.tableStyles = drawing.TableStyleList{Node: list}
	return r
}

// Drawing returns the theme and colour map of the surface, for resolving
// colours, fills and text that the methods of the Resolution do not cover.
func (r *Resolution) Drawing() *drawing.Resolver {
	colors := r.colors
	d := &drawing.Resolver{Map: &colors}
	if r.hasTheme {
		theme := r.theme
		d.Theme = &theme
	}
	return d
}

// Shape returns the appearance of a shape of the surface: position, geometry,
// fill, line and effects, each from the shape or from the placeholder it
// inherits it from, with theme styles applied and colours absolute. A shape that
// takes the fill of its group has that fill.
func (r *Resolution) Shape(s *Shape) drawing.Shape {
	d := r.Drawing()
	var sources []drawing.ShapeSource
	chain := r.matcher.chain(s)
	for _, c := range chain {
		sources = append(sources, drawing.ShapeSource{Properties: c.properties(), Style: c.node.Child(nsP, "style")})
	}
	out := d.Shape(sources...)
	for _, c := range chain {
		if t, ok := c.ownTransform(); ok {
			out.Transform, out.HasTransform = t, true
			break
		}
	}
	if out.Fill.Kind == drawing.GroupFill {
		out.Fill = drawing.Fill{Kind: drawing.NoFill}
		for g := s.node.Parent(); !g.IsZero() && !g.Is(nsP, "spTree"); g = g.Parent() {
			if !g.Is(nsP, "grpSp") {
				continue
			}
			f := drawing.ShapeProperties{Node: g.Child(nsP, "grpSpPr")}.Fill()
			if f.Kind != drawing.GroupFill && f.Kind != drawing.FillUnset {
				out.Fill = f.Resolve(d.Colors(drawing.Color{}))
				break
			}
		}
	}
	return out
}

// TextStyles returns the list styles the text of a shape inherits from, the
// nearest first: the a:lstStyle of the shape and of each placeholder of
// [Shape.Chain]; for a placeholder the title, body or other style of the
// master; the font and colour its p:style refers to; and the default text style
// of the presentation (ECMA-376 Part 1, 19.3.1 and 21.1.2.4).
func (r *Resolution) TextStyles(s *Shape) drawing.TextStyles {
	chain := r.matcher.chain(s)
	var styles drawing.TextStyles
	for _, c := range chain {
		if body := c.TextBody(); !body.Node.IsZero() {
			styles = append(styles, body.ListStyle())
		}
	}
	if ph, ok := chain[len(chain)-1].Placeholder(); ok {
		name := "otherStyle"
		switch ph.role() {
		case PlaceholderTitle:
			name = "titleStyle"
		case PlaceholderBody:
			name = "bodyStyle"
		}
		styles = append(styles, r.masterStyles[name])
	}
	for _, c := range chain {
		if style := c.node.Child(nsP, "style"); !style.IsZero() {
			styles = append(styles, drawing.ParseShapeStyle(style).Font.TextStyle())
			break
		}
	}
	return append(styles, r.defaults)
}

// Text is a text body with inheritance applied.
type Text struct {
	Body       drawing.BodyProperties
	Paragraphs []ResolvedParagraph
}

// ResolvedParagraph is a paragraph with inheritance applied. Its colours are
// absolute and its theme fonts named.
type ResolvedParagraph struct {
	// Node is the a:p.
	Node       markup.Node
	Properties drawing.ParagraphProperties
	Runs       []ResolvedRun
	// End is that of the paragraph mark, a:endParaRPr, which gives an empty
	// paragraph its height.
	End drawing.RunProperties
}

// ResolvedRun is a run, line break or field with inheritance applied.
type ResolvedRun struct {
	Node markup.Node
	Kind drawing.RunKind
	// Text is the text of the run; a line break is a vertical tab.
	Text string
	// Field is the type of a field, such as "slidenum".
	Field      string
	Properties drawing.RunProperties
}

// Text returns the text of a shape as it is shown, and false when the shape has
// no text body.
func (r *Resolution) Text(s *Shape) (Text, bool) {
	body := s.TextBody()
	if body.Node.IsZero() {
		return Text{}, false
	}
	var props drawing.BodyProperties
	for _, c := range r.matcher.chain(s) {
		if b := c.TextBody(); !b.Node.IsZero() {
			props = props.Inherit(b.BodyProperties())
		}
	}
	return r.text(body, props, r.TextStyles(s)), true
}

// CellText returns the text of a table cell as it is shown: its own formatting
// first, then what the table style gives the cell, then the default text style
// of the presentation. The anchor, direction and insets of the body are those
// of the cell. A covered cell shows nothing of its own, but its text is
// returned all the same, formatted as the cell that covers it.
func (r *Resolution) CellText(c *Cell) Text {
	body := c.TextBody()
	styles := drawing.TextStyles{}
	if !body.Node.IsZero() {
		styles = append(styles, body.ListStyle())
	}
	// The style stands before the default text style, which would otherwise
	// take away the colour a header row has, as a font reference of a shape
	// does (ECMA-376 Part 1, 20.1.4.2.30).
	styles = append(styles, r.Cell(c).Text, r.defaults)
	return r.text(body, c.bodyProperties(), styles)
}

// Cell returns the fill, borders and text style of a table cell: what the style
// of the table gives it, with the cell's own a:tcPr applied. A merged cell has
// the right and bottom borders of the far end of the block, and a covered cell
// the appearance of the cell that covers it. A table style that is neither
// written in the table nor listed in the presentation's table style part is
// looked up among PowerPoint's built-in ones, for which the definitions of
// [drawing.BuiltinTableStyle] are used; any other adds nothing.
func (r *Resolution) Cell(c *Cell) drawing.CellStyle {
	t := c.table
	rows, columns := t.Rows(), t.Columns()
	row, column := c.row, c.column
	origin := c
	if h, w := c.Span(); h == 0 && w == 0 {
		// Left, then up, to the cell that covers this one.
		for column > 0 && origin != nil && boolAttr(origin.node, "hMerge", false) {
			column--
			origin = t.Cell(row, column)
		}
		for row > 0 && origin != nil && boolAttr(origin.node, "vMerge", false) {
			row--
			origin = t.Cell(row, column)
		}
		if origin == nil {
			origin, row, column = c, c.row, c.column
		}
	}
	d := r.Drawing()
	props := drawing.ParseTableProperties(t.node.Child(nsA, "tblPr"))
	style := props.Style
	if !style.Set && props.StyleID != "" {
		// What the file defines comes before what PowerPoint builds in.
		if s, ok := r.tableStyles.Lookup(props.StyleID); ok {
			style = drawing.Set(s)
		} else if s, ok := drawing.BuiltinTableStyle(props.StyleID); ok {
			style = drawing.Set(s)
		}
	}
	at := func(row, column int, tc markup.Node) drawing.CellStyle {
		var out drawing.CellStyle
		if style.Set {
			out = d.TableCell(style.Value, props, row, column, rows, columns)
		}
		return out.Override(tc.Child(nsA, "tcPr"), d.Colors(drawing.Color{}))
	}
	out := at(row, column, origin.node)
	h, w := origin.Span()
	if last := t.Cell(row, min(column+w, columns)-1); w > 1 && last != nil {
		out.Right = at(row, last.column, last.node).Right
	}
	if last := t.Cell(min(row+h, rows)-1, column); h > 1 && last != nil {
		out.Bottom = at(last.row, column, last.node).Bottom
	}
	return out
}

// FillPicture returns the part that holds the picture that fills a shape, when
// the fill in effect, as Shape gives it, is one: the relationship of an
// inherited fill is that of the layout, master or theme it comes from. For a
// picture shape see Shape.Picture.
func (r *Resolution) FillPicture(s *Shape) *opc.Part {
	f := r.Shape(s).Fill
	if f.Kind != drawing.PictureFill || f.Picture == nil {
		return nil
	}
	if f.Picture.FromTheme {
		return r.themeRelated(f.Picture.Embed)
	}
	p := s.surface.p
	for _, c := range r.matcher.chain(s) {
		// A fill taken from a group is that of a group on the same surface.
		if c.Properties().Fill().Kind != drawing.FillUnset {
			return p.byID(c.surface.part, f.Picture.Embed)
		}
	}
	return nil
}

func (r *Resolution) themeRelated(id string) *opc.Part {
	root := r.chain[len(r.chain)-1]
	return root.p.byID(root.p.related(root.part, relTheme), id)
}

// BackgroundPicture returns the part that holds the picture of the background,
// when it is one.
func (r *Resolution) BackgroundPicture() *opc.Part {
	f, on := r.Background()
	if f.Kind != drawing.PictureFill || f.Picture == nil {
		return nil
	}
	if f.Picture.FromTheme {
		return r.themeRelated(f.Picture.Embed)
	}
	return on.base().p.byID(on.Part(), f.Picture.Embed)
}

func (r *Resolution) text(body drawing.TextBody, props drawing.BodyProperties, styles drawing.TextStyles) Text {
	d := r.Drawing()
	t := Text{Body: props.Inherit(drawing.DefaultBodyProperties)}
	for p := range body.Paragraphs() {
		inherited := styles.Paragraph(p.Properties())
		out := ResolvedParagraph{Node: p.Node, Properties: d.Paragraph(inherited),
			End: d.Run(p.EndProperties().Inherit(inherited.DefaultRun))}
		for run := range p.Runs() {
			_, field := run.Field()
			out.Runs = append(out.Runs, ResolvedRun{
				Node: run.Node, Kind: run.Kind(), Text: run.Text(), Field: field,
				Properties: d.Run(run.Properties().Inherit(inherited.DefaultRun)),
			})
		}
		t.Paragraphs = append(t.Paragraphs, out)
	}
	return t
}

// Background returns the background fill in effect, that of the surface or the
// nearest one inherited, and the surface it comes from, whose relationships a
// picture fill refers to. The fill is unset and the surface nil when none is
// declared.
func (r *Resolution) Background() (drawing.Fill, Surface) {
	d := r.Drawing()
	for _, c := range r.chain {
		bg := c.Node().Child(nsP, "cSld").Child(nsP, "bg")
		if bg.IsZero() {
			continue
		}
		if ref := bg.Child(nsP, "bgRef"); !ref.IsZero() {
			style := drawing.StyleReference{Index: int(intAttr(ref, "idx", 0)), Color: drawing.ParseColor(ref.FirstElement())}
			return d.StyleFill(style), c.self
		}
		for e := range bg.Child(nsP, "bgPr").Elements() {
			if f := drawing.ParseFill(e); f.Kind != drawing.FillUnset {
				return f.Resolve(d.Colors(drawing.Color{})), c.self
			}
		}
		return drawing.Fill{}, c.self
	}
	return drawing.Fill{}, nil
}
