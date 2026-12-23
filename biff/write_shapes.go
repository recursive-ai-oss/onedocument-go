package biff

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/officeart"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// outShape is a shape or a group as its records hold it.
type outShape struct {
	typ, objectType int
	props           []shapeProperty
	text            *outText
	link            []byte // the tokens of the cell a text box shows
	group           bool
	coords          [4]int // the coordinates of a group's shapes
	children        []drawn
}

// outText is what a TxO record holds ([MS-XLS] 2.4.329).
type outText struct {
	flags, turn int
	text        []uint16
	runs        []formatRun
}

const (
	maxTextChars = 32767
	maxTextRuns  = 8191
	maxObjects16 = 0xFFFE
)

// shapeReader reads the shapes of one sheet's DrawingML drawing.
type shapeReader struct {
	e    *exporter
	s    *outSheet
	d    *sheetDrawing
	rels *opc.Relationships
	// The anchor of the shape on the sheet that is read.
	cell     string
	row, col int
	colours  drawing.ColorContext
	err      error
}

func (r *shapeReader) lose(code, message string) { r.e.lose(code, r.s.name, r.cell, message) }

func (r *shapeReader) approximate(code, message string) { r.e.styles.approximate(code, message) }

// local returns the first child element of a local name, whatever its
// namespace: the transitional and strict forms of a drawing spell alike.
func local(n markup.Node, name string) markup.Node {
	if !n.IsZero() {
		for c := range n.Elements() {
			if c.LocalName() == name {
				return c
			}
		}
	}
	return markup.Node{}
}

// theme resolves the colours of the workbook's theme.
func (e *exporter) theme() drawing.ColorContext {
	var t drawing.ThemeColors
	slots := [12]drawing.ThemeSlot{drawing.Light1, drawing.Dark1, drawing.Light2, drawing.Dark2, drawing.Accent1,
		drawing.Accent2, drawing.Accent3, drawing.Accent4, drawing.Accent5, drawing.Accent6, drawing.HyperlinkColor,
		drawing.FollowedHyperlinkColor}
	for i, slot := range slots {
		if argb, ok := e.styles.styles.ResolveColor(spreadsheet.Theme(i, 0)); ok {
			t.Colors[slot] = drawing.SRGB(drawing.RGB{R: uint8(argb >> 16), G: uint8(argb >> 8), B: uint8(argb)})
		}
	}
	return drawing.ColorContext{Scheme: &t}
}

// shape reads an xdr:sp, xdr:grpSp or xdr:pic of a drawing. inherited is the
// fill of the group that holds it.
func (r *shapeReader) shape(n markup.Node, depth int, inherited markup.Node) (drawn, bool) {
	if r.d.count >= maxObjects16 {
		r.lose("xls.drawing", "objects past the 65,534th are not written")
		return drawn{}, false
	}
	var o drawn
	ok := false
	r.d.count++
	switch n.LocalName() {
	case "sp":
		o, ok = r.single(n, inherited)
	case "grpSp":
		o, ok = r.grouped(n, depth, inherited)
	case "cxnSp":
		r.lose("xls.shape", "lines and connectors are not written")
	case "graphicFrame":
		r.lose("xls.chart", "charts are not written")
	default:
		r.lose("xls.drawing", "a drawn object of an unknown kind is not written")
	}
	if !ok {
		r.d.count--
	}
	return o, ok
}

// common reads xdr:cNvPr: the name, the description and the link.
func (r *shapeReader) common(props markup.Node) []shapeProperty {
	var list []shapeProperty
	text := func(id int, v string) {
		if v != "" {
			list = append(list, shapeProperty{id: id, data: wideString(v)})
		}
	}
	hidden := attrBool(props, "hidden", false)
	text(propName, attr(props, "name"))
	text(propDescription, attr(props, "descr"))
	if link := r.link(local(props, "hlinkClick")); link != nil {
		list = append(list, shapeProperty{id: propLink, data: link})
	}
	if hidden {
		list = append(list, shapeProperty{id: propGroupBools, value: 0x00020002})
	}
	return list
}

