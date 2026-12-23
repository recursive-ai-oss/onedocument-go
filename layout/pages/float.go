package pages

import (
	"recursiveai.org/go/onedocument/layout"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/markup"
)

// Floating objects (ECMA-376 Part 1, 20.4) and the VML shapes of older files
// (Part 4).

const (
	nsWPS  = "http://schemas.microsoft.com/office/word/2010/wordprocessingShape"
	nsVML  = "urn:schemas-microsoft-com:vml"
	nsWord = "urn:schemas-microsoft-com:office:word"
)

type axis struct {
	rel, align string
	off        layout.Length
}

type point struct{ x, y layout.Length }

// anchor is a floating object as its paragraph holds it.
type anchor struct {
	// pos is its position in the paragraph.
	pos  int
	node markup.Node

	w, h     layout.Length
	hor, ver axis
	// relW and relH, where set, size the object from its page.
	relW, relH document.RelativeSize
	// box is the text of a text box, kept to be set again in a box of another
	// size.
	box *textBox

	// simple places the object at sx, sy on the page.
	simple bool
	sx, sy layout.Length

	wrap                     document.WrapKind
	side                     string
	distT, distB, distL, atR layout.Length
	// polygon is the outline text wraps at, in 21600ths of the box.
	polygon []point
	behind  bool
	inCell  bool
	z       uint32
	// apart keeps the object from lying over another (allowOverlap="0").
	apart bool

	// The text of a text box, laid out, and where it starts in the box.
	frags        []frag
	textX, textY layout.Length
	// turn takes the text of a box that runs down or up it to its place, both
	// from the corner of the object.
	turn layout.Turn

	watermark string
}

// maxExtent bounds the sides of an object and its offsets.
const maxExtent = maxPage * twip

func clamp(l layout.Length) layout.Length { return max(-maxExtent, min(l, maxExtent)) }

func fromEMU(v document.EMU) layout.Length {
	return clamp(layout.Length(max(-1<<40, min(int64(v), 1<<40))) * emu)
}

func emuAttr(n markup.Node, name string, def layout.Length) layout.Length {
	s, ok := n.Attr("", name)
	if !ok {
		return def
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return def
	}
	return fromEMU(document.EMU(v))
}

// maxBoxDepth bounds text boxes inside text boxes, and maxPolygon the points of
// an outline.
const (
	maxBoxDepth = 2
	maxPolygon  = 1000
	// maxExclusions bounds the objects of one page that text goes around, as
	// every line is held against each.
	maxExclusions = 100
)

// drawingAnchor reads a wp:anchor.
func (b *builder) drawingAnchor(g document.Drawing, pos int) (*anchor, error) {
	node := g.Node()
	a := &anchor{
		pos: pos, node: node, w: max(0, fromEMU(g.Width)), h: max(0, fromEMU(g.Height)),
		hor:  axis{g.Horizontal.RelativeFrom, g.Horizontal.Align, fromEMU(g.Horizontal.Offset)},
		ver:  axis{g.Vertical.RelativeFrom, g.Vertical.Align, fromEMU(g.Vertical.Offset)},
		wrap: g.Wrap, side: g.WrapText,
		distT: max(0, fromEMU(g.DistanceTop)), distB: max(0, fromEMU(g.DistanceBottom)),
		distL: max(0, fromEMU(g.DistanceLeft)), atR: max(0, fromEMU(g.DistanceRight)),
		behind: g.BehindText, inCell: g.LayoutInCell, z: g.ZOrder,
		relW: g.RelativeWidth, relH: g.RelativeHeight,
	}
	if v, ok := node.Attr("", "allowOverlap"); ok {
		a.apart = v == "0" || v == "false"
	}
	space := node.NamespaceURI()
	if v, _ := node.Attr("", "simplePos"); v == "1" || v == "true" {
		sp := node.Child(space, "simplePos")
		a.simple, a.sx, a.sy = true, emuAttr(sp, "x", 0), emuAttr(sp, "y", 0)
	}
	for c := range node.Elements() {
		if !strings.HasPrefix(c.LocalName(), "wrap") {
			continue
		}
		for n := range c.Child(space, "wrapPolygon").Elements() {
			if len(a.polygon) >= maxPolygon {
				break
			}
			x, _ := n.Attr("", "x")
			y, _ := n.Attr("", "y")
			vx, _ := strconv.Atoi(x)
			vy, _ := strconv.Atoi(y)
			a.polygon = append(a.polygon, point{layout.Length(max(-216000, min(vx, 216000))), layout.Length(max(-216000, min(vy, 216000)))})
		}
	}
	for n := range node.Descendants() {
		if n.Is(nsWPS, "wsp") {
			body := n.Child(nsWPS, "bodyPr")
			inset := [4]layout.Length{
				emuAttr(body, "lIns", 91440*emu), emuAttr(body, "tIns", 45720*emu),
				emuAttr(body, "rIns", 91440*emu), emuAttr(body, "bIns", 45720*emu),
			}
			valign, _ := body.Attr("", "anchor")
			vert, _ := body.Attr("", "vert")
			var angle int32
			switch vert {
			case "vert":
				angle = layout.FullTurn / 4
			case "eaVert", "mongolianVert":
				angle = layout.FullTurn / 4
				b.note("layout.vertical-text")
			case "vert270":
				angle = layout.FullTurn / 4 * 3
			}
			// A box that grows with its text shows all of it.
			clips := (valign == "" || valign == "t") && !grows(body)
			for story := range g.TextBoxes() {
				return a, b.textBox(a, story, textBox{inset: inset, valign: valign, clips: clips, angle: angle})
			}
		}
	}
	return a, nil
}

