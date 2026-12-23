package biff

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/internal/officeart"
	"recursiveai.org/go/onedocument/markup"
)

// The properties of a shape that are converted ([MS-ODRAW] 2.3).
const (
	propRotation    = 0x0004
	propTextLeft    = 0x0081
	propTextTop     = 0x0082
	propTextRight   = 0x0083
	propTextBottom  = 0x0084
	propWrapText    = 0x0085
	propTextBools   = 0x00BF
	propGeoText     = 0x00C0
	propVertices    = 0x0145
	propAdjust      = 0x0147
	propFillType    = 0x0180
	propFillColor   = 0x0181
	propFillOpacity = 0x0182
	propFillBack    = 0x0183
	propBackOpacity = 0x0184
	propFillAngle   = 0x018B
	propFillBools   = 0x01BF
	propLineColor   = 0x01C0
	propLineOpacity = 0x01C1
	propLineWidth   = 0x01CB
	propLineDash    = 0x01CE
	propLineBools   = 0x01FF
	propShadowBools = 0x023F
	propLink        = 0x0382
	propGroupBools  = 0x03BF
)

// Shape types (2.4.24) that need a word of their own.
const (
	shapeRectangle = 1
	shapeRound     = 2
	shapeTriangle  = 5
	shapeLine      = 20
)

// maxShapeDepth bounds the groups within groups that are converted.
const maxShapeDepth = 32

var lineDashes = []string{"solid", "sysDash", "sysDot", "sysDashDot", "sysDashDotDot", "dot", "dash", "lgDash", "dashDot",
	"lgDashDot", "lgDashDotDot"}

// artNode is a shape of the drawing of a sheet.
type artNode struct {
	shape officeart.Shape
	// The records of the host format: the anchor to cells, the rectangle
	// within a group, and the coordinates a group gives its shapes.
	anchor, childAnchor, coordinates []byte
	client                           bool // has client data, and so an Obj record
	object                           int  // the number of its Obj record, -1 without
	children                         []*artNode
}

// drawingShapes reads the shapes of a sheet's drawing. It returns those
// directly on the sheet, and all of them in the order they stand, which is the
// order of their Obj records.
func drawingShapes(data []byte) (top, all []*artNode) {
	type level struct {
		rest  []byte
		group bool
		self  *artNode // the shape of the group, once read
		into  *artNode // the group that holds it, nil for the sheet
		whole bool     // the group of the whole drawing
	}
	stack := []*level{{rest: data}}
	objects := 0
	for len(stack) > 0 && len(all) < maxItems {
		l := stack[len(stack)-1]
		if len(l.rest) < 8 {
			stack = stack[:len(stack)-1]
			continue
		}
		r, n, _ := officeart.Next(l.rest)
		l.rest = l.rest[n:]
		// The group that holds what follows: the one being read, unless it is
		// that of the whole drawing.
		holder := l.into
		if l.self != nil && !l.whole {
			holder = l.self
		}
		add := func(node, into *artNode) {
			if into == nil {
				top = append(top, node)
			} else {
				into.children = append(into.children, node)
			}
		}
		switch r.Type {
		case officeart.DgContainer:
			stack = append(stack, &level{rest: r.Data})
		case officeart.SpgrContainer:
			stack = append(stack, &level{rest: r.Data, group: true, into: holder})
		case officeart.SpContainer:
			node := &artNode{shape: officeart.ReadShape(r.Data), object: -1}
			for part := range officeart.Records(r.Data) {
				switch part.Type {
				case officeart.ClientAnchor:
					node.anchor = part.Data
				case officeart.ChildAnchor:
					node.childAnchor = part.Data
				case officeart.FSPGR:
					node.coordinates = part.Data
				case officeart.ClientData:
					node.client = true
				}
			}
			if node.client {
				node.object = objects
				objects++
			}
			all = append(all, node)
			switch {
			case !l.group: // the background stands beside the groups
			case l.self == nil: // the shape of the group itself
				l.self = node
				if l.whole = node.shape.Flags&officeart.FlagPatriarch != 0; !l.whole {
					add(node, l.into)
				}
			default:
				add(node, holder)
			}
		}
	}
	return top, all
}