func (r *shapeReader) link(n markup.Node) []byte {
	if n.IsZero() {
		return nil
	}
	id, ok := n.Attr(nsRel, "id")
	if !ok {
		id, ok = n.Attr(nsStrictRel, "id")
	}
	var rel opc.Relationship
	if ok && r.rels != nil {
		rel, ok = r.rels.ByID(id)
	}
	if !ok || rel.Target == "" {
		if id != "" {
			r.lose("xls.hyperlink", "a link of a shape is not written")
		}
		return nil
	}
	target, location, _ := strings.Cut(rel.Target, "#")
	return hyperlinkObject("", target, location)
}

// single reads a shape that is no group.
func (r *shapeReader) single(sp markup.Node, inherited markup.Node) (drawn, bool) {
	nv := local(sp, "nvSpPr")
	spPr := local(sp, "spPr")
	txBody := local(sp, "txBody")
	style := local(sp, "style")
	s := &outShape{typ: shapeRectangle, objectType: 0x1E}
	textBox := attrBool(local(nv, "cNvSpPr"), "txBox", false)
	hasText := false
	if !txBody.IsZero() {
		for n := range txBody.Descendants() {
			if n.LocalName() == "t" && n.Text() != "" {
				hasText = true
				break
			}
		}
	}
	preset := attr(local(spPr, "prstGeom"), "prst")
	switch {
	case textBox:
		s.typ, s.objectType = shapeTextBox, objectText
	case preset == "line" || strings.Contains(preset, "Connector"):
		r.lose("xls.shape", "lines and connectors are not written")
		return drawn{}, false
	case preset != "" && officeart.ShapeType(preset) != 0:
		s.typ = officeart.ShapeType(preset)
	case preset != "" || !local(spPr, "custGeom").IsZero():
		if !hasText {
			r.lose("xls.shape", "shapes with outlines of their own and no text are not written")
			return drawn{}, false
		}
		r.approximate("xls.shape-outline", "a shape the format has no outline for is written as a rectangle")
	}
	if attr(sp, "macro") != "" {
		r.lose("xls.shape-macro", "the macro assigned to a shape is not written")
	}
	warp := attr(local(local(txBody, "bodyPr"), "prstTxWarp"), "prst")
	if warp != "" && warp != "textNoShape" {
		r.approximate("xls.wordart", "the warp of WordArt text is not written")
	}
	s.props = r.common(local(nv, "cNvPr"))
	r.look(s, spPr, style, inherited)
	if link := strings.TrimPrefix(attr(sp, "textlink"), "="); link != "" {
		rgce, _, err := r.e.tokens(link, tokens.CellUse, r.row, r.col)
		if err != nil || len(rgce) == 0 || len(rgce) > 2000 {
			r.lose("xls.shape-link", "a text box's link to a cell is not written; its text is")
		} else {
			// A record of an object names a cell by reference ([MS-XLS]
			// 2.5.198.17): the class of a single operand is bits 5 and 6.
			if len(rgce) <= 9 {
				rgce[0] = rgce[0]&0x1F | 0x20
			}
			s.link = rgce
		}
	}
	if !txBody.IsZero() || s.link != nil {
		s.text = r.text(s, txBody, style)
	}
	return drawn{shape: s}, true
}