// grows reports a wps:bodyPr of a box that takes the height of its text.
func grows(body markup.Node) bool {
	for c := range body.Elements() {
		if c.LocalName() == "spAutoFit" {
			return true
		}
	}
	return false
}

// inlineBox keeps the text of a text box that is set in the line.
func (b *builder) inlineBox(g document.Drawing, at int) {
	if a, err := b.drawingAnchor(g, at); err == nil {
		b.keepInline(a)
	}
}

// keepInline keeps the text of an object set in the line, from its corner.
func (b *builder) keepInline(a *anchor) {
	if len(a.frags) == 0 {
		return
	}
	out := &Float{Rect: layout.Rect{Width: a.w, Height: a.h}, Turn: a.turn, Node: a.node}
	var fills [layers][]layout.Fill
	emit(a.frags, a.textX, a.textY, sink{lines: &out.Lines, tables: &out.Tables, fills: &fills})
	for _, l := range fills {
		out.Fills = append(out.Fills, l...)
	}
	if b.inlineText == nil {
		b.inlineText = map[markup.Node]*Float{}
	}
	b.inlineText[a.node] = out
}

// textBox lays out the text of a box inside its insets.
func (b *builder) textBox(a *anchor, s *document.Story, box textBox) error {
	if b.boxDepth >= maxBoxDepth {
		b.note("layout.drawing-skipped")
		return nil
	}
	var content []document.Block
	for bl := range s.Blocks() {
		content = append(content, bl)
	}
	b.boxDepth++
	fields := b.fields
	b.fields = nil
	blocks, err := b.blocks(content, 0, 0)
	b.fields = fields
	b.boxDepth--
	if err != nil {
		return err
	}
	box.blocks = blocks
	a.box = &box
	a.setBox()
	return nil
}

// textBox is the text of a box before it is set in it.
type textBox struct {
	blocks []block
	inset  [4]layout.Length
	valign string
	// clips leaves out the lines that do not fit.
	clips bool
	// angle turns text that runs down or up the box, clockwise.
	angle int32
}