// shape is what a shape container of a sheet's drawing says about the object
// it goes with.
type shape struct {
	shape  officeart.Shape
	anchor []byte
}

// clientShapes returns the shapes that have client data, in order: the nth of
// them belongs to the nth Obj record.
func clientShapes(data []byte) []shape {
	var out []shape
	_, all := drawingShapes(data)
	for _, n := range all {
		if n.client {
			out = append(out, shape{shape: n.shape, anchor: n.anchor})
		}
	}
	return out
}

// shapeWriter writes the shapes of one sheet as a DrawingML drawing.
type shapeWriter struct {
	b        *book
	s        *sheet
	sizes    *sizes
	w        xmlWriter
	pictures []int
	relation map[int]int
	links    []link
	id       int
	cell     string // where the shape on the sheet that is written is anchored
}

// rect is a place in the units of its holder: EMUs on the sheet, a group's own
// units within it.
type rect struct{ x, y, cx, cy int64 }

func (c *shapeWriter) lose(code, message string) {
	c.b.loss.Add(code, diag.Omitted, diag.Location{Sheet: c.s.name, Cell: c.cell}, message)
}

func (c *shapeWriter) approximate(code, message string) {
	c.b.loss.Add(code, diag.Approximated, diag.Location{Sheet: c.s.name, Cell: c.cell}, message)
}

// drawingPart writes the shapes and pictures of a sheet as a DrawingML drawing
// and returns the pictures it shows and the links of its shapes, each in the
// order of their relationships.
func (b *book) drawingPart(s *sheet) ([]byte, []int, []link, error) {
	top, all := drawingShapes(s.drawing)
	c := &shapeWriter{b: b, s: s, sizes: s.sizes(), relation: map[int]int{}, id: 1}
	objects := 0
	for _, n := range all {
		if n.client {
			objects++
		}
	}
	for _, o := range s.shapes[min(objects, len(s.shapes)):] {
		if o.kind != objectNote && o.kind != objectList && o.kind != objectChart {
			b.lose("xls.shape", "shapes whose drawing cannot be read are left out")
		}
	}
	for _, n := range top {
		if len(n.anchor) < 18 {
			if o := c.object(n); o != nil && o.kind == objectPicture {
				b.lose("xls.picture", "a picture that cannot be read is left out")
			}
			continue
		}
		var a [9]int // flags, then column, offset, row, offset of two corners
		for j := range a {
			a[j] = int(le.Uint16(n.anchor[2*j:]))
		}
		c.cell = cellName(a[3], min(a[1], maxCol))
		editAs := ""
		switch a[0] & 3 {
		case 2:
			editAs = "oneCell"
		case 3:
			editAs = "absolute"
		}
		start := len(c.w.b)
		c.w.open("xdr:twoCellAnchor", "editAs", editAs)
		x1, y1 := c.marker("from", a[1], a[2], a[3], a[4])
		x2, y2 := c.marker("to", a[5], a[6], a[7], a[8])
		if !c.node(n, rect{x1, y1, max(x2-x1, 0), max(y2-y1, 0)}, 0) {
			c.w.b = c.w.b[:start]
			continue
		}
		var locks, prints string
		if o := c.object(n); o != nil {
			if o.cmo&0x0001 == 0 {
				locks = "0"
			}
			if o.cmo&0x0010 == 0 {
				prints = "0"
			}
		}
		c.w.empty("xdr:clientData", "fLocksWithSheet", locks, "fPrintsWithSheet", prints)
		c.w.close("xdr:twoCellAnchor")
		if int64(len(c.w.b)) > b.lim.MaxPartSize {
			return nil, nil, nil, limits.Exceeded("MaxPartSize", b.lim.MaxPartSize, diag.Location{})
		}
	}
	if len(c.w.b) == 0 {
		return nil, nil, nil, nil
	}
	return drawingDocument(c.w.b), c.pictures, c.links, nil
}