// look reads the fill and the outline of a shape, from its own properties or
// else from the style it refers to.
func (r *shapeReader) look(s *outShape, spPr, style, inherited markup.Node) {
	colour := func(c drawing.Color) (value, opacity int, ok bool) {
		v, ok := c.Resolve(r.colours)
		if !ok {
			return 0, 0, false
		}
		return int(v.R) | int(v.G)<<8 | int(v.B)<<16, int(v.A) * 65536 / 255, true
	}
	referred := func(name string) (drawing.Color, int) {
		ref := local(style, name)
		index := attrInt(ref, "idx", 0)
		if !ref.IsZero() {
			for c := range ref.Elements() {
				return drawing.ParseColor(c), index
			}
		}
		return drawing.Color{}, index
	}
	add := func(id, value int) { s.props = append(s.props, shapeProperty{id: id, value: value}) }
	paint := func(id, opacityID int, c drawing.Color) bool {
		v, a, ok := colour(c)
		if ok {
			add(id, v)
			if a < 65536 {
				add(opacityID, a)
			}
		}
		return ok
	}

	var fill drawing.Fill
	if !spPr.IsZero() {
		for c := range spPr.Elements() {
			if f := drawing.ParseFill(c); f.Kind != drawing.FillUnset {
				if f.Kind == drawing.GroupFill && !inherited.IsZero() {
					f = drawing.ParseFill(inherited)
				}
				fill = f
				break
			}
		}
	}
	filled := false
	switch fill.Kind {
	case drawing.SolidFill:
		filled = paint(propFillColor, propFillOpacity, fill.Color)
	case drawing.GradientFill:
		if g := fill.Gradient; g != nil && len(g.Stops) > 0 {
			r.approximate("xls.shape-fill", "a gradient takes its two end colours and its direction")
			add(propFillType, 7)
			filled = paint(propFillColor, propFillOpacity, g.Stops[0].Color)
			paint(propFillBack, propBackOpacity, g.Stops[len(g.Stops)-1].Color)
			if g.Linear {
				add(propFillAngle, int(int64(90*60000-int64(g.Angle))*65536/60000))
			}
		}
	case drawing.PatternFill:
		r.approximate("xls.shape-fill", "a pattern or picture fill is made solid")
		if fill.Pattern != nil {
			filled = paint(propFillColor, propFillOpacity, fill.Pattern.Foreground)
		}
	case drawing.PictureFill:
		r.approximate("xls.shape-fill", "a pattern or picture fill is made solid")
		filled = true
	case drawing.FillUnset:
		if c, index := referred("fillRef"); index > 0 {
			filled = paint(propFillColor, propFillOpacity, c)
		}
	}
	if filled {
		add(propFillBools, 0x00100010)
	} else {
		add(propFillBools, 0x00100000)
	}

	ln := local(spPr, "ln")
	line := drawing.ParseLine(ln)
	width := int(line.Width.Or(drawing.DefaultLineWidth))
	lined := false
	switch line.Fill.Kind {
	case drawing.SolidFill:
		lined = paint(propLineColor, propLineOpacity, line.Fill.Color)
	case drawing.GradientFill:
		if g := line.Fill.Gradient; g != nil && len(g.Stops) > 0 {
			r.approximate("xls.shape-fill", "a gradient outline takes its first colour")
			lined = paint(propLineColor, propLineOpacity, g.Stops[0].Color)
		}
	case drawing.FillUnset:
		if c, index := referred("lnRef"); index > 0 {
			lined = paint(propLineColor, propLineOpacity, c)
			if !line.Width.Set {
				width = 6350 * min(index, 3) // the widths of the Office theme's lines
			}
		}
	}
	if lined {
		add(propLineWidth, min(max(width, 0), 20116800))
		if d := slices.Index(lineDashes, line.Dash.Or("solid")); d > 0 {
			add(propLineDash, d)
		}
		add(propLineBools, 0x00080008)
	} else {
		add(propLineBools, 0x00080000)
	}
	if effects := local(spPr, "effectLst"); !effects.IsZero() {
		for range effects.Elements() {
			r.approximate("xls.shape-shadow", "the effects of shapes are not written")
			break
		}
	}
}

var (
	outAligns  = map[string]int{"l": 1, "ctr": 2, "r": 3, "just": 4, "dist": 7}
	outAnchors = map[string]int{"t": 1, "ctr": 2, "b": 3, "just": 4, "dist": 7}
	outFlows   = map[string]int{"wordArtVert": 1, "wordArtVertRtl": 1, "vert270": 2, "vert": 3, "eaVert": 3}
)