// setBox sets the text of a box in the size the object has.
func (a *anchor) setBox() {
	inset := a.box.inset
	// The text is set level in a room that the turn brings onto the box
	// inside its insets.
	x, y := inset[0], inset[1]
	width, depth := a.w-inset[0]-inset[2], a.h-inset[1]-inset[3]
	a.turn = layout.Turn{}
	if a.box.angle != 0 {
		a.turn = layout.Turn{Angle: a.box.angle, X: x + width/2, Y: y + depth/2}
		width, depth = depth, width
		x, y = a.turn.X-width/2, a.turn.Y-depth/2
	}
	frags, height := stack(a.box.blocks, max(layout.Point, width))
	free := depth - height
	// Word shows nothing of a line that starts its letters below the box. A
	// line that only reaches past it stays, as fonts that stand in for the
	// document's may be a little taller.
	if a.box.clips && a.h > 0 && free < 0 {
		frags = slices.DeleteFunc(slices.Clone(frags), func(f frag) bool {
			return f.line != nil && f.y+f.line.Baseline > depth
		})
	}
	a.frags, a.textX, a.textY = frags, x, y
	switch a.box.valign {
	case "ctr":
		a.textY += free / 2
	case "b":
		a.textY += free
	}
}

// resize gives an object that is sized from its page the size it has on the
// page of r ([MS-DOCX], wp14:sizeRelH and sizeRelV).
func (a *anchor) resize(r region) {
	if a.relW.Percent <= 0 && a.relH.Percent <= 0 {
		return
	}
	p := r.page
	odd := p.printed%2 == 1
	share := func(rel document.RelativeSize, size, page, start, end, inside, outside layout.Length) layout.Length {
		if rel.Percent <= 0 {
			return size
		}
		var base layout.Length
		switch rel.RelativeFrom {
		case "page":
			base = page
		case "margin":
			base = page - start - end
		case "leftMargin", "topMargin":
			base = start
		case "rightMargin", "bottomMargin":
			base = end
		case "insideMargin":
			base = inside
		case "outsideMargin":
			base = outside
		default:
			return size
		}
		return clamp(min(max(0, base), maxExtent) * layout.Length(min(rel.Percent, 10_000_000)) / 100000)
	}
	left, right := r.left, p.Width-r.right
	inside, outside := left, right
	if !odd {
		inside, outside = right, left
	}
	w := share(a.relW, a.w, p.Width, left, right, inside, outside)
	// Inside is the top margin and outside the bottom one.
	h := share(a.relH, a.h, p.Height, r.top, p.Height-r.bottom, r.top, p.Height-r.bottom)
	if w == a.w && h == a.h {
		return
	}
	a.w, a.h = w, h
	if a.box != nil {
		a.setBox()
	}
}

// cssLength reads a length of a VML style, such as "12pt" or "1.5in"; def where
// there is none. A number without a unit is in units of unit.
func cssLength(s string, unit, def layout.Length) layout.Length {
	s = strings.TrimSpace(s)
	i, neg := 0, false
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		neg = s[i] == '-'
		i++
	}
	var v, scale int64 = 0, 1
	digits, fraction := 0, false
	for ; i < len(s); i++ {
		c := s[i]
		if c == '.' && !fraction {
			fraction = true
			continue
		}
		if c < '0' || c > '9' {
			break
		}
		if v >= 1e9 || scale >= 1000 {
			continue
		}
		v = v*10 + int64(c-'0')
		digits++
		if fraction {
			scale *= 10
		}
	}
	if digits == 0 {
		return def
	}
	switch strings.TrimSpace(s[i:]) {
	case "pt":
		unit = layout.Point
	case "in":
		unit = 72 * layout.Point
	case "pc":
		unit = 12 * layout.Point
	case "cm":
		unit = 3600000 // 1 cm is 360,000 EMUs
	case "mm":
		unit = 360000
	case "px":
		unit = layout.Point * 3 / 4
	case "emu":
		unit = emu
	}
	out := int64(unit) * v / scale
	if neg {
		out = -out
	}
	return clamp(layout.Length(out))
}