func (c *shapeWriter) object(n *artNode) *object {
	if n.object < 0 || n.object >= len(c.s.shapes) {
		return nil
	}
	return &c.s.shapes[n.object]
}

// marker writes a corner of an anchor and returns its place on the sheet.
func (c *shapeWriter) marker(name string, col, dx, row, dy int) (x, y int64) {
	// Offsets are in 1024ths of the column and 256ths of the row.
	col = min(col, maxCol)
	ox := c.sizes.column(col) * min(dx, 1024) / 1024
	oy := c.sizes.row(row) * min(dy, 256) / 256
	c.w.open("xdr:" + name)
	c.w.elem("xdr:col", itoa(col))
	c.w.elem("xdr:colOff", itoa(ox))
	c.w.elem("xdr:row", itoa(row))
	c.w.elem("xdr:rowOff", itoa(oy))
	c.w.close("xdr:" + name)
	left, top := c.sizes.offset(col, row)
	return left + int64(ox), top + int64(oy)
}

// node writes one shape, and reports whether there is anything to show.
func (c *shapeWriter) node(n *artNode, at rect, depth int) bool {
	o := c.object(n)
	if o == nil && n.client {
		return false // reported above
	}
	if n.shape.Flags&officeart.FlagDeleted != 0 {
		return false
	}
	kind := -1
	if o != nil {
		kind = o.kind
	}
	if n.shape.Flags&officeart.FlagGroup != 0 {
		return c.group(n, o, at, depth)
	}
	switch kind {
	case objectNote, objectChart:
		return false // carried as a note, or reported with the charts
	case objectList:
		// The arrows of filters are objects the application adds by itself.
		if o.cmo&0x0100 == 0 {
			c.lose("xls.shape", "form controls are left out")
		}
		return false
	case 0x07, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F, 0x10, 0x11, 0x12, 0x13:
		c.lose("xls.shape", "form controls are left out")
		return false
	case objectPicture:
		if o.taken {
			return false
		}
		return c.picture(n, o, at, depth)
	}
	typ := n.shape.Type
	switch {
	case typ == shapeLine || typ >= 32 && typ <= 40:
		c.lose("xls.shape", "lines and connectors are left out")
		return false
	case typ >= 136 && typ < 176 || n.shape.Value(propGeoText, 0) != 0 || len(n.shape.Properties[propGeoText].Data) > 0:
		c.lose("xls.shape", "WordArt is left out")
		return false
	case typ == shapePicture:
		return c.picture(n, o, at, depth)
	}
	text := o != nil && o.hasText && len(o.text.text) > 0
	preset := officeart.Preset(typ)
	if preset == "" || len(n.shape.Properties[propVertices].Data) > 0 {
		if !text && typ != shapeTextBox {
			c.lose("xls.shape", "shapes with outlines of their own and no text are left out")
			return false
		}
		if typ != shapeTextBox {
			c.approximate("xls.shape-outline", "a shape with an outline of its own is made a rectangle")
		}
		preset = "rect"
	}
	textBox := typ == shapeTextBox || kind == objectText

	c.w.open("xdr:sp", "textlink", c.linkedCell(o))
	c.w.open("xdr:nvSpPr")
	c.nonVisual(n, o, map[bool]string{false: "Shape", true: "TextBox"}[textBox])
	if textBox {
		c.w.empty("xdr:cNvSpPr", "txBox", "1")
	} else {
		c.w.empty("xdr:cNvSpPr")
	}
	c.w.close("xdr:nvSpPr")
	c.w.open("xdr:spPr")
	c.transform(n, at, depth)
	c.geometry(n, preset)
	c.fill(&n.shape)
	c.line(&n.shape)
	c.w.close("xdr:spPr")
	if textBox || text {
		c.textBody(n, o)
	}
	c.w.close("xdr:sp")
	if boolean(&n.shape, propShadowBools, 0x2, false) {
		c.approximate("xls.shape-shadow", "the shadows of shapes are left out")
	}
	return true
}