// text reads the body of a shape's text and gathers its properties.
func (r *shapeReader) text(s *outShape, txBody, style markup.Node) *outText {
	bodyPr := local(txBody, "bodyPr")
	body := drawing.ParseBodyProperties(bodyPr)
	add := func(id, value int) { s.props = append(s.props, shapeProperty{id: id, value: value}) }
	for i, inset := range []drawing.Opt[drawing.EMU]{body.InsetLeft, body.InsetTop, body.InsetRight, body.InsetBottom} {
		if inset.Set {
			add(propTextLeft+i, int(max(0, min(inset.Value, 51206400))))
		}
	}
	if body.Wrap.Value == "none" {
		add(propWrapText, 2)
	}
	if !local(bodyPr, "spAutoFit").IsZero() {
		add(propTextBools, 0x00020002)
	}
	t := &outText{turn: outFlows[body.Vertical.Value]}

	// The colour the shape's style gives its text.
	var styled drawing.Color
	if ref := local(style, "fontRef"); !ref.IsZero() {
		for c := range ref.Elements() {
			styled = drawing.ParseColor(c)
			break
		}
	}
	align, paragraphs, font := "", 0, -1
	full := false
	put := func(text string, props drawing.RunProperties) {
		u := units(text, maxTextChars+1)
		if len(t.text)+len(u) > maxTextChars {
			full = true
			u = u[:maxTextChars-len(t.text)]
		}
		if len(u) == 0 {
			return
		}
		if f := r.font(props, styled); f != font && len(t.runs) < maxTextRuns {
			t.runs = append(t.runs, formatRun{len(t.text), f})
			font = f
		}
		t.text = append(t.text, u...)
	}
	var last drawing.RunProperties
	if !txBody.IsZero() {
		for p := range txBody.Elements() {
			if p.LocalName() != "p" {
				continue
			}
			if paragraphs > 0 {
				put("\n", last)
			}
			pPr := local(p, "pPr")
			a := attr(pPr, "algn")
			if a == "" {
				a = "l"
			}
			if paragraphs == 0 {
				align = a
			} else if a != align {
				r.approximate("xls.shape-align", "the paragraphs of a shape take the alignment of the first")
			}
			paragraphs++
			base := local(pPr, "defRPr")
			for c := range p.Elements() {
				switch c.LocalName() {
				case "r", "fld", "br":
					pr := local(c, "rPr")
					if pr.IsZero() {
						pr = base
					}
					last = drawing.ParseRunProperties(pr)
					if !local(pr, "hlinkClick").IsZero() {
						r.lose("xls.hyperlink", "links within the text of a shape are not written")
					}
					if c.LocalName() == "br" {
						put("\n", last)
					} else {
						put(local(c, "t").Text(), last)
					}
				}
				if full {
					break
				}
			}
		}
	}
	if full {
		r.lose("xls.shape-text", "the text of a shape past 32,767 characters is not written")
	}
	h, v := outAligns[align], outAnchors[body.Anchor.Value]
	t.flags = 0x0200 | max(h, 1)<<1 | max(v, 1)<<4
	return t
}

// font returns the number of the font of a run.
func (r *shapeReader) font(p drawing.RunProperties, styled drawing.Color) int {
	f := spreadsheet.Font{Bold: p.Bold.Value, Italic: p.Italic.Value, SizePoints: 11,
		Strike: p.Strike.Value != "" && p.Strike.Value != "noStrike"}
	if p.Size.Set {
		f.SizePoints = float64(p.Size.Value) / 100
	}
	switch p.Underline.Value {
	case "", "none":
	case "dbl", "wavyDbl":
		f.Underline = "double"
	default:
		f.Underline = "single"
	}
	switch {
	case p.Baseline.Value > 0:
		f.VertAlign = "superscript"
	case p.Baseline.Value < 0:
		f.VertAlign = "subscript"
	}
	// A name that starts with a plus stands for a font of the theme.
	if face := p.Latin.Value.Typeface; !strings.HasPrefix(face, "+") {
		f.Name = face
	}
	c := styled
	if p.Fill.Kind == drawing.SolidFill {
		c = p.Fill.Color
	}
	if v, ok := c.Resolve(r.colours); ok {
		f.Color = spreadsheet.RGB(uint32(v.R)<<16 | uint32(v.G)<<8 | uint32(v.B))
	}
	return r.e.styles.font(f)
}

// place is where a shape of a group stands, from its a:xfrm: the box as it is
// seen, turned on its side where the shape is.
type place struct {
	at       rect
	rotation int64
	flip     uint32
}

func placeOf(xfrm markup.Node) (place, bool) {
	number := func(n markup.Node, name string) int64 {
		v, _ := strconv.ParseInt(attr(n, name), 10, 64)
		return max(-1<<50, min(v, 1<<50))
	}
	off, ext := local(xfrm, "off"), local(xfrm, "ext")
	const turn = 360 * 60000
	p := place{at: rect{number(off, "x"), number(off, "y"), max(number(ext, "cx"), 0), max(number(ext, "cy"), 0)},
		rotation: (number(xfrm, "rot")%turn + turn) % turn}
	if attrBool(xfrm, "flipH", false) {
		p.flip |= officeart.FlagFlipH
	}
	if attrBool(xfrm, "flipV", false) {
		p.flip |= officeart.FlagFlipV
	}
	if turned(p.rotation) {
		a := p.at
		p.at = rect{a.x + (a.cx-a.cy)/2, a.y + (a.cy-a.cx)/2, a.cy, a.cx}
	}
	return p, !off.IsZero() && !ext.IsZero()
}

