package pages

import (
	"recursiveai.org/go/onedocument/layout"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/vmlshape"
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
	// boxes are the texts of the object: one for a text box, one for each box
	// of a group. They are kept to be set again in an object of another size.
	boxes []*textBox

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
	maxBoxDepth = 16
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
	var boxes []*textBox
	var stories []*document.Story
	for story := range g.TextBoxes() {
		// The content is in the wps:txbx of its shape.
		shape := story.Node().Parent().Parent()
		body := shape.Child(nsWPS, "bodyPr")
		box := &textBox{at: placeInGroup(shape, node, g.Width, g.Height), inset: [4]layout.Length{
			emuAttr(body, "lIns", 91440*emu), emuAttr(body, "tIns", 45720*emu),
			emuAttr(body, "rIns", 91440*emu), emuAttr(body, "bIns", 45720*emu),
		}}
		box.valign, _ = body.Attr("", "anchor")
		vert, _ := body.Attr("", "vert")
		switch vert {
		case "vert":
			box.angle = layout.FullTurn / 4
		case "eaVert", "mongolianVert":
			box.angle = layout.FullTurn / 4
			b.note("layout.vertical-text")
		case "vert270":
			box.angle = layout.FullTurn / 4 * 3
		}
		// A box that grows with its text shows all of it.
		box.clips = (box.valign == "" || box.valign == "t") && !grows(body)
		boxes, stories = append(boxes, box), append(stories, story)
	}
	return a, b.textBoxes(a, stories, boxes)
}

// placeInGroup is where a shape of a group or drawing canvas stands in the
// object, as parts of its width and height (ECMA-376 Part 1, 20.1.7.5). A
// shape on its own fills the object.
func placeInGroup(shape, object markup.Node, width, height document.EMU) [4]float64 {
	full := [4]float64{0, 0, 1, 1}
	pair := func(xfrm markup.Node, name, first, second string) (float64, float64) {
		for c := range xfrm.Elements() {
			if c.LocalName() == name {
				return float64(emuAttr(c, first, 0)), float64(emuAttr(c, second, 0))
			}
		}
		return 0, 0
	}
	transform := func(n markup.Node, properties string) markup.Node {
		for c := range n.Elements() {
			if c.LocalName() == properties {
				for x := range c.Elements() {
					if x.LocalName() == "xfrm" {
						return x
					}
				}
			}
		}
		return markup.Node{}
	}
	own := transform(shape, "spPr")
	x, y := pair(own, "off", "x", "y")
	w, h := pair(own, "ext", "cx", "cy")
	// part is a place as parts of a room that starts at ox, oy.
	part := func(ox, oy, cw, ch float64) [4]float64 {
		if cw <= 0 || ch <= 0 || w <= 0 || h <= 0 {
			return full
		}
		return inside([4]float64{(x - ox) / cw, (y - oy) / ch, w / cw, h / ch})
	}
	for p := shape.Parent(); !p.IsZero() && p != object; p = p.Parent() {
		switch p.LocalName() {
		case "grpSp":
			group := transform(p, "grpSpPr")
			gx, gy := pair(group, "off", "x", "y")
			gw, gh := pair(group, "ext", "cx", "cy")
			ox, oy := pair(group, "chOff", "x", "y")
			cw, ch := pair(group, "chExt", "cx", "cy")
			if cw > 0 && ch > 0 {
				x, y = gx+float64((x-ox)*gw)/cw, gy+float64((y-oy)*gh)/ch
				w, h = float64(w*gw)/cw, float64(h*gh)/ch
			}
		case "wgp":
			group := transform(p, "grpSpPr")
			ox, oy := pair(group, "chOff", "x", "y")
			cw, ch := pair(group, "chExt", "cx", "cy")
			return part(ox, oy, cw, ch)
		case "wpc":
			return part(0, 0, float64(fromEMU(width)), float64(fromEMU(height)))
		}
	}
	return full
}