func (c *shapeWriter) group(n *artNode, o *object, at rect, depth int) bool {
	if depth >= c.b.lim.Recursion(maxShapeDepth) {
		c.lose("xls.shape", "groups nested too deeply are left out")
		return false
	}
	if len(n.coordinates) < 16 {
		c.lose("xls.shape", "a group without coordinates is left out")
		return false
	}
	ch := rectOf(n.coordinates)
	start, id := len(c.w.b), c.id
	c.w.open("xdr:grpSp")
	c.w.open("xdr:nvGrpSpPr")
	c.nonVisual(n, o, "Group")
	c.w.empty("xdr:cNvGrpSpPr")
	c.w.close("xdr:nvGrpSpPr")
	c.w.open("xdr:grpSpPr")
	c.openTransform(n)
	c.place(at)
	c.w.empty("a:chOff", "x", i64(ch.x), "y", i64(ch.y))
	c.w.empty("a:chExt", "cx", i64(ch.cx), "cy", i64(ch.cy))
	c.w.close("a:xfrm")
	c.w.close("xdr:grpSpPr")
	kept := false
	for _, child := range n.children {
		if len(child.childAnchor) < 16 {
			c.lose("xls.shape", "a shape without a place in its group is left out")
			continue
		}
		if c.node(child, rectOf(child.childAnchor), depth+1) {
			kept = true
		}
	}
	if !kept {
		c.w.b, c.id = c.w.b[:start], id
		return false
	}
	c.w.close("xdr:grpSp")
	return true
}

// rectOf reads a rectangle of four signed coordinates.
func rectOf(b []byte) rect {
	var v [4]int64
	for i := range v {
		v[i] = int64(int32(le.Uint32(b[4*i:])))
	}
	return rect{v[0], v[1], max(v[2]-v[0], 0), max(v[3]-v[1], 0)}
}

func (c *shapeWriter) picture(n *artNode, o *object, at rect, depth int) bool {
	index := int(n.shape.Value(propBlip, 0))
	if index < 1 || index > len(c.b.blips) || !c.b.blips[index-1].ok {
		c.lose("xls.picture", "a picture that cannot be read is left out")
		return false
	}
	rel, ok := c.relation[index]
	if !ok {
		c.pictures = append(c.pictures, index-1)
		rel = len(c.pictures)
		c.relation[index] = rel
	}
	c.w.open("xdr:pic")
	c.w.open("xdr:nvPicPr")
	c.nonVisual(n, o, "Picture")
	c.w.empty("xdr:cNvPicPr")
	c.w.close("xdr:nvPicPr")
	c.w.open("xdr:blipFill")
	c.w.empty("a:blip", "r:embed", "rId"+itoa(rel))
	c.w.b = append(c.w.b, "<a:stretch><a:fillRect/></a:stretch>"...)
	c.w.close("xdr:blipFill")
	c.w.open("xdr:spPr")
	if depth > 0 {
		c.transform(n, at, depth)
	}
	c.w.b = append(c.w.b, `<a:prstGeom prst="rect"><a:avLst/></a:prstGeom>`...)
	c.w.close("xdr:spPr")
	c.w.close("xdr:pic")
	return true
}

// attribute writes an attribute of a value from the file, without the
// characters XML cannot hold.
func (c *shapeWriter) attribute(name, value string) {
	c.w.b = append(append(append(append(c.w.b, ' '), name...), `="`...), markup.Escape(xmlText(value))...)
	c.w.b = append(c.w.b, '"')
}

func xmlText(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' || r == 0xFFFE || r == 0xFFFF {
			return -1
		}
		return r
	}, s)
}

