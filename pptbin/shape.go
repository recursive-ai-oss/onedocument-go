package pptbin

import (
	"math"
	"slices"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/internal/officeart"
)

// The kinds of pages that hold a drawing.
type pageKind int

const (
	pageMaster pageKind = iota
	pageTitleLayout
	pageSlide
	pageNotes
	pageNotesMaster
	pageHandout
)

// The placeholder types of PlaceholderEnum (2.13.21).
const (
	ptMasterTitle = iota + 1
	ptMasterBody
	ptMasterCenterTitle
	ptMasterSubTitle
	ptMasterNotesImage
	ptMasterNotesBody
	ptMasterDate
	ptMasterNumber
	ptMasterFooter
	ptMasterHeader
	ptNotesImage
	ptNotesBody
	ptTitle
	ptBody
	ptCenterTitle
	ptSubTitle
	ptVerticalTitle
	ptVerticalBody
	ptObject
	ptGraph
	ptTable
	ptClipArt
	ptOrgChart
	ptMedia
	ptVerticalObject
	ptPicture
)

type placeholder struct {
	kind   string // ST_PlaceholderType
	idx    int    // zero for none
	orient bool   // vertical
	size   int    // 1 half, 2 quarter
}

func (ph placeholder) xml() string {
	x := "<p:ph"
	if ph.kind != "obj" {
		x += ` type="` + ph.kind + `"`
	}
	if ph.orient {
		x += ` orient="vert"`
	}
	if ph.size == 1 {
		x += ` sz="half"`
	} else if ph.size == 2 {
		x += ` sz="quarter"`
	}
	if ph.idx != 0 {
		x += ` idx="` + itoa(ph.idx) + `"`
	}
	return x + "/>"
}

// placeholderOf maps a PlaceholderAtom (2.7.8) to the placeholder a page of the
// kind may have.
func placeholderOf(kind pageKind, id, size int) (placeholder, bool) {
	ph := placeholder{size: size}
	master := kind == pageMaster || kind == pageTitleLayout || kind == pageNotesMaster || kind == pageHandout
	switch {
	case master && id == ptMasterDate:
		ph.kind, ph.idx = "dt", 10
	case master && id == ptMasterFooter:
		ph.kind, ph.idx = "ftr", 11
	case master && id == ptMasterNumber:
		ph.kind, ph.idx = "sldNum", 12
	case (kind == pageNotesMaster || kind == pageHandout) && id == ptMasterHeader:
		ph.kind = "hdr"
	case kind == pageNotesMaster && id == ptMasterNotesImage || kind == pageNotes && id == ptNotesImage:
		ph.kind = "sldImg"
	case kind == pageNotesMaster && id == ptMasterNotesBody || kind == pageNotes && id == ptNotesBody:
		ph.kind, ph.idx = "body", 1
	case (kind == pageMaster || kind == pageTitleLayout) && id == ptMasterTitle:
		ph.kind = "title"
	case kind == pageMaster && id == ptMasterBody:
		ph.kind, ph.idx = "body", 1
	case kind == pageTitleLayout && id == ptMasterCenterTitle:
		ph.kind = "ctrTitle"
	case kind == pageTitleLayout && id == ptMasterSubTitle:
		ph.kind, ph.idx = "subTitle", 1
	case kind != pageSlide:
		return ph, false
	default:
		switch id {
		case ptTitle:
			ph.kind = "title"
		case ptCenterTitle:
			ph.kind = "ctrTitle"
		case ptVerticalTitle:
			ph.kind, ph.orient = "title", true
		case ptSubTitle:
			ph.kind = "subTitle"
		case ptBody:
			ph.kind = "body"
		case ptVerticalBody:
			ph.kind, ph.orient = "body", true
		case ptObject:
			ph.kind = "obj"
		case ptVerticalObject:
			ph.kind, ph.orient = "obj", true
		case ptGraph:
			ph.kind = "chart"
		case ptTable:
			ph.kind = "tbl"
		case ptClipArt:
			ph.kind = "clipArt"
		case ptOrgChart:
			ph.kind = "dgm"
		case ptMedia:
			ph.kind = "media"
		case ptPicture:
			ph.kind = "pic"
		default:
			return ph, false
		}
	}
	return ph, true
}

// box is a rectangle in the units of the space it is in.
type box struct{ left, top, right, bottom int }