// inside bounds a place to something near the object it is part of.
func inside(at [4]float64) [4]float64 {
	for i, v := range at {
		if !(v >= -4) {
			v = -4
		}
		at[i] = min(v, 4)
	}
	return at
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
// One without text is kept too, so that the painter knows it has its place.
func (b *builder) keepInline(a *anchor) {
	out := &Float{Rect: layout.Rect{Width: a.w, Height: a.h}, Node: a.node}
	a.emitText(out, 0, 0)
	if b.inlineText == nil {
		b.inlineText = map[markup.Node]*Float{}
	}
	b.inlineText[a.node] = out
}

// emitText puts the text of an object whose corner is at x, y into out.
func (a *anchor) emitText(out *Float, x, y layout.Length) {
	var fills [layers][]layout.Fill
	for _, t := range a.boxes {
		emit(t.frags, x+t.x, y+t.y, sink{lines: &out.Lines, tables: &out.Tables, fills: &fills})
		// Only the text of an object with one box is turned.
		if t.turn.Angle != 0 {
			out.Turn = layout.Turn{Angle: t.turn.Angle, X: x + t.turn.X, Y: y + t.turn.Y}
		}
	}
	for _, l := range fills {
		out.Fills = append(out.Fills, l...)
	}
}

// textBoxes lays out the texts of the boxes of an object inside their insets.
func (b *builder) textBoxes(a *anchor, stories []*document.Story, boxes []*textBox) error {
	if len(boxes) > 0 && b.boxDepth >= maxBoxDepth {
		b.note("layout.text-box-depth")
		return nil
	}
	for i, box := range boxes {
		var content []document.Block
		for bl := range stories[i].Blocks() {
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
		if len(boxes) > 1 && box.angle != 0 {
			box.angle = 0
			b.note("layout.vertical-text")
		}
		box.blocks, box.holds = blocks, b.holds
		a.boxes = append(a.boxes, box)
	}
	if a.setBoxes() {
		b.note("layout.text-box-overflow")
	}
	return nil
}

// textBox is the text of a box, and after setBoxes where it stands.
type textBox struct {
	blocks []block
	// at is the box as parts of its object: left, top, width and height.
	at     [4]float64
	inset  [4]layout.Length
	valign string
	// clips leaves out the lines that do not fit, except those of the runs in
	// holds: they hold a box of their own, which would be lost with them.
	clips bool
	holds map[markup.Node]bool
	// angle turns text that runs down or up the box, clockwise.
	angle int32

	// The text laid out, where it starts from the corner of the object, and
	// the turn that takes it to its place.
	frags []frag
	x, y  layout.Length
	turn  layout.Turn
}

// setBoxes sets the texts in the size the object has, and reports whether some
// of it does not fit and is left out.
func (a *anchor) setBoxes() (cut bool) {
	for _, t := range a.boxes {
		share := func(of layout.Length, part float64) layout.Length {
			return clamp(layout.Length(float64(float64(of) * part)))
		}
		cut = t.set(share(a.w, t.at[0]), share(a.h, t.at[1]), share(a.w, t.at[2]), share(a.h, t.at[3])) || cut
	}
	return cut
}

func (t *textBox) set(left, top, w, h layout.Length) (cut bool) {
	// The text is set level in a room that the turn brings onto the box
	// inside its insets.
	x, y := left+t.inset[0], top+t.inset[1]
	width, depth := w-t.inset[0]-t.inset[2], h-t.inset[1]-t.inset[3]
	t.turn = layout.Turn{}
	if t.angle != 0 {
		t.turn = layout.Turn{Angle: t.angle, X: x + width/2, Y: y + depth/2}
		width, depth = depth, width
		x, y = t.turn.X-width/2, t.turn.Y-depth/2
	}
	frags, height := stack(t.blocks, max(layout.Point, width))
	free := depth - height
	// Word shows nothing of a line that starts its letters below the box. A
	// line that only reaches past it stays, as fonts that stand in for the
	// document's may be a little taller.
	if t.clips && h > 0 && free < 0 {
		frags = slices.DeleteFunc(slices.Clone(frags), func(f frag) bool {
			if f.line == nil || f.y+f.line.Baseline <= depth || t.held(f.line) {
				return false
			}
			cut = cut || strings.TrimSpace(f.line.Text) != ""
			return true
		})
	}
	t.frags, t.x, t.y = frags, x, y
	switch t.valign {
	case "ctr":
		t.y += free / 2
	case "b":
		t.y += free
	}
	return cut
}

// held reports a line with a text box of its own.
func (t *textBox) held(l *layout.Line) bool {
	for i := range l.Runs {
		if run, ok := l.Runs[i].Source.(document.Run); ok && l.Runs[i].Kind == layout.ObjectRun && t.holds[run.Node()] {
			return true
		}
	}
	return false
}

// resize gives an object that is sized from its page the size it has on the
// page of r ([MS-DOCX], wp14:sizeRelH and sizeRelV).
func (a *anchor) resize(r region) (cut bool) {
	if a.relW.Percent <= 0 && a.relH.Percent <= 0 {
		return false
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
		return false
	}
	a.w, a.h = w, h
	return a.setBoxes()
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
// the line is returned with its size. Where nothing can float, inLine sets the
// floating text boxes in the line too.
func (b *builder) vml(n markup.Node, pos int, inLine bool) (anchors []*anchor, inline point, err error) {
	for shape := range n.Elements() {
		if shape.NamespaceURI() != nsVML {
			continue
		}
		switch shape.LocalName() {
		case "rect", "shape", "oval", "roundrect", "image":
		case "shapetype":
			continue
		case "group":
			// Its pictures are drawn and its texts set, its other shapes not.
			if len(vmlshape.Read(shape).Pictures) == 0 {
				b.note("layout.drawing-skipped")
				if !b.holdsText(shape) {
					continue
				}
			}
		default:
			b.note("layout.drawing-skipped")
			continue
		}
		css := cssStyle(shape)
		w, h := max(0, cssLength(css["width"], emu, 0)), max(0, cssLength(css["height"], emu, 0))
		floating := css["position"] == "absolute"
		if floating && inLine {
			if !b.holdsText(shape) {
				b.note("layout.drawing-skipped")
				continue
			}
			b.note("layout.nested-box-in-line")
		}
		if !floating || inLine {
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

// holdsText reports a VML shape or group with a text box.
func (b *builder) holdsText(shape markup.Node) bool {
	for story := range b.para.TextBoxes() {
		if within(story.Node(), shape) {
			return true
		}
	}
	return false
}

// within reports content that stands in a VML shape or group.
func within(content, shape markup.Node) bool {
	for n := content.Parent(); !n.IsZero(); n = n.Parent() {
		switch n.LocalName() {
		case "pict", "object", "r":
			return false
		}
		if n == shape {
			return true
		}
	}
	return false
}

// vmlText lays out the texts of a VML shape or group, if it has text boxes.
func (b *builder) vmlText(a *anchor, shape markup.Node) error {
	var boxes []*textBox
	var stories []*document.Story
	for story := range b.para.TextBoxes() {
		if !within(story.Node(), shape) {
			continue
		}
		// The content is in the v:textbox of its shape.
		box := story.Node().Parent()
		if !box.Is(nsVML, "textbox") {
			continue
		}
		inset := [4]layout.Length{36 * layout.Point / 5, 18 * layout.Point / 5, 36 * layout.Point / 5, 18 * layout.Point / 5}
		if v, ok := box.Attr("", "inset"); ok {
			for i, part := range strings.SplitN(v, ",", 4) {
				inset[i] = cssLength(part, emu, inset[i])
			}
		}
		style := cssStyle(box)
		// Text set down a box, or up it (ECMA-376 Part 4, 19.1.2.22).
		var angle int32
		if style["layout-flow"] == "vertical" || style["layout-flow"] == "vertical-ideographic" {
			angle = layout.FullTurn / 4
			if style["mso-layout-flow-alt"] == "bottom-to-top" {
				angle = layout.FullTurn / 4 * 3
			}
		}
		boxes = append(boxes, &textBox{at: placeInVML(box.Parent(), shape), inset: inset,
			clips: style["mso-fit-shape-to-text"] != "t", angle: angle})
		stories = append(stories, story)
	}
	return b.textBoxes(a, stories, boxes)
}

// placeInVML is where a shape of a group stands in the outermost group, as
// parts of its width and height. The shapes of a group are placed in its
// coordinates (ECMA-376 Part 4, 19.1.2.7).
func placeInVML(shape, group markup.Node) [4]float64 {
	at := [4]float64{0, 0, 1, 1}
	number := func(s string) float64 { return float64(cssLength(s, 1, 0)) }
	pair := func(n markup.Node, name string, x, y float64) (float64, float64) {
		if v, ok := n.Attr("", name); ok {
			first, second, _ := strings.Cut(v, ",")
			if first != "" {
				x = number(first)
			}
			if second != "" {
				y = number(second)
			}
		}
		return x, y
	}
	for n := shape; n != group && !n.IsZero(); n = n.Parent() {
		parent := n.Parent()
		css := cssStyle(n)
		x, y := number(css["left"])+number(css["margin-left"]), number(css["top"])+number(css["margin-top"])
		w, h := number(css["width"]), number(css["height"])
		ox, oy := pair(parent, "coordorigin", 0, 0)
		cw, ch := pair(parent, "coordsize", 1000, 1000)
		if cw <= 0 || ch <= 0 || w <= 0 || h <= 0 {
			continue
		}
		// at is a place in n; it becomes one in the parent.
		at = inside([4]float64{(x - ox + float64(at[0]*w)) / cw, (y - oy + float64(at[1]*h)) / ch,
			float64(at[2]*w) / cw, float64(at[3]*h) / ch})
	}
	return at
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
	if a.resize(r) {
		f.b.note("layout.text-box-overflow")
	}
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
	a.emitText(out, box.X, box.Y)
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