// nonVisual writes xdr:cNvPr: the name, the description and the link.
func (c *shapeWriter) nonVisual(n *artNode, o *object, kind string) {
	c.id++
	name := xmlText(n.shape.String(propName))
	if name == "" {
		name = kind + " " + itoa(c.id-1)
	}
	c.w.b = append(append(c.w.b, `<xdr:cNvPr id="`...), itoa(c.id)...)
	c.w.b = append(c.w.b, '"')
	c.attribute("name", name)
	if d := n.shape.String(propDescription); d != "" {
		c.attribute("descr", d)
	}
	if boolean(&n.shape, propGroupBools, 0x2, false) {
		c.w.b = append(c.w.b, ` hidden="1"`...)
	}
	if o != nil && o.macro {
		c.lose("xls.shape-macro", "the macro assigned to a shape is not carried over")
	}
	rel := c.link(n)
	if rel == "" {
		c.w.b = append(c.w.b, "/>"...)
		return
	}
	c.w.b = append(c.w.b, `><a:hlinkClick r:id="`+rel+`"/></xdr:cNvPr>`...)
}

// link reads the hyperlink of a shape ([MS-ODRAW] 2.2.60: the class of a
// standard link and then a hyperlink object) and returns the relationship it
// will have, "" for none.
func (c *shapeWriter) link(n *artNode) string {
	data := n.shape.Properties[propLink].Data
	if len(data) == 0 {
		return ""
	}
	f := fields{b: data}
	f.skip(16 + 4)
	var l link
	if !c.b.hyperlinkObject(&f, &l) || f.bad || l.target == "" && l.location == "" {
		c.lose("xls.hyperlink", "a link of a shape that cannot be read is left out")
		return ""
	}
	c.links = append(c.links, l)
	return "rIdLink" + itoa(len(c.links))
}

// linkedCell spells the cell whose value a text box shows.
func (c *shapeWriter) linkedCell(o *object) string {
	if o == nil || len(o.link) == 0 {
		return ""
	}
	text, err := c.b.text(o.link, nil, calcCell, firstCell)
	if err != nil || text == "" {
		c.lose("xls.shape-link", "a text box's link to a cell cannot be read; its text is kept")
		return ""
	}
	return xmlText(text)
}

func (c *shapeWriter) openTransform(n *artNode) {
	c.w.b = append(c.w.b, "<a:xfrm"...)
	if r := rotation(&n.shape); r != 0 {
		c.w.b = append(c.w.b, ` rot="`+i64(r)+`"`...)
	}
	if n.shape.Flags&officeart.FlagFlipH != 0 {
		c.w.b = append(c.w.b, ` flipH="1"`...)
	}
	if n.shape.Flags&officeart.FlagFlipV != 0 {
		c.w.b = append(c.w.b, ` flipV="1"`...)
	}
	c.w.b = append(c.w.b, '>')
}

// rotation is the angle of a shape in 60000ths of a degree.
func rotation(s *officeart.Shape) int64 {
	const turn = 360 * 60000
	return (int64(int32(s.Value(propRotation, 0)))*60000/65536%turn + turn) % turn
}

// turned reports whether an angle is nearer to upright on its side, where the
// anchor holds the shape as it is seen: its width and height are exchanged.
func turned(r int64) bool {
	d := r / 60000
	return d >= 45 && d < 135 || d >= 225 && d < 315
}

func (c *shapeWriter) place(at rect) {
	c.w.empty("a:off", "x", i64(at.x), "y", i64(at.y))
	c.w.empty("a:ext", "cx", i64(at.cx), "cy", i64(at.cy))
}

func (c *shapeWriter) transform(n *artNode, at rect, depth int) {
	c.openTransform(n)
	if turned(rotation(&n.shape)) {
		at = rect{at.x + (at.cx-at.cy)/2, at.y + (at.cy-at.cx)/2, at.cy, at.cx}
	}
	c.place(at)
	c.w.close("a:xfrm")
}

func i64(v int64) string { return strconv.FormatInt(v, 10) }