func anchorOf(s *officeart.Shape) (box, bool) {
	if d := child(s.Data, officeart.ChildAnchor); len(d) >= 16 {
		i := func(at int) int { return int(int32(le.Uint32(d[at:]))) }
		return box{i(0), i(4), i(8), i(12)}, true
	}
	// OfficeArtClientAnchor (2.7.1): top, left, right, bottom.
	switch d := child(s.Data, officeart.ClientAnchor); {
	case len(d) >= 16:
		i := func(at int) int { return int(int32(le.Uint32(d[at:]))) }
		return box{i(4), i(0), i(8), i(12)}, true
	case len(d) >= 8:
		i := func(at int) int { return int(int16(le.Uint16(d[at:]))) }
		return box{i(2), i(0), i(4), i(6)}, true
	}
	return box{}, false
}

// bounds keeps a coordinate within what a slide of any size can use.
func bounds(v int) int { return max(min(v, 1<<24), -(1 << 24)) }

func (b box) normal() box {
	return box{bounds(min(b.left, b.right)), bounds(min(b.top, b.bottom)), bounds(max(b.left, b.right)), bounds(max(b.top, b.bottom))}
}

func offExt(b box) string {
	return `<a:off x="` + itoa(emu(b.left)) + `" y="` + itoa(emu(b.top)) + `"/><a:ext cx="` + itoa(emu(b.right-b.left)) +
		`" cy="` + itoa(emu(b.bottom-b.top)) + `"/>`
}

// transform returns the box of a shape and the attributes of its transform.
func transform(s *officeart.Shape) (box, string, bool) {
	b, ok := anchorOf(s)
	if !ok {
		return b, "", false
	}
	b = b.normal()
	attrs := ""
	degrees := math.Mod(float64(int32(s.Value(opRotation, 0)))/65536, 360)
	if degrees < 0 {
		degrees += 360
	}
	if degrees != 0 {
		attrs = ` rot="` + itoa(int(math.Round(degrees*60000))%21600000) + `"`
		// Turned towards the side, the anchor holds the box as it looks.
		if degrees >= 45 && degrees < 135 || degrees >= 225 && degrees < 315 {
			w, h := b.right-b.left, b.bottom-b.top
			cx, cy := b.left+w/2, b.top+h/2
			b = box{cx - h/2, cy - w/2, cx - h/2 + h, cy - w/2 + w}
		}
	}
	if s.Flags&officeart.FlagFlipH != 0 {
		attrs += ` flipH="1"`
	}
	if s.Flags&officeart.FlagFlipV != 0 {
		attrs += ` flipV="1"`
	}
	return b, attrs, true
}

const (
	flagOLE        = 0x010
	flagConnector  = 0x100
	flagBackground = 0x400
)

// shapeData is what the client records of a shape say (2.7.3).
type shapeData struct {
	placeholder *placeholder
	position    int
	object      uint32
	click, over *action
	animated    bool
	records     []byte
}

func clientData(p *page, s *officeart.Shape) shapeData {
	d := shapeData{records: child(s.Data, officeart.ClientData)}
	for r := range officeart.Records(d.records) {
		switch r.Type {
		case rtPlaceholder:
			if len(r.Data) >= 6 && r.Data[4] != 0 {
				if ph, ok := placeholderOf(p.kind, int(r.Data[4]), int(r.Data[5])); ok {
					d.placeholder, d.position = &ph, int(int32(le.Uint32(r.Data)))
				}
			}
		case rtExObjRef:
			if len(r.Data) >= 4 {
				d.object = le.Uint32(r.Data)
			}
		case rtInteractive:
			a := readAction(r.Data)
			if r.Instance == 1 {
				d.over = &a
			} else {
				d.click = &a
			}
		case rtAnimationInfo:
			d.animated = true
		}
	}
	return d
}

// newID gives the next shape identifier of the page.
func (p *page) newID() int {
	p.lastID++
	return p.lastID
}

// number gives every shape of the drawing its identifier before any is
// written, for the connectors.
func (p *page) number(shapes []officeart.Shape) {
	for i := range shapes {
		if shapes[i].Flags&(flagBackground|officeart.FlagDeleted) != 0 {
			continue
		}
		p.ids[shapes[i].ID] = p.newID()
		p.number(shapes[i].Children)
	}
}