// properties of the object's own transform: its rotation, and the flips that
// go with its FSP record.
func (o *drawn) turn(p place) {
	o.flip = p.flip
	if p.rotation != 0 {
		o.rotation = int(p.rotation * 65536 / 60000)
	}
}

// grouped reads a group and what it holds.
func (r *shapeReader) grouped(g markup.Node, depth int, inherited markup.Node) (drawn, bool) {
	if depth >= maxShapeDepth {
		r.lose("xls.shape", "groups nested too deeply are not written")
		return drawn{}, false
	}
	nv, pr := local(g, "nvGrpSpPr"), local(g, "grpSpPr")
	xfrm := local(pr, "xfrm")
	off, ext := local(xfrm, "chOff"), local(xfrm, "chExt")
	number := func(n markup.Node, name string) int64 {
		v, _ := strconv.ParseInt(attr(n, name), 10, 64)
		return max(-1<<50, min(v, 1<<50))
	}
	coords := rect{number(off, "x"), number(off, "y"), max(number(ext, "cx"), 0), max(number(ext, "cy"), 0)}
	if off.IsZero() || ext.IsZero() {
		r.lose("xls.shape", "a group without coordinates is not written")
		return drawn{}, false
	}
	if !pr.IsZero() {
		for c := range pr.Elements() {
			if f := drawing.ParseFill(c); f.Kind != drawing.FillUnset && f.Kind != drawing.GroupFill {
				inherited = c
			}
		}
	}
	s := &outShape{group: true, props: r.common(local(nv, "cNvPr"))}
	var places []rect
	for c := range g.Elements() {
		var own markup.Node
		switch c.LocalName() {
		case "sp":
			own = local(local(c, "spPr"), "xfrm")
		case "grpSp":
			own = local(local(c, "grpSpPr"), "xfrm")
		case "pic":
			own = local(local(c, "spPr"), "xfrm")
		case "cxnSp", "graphicFrame", "contentPart", "AlternateContent":
		default:
			continue
		}
		p, placed := placeOf(own)
		if !placed && (c.LocalName() == "sp" || c.LocalName() == "grpSp" || c.LocalName() == "pic") {
			r.lose("xls.shape", "a shape without a place in its group is not written")
			continue
		}
		var o drawn
		var ok bool
		if c.LocalName() == "pic" {
			if o, ok = r.picture(c); ok {
				r.d.count++
			}
		} else {
			o, ok = r.shape(c, depth+1, inherited)
		}
		if ok {
			o.turn(p)
			s.children = append(s.children, o)
			places = append(places, p.at)
		}
	}
	if len(s.children) == 0 {
		return drawn{}, false
	}
	// The coordinates are 32 bits wide: larger ones are all made smaller by
	// the same whole number.
	largest := int64(1)
	for _, p := range append(places, coords) {
		largest = max(largest, abs(p.x)+p.cx, abs(p.y)+p.cy)
	}
	scale := largest/(1<<30) + 1
	box := func(p rect) [4]int {
		return [4]int{int(p.x / scale), int(p.y / scale), int((p.x + p.cx) / scale), int((p.y + p.cy) / scale)}
	}
	s.coords = box(coords)
	for i := range s.children {
		s.children[i].rect = box(places[i])
	}
	return drawn{shape: s}, true
}

func abs(v int64) int64 { return max(v, -v) }

// picture reads an xdr:pic that stands in a group.
func (r *shapeReader) picture(pic markup.Node) (drawn, bool) {
	if r.d.count >= maxObjects16 {
		r.lose("xls.drawing", "objects past the 65,534th are not written")
		return drawn{}, false
	}
	index, err := r.e.image(r, pic)
	if err != nil {
		r.err = err
	}
	if index == 0 {
		return drawn{}, false
	}
	props := local(local(pic, "nvPicPr"), "cNvPr")
	return drawn{picture: index, name: attr(props, "name"), descr: attr(props, "descr")}, true
}