func (c *shapeWriter) geometry(n *artNode, preset string) {
	c.w.open("a:prstGeom", "prst", preset)
	c.w.open("a:avLst")
	// The adjustments are in the 21600 units of the shape's own box.
	p, set := n.shape.Properties[propAdjust]
	v := int(int32(p.Value))
	switch {
	case set && n.shape.Type == shapeRound:
		c.w.empty("a:gd", "name", "adj", "fmla", "val "+itoa((max(min(v, 10800), 0)*100000+10800)/21600))
	case set && n.shape.Type == shapeTriangle:
		c.w.empty("a:gd", "name", "adj", "fmla", "val "+itoa((max(min(v, 21600), 0)*100000+10800)/21600))
	default:
		for i := range 10 {
			if _, ok := n.shape.Properties[uint16(propAdjust+i)]; ok {
				c.approximate("xls.shape-outline", "the adjustments of a preset shape are left at their defaults")
				break
			}
		}
	}
	c.w.close("a:avLst")
	c.w.close("a:prstGeom")
}

// boolean reads a flag of a boolean property: the low half holds the values and
// the high half says which of them are set.
func boolean(s *officeart.Shape, id uint16, bit uint32, def bool) bool {
	v := s.Value(id, 0)
	if v&(bit<<16) == 0 {
		return def
	}
	return v&bit != 0
}

// artRGB reads an OfficeArtCOLORREF ([MS-ODRAW] 2.2.2) as red, green and blue.
// In a workbook a scheme index is a colour of the palette ([MS-XLS] 2.5.161).
func (b *book) artRGB(s *officeart.Shape, v uint32, def string) string {
	index := func(i int) string {
		if rgb, ok := b.rgb(i); ok {
			return rgb[2:]
		}
		switch i {
		case 0x41: // the background of windows
			return "FFFFFF"
		case 0x50: // the background of notes
			return "FFFFE1"
		case 0x40, 0x4D, 0x51:
			return "000000"
		}
		return def
	}
	flags := v >> 24
	switch {
	case flags&0x10 != 0:
		// A system index may name another colour of the shape, darkened or
		// lightened by the parameter out of 255.
		var base string
		own := func(id uint16, def uint32, fallback string) string {
			return b.artRGB(s, s.Value(id, def)&^0x10000000, fallback)
		}
		switch v & 0xFF {
		case 0xF0:
			base = own(propFillColor, 0x00FFFFFF, "FFFFFF")
		case 0xF2:
			base = own(propLineColor, 0, "000000")
		case 0xF1, 0xF7:
			if boolean(s, propFillBools, 0x10, true) {
				base = own(propFillColor, 0x00FFFFFF, "FFFFFF")
			} else {
				base = own(propLineColor, 0, "000000")
			}
		case 0xF5:
			base = own(propFillBack, 0x00FFFFFF, "FFFFFF")
		default:
			return def
		}
		n, err := strconv.ParseUint(base, 16, 32)
		if err != nil {
			return def
		}
		amount, function := int(v>>16&0xFF), v>>8&0x0F
		var out [3]int
		for i := range out {
			x := int(n >> (16 - 8*i) & 0xFF)
			switch function {
			case 1:
				x = x * amount / 255
			case 2:
				x = 255 - (255-x)*amount/255
			}
			out[i] = x
		}
		return hex6(out[0], out[1], out[2])
	case flags&0x08 != 0 || flags&0x01 != 0:
		return index(int(v & 0xFFFF))
	}
	return hex6(int(v&0xFF), int(v>>8&0xFF), int(v>>16&0xFF))
}

func hex6(r, g, b int) string {
	const digits = "0123456789ABCDEF"
	return string([]byte{digits[r>>4&15], digits[r&15], digits[g>>4&15], digits[g&15], digits[b>>4&15], digits[b&15]})
}