// nonVisual writes p:cNvPr with the name, description and actions of a shape.
func (c *conversion) nonVisual(b *strings.Builder, p *page, s *officeart.Shape, d *shapeData, kind string) error {
	id := p.ids[s.ID]
	name := s.String(opName)
	if name == "" {
		name = kind + " " + itoa(id)
	}
	b.WriteString(`<p:cNvPr id="` + itoa(id) + `" name="` + esc(name) + `"`)
	if v := s.String(opDescription); v != "" {
		b.WriteString(` descr="` + esc(v) + `"`)
	}
	if boolean(s, opGroupBools, 0x2, false) {
		b.WriteString(` hidden="1"`)
	}
	links := ""
	for _, a := range []struct {
		action *action
		name   string
	}{{d.click, "hlinkClick"}, {d.over, "hlinkHover"}} {
		if a.action != nil {
			x, err := c.linkXML(p, a.name, *a.action)
			if err != nil {
				return err
			}
			links += x
		}
	}
	if links == "" {
		b.WriteString("/>")
	} else {
		b.WriteString(">" + links + "</p:cNvPr>")
	}
	return nil
}

// tree writes the shapes of a drawing or of a group.
func (c *conversion) tree(b *strings.Builder, p *page, shapes []officeart.Shape) error {
	for i := range shapes {
		s := &shapes[i]
		if s.Flags&(flagBackground|officeart.FlagDeleted) != 0 {
			continue
		}
		before := b.Len()
		if err := c.shape(b, p, s); err != nil {
			return err
		}
		if len(s.Children) == 0 {
			if err := c.grow(b.Len() - before); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *conversion) shape(b *strings.Builder, p *page, s *officeart.Shape) error {
	if err := c.f.stop.Step(); err != nil {
		return err
	}
	d := clientData(p, s)
	if d.animated {
		c.omit("ppt.animations", "animations are not converted")
	}
	switch ph := d.placeholder; {
	case ph == nil:
		c.applyDefaults(s)
	case p.kind == pageSlide:
		p.assign(&d)
	case p.kind == pageNotes:
	case p.seen[ph.kind]:
		// A master has one placeholder of each type.
		d.placeholder = nil
		c.applyDefaults(s)
	default:
		p.seen[ph.kind] = true
		c.applyDefaults(s)
	}
	if s.Flags&officeart.FlagGroup != 0 || len(s.Children) > 0 {
		if s.Value(opTableFlags, 0)&1 != 0 {
			return c.table(b, p, s, &d)
		}
		return c.group(b, p, s, &d)
	}
	if d.object != 0 {
		if o, ok := c.objects[d.object]; ok {
			return c.object(b, p, s, &d, o)
		}
		c.omit("ppt.objects", "media and controls are left out; their picture stays")
	}
	_, textBox := officeart.Child(s.Data, officeart.ClientTextbox)
	if pib := int(s.Value(opBlip, 0)); pib != 0 && (s.Type == msosptPictureFrame || !textBox) {
		return c.pictureShape(b, p, s, &d, pib)
	}
	if s.Flags&flagConnector != 0 {
		return c.connector(b, p, s, &d)
	}
	return c.autoShape(b, p, s, &d)
}

// assign gives a placeholder of a slide its index and remembers it for the
// layout.
func (p *page) assign(d *shapeData) {
	ph := d.placeholder
	switch ph.kind {
	case "title", "ctrTitle":
		ph.idx = 0
	case "dt":
		ph.idx = 10
	case "ftr":
		ph.idx = 11
	case "sldNum":
		ph.idx = 12
	default:
		idx := max(d.position, 1)
		if idx > 1<<20 {
			idx = 1
		}
		for idx >= 10 && idx <= 12 || p.used[idx] {
			idx++
		}
		ph.idx = idx
	}
	p.used[ph.idx] = true
	p.placeholders = append(p.placeholders, *ph)
}

func (c *conversion) group(b *strings.Builder, p *page, s *officeart.Shape, d *shapeData) error {
	b.WriteString("<p:grpSp><p:nvGrpSpPr>")
	if err := c.nonVisual(b, p, s, d, "Group"); err != nil {
		return err
	}
	b.WriteString("<p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr>")
	if at, attrs, ok := transform(s); ok {
		space := at
		// OfficeArtFSPGR ([MS-ODRAW] 2.2.38) is the space of the children.
		if v := child(s.Data, officeart.FSPGR); len(v) >= 16 {
			i := func(o int) int { return int(int32(le.Uint32(v[o:]))) }
			space = box{i(0), i(4), i(8), i(12)}.normal()
		}
		child := offExt(space)
		child = strings.Replace(strings.Replace(child, "<a:off ", "<a:chOff ", 1), "<a:ext ", "<a:chExt ", 1)
		b.WriteString("<a:xfrm" + attrs + ">" + offExt(at) + child + "</a:xfrm>")
	}
	b.WriteString("</p:grpSpPr>")
	if err := c.tree(b, p, s.Children); err != nil {
		return err
	}
	b.WriteString("</p:grpSp>")
	return nil
}

func (c *conversion) autoShape(b *strings.Builder, p *page, s *officeart.Shape, d *shapeData) error {
	b.WriteString("<p:sp><p:nvSpPr>")
	if err := c.nonVisual(b, p, s, d, "Shape"); err != nil {
		return err
	}
	ph := d.placeholder
	switch {
	case ph != nil:
		b.WriteString(`<p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr>` + ph.xml() + `</p:nvPr>`)
	case s.Type == msosptTextBox:
		b.WriteString(`<p:cNvSpPr txBox="1"/><p:nvPr/>`)
	default:
		b.WriteString(`<p:cNvSpPr/><p:nvPr/>`)
	}
	b.WriteString("</p:nvSpPr><p:spPr>")
	if at, attrs, ok := transform(s); ok {
		b.WriteString("<a:xfrm" + attrs + ">" + offExt(at) + "</a:xfrm>")
	}
	// A placeholder of a slide inherits what it does not say.
	inherits := ph != nil && (p.kind == pageSlide || p.kind == pageNotes)
	wordArt := boolean(s, opGeoTextBool, 0x4000, false)
	if !inherits || s.Type != 1 && s.Type != 0 || has(s, opVertices) {
		c.geometryXML(b, s)
	}
	open := s.Type == 20 // a line has nothing to fill
	if pib := int(s.Value(opBlip, 0)); pib != 0 {
		rid, _, err := c.picture(p, pib)
		if err != nil {
			return err
		}
		if rid != "" {
			b.WriteString(`<a:blipFill><a:blip r:embed="` + rid + `"/><a:stretch><a:fillRect/></a:stretch></a:blipFill>`)
		}
	} else if !open {
		if err := c.fillXML(b, p, s, inherits, true); err != nil {
			return err
		}
	}
	c.lineXML(b, s, inherits, true)
	c.effectXML(b, s)
	b.WriteString("</p:spPr>")

	if wordArt {
		c.omit("ppt.wordArt", "WordArt becomes a shape with its text")
	}
	block, ruler := c.shapeText(p, s, d)
	if block == nil && wordArt && has(s, opGeoText) {
		block = &textBlock{kind: txOther, text: utf16.Encode([]rune(s.String(opGeoText)))}
	}
	if block != nil || ph != nil && ph.kind != "sldImg" {
		if err := c.textBody(b, p, s, ph, block, ruler, inherits); err != nil {
			return err
		}
	}
	b.WriteString("</p:sp>")
	return nil
}

// shapeText returns the text of a shape: that of its text box, or the text of
// the slide list its text box refers to (2.9.78).
func (c *conversion) shapeText(p *page, s *officeart.Shape, d *shapeData) (*textBlock, ruler) {
	box, ok := officeart.Child(s.Data, officeart.ClientTextbox)
	if !ok {
		return nil, ruler{}
	}
	records := childRecords(box.Data)
	var block *textBlock
	var rules ruler
	index := -1
	for _, r := range records {
		switch {
		case r.Type == rtOutlineRef && len(r.Data) >= 4:
			i := int(int32(le.Uint32(r.Data)))
			if i < 0 || i >= len(p.outline) {
				c.defect("ppt.outline-reference", "a shape refers to text that is not there")
				return nil, ruler{}
			}
			copied := *p.outline[i]
			block, index = &copied, i
		case r.Type == rtTextRuler:
			rules = readRuler(r.Data)
		}
	}
	if block == nil {
		blocks := textBlocks(records)
		if len(blocks) == 0 {
			return nil, rules
		}
		block = blocks[0]
	}
	if block.ruler != nil {
		rules = readRuler(block.ruler)
	}
	if x := child(progTag(d.records, "___PPT9"), rtStyleText9); x != nil {
		block.style9 = x
	} else if index >= 0 {
		block.style9 = p.outline9[index]
	}
	return block, rules
}

// textBody writes p:txBody for a shape.
func (c *conversion) textBody(b *strings.Builder, p *page, s *officeart.Shape, ph *placeholder, block *textBlock, rules ruler, inherits bool) error {
	b.WriteString("<p:txBody><a:bodyPr")
	for _, inset := range []struct {
		name string
		id   uint16
	}{{"lIns", opTextLeft}, {"tIns", opTextTop}, {"rIns", opTextRight}, {"bIns", opTextBottom}} {
		if has(s, inset.id) {
			b.WriteString(" " + inset.name + `="` + itoa(max(min(int(int32(s.Value(inset.id, 0))), 51206400), 0)) + `"`)
		}
	}
	if has(s, opWrapText) {
		b.WriteString(` wrap="` + map[bool]string{false: "square", true: "none"}[s.Value(opWrapText, 0) == 2] + `"`)
	}
	if v := s.Value(opTextFlow, 0); v == 1 || v == 2 || v == 3 {
		b.WriteString(` vert="` + []string{"", "eaVert", "vert270", "vert"}[v] + `"`)
	}
	if v := s.Value(opAnchorText, 0); has(s, opAnchorText) && v <= 5 {
		b.WriteString(` anchor="` + []string{"t", "ctr", "b"}[v%3] + `"`)
		if v >= 3 {
			b.WriteString(` anchorCtr="1"`)
		}
	}
	if boolean(s, opTextBools, 0x2, false) {
		b.WriteString("><a:spAutoFit/></a:bodyPr>")
	} else {
		b.WriteString("/>")
	}

	kind := txOther
	if block != nil {
		kind = block.kind
	}
	if ph != nil {
		switch ph.kind {
		case "title":
			kind = txTitle
		case "ctrTitle":
			kind = txCenterTitle
		case "body", "obj", "subTitle":
			if kind != txCenterBody && kind != txHalfBody && kind != txQuarterBody && kind != txNotes {
				kind = txBody
			}
		}
	}
	list := ""
	switch {
	case ph != nil && p.kind != pageNotes && p.kind != pageNotesMaster && kind >= txCenterBody:
		list = c.listLevels(p.master, kind, true)
	case ph == nil && kind != txOther:
		// Only placeholders take the master's title and body styles, so
		// other shapes with such text carry the style themselves.
		list = c.listLevels(p.master, kind, false)
	}
	if list == "" {
		b.WriteString("<a:lstStyle/>")
	} else {
		b.WriteString("<a:lstStyle>" + list + "</a:lstStyle>")
	}
	if err := c.paragraphsXML(b, body{page: p, block: block, ruler: rules, kind: kind}); err != nil {
		return err
	}
	b.WriteString("</p:txBody>")
	return nil
}

func (c *conversion) connector(b *strings.Builder, p *page, s *officeart.Shape, d *shapeData) error {
	b.WriteString("<p:cxnSp><p:nvCxnSpPr>")
	if err := c.nonVisual(b, p, s, d, "Connector"); err != nil {
		return err
	}
	b.WriteString("<p:cNvCxnSpPr>")
	if rule, ok := p.connections[s.ID]; ok {
		for _, end := range []struct {
			name        string
			shape, site uint32
		}{{"stCxn", rule.from, rule.fromSite}, {"endCxn", rule.to, rule.toSite}} {
			if id := p.ids[end.shape]; id != 0 && end.site < 1<<20 {
				b.WriteString("<a:" + end.name + ` id="` + itoa(id) + `" idx="` + itoa(int(end.site)) + `"/>`)
			}
		}
	}
	b.WriteString("</p:cNvCxnSpPr><p:nvPr/></p:nvCxnSpPr><p:spPr>")
	if at, attrs, ok := transform(s); ok {
		b.WriteString("<a:xfrm" + attrs + ">" + offExt(at) + "</a:xfrm>")
	}
	c.geometryXML(b, s)
	c.lineXML(b, s, false, true)
	c.effectXML(b, s)
	b.WriteString("</p:spPr></p:cxnSp>")
	return nil
}

// blipFill writes the picture of a picture shape with its cropping and
// adjustments.
func blipFill(b *strings.Builder, s *officeart.Shape, rid string) {
	b.WriteString("<p:blipFill>")
	if rid != "" {
		b.WriteString(`<a:blip r:embed="` + rid + `">`)
		// The brightness is a share of 0x8000 and the contrast a 16.16 gain.
		bright := int(int32(s.Value(opBrightness, 0))) * 100000 / 0x8000
		contrast := 0
		if v := int32(s.Value(opContrast, 0x10000)); v >= 0 && v < 0x10000 {
			contrast = int(v)*100000/0x10000 - 100000
		} else if v > 0x10000 {
			contrast = 100000 - int(int64(0x10000)*100000/int64(v))
		}
		if bright != 0 || contrast != 0 {
			b.WriteString(`<a:lum bright="` + itoa(max(min(bright, 100000), -100000)) + `" contrast="` + itoa(contrast) + `"/>`)
		}
		b.WriteString("</a:blip>")
	}
	l, t := fixed(s.Value(opCropLeft, 0)), fixed(s.Value(opCropTop, 0))
	r, bottom := fixed(s.Value(opCropRight, 0)), fixed(s.Value(opCropBottom, 0))
	if l != 0 || t != 0 || r != 0 || bottom != 0 {
		b.WriteString(`<a:srcRect l="` + itoa(l) + `" t="` + itoa(t) + `" r="` + itoa(r) + `" b="` + itoa(bottom) + `"/>`)
	}
	b.WriteString("<a:stretch><a:fillRect/></a:stretch></p:blipFill>")
}

func (c *conversion) pictureShape(b *strings.Builder, p *page, s *officeart.Shape, d *shapeData, pib int) error {
	rid, _, err := c.picture(p, pib)
	if err != nil {
		return err
	}
	b.WriteString("<p:pic><p:nvPicPr>")
	if err := c.nonVisual(b, p, s, d, "Picture"); err != nil {
		return err
	}
	b.WriteString(`<p:cNvPicPr><a:picLocks noChangeAspect="1"/></p:cNvPicPr><p:nvPr>`)
	if d.placeholder != nil {
		b.WriteString(d.placeholder.xml())
	}
	b.WriteString("</p:nvPr></p:nvPicPr>")
	blipFill(b, s, rid)
	b.WriteString("<p:spPr>")
	if at, attrs, ok := transform(s); ok {
		b.WriteString("<a:xfrm" + attrs + ">" + offExt(at) + "</a:xfrm>")
	}
	b.WriteString(`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom>`)
	if isSet(s, opFillBools, 0x10) {
		if err := c.fillXML(b, p, s, false, false); err != nil {
			return err
		}
	}
	c.lineXML(b, s, false, false)
	c.effectXML(b, s)
	b.WriteString("</p:spPr></p:pic>")
	return nil
}

// object writes an embedded OLE object with its preview picture.
func (c *conversion) object(b *strings.Builder, p *page, s *officeart.Shape, d *shapeData, o oleObject) error {
	pib := int(s.Value(opBlip, 0))
	var data []byte
	if !o.linked {
		var err error
		if data, err = c.f.storage(o.persist); err != nil {
			return err
		}
	}
	if data == nil {
		c.omit("ppt.objects", "a linked or missing object is left as its picture")
		if pib != 0 {
			return c.pictureShape(b, p, s, d, pib)
		}
		return c.autoShape(b, p, s, d)
	}
	rid, err := c.embed(p, o.persist, data)
	if err != nil {
		return err
	}
	image := ""
	if pib != 0 {
		if image, _, err = c.picture(p, pib); err != nil {
			return err
		}
	}
	b.WriteString("<p:graphicFrame><p:nvGraphicFramePr>")
	if err := c.nonVisual(b, p, s, d, "Object"); err != nil {
		return err
	}
	b.WriteString("<p:cNvGraphicFramePr/><p:nvPr>")
	if d.placeholder != nil {
		b.WriteString(d.placeholder.xml())
	}
	at, attrs, _ := transform(s)
	// The preview is a shape of its own to the schema, with its own identifier.
	id := itoa(p.newID())
	progID := ""
	if o.progID != "" {
		progID = ` progId="` + esc(o.progID) + `"`
	}
	b.WriteString("</p:nvPr></p:nvGraphicFramePr><p:xfrm" + attrs + ">" + offExt(at) + `</p:xfrm><a:graphic><a:graphicData uri="` + uriOLE +
		`"><p:oleObj name="` + esc(o.name) + `" r:id="` + rid + `"` + progID + `><p:embed/><p:pic><p:nvPicPr><p:cNvPr id="` + id +
		`" name="Object picture"/><p:cNvPicPr/><p:nvPr/></p:nvPicPr>`)
	blipFill(b, s, image)
	b.WriteString(`<p:spPr><a:xfrm>` + offExt(at) + `</a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></p:spPr></p:pic></p:oleObj>` +
		`</a:graphicData></a:graphic></p:graphicFrame>`)
	return nil
}

// table writes a group whose tableProperties say it is a table ([MS-ODRAW]
// 2.3.4.36). Its rectangles are the cells and its lines the borders.
func (c *conversion) table(b *strings.Builder, p *page, s *officeart.Shape, d *shapeData) error {
	type cell struct {
		shape *officeart.Shape
		at    box
	}
	var cells, lines []cell
	var xs, ys []int
	for i := range s.Children {
		child := &s.Children[i]
		at, ok := anchorOf(child)
		if !ok || child.Flags&officeart.FlagDeleted != 0 {
			continue
		}
		at = at.normal()
		c.applyDefaults(child)
		if child.Type == 20 || child.Flags&flagConnector != 0 {
			lines = append(lines, cell{child, at})
			continue
		}
		if at.right <= at.left || at.bottom <= at.top {
			continue
		}
		cells = append(cells, cell{child, at})
		xs = append(xs, at.left, at.right)
		ys = append(ys, at.top, at.bottom)
	}
	xs, ys = sortedUnique(xs), sortedUnique(ys)
	columns, rows := len(xs)-1, len(ys)-1
	at, _, ok := transform(s)
	if columns < 1 || rows < 1 || !ok || columns > 1000 || rows > 10000 || columns*rows > 100000 {
		c.approximate("ppt.tables", "a table that has no grid stays a group of shapes")
		return c.group(b, p, s, d)
	}
	space := box{xs[0], ys[0], xs[columns], ys[rows]}
	if v := child(s.Data, officeart.FSPGR); len(v) >= 16 {
		i := func(o int) int { return int(int32(le.Uint32(v[o:]))) }
		space = box{i(0), i(4), i(8), i(12)}.normal()
	}
	scale := func(v, from, to int) int {
		if from <= 0 {
			return v
		}
		return int(int64(v) * int64(to) / int64(from))
	}
	grid := make([]*cell, columns*rows)
	for i := range cells {
		x := &cells[i]
		x0, _ := slices.BinarySearch(xs, x.at.left)
		x1, _ := slices.BinarySearch(xs, x.at.right)
		y0, _ := slices.BinarySearch(ys, x.at.top)
		y1, _ := slices.BinarySearch(ys, x.at.bottom)
		if grid[y0*columns+x0] != nil {
			c.approximate("ppt.tables", "a cell that overlaps another is left out")
			continue
		}
		free := true
		for r := y0; r < y1 && free; r++ {
			for k := x0; k < x1; k++ {
				free = free && grid[r*columns+k] == nil
			}
		}
		if !free {
			c.approximate("ppt.tables", "a cell that overlaps another is left out")
			continue
		}
		for r := y0; r < y1; r++ {
			for k := x0; k < x1; k++ {
				grid[r*columns+k] = x
			}
		}
	}
	// The borders, by the edge of the grid they run along.
	across, down := map[[2]int]*officeart.Shape{}, map[[2]int]*officeart.Shape{}
	for _, l := range lines {
		if l.at.top == l.at.bottom {
			y, ok := slices.BinarySearch(ys, l.at.top)
			if !ok {
				continue
			}
			from, _ := slices.BinarySearch(xs, l.at.left)
			for k := from; k < columns && xs[k+1] <= l.at.right; k++ {
				across[[2]int{y, k}] = l.shape
			}
		} else if l.at.left == l.at.right {
			x, ok := slices.BinarySearch(xs, l.at.left)
			if !ok {
				continue
			}
			from, _ := slices.BinarySearch(ys, l.at.top)
			for r := from; r < rows && ys[r+1] <= l.at.bottom; r++ {
				down[[2]int{r, x}] = l.shape
			}
		}
	}

	b.WriteString("<p:graphicFrame><p:nvGraphicFramePr>")
	if err := c.nonVisual(b, p, s, d, "Table"); err != nil {
		return err
	}
	b.WriteString(`<p:cNvGraphicFramePr><a:graphicFrameLocks noGrp="1"/></p:cNvGraphicFramePr><p:nvPr>`)
	if d.placeholder != nil {
		b.WriteString(d.placeholder.xml())
	}
	b.WriteString("</p:nvPr></p:nvGraphicFramePr><p:xfrm>" + offExt(at) + `</p:xfrm><a:graphic><a:graphicData uri="` + uriTable + `"><a:tbl><a:tblPr/><a:tblGrid>`)
	for k := range columns {
		w := scale(xs[k+1]-xs[k], space.right-space.left, at.right-at.left)
		b.WriteString(`<a:gridCol w="` + itoa(emu(w)) + `"/>`)
	}
	b.WriteString("</a:tblGrid>")
	heights, count, size := array(s.Properties[opTableRows].Data)
	for r := range rows {
		h := scale(ys[r+1]-ys[r], space.bottom-space.top, at.bottom-at.top)
		if count == rows && size == 4 {
			h = bounds(max(int(int32(le.Uint32(heights[4*r:]))), 0))
		}
		b.WriteString(`<a:tr h="` + itoa(emu(h)) + `">`)
		for k := range columns {
			x := grid[r*columns+k]
			before := b.Len()
			b.WriteString("<a:tc")
			first := x != nil && (k == 0 || grid[r*columns+k-1] != x) && (r == 0 || grid[(r-1)*columns+k] != x)
			if x != nil {
				if first {
					span, deep := 1, 1
					for k+span < columns && grid[r*columns+k+span] == x {
						span++
					}
					for r+deep < rows && grid[(r+deep)*columns+k] == x {
						deep++
					}
					if span > 1 {
						b.WriteString(` gridSpan="` + itoa(span) + `"`)
					}
					if deep > 1 {
						b.WriteString(` rowSpan="` + itoa(deep) + `"`)
					}
				}
				if k > 0 && grid[r*columns+k-1] == x {
					b.WriteString(` hMerge="1"`)
				}
				if r > 0 && grid[(r-1)*columns+k] == x {
					b.WriteString(` vMerge="1"`)
				}
			}
			b.WriteString(">")
			var shape *officeart.Shape
			var block *textBlock
			var rules ruler
			if first {
				shape = x.shape
				cd := clientData(p, shape)
				block, rules = c.shapeText(p, shape, &cd)
			}
			b.WriteString("<a:txBody><a:bodyPr/><a:lstStyle/>")
			if err := c.paragraphsXML(b, body{page: p, block: block, ruler: rules, kind: txOther}); err != nil {
				return err
			}
			b.WriteString("</a:txBody><a:tcPr")
			if shape != nil {
				for _, m := range []struct {
					name string
					id   uint16
				}{{"marL", opTextLeft}, {"marR", opTextRight}, {"marT", opTextTop}, {"marB", opTextBottom}} {
					if has(shape, m.id) {
						b.WriteString(" " + m.name + `="` + itoa(max(min(int(int32(shape.Value(m.id, 0))), 51206400), 0)) + `"`)
					}
				}
				if v := shape.Value(opAnchorText, 0); has(shape, opAnchorText) && v <= 5 {
					b.WriteString(` anchor="` + []string{"t", "ctr", "b"}[v%3] + `"`)
				}
			}
			b.WriteString(">")
			for _, edge := range []struct {
				tag  string
				line *officeart.Shape
			}{{"lnL", down[[2]int{r, k}]}, {"lnR", down[[2]int{r, k + 1}]}, {"lnT", across[[2]int{r, k}]}, {"lnB", across[[2]int{r + 1, k}]}} {
				if edge.line != nil {
					var ln strings.Builder
					c.lineXML(&ln, edge.line, false, true)
					x := strings.TrimSuffix(strings.TrimPrefix(ln.String(), "<a:ln"), "</a:ln>")
					b.WriteString("<a:" + edge.tag + x + "</a:" + edge.tag + ">")
				}
			}
			if shape != nil {
				if err := c.fillXML(b, p, shape, false, true); err != nil {
					return err
				}
			}
			b.WriteString("</a:tcPr></a:tc>")
			if err := c.grow(b.Len() - before); err != nil {
				return err
			}
		}
		b.WriteString("</a:tr>")
	}
	b.WriteString("</a:tbl></a:graphicData></a:graphic></p:graphicFrame>")
	return nil
}