func cssStyle(n markup.Node) map[string]string {
	v, _ := n.Attr("", "style")
	out := map[string]string{}
	for _, part := range strings.Split(v[:min(len(v), 4096)], ";") {
		if k, v, ok := strings.Cut(part, ":"); ok {
			out[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	return out
}

// vml reads the shapes of a w:pict: floating ones become anchors, one set in
// the line is returned with its size.
func (b *builder) vml(n markup.Node, pos int) (anchors []*anchor, inline point, err error) {
	for shape := range n.Elements() {
		if shape.NamespaceURI() != nsVML {
			continue
		}
		switch shape.LocalName() {
		case "rect", "shape", "oval", "roundrect", "image":
		case "shapetype":
			continue
		default:
			b.note("layout.drawing-skipped")
			continue
		}
		css := cssStyle(shape)
		w, h := max(0, cssLength(css["width"], emu, 0)), max(0, cssLength(css["height"], emu, 0))
		if css["position"] != "absolute" {
			inline = point{inline.x + w, max(inline.y, h)}
			a := &anchor{pos: pos, node: shape, w: w, h: h}
			if err := b.vmlText(a, shape); err != nil {
				return nil, inline, err
			}
			b.keepInline(a)
			continue
		}
		base := func(rel string, horizontal bool) string {
			switch rel {
			case "margin", "page", "line":
				return rel
			case "char":
				return "character"
			case "left-margin-area":
				return "leftMargin"
			case "right-margin-area":
				return "rightMargin"
			case "top-margin-area":
				return "topMargin"
			case "bottom-margin-area":
				return "bottomMargin"
			case "inner-margin-area":
				return "insideMargin"
			case "outer-margin-area":
				return "outsideMargin"
			}
			if horizontal {
				return "column"
			}
			return "paragraph"
		}
		place := func(dir, offset string, horizontal bool) axis {
			a := axis{rel: base(css["mso-position-"+dir+"-relative"], horizontal), off: cssLength(css[offset], emu, 0)}
			if v := css["mso-position-"+dir]; v != "" && v != "absolute" {
				a.align = v
			}
			return a
		}
		a := &anchor{
			pos: pos, node: shape, w: w, h: h, inCell: true,
			hor: place("horizontal", "margin-left", true), ver: place("vertical", "margin-top", false),
			wrap:  document.WrapNone,
			distL: cssLength(css["mso-wrap-distance-left"], emu, 9*layout.Point), atR: cssLength(css["mso-wrap-distance-right"], emu, 9*layout.Point),
			distT: cssLength(css["mso-wrap-distance-top"], emu, 0), distB: cssLength(css["mso-wrap-distance-bottom"], emu, 0),
			behind: strings.HasPrefix(css["z-index"], "-"),
		}
		if z := number(css["z-index"]); z > 0 {
			a.z = uint32(z)
		}
		if wrap := shape.Child(nsWord, "wrap"); !wrap.IsZero() {
			kind, _ := wrap.Attr("", "type")
			switch kind {
			case "square":
				a.wrap = document.WrapSquare
			case "tight":
				a.wrap = document.WrapTight
			case "through":
				a.wrap = document.WrapThrough
			case "topAndBottom":
				a.wrap = document.WrapTopAndBottom
			}
			a.side, _ = wrap.Attr("", "side")
			if a.side == "both" || a.side == "" {
				a.side = "bothSides"
			}
		}
		if path := shape.Child(nsVML, "textpath"); !path.IsZero() {
			a.watermark, _ = path.Attr("", "string")
		}
		if err := b.vmlText(a, shape); err != nil {
			return nil, inline, err
		}
		anchors = append(anchors, a)
	}
	return anchors, inline, nil
}

// vmlText lays out the text of a VML shape, if it has a text box.
func (b *builder) vmlText(a *anchor, shape markup.Node) error {
	box := shape.Child(nsVML, "textbox")
	if box.IsZero() {
		return nil
	}
	inset := [4]layout.Length{36 * layout.Point / 5, 18 * layout.Point / 5, 36 * layout.Point / 5, 18 * layout.Point / 5}
	if v, ok := box.Attr("", "inset"); ok {
		for i, part := range strings.SplitN(v, ",", 4) {
			inset[i] = cssLength(part, emu, inset[i])
		}
	}
	style := cssStyle(box)
	clips := style["mso-fit-shape-to-text"] != "t"
	// Text set down a box, or up it (ECMA-376 Part 4, 19.1.2.22).
	var angle int32
	if style["layout-flow"] == "vertical" || style["layout-flow"] == "vertical-ideographic" {
		angle = layout.FullTurn / 4
		if style["mso-layout-flow-alt"] == "bottom-to-top" {
			angle = layout.FullTurn / 4 * 3
		}
	}
	content := box.Child(shape.Parent().Parent().NamespaceURI(), "txbxContent")
	if content.IsZero() {
		return nil
	}
	for story := range b.para.TextBoxes() {
		if story.Node() == content {
			return b.textBox(a, story, textBox{inset: inset, clips: clips, angle: angle})
		}
	}
	return nil
}

// region is what positions are measured from.
type region struct {
	page *Page
	// The page margins.
	left, top, right, bottom layout.Length
	colX, colW               layout.Length
	paraTop, lineTop, charX  layout.Length
}

// inText reports an object placed from the text around it.
func (a *anchor) inText() bool {
	return !a.simple && (a.ver.rel == "paragraph" || a.ver.rel == "line")
}

// needsLines reports a position that only the lines of the paragraph give.
func (a *anchor) needsLines() bool {
	return !a.simple && (a.ver.rel == "line" || a.hor.rel == "character")
}

func (a *anchor) place(r region) layout.Rect {
	out := layout.Rect{Width: a.w, Height: a.h}
	if a.simple {
		out.X, out.Y = a.sx, a.sy
		return out
	}
	p := r.page
	odd := p.printed%2 == 1
	// span resolves an offset or an alignment within a base.
	span := func(ax axis, from, size, of layout.Length) layout.Length {
		align := ax.align
		switch align {
		case "inside":
			align = map[bool]string{true: "left", false: "right"}[odd]
		case "outside":
			align = map[bool]string{true: "right", false: "left"}[odd]
		}
		switch align {
		case "":
			return from + ax.off
		case "center":
			return from + (size-of)/2
		case "right", "bottom":
			return from + size - of
		}
		return from
	}
	left, right := [2]layout.Length{0, r.left}, [2]layout.Length{r.right, p.Width - r.right}
	var from, size layout.Length
	switch a.hor.rel {
	case "page":
		from, size = 0, p.Width
	case "margin":
		from, size = r.left, r.right-r.left
	case "character":
		from, size = r.charX, 0
	case "leftMargin":
		from, size = left[0], left[1]
	case "rightMargin":
		from, size = right[0], right[1]
	case "insideMargin":
		from, size = left[0], left[1]
		if !odd {
			from, size = right[0], right[1]
		}
	case "outsideMargin":
		from, size = right[0], right[1]
		if !odd {
			from, size = left[0], left[1]
		}
	default:
		from, size = r.colX, r.colW
	}
	out.X = span(a.hor, from, size, a.w)
	switch a.ver.rel {
	case "margin":
		from, size = r.top, r.bottom-r.top
	case "topMargin", "insideMargin":
		from, size = 0, r.top
	case "bottomMargin", "outsideMargin":
		from, size = r.bottom, p.Height-r.bottom
	case "paragraph":
		from, size = r.paraTop, 0
	case "line":
		from, size = r.lineTop, 0
	default:
		from, size = 0, p.Height
	}
	out.Y = span(a.ver, from, size, a.h)
	return out
}

// exclusion is room on a page that text keeps out of.
type exclusion struct {
	top, bottom, left, right layout.Length
	// polygon, in page coordinates, narrows left and right line by line.
	polygon      []point
	distL, distR layout.Length
	side         string
	topAndBottom bool
}

// exclusionOf is what an object at r keeps text out of.
func (a *anchor) exclusionOf(r layout.Rect) (exclusion, bool) {
	if a.wrap == document.WrapNone || a.wrap == document.WrapInline || a.watermark != "" {
		return exclusion{}, false
	}
	e := exclusion{top: r.Y - a.distT, bottom: r.Y + r.Height + a.distB, left: r.X - a.distL, right: r.X + r.Width + a.atR,
		distL: a.distL, distR: a.atR, side: a.side, topAndBottom: a.wrap == document.WrapTopAndBottom}
	if (a.wrap == document.WrapTight || a.wrap == document.WrapThrough) && len(a.polygon) > 2 {
		e.polygon = make([]point, len(a.polygon))
		top, bottom := everything, -everything
		for i, p := range a.polygon {
			q := point{r.X + scale(r.Width/100, int(p.x), 216), r.Y + scale(r.Height/100, int(p.y), 216)}
			e.polygon[i] = q
			top, bottom = min(top, q.y), max(bottom, q.y)
		}
		e.top, e.bottom = top-a.distT, bottom+a.distB
	}
	return e, true
}

// extent is how far the exclusion reaches sideways between y0 and y1.
func (e *exclusion) extent(y0, y1 layout.Length) (left, right layout.Length, ok bool) {
	if e.top >= y1 || e.bottom <= y0 {
		return 0, 0, false
	}
	if e.polygon == nil {
		return e.left, e.right, true
	}
	left, right = everything, -everything
	add := func(x layout.Length) { left, right = min(left, x), max(right, x) }
	for i, p := range e.polygon {
		q := e.polygon[(i+1)%len(e.polygon)]
		if p.y > q.y {
			p, q = q, p
		}
		// The part of the edge inside the band.
		lo, hi := max(p.y, y0), min(q.y, y1)
		if lo > hi || p.y >= y1 || q.y <= y0 {
			continue
		}
		if p.y == q.y {
			add(p.x)
			add(q.x)
			continue
		}
		at := func(y layout.Length) layout.Length {
			return p.x + layout.Length(mulDiv(int64((q.x-p.x)/100), int64((y-p.y)/100), int64(max(1, (q.y-p.y)/100))))*100
		}
		add(at(lo))
		add(at(hi))
	}
	if left > right {
		return 0, 0, false
	}
	return left - e.distL, right + e.distR, true
}

type stretch struct{ from, to layout.Length }

// free returns what exclusions leave of a column between y0 and y1, and whether
// they take any of it.
func free(list []exclusion, colX, width, y0, y1 layout.Length) (out []stretch, taken bool) {
	out = []stretch{{colX, colX + width}}
	for i := range list {
		e := &list[i]
		l, r, ok := e.extent(y0, y1)
		if !ok || r <= colX || l >= colX+width {
			continue
		}
		taken = true
		switch {
		case e.topAndBottom:
			l, r = colX, colX+width
		case e.side == "left":
			r = colX + width
		case e.side == "right":
			l = colX
		case e.side == "largest":
			if l-colX >= colX+width-r {
				r = colX + width
			} else {
				l = colX
			}
		}
		next := out[:0:0]
		for _, s := range out {
			if l > s.from {
				next = append(next, stretch{s.from, min(s.to, l)})
			}
			if r < s.to {
				next = append(next, stretch{max(s.from, r), s.to})
			}
		}
		out = next
	}
	return slices.DeleteFunc(out, func(s stretch) bool { return s.to-s.from < minStretch }), taken
}

// minStretch is the narrowest room beside an object that takes text.
const minStretch = 18 * layout.Point

// nextEdge is the first bottom of an exclusion below y.
func nextEdge(list []exclusion, y layout.Length) layout.Length {
	out := everything
	for _, e := range list {
		if e.bottom > y {
			out = min(out, e.bottom)
		}
	}
	return out
}

// region is what objects anchored in the current column are placed from.
func (f *flow) region() region {
	return region{page: f.page, left: f.left, right: f.left + f.sec.textW, top: f.marginTop, bottom: f.marginBottom,
		colX: f.left + f.sec.cols[f.col].X, colW: f.width()}
}

// float puts an object on the page. wraps says whether text keeps out of it.
func (f *flow) float(a *anchor, r region, wraps bool) {
	a.resize(r)
	box := a.place(r)
	// An object placed from the text stays on its page.
	if a.inText() && box.Y+box.Height > f.page.Height {
		box.Y = max(0, f.page.Height-box.Height)
	}
	if a.watermark != "" {
		line := &layout.Line{Text: a.watermark, Baseline: box.Y + box.Height}
		f.page.Decorations = append(f.page.Decorations, Decoration{Kind: Watermark, Rect: box, Line: line})
		return
	}
	box = f.clearOfFloats(a, box)
	out := &Float{Rect: box, Behind: a.behind, ZOrder: a.z, Node: a.node, inText: a.inText(), apart: a.apart}
	if len(a.frags) > 0 {
		var fills [layers][]layout.Fill
		emit(a.frags, box.X+a.textX, box.Y+a.textY, sink{lines: &out.Lines, tables: &out.Tables, fills: &fills})
		if a.turn.Angle != 0 {
			out.Turn = layout.Turn{Angle: a.turn.Angle, X: box.X + a.turn.X, Y: box.Y + a.turn.Y}
		}
		for _, l := range fills {
			out.Fills = append(out.Fills, l...)
		}
	}
	f.page.Floats = append(f.page.Floats, out)
	if e, ok := a.exclusionOf(box); ok {
		if !wraps || len(f.excl) >= maxExclusions {
			f.b.note("layout.float-wrap-skipped")
			return
		}
		f.excl = append(f.excl, e)
	}
}

// maxOverlapChecks bounds the earlier objects one is held clear of.
const maxOverlapChecks = 100

// clearOfFloats moves an object off the earlier ones of the page where it or
// they may not overlap (ECMA-376 Part 1, 20.4.2.3). As Word does, it goes to
// the right of what is in its way while the page has room there, and below it
// otherwise.
func (f *flow) clearOfFloats(a *anchor, box layout.Rect) layout.Rect {
	placed := f.page.Floats[min(f.bodyFloats, len(f.page.Floats)):]
	placed = placed[:min(len(placed), maxOverlapChecks)]
	x := box.X
	// Every move passes one object's right edge or foot.
	for moves, moved := 0, true; moved && moves < 2*maxOverlapChecks; moves++ {
		moved = false
		for _, o := range placed {
			r := o.Rect
			if !a.apart && !o.apart || box.X >= r.X+r.Width || r.X >= box.X+box.Width ||
				box.Y >= r.Y+r.Height || r.Y >= box.Y+box.Height {
				continue
			}
			if right := r.X + r.Width; right+box.Width <= f.page.Width {
				box.X = right
			} else {
				box.X, box.Y = x, r.Y+r.Height
			}
			moved = true
			break
		}
	}
	return box
}

// floatMark is what has been placed so far, to take objects back.
type floatMark struct{ floats, excl, decorations int }

func (f *flow) floatMark() floatMark {
	return floatMark{len(f.page.Floats), len(f.excl), len(f.page.Decorations)}
}

func (f *flow) takeBack(m floatMark) {
	f.page.Floats = f.page.Floats[:m.floats]
	f.excl = f.excl[:m.excl]
	f.page.Decorations = f.page.Decorations[:m.decorations]
}

// floatAll places the objects of a paragraph whose first line starts at top.
// frags are its lines once they are known.
func (f *flow) floatAll(anchors []*anchor, top layout.Length, frags []frag) {
	for _, a := range anchors {
		r := f.region()
		r.paraTop, r.lineTop, r.charX = top, top, r.colX
		if a.needsLines() {
			if frags == nil {
				continue
			}
			i := lineOf(frags, a.pos)
			r.lineTop = top + frags[i].y
			r.charX = r.colX + charX(frags[i], a.pos)
		}
		f.float(a, r, true)
	}
}

// lineEnd is the position in the paragraph that the line of a fragment reaches.
func lineEnd(f frag) int {
	end := 0
	for _, r := range f.line.Runs {
		if r.Kind != layout.LabelRun {
			end = max(end, r.End)
		}
	}
	return end
}

// lineOf is the fragment that holds a position, the last where it is at the
// end.
func lineOf(frags []frag, pos int) int {
	for i := range frags {
		if lineEnd(frags[i]) > pos {
			return i
		}
	}
	return len(frags) - 1
}

// charX is where the character at a position stands.
func charX(f frag, pos int) layout.Length {
	var end layout.Length = f.line.Left
	for _, part := range append(slices.Clip(f.extra), f.line) {
		for _, r := range part.Runs {
			if r.Kind == layout.LabelRun {
				continue
			}
			if pos >= r.Start && pos < r.End {
				x := r.X
				for _, g := range r.Glyphs[:min(len(r.Glyphs), pos-r.Start)] {
					x += g.Advance
				}
				return x
			}
			if r.End <= pos {
				end = r.X + r.Width
			}
		}
	}
	return end
}