func (c *shapeWriter) colour(rgb string, s *officeart.Shape, opacity uint16) {
	alpha := min(max(int(int64(int32(s.Value(opacity, 0x10000)))*100000/65536), 0), 100000)
	if alpha == 100000 {
		c.w.empty("a:srgbClr", "val", rgb)
		return
	}
	c.w.open("a:srgbClr", "val", rgb)
	c.w.empty("a:alpha", "val", itoa(alpha))
	c.w.close("a:srgbClr")
}

func (c *shapeWriter) fill(s *officeart.Shape) {
	if !boolean(s, propFillBools, 0x10, true) {
		c.w.empty("a:noFill")
		return
	}
	fore := c.b.artRGB(s, s.Value(propFillColor, 0x00FFFFFF), "FFFFFF")
	switch kind := s.Value(propFillType, 0); kind {
	case 4, 5, 6, 7: // shades
		c.approximate("xls.shape-fill", "a gradient takes its two main colours and its direction")
		c.w.open("a:gradFill", "rotWithShape", "1")
		c.w.open("a:gsLst")
		c.w.open("a:gs", "pos", "0")
		c.colour(fore, s, propFillOpacity)
		c.w.close("a:gs")
		c.w.open("a:gs", "pos", "100000")
		c.colour(c.b.artRGB(s, s.Value(propFillBack, 0x00FFFFFF), "FFFFFF"), s, propBackOpacity)
		c.w.close("a:gs")
		c.w.close("a:gsLst")
		degrees := (90 - int64(int32(s.Value(propFillAngle, 0)))/65536) % 360
		c.w.empty("a:lin", "ang", i64((degrees+360)%360*60000), "scaled", "0")
		c.w.close("a:gradFill")
	default:
		if kind != 0 {
			c.approximate("xls.shape-fill", "a pattern or picture fill is made solid")
		}
		c.w.open("a:solidFill")
		c.colour(fore, s, propFillOpacity)
		c.w.close("a:solidFill")
	}
}

func (c *shapeWriter) line(s *officeart.Shape) {
	if !boolean(s, propLineBools, 0x8, true) {
		c.w.b = append(c.w.b, "<a:ln><a:noFill/></a:ln>"...)
		return
	}
	c.w.open("a:ln", "w", itoa(int(min(s.Value(propLineWidth, 9525), 20116800))))
	c.w.open("a:solidFill")
	c.colour(c.b.artRGB(s, s.Value(propLineColor, 0), "000000"), s, propLineOpacity)
	c.w.close("a:solidFill")
	if d := s.Value(propLineDash, 0); d > 0 && d < uint32(len(lineDashes)) {
		c.w.empty("a:prstDash", "val", lineDashes[d])
	}
	c.w.close("a:ln")
}

var (
	textAligns  = map[int]string{2: "ctr", 3: "r", 4: "just", 7: "dist"}
	textAnchors = map[int]string{1: "t", 2: "ctr", 3: "b", 4: "just", 7: "dist"}
	textFlows   = map[int]string{1: "wordArtVert", 2: "vert270", 3: "vert"}
)

// textBody writes the text of a shape, a paragraph for each line.
func (c *shapeWriter) textBody(n *artNode, o *object) {
	var text richString
	align, anchor, flow := 1, 1, 0
	if o != nil && o.hasText {
		text, align, anchor, flow = o.text, o.align, o.anchor, o.turn
	}
	c.w.open("xdr:txBody")
	inset := func(id uint16) string {
		if p, ok := n.shape.Properties[id]; ok {
			return itoa(int(min(p.Value, 51206400)))
		}
		return ""
	}
	wrap := "square"
	if n.shape.Value(propWrapText, 0) == 2 {
		wrap = "none"
	}
	c.w.tag("a:bodyPr", []string{"vert", textFlows[flow], "wrap", wrap, "lIns", inset(propTextLeft), "tIns", inset(propTextTop),
		"rIns", inset(propTextRight), "bIns", inset(propTextBottom), "rtlCol", "0", "anchor", textAnchors[anchor]})
	if boolean(&n.shape, propTextBools, 0x2, false) {
		c.w.b = append(c.w.b, "><a:spAutoFit/></a:bodyPr>"...)
	} else {
		c.w.b = append(c.w.b, "/>"...)
	}
	c.w.empty("a:lstStyle")

	units := text.text
	run, font := 0, 0
	// The formatting at a position; positions only grow.
	fontAt := func(i int) {
		for run < len(text.runs) && text.runs[run].at <= i {
			font = text.runs[run].font
			run++
		}
	}
	for start := 0; ; {
		end := start
		for end < len(units) && units[end] != '\n' {
			end++
		}
		c.w.open("a:p")
		if a := textAligns[align]; a != "" {
			c.w.empty("a:pPr", "algn", a)
		}
		for i := start; i < end; {
			fontAt(i)
			next := end
			if run < len(text.runs) {
				next = max(min(text.runs[run].at, end), i+1)
			}
			// A pair of surrogates stays in one run.
			if next < end && utf16.IsSurrogate(rune(units[next])) && units[next] >= 0xDC00 {
				next++
			}
			c.w.open("a:r")
			c.runProperties("a:rPr", font)
			c.w.open("a:t")
			c.w.b = append(c.w.b, markup.Escape(xmlText(strings.ReplaceAll(string(utf16.Decode(units[i:next])), "\r", "")))...)
			c.w.close("a:t")
			c.w.close("a:r")
			i = next
		}
		if start == end {
			fontAt(start)
			c.runProperties("a:endParaRPr", font)
		}
		c.w.close("a:p")
		if end >= len(units) || int64(len(c.w.b)) > c.b.lim.MaxPartSize {
			break
		}
		start = end + 1
	}
	c.w.close("xdr:txBody")
}

// runProperties writes the formatting of a run from the font of an index.
func (c *shapeWriter) runProperties(name string, index int) {
	if len(c.b.fonts) == 0 {
		c.w.empty(name)
		return
	}
	f := c.b.fonts[c.b.fontAt(index)]
	attrs := []string{"sz", "", "b", "0", "i", "0", "u", "", "strike", "", "baseline", ""}
	if f.height > 0 {
		attrs[1] = itoa(max(min(f.height*5, 400000), 100))
	}
	if f.weight >= 600 {
		attrs[3] = "1"
	}
	if f.italic {
		attrs[5] = "1"
	}
	switch f.underline {
	case 1, 0x21:
		attrs[7] = "sng"
	case 2, 0x22:
		attrs[7] = "dbl"
	}
	if f.strike {
		attrs[9] = "sngStrike"
	}
	switch f.vertical {
	case 1:
		attrs[11] = "30000"
	case 2:
		attrs[11] = "-25000"
	}
	c.w.open(name, attrs...)
	if rgb, ok := c.b.rgb(f.color); ok {
		c.w.open("a:solidFill")
		c.w.empty("a:srgbClr", "val", rgb[2:])
		c.w.close("a:solidFill")
	}
	if face := xmlText(f.name); face != "" {
		c.w.b = append(c.w.b, `<a:latin typeface="`+markup.Escape(face)+`"/>`...)
	}
	c.w.close(name)
}

// offset gives the place of the top left corner of a cell, in EMUs.
func (z *sizes) offset(col, row int) (x, y int64) {
	if z.lefts == nil {
		z.lefts = make([]int64, maxCol+2)
		for i := range maxCol + 1 {
			z.lefts[i+1] = z.lefts[i] + int64(z.column(i))
		}
		for r := range z.heights {
			z.custom = append(z.custom, r)
		}
		slices.Sort(z.custom)
		// What the rows of their own height add to those of the common one.
		z.extra = make([]int64, len(z.custom)+1)
		for i, r := range z.custom {
			z.extra[i+1] = z.extra[i] + int64(z.row(r)-z.common()*635)
		}
	}
	col = max(min(col, maxCol), 0)
	return z.lefts[col], int64(row)*int64(z.common())*635 + z.extra[sort.SearchInts(z.custom, row)]
}
