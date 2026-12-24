package docbin

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io/fs"
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/internal/officeart"
	"recursiveai.org/go/onedocument/ole"
)

// emu is the English metric units of a length in twips (ECMA-376 20.1.10.16).
func emu(twips int) int64 { return int64(twips) * 635 }

// anchor is a shape's place (SPA, 2.9.253).
type anchor struct {
	shape                    uint32
	left, top, right, bottom int
	flags                    uint16
}

// within is the place of a shape of a group: inner, in the coordinate space
// the group gives its children ([MS-ODRAW] 2.2.38 and 2.2.39), scaled to the
// place of the group. Without both rectangles it is that of the group.
func (a anchor) within(space, inner *[4]int32) anchor {
	if space == nil || inner == nil || space[2] <= space[0] || space[3] <= space[1] {
		return a
	}
	scale := func(from, to int, v, low, high int32) int {
		r := float64(int64(v)-int64(low)) / float64(int64(high)-int64(low))
		return int(max(math.MinInt32, min(float64(from)+float64(r*float64(to-from)), math.MaxInt32)))
	}
	out := a
	out.left, out.right = scale(a.left, a.right, inner[0], space[0], space[2]), scale(a.left, a.right, inner[2], space[0], space[2])
	out.top, out.bottom = scale(a.top, a.bottom, inner[1], space[1], space[3]), scale(a.top, a.bottom, inner[3], space[1], space[3])
	return out
}

// groupRect is the rectangle of a shape's record of the kind, left, top, right
// and bottom, or nil.
func groupRect(s *officeart.Shape, kind int) *[4]int32 {
	for r := range officeart.Records(s.Data) {
		if r.Type == kind && len(r.Data) >= 16 {
			var out [4]int32
			for i := range out {
				out[i] = int32(le.Uint32(r.Data[4*i:]))
			}
			return &out
		}
	}
	return nil
}

// drawingLayer is the OfficeArtContent of the file (2.9.170).
type drawingLayer struct {
	store []officeart.StoreEntry
	// The shapes of the main text and of headers, and where they are
	// anchored.
	shapes  [2]map[uint32]*officeart.Shape
	anchors map[int]anchor
	header  map[int]anchor
}

func (c *conversion) readDrawings() {
	d := &c.shapes
	d.anchors, d.header = map[int]anchor{}, map[int]anchor{}
	for i := range d.shapes {
		d.shapes[i] = map[uint32]*officeart.Shape{}
	}
	if c.f.info.Legacy() {
		return
	}
	for _, x := range []struct {
		pair  int
		story StoryKind
		into  map[int]anchor
	}{{pairShapesMain, StoryMain, d.anchors}, {pairShapesHeader, StoryHeaders, d.header}} {
		cps, data := plc(c.region(x.pair, "the shape anchors"), 26)
		base := c.f.storyOf(x.story).Start
		for i, b := range data {
			x.into[base+cps[i]] = anchor{shape: le.Uint32(b), left: int(int32(le.Uint32(b[4:]))), top: int(int32(le.Uint32(b[8:]))),
				right: int(int32(le.Uint32(b[12:]))), bottom: int(int32(le.Uint32(b[16:]))), flags: le.Uint16(b[20:])}
		}
	}
	b := c.region(pairDrawings, "the drawing layer")
	if len(b) == 0 {
		return
	}
	group, n, ok := officeart.Next(b)
	if !ok || group.Type != officeart.DggContainer {
		c.defect("doc.drawing", diag.Dropped, "table", 0, "the drawing layer is damaged")
		return
	}
	if store, ok := officeart.Child(group.Data, officeart.BStoreContainer); ok {
		for r := range officeart.Records(store.Data) {
			d.store = append(d.store, officeart.Entry(r))
		}
	}
	for b = b[n:]; len(b) > 9; {
		which := min(int(b[0]), 1)
		r, n, ok := officeart.Next(b[1:])
		if !ok || r.Type != officeart.DgContainer {
			c.defect("doc.drawing", diag.Dropped, "table", 0, "a drawing is damaged")
			return
		}
		var add func(list []officeart.Shape)
		add = func(list []officeart.Shape) {
			for i := range list {
				d.shapes[which][list[i].ID] = &list[i]
				add(list[i].Children)
			}
		}
		add(officeart.Shapes(r.Data, c.f.lim))
		b = b[1+n:]
	}
}

// picture is a picture ready to be placed.
type picture struct {
	rel               string
	cx, cy            int64
	crop              [4]int // left, top, right, bottom in thousandths of a percent
	rotation          int64
	flipH, flipV      bool
	description, name string
}

// media adds the picture as a part, once, and relates the writer's part to it.
func (w *partWriter) media(p officeart.Picture) (string, error) {
	c := w.c
	// A picture shown many times is summed once.
	var sum [sha256.Size]byte
	if len(p.Data) > 0 {
		first, ok := &p.Data[0], false
		if sum, ok = c.sums[first]; !ok {
			sum = sha256.Sum256(p.Data)
			c.sums[first] = sum
		}
	}
	part, ok := c.media[string(sum[:])]
	if !ok {
		if err := c.grow(len(p.Data)); err != nil {
			return "", err
		}
		c.images++
		var err error
		part, err = c.pkg.Add("/word/media/image"+itoa(c.images)+"."+p.Extension, p.ContentType, p.Data)
		if err != nil {
			return "", err
		}
		c.media[string(sum[:])] = part
	}
	return w.relate(part, relBase+"image")
}

// blip reads the picture the store has at the index, counted from 1. delay is
// where pictures kept outside the store are.
func (c *conversion) blip(e officeart.StoreEntry) (officeart.Picture, bool) {
	r := e.Blip
	if !e.Embedded {
		if int64(e.Offset) >= int64(len(c.f.word)) {
			return officeart.Picture{}, false
		}
		var ok bool
		if r, _, ok = officeart.Next(c.f.word[e.Offset:]); !ok {
			return officeart.Picture{}, false
		}
	}
	p, ok, err := c.expand.Read(r)
	if err != nil {
		c.defect("doc.picture", diag.Dropped, "WordDocument", int(e.Offset), "a picture cannot be expanded: "+err.Error())
		return p, false
	}
	return p, ok
}

// look takes from a shape's properties how its picture shows.
func (p *picture) look(s *officeart.Shape) {
	// Cropping is in 16.16 fractions of the picture (cropFromTop and its kin).
	for i, id := range []uint16{0x102, 0x100, 0x103, 0x101} {
		p.crop[i] = int(int64(int32(s.Value(id, 0))) * 100000 / 65536)
	}
	p.cx = p.cx * int64(max(100000-p.crop[0]-p.crop[2], 0)) / 100000
	p.cy = p.cy * int64(max(100000-p.crop[1]-p.crop[3], 0)) / 100000
	p.rotation = int64(int32(s.Value(0x0004, 0))) * 60000 / 65536
	p.flipH, p.flipV = s.Flags&officeart.FlagFlipH != 0, s.Flags&officeart.FlagFlipV != 0
	p.name, p.description = s.String(0x380), s.String(0x381)
}

// graphic writes the DrawingML of a picture.
func (c *conversion) graphic(p *picture) (docPr, graphic string) {
	c.drawingID++
	id := itoa(c.drawingID)
	name := p.name
	if name == "" {
		name = "Picture " + id
	}
	docPr = `<wp:docPr id="` + id + `" name="` + escaped(name) + `"`
	if p.description != "" {
		docPr += ` descr="` + escaped(p.description) + `"`
	}
	docPr += "/>"
	var b strings.Builder
	b.WriteString(`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/picture"><pic:pic><pic:nvPicPr><pic:cNvPr id="` +
		id + `" name="` + escaped(name) + `"/><pic:cNvPicPr/></pic:nvPicPr><pic:blipFill><a:blip r:embed="` + p.rel + `"/>`)
	if p.crop != [4]int{} {
		b.WriteString("<a:srcRect")
		for i, side := range []string{"l", "t", "r", "b"} {
			if p.crop[i] != 0 {
				b.WriteString(" " + side + `="` + itoa(p.crop[i]) + `"`)
			}
		}
		b.WriteString("/>")
	}
	b.WriteString(`<a:stretch><a:fillRect/></a:stretch></pic:blipFill><pic:spPr><a:xfrm`)
	if p.rotation != 0 {
		b.WriteString(` rot="` + strconv.FormatInt((p.rotation%21600000+21600000)%21600000, 10) + `"`)
	}
	if p.flipH {
		b.WriteString(` flipH="1"`)
	}
	if p.flipV {
		b.WriteString(` flipV="1"`)
	}
	b.WriteString(`><a:off x="0" y="0"/><a:ext ` + extent(p.cx, p.cy) + `/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></pic:spPr></pic:pic></a:graphicData></a:graphic>`)
	return docPr, b.String()
}

func extent(cx, cy int64) string {
	const most = 27273042316900 // ST_PositiveCoordinate
	cx, cy = min(max(cx, 0), most), min(max(cy, 0), most)
	return `cx="` + strconv.FormatInt(cx, 10) + `" cy="` + strconv.FormatInt(cy, 10) + `"`
}

// picture converts the picture character of an inline picture: a PICF in the
// Data stream with what follows it (2.9.192).
func (s *story) picture(p *charProps, cp int) (string, error) {
	c := s.w.c
	if p.data {
		// Binary data, not a picture. What a hyperlink keeps there is in its
		// instruction too; the state of a form field is nowhere else.
		if n := len(s.fields); n > 0 && strings.HasPrefix(strings.TrimSpace(c.f.Text(s.fields[n-1].begin+1, min(cp, s.fields[n-1].begin+32))), "FORM") {
			c.lose("doc.form-fields", diag.Omitted, "the state of form fields is left out")
		}
		return "", nil
	}
	if !p.hasPicture {
		return "", nil
	}
	data := c.f.data
	at := p.picture
	bad := func() (string, error) {
		c.defect("doc.picture", diag.Dropped, "Data", at, "a picture cannot be read")
		return "", nil
	}
	if at < 0 || at > len(data)-68 {
		return bad()
	}
	size, header := int(le.Uint32(data[at:])), int(le.Uint16(data[at+4:]))
	if header < 44 || size < header || size > len(data)-at {
		return bad()
	}
	pic := data[at : at+size]
	mm := int(int16(le.Uint16(pic[6:])))
	field := func(o int) int { return int(int16(le.Uint16(pic[o:]))) }
	width := field(28) * int(le.Uint16(pic[32:])) / 1000
	height := field(30) * int(le.Uint16(pic[34:])) / 1000
	rest := pic[header:]
	if mm == 0x66 && len(rest) > 0 { // MM_SHAPEFILE: a name comes first
		rest = rest[min(1+int(rest[0]), len(rest)):]
	}
	var shape officeart.Shape
	var found officeart.Picture
	ok := false
	if mm == 0x64 || mm == 0x66 {
		r, n, whole := officeart.Next(rest)
		if !whole || r.Type != officeart.SpContainer {
			return bad()
		}
		shape = officeart.ReadShape(r.Data)
		want := int(shape.Value(0x104, 1)) // pib
		i := 0
		for r := range officeart.Records(rest[n:]) {
			if i++; i == want || i == 1 {
				if x, good := c.blip(officeart.Entry(r)); good {
					found, ok = x, true
				}
			}
			if i >= want {
				break
			}
		}
		// A picture kept only in the store of the drawing layer.
		if !ok && want >= 1 && want <= len(c.shapes.store) {
			found, ok = c.blip(c.shapes.store[want-1])
		}
	} else if mm == 8 && len(rest) > 0 { // a bare metafile
		found, ok = officeart.Picture{Data: rest, ContentType: "image/x-wmf", Extension: "wmf"}, true
	}
	if !ok {
		if shape.ID != 0 && shape.Type != 75 {
			c.lose("doc.shapes", diag.Omitted, "drawing shapes that are not pictures or text boxes are left out")
			return "", nil
		}
		return bad()
	}
	rel, err := s.w.media(found)
	if err != nil {
		return "", err
	}
	out := picture{rel: rel, cx: emu(width), cy: emu(height)}
	if shape.Properties != nil {
		out.look(&shape)
	}
	if n := len(s.fields); n > 0 && s.fields[n-1].hasObject && !s.fields[n-1].instruction {
		number := s.fields[n-1].object
		s.fields[n-1].hasObject = false
		xml, err := s.object(number, &out)
		if err != nil || xml != "" {
			return xml, err
		}
	}
	docPr, graphic := c.graphic(&out)
	return `<w:drawing><wp:inline distT="0" distB="0" distL="0" distR="0"><wp:extent ` + extent(out.cx, out.cy) + `/>` +
		docPr + graphic + "</wp:inline></w:drawing>", nil
}

// objectPath is the storage of an embedded object (2.1.9).
func objectPath(number int) string {
	return "ObjectPool/_" + strconv.FormatUint(uint64(uint32(number)), 10)
}

// objectWithoutPicture reports an object that nothing shows.
func (s *story) objectWithoutPicture(number int) {
	c := s.w.c
	if !c.f.hasStorage(objectPath(number)) {
		c.defect("doc.object", diag.Dropped, "ObjectPool", 0, "the storage of an embedded object is missing")
		c.lose("doc.objects", diag.Omitted, "an embedded object whose storage is missing is left out")
		return
	}
	c.lose("doc.objects", diag.Omitted, "an embedded object without a picture is left out")
}

// object embeds the storage of an embedded object (2.1.9) and shows it with
// its picture. It returns nothing when the storage cannot be carried.
func (s *story) object(number int, p *picture) (string, error) {
	c := s.w.c
	path := objectPath(number)
	limit := c.f.lim.MaxTotalSize - c.written
	items, err := c.f.storageItems(path, &limit)
	if errors.Is(err, fs.ErrNotExist) {
		c.defect("doc.object", diag.Dropped, "ObjectPool", 0, "the storage of an embedded object is missing; only its picture is kept")
		c.lose("doc.objects", diag.Omitted, "an embedded object is kept as its picture only")
		return "", nil
	}
	if errors.Is(err, diag.ErrLimit) {
		return "", err
	}
	var data bytes.Buffer
	if err == nil {
		err = cfbio.Write(&data, items)
	}
	if err != nil {
		c.defect("doc.object", diag.Dropped, "ObjectPool", 0, "an embedded object cannot be read; only its picture is kept")
		c.lose("doc.objects", diag.Omitted, "an embedded object is kept as its picture only")
		return "", nil
	}
	if err := c.grow(data.Len()); err != nil {
		return "", err
	}
	// A linked object stays a link, to be refreshed only when asked; anything
	// else carries its storage.
	kind, mode, rel := "Embed", "", ""
	if target := linkedTo(data.Bytes()); target != "" {
		rels, err := s.w.part.Relationships()
		if err != nil {
			return "", err
		}
		kind, mode = "Link", ` UpdateMode="OnCall"`
		rel = rels.AddExternal(relBase+"oleObject", target).ID
	} else {
		c.objects++
		part, err := c.pkg.Add("/word/embeddings/oleObject"+itoa(c.objects)+".bin",
			"application/vnd.openxmlformats-officedocument.oleObject", data.Bytes())
		if err != nil {
			return "", err
		}
		if rel, err = s.w.relate(part, relBase+"oleObject"); err != nil {
			return "", err
		}
	}
	program := "Package"
	if b, err := c.f.stream(path + "/\x01CompObj"); err == nil {
		if name := programID(b); name != "" {
			program = name
		}
	}
	c.drawingID++
	id := itoa(c.drawingID)
	points := func(v int64) string { return strconv.FormatFloat(float64(v)/12700, 'f', -1, 64) + "pt" }
	return `<w:object w:dxaOrig="` + strconv.FormatInt(p.cx/635, 10) + `" w:dyaOrig="` + strconv.FormatInt(p.cy/635, 10) + `">` +
		`<v:shape id="_x0000_i` + id + `" style="width:` + points(p.cx) + `;height:` + points(p.cy) + `" o:ole=""><v:imagedata r:id="` + p.rel + `" o:title=""/></v:shape>` +
		`<o:OLEObject Type="` + kind + `" ProgID="` + escaped(program) + `" ShapeID="_x0000_i` + id + `" DrawAspect="Content" ObjectID="_` + id + `" r:id="` + rel + `"` + mode + `/></w:object>`, nil
}

// linkedTo returns the address of the file a linked object names, when it is
// on a drive of the computer. Network and other addresses are not carried over
// as links, since opening such a link reaches out to whatever it names.
func linkedTo(object []byte) string {
	f, err := ole.OpenBytes(object)
	if err != nil {
		return ""
	}
	stored, err := f.ObjectStorage("")
	if err != nil {
		return ""
	}
	if info := stored.Info(); info.Kind == ole.LinkedObject {
		return driveURL(info.LinkTarget)
	}
	return ""
}

// driveURL is the file address of a path that starts with a drive letter, and
// empty for any other.
func driveURL(p string) string {
	if len(p) < 4 || p[1] != ':' || p[2] != '\\' || p[0]|0x20 < 'a' || p[0]|0x20 > 'z' {
		return ""
	}
	return "file:///" + strings.NewReplacer("%", "%25", " ", "%20", "#", "%23").Replace(p)
}

// programID reads the program identifier of a CompObj stream ([MS-OLEDS]
// 2.3.8).
func programID(b []byte) string {
	if len(b) < 28 {
		return ""
	}
	b = b[28:]
	next := func() ([]byte, bool) {
		if len(b) < 4 {
			return nil, false
		}
		n := int(le.Uint32(b))
		if n < 0 || n > len(b)-4 {
			return nil, false
		}
		s := b[4 : 4+n]
		b = b[4+n:]
		return s, true
	}
	if _, ok := next(); !ok { // the user type
		return ""
	}
	if len(b) < 4 {
		return ""
	}
	switch m := le.Uint32(b); m { // the clipboard format
	case 0:
		b = b[4:]
	case 0xFFFFFFFE, 0xFFFFFFFF:
		b = b[min(8, len(b)):]
	default:
		if _, ok := next(); !ok {
			return ""
		}
	}
	s, ok := next()
	if !ok || len(s) > 40 {
		return ""
	}
	return strings.TrimRight(string(s), "\x00")
}

// shape converts the character that anchors a shape of the drawing layer.
func (s *story) shape(out *runs, format *runFormat, cp int) error {
	c := s.w.c
	which, anchors := 0, c.shapes.anchors
	if s.w.story == StoryHeaders {
		which, anchors = 1, c.shapes.header
	}
	a, ok := anchors[cp]
	if !ok || s.w.box {
		c.lose("doc.shapes", diag.Omitted, "drawing shapes that are not pictures or text boxes are left out")
		return nil
	}
	shape := c.shapes.shapes[which][a.shape]
	if shape == nil {
		c.defect("doc.drawing", diag.Dropped, "table", 0, "the shape of an anchor is missing")
		return nil
	}
	return s.place(out, format, a, shape, 0)
}

// place writes one anchored shape; the shapes of a group are placed where the
// group is.
func (s *story) place(out *runs, format *runFormat, a anchor, shape *officeart.Shape, depth int) error {
	c := s.w.c
	if shape.Flags&officeart.FlagDeleted != 0 {
		return nil
	}
	if shape.Flags&officeart.FlagGroup != 0 {
		c.lose("doc.shapes", diag.Approximated, "the shapes of a group are placed apart")
		for i := range shape.Children {
			if depth < 32 {
				child := &shape.Children[i]
				if err := s.place(out, format, a.within(groupRect(shape, officeart.FSPGR), groupRect(child, officeart.ChildAnchor)), child, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if pib := int(shape.Value(0x104, 0)); pib > 0 {
		if pib > len(c.shapes.store) {
			c.defect("doc.picture", diag.Dropped, "table", 0, "the picture of a shape is missing")
			return nil
		}
		found, ok := c.blip(c.shapes.store[pib-1])
		if !ok {
			c.defect("doc.picture", diag.Dropped, "WordDocument", 0, "a picture cannot be read")
			return nil
		}
		rel, err := s.w.media(found)
		if err != nil {
			return err
		}
		p := picture{rel: rel, cx: emu(a.right - a.left), cy: emu(a.bottom - a.top)}
		crop := p
		crop.look(shape)
		crop.cx, crop.cy = p.cx, p.cy // the anchor already has the size shown
		if s.inLine && depth == 0 {
			docPr, graphic := c.graphic(&crop)
			out.element(c, format, `<w:drawing><wp:inline distT="0" distB="0" distL="0" distR="0"><wp:extent `+extent(crop.cx, crop.cy)+`/>`+
				docPr+graphic+"</wp:inline></w:drawing>")
			return nil
		}
		out.element(c, format, "<w:drawing>"+c.anchored(a, shape, &crop)+"</w:drawing>")
		return nil
	}
	if box := int(shape.Value(0x80, 0) >> 16); box > 0 { // lTxid
		return s.textBox(out, format, a, shape, box-1)
	}
	c.lose("doc.shapes", diag.Omitted, "drawing shapes that are not pictures or text boxes are left out")
	return nil
}

// repeatsBox reports that the drawn object at cp, in the result of the SHAPE
// field that begins at begin, is an empty text box of the size of the text box
// just before the field. LibreOffice writes a text box set in the line so, and
// shows one box.
func (s *story) repeatsBox(begin, cp int) bool {
	c := s.w.c
	if begin < 1 || c.f.text[begin-1] != 0x08 || !s.special(begin-1) {
		return false
	}
	which, anchors, header := 0, c.shapes.anchors, false
	if s.w.story == StoryHeaders {
		which, anchors, header = 1, c.shapes.header, true
	}
	box := func(at int) (width, height int, text string, ok bool) {
		a, found := anchors[at]
		shape := c.shapes.shapes[which][a.shape]
		if !found || shape == nil || shape.Value(0x104, 0) != 0 || shape.Value(0x80, 0)>>16 == 0 {
			return
		}
		if from, to, in := c.boxRange(header, int(shape.Value(0x80, 0)>>16)-1); in {
			text = strings.Trim(c.f.Text(from, to), "\r")
		}
		return a.right - a.left, a.bottom - a.top, text, true
	}
	w1, h1, _, first := box(begin - 1)
	w2, h2, text, second := box(cp)
	// Within a point: the writer rounds the two on their own.
	return first && second && text == "" && max(w1-w2, w2-w1) <= 20 && max(h1-h2, h2-h1) <= 20
}

// The places of an anchor (SPA flags, 2.9.253).
var (
	horizontal = []string{"margin", "page", "column", "column"}
	vertical   = []string{"margin", "page", "paragraph", "paragraph"}
)

func (c *conversion) anchored(a anchor, shape *officeart.Shape, p *picture) string {
	docPr, graphic := c.graphic(p)
	offset := func(v int) string { return strconv.FormatInt(min(max(emu(v), -2147483648), 2147483647), 10) }
	wrap, side := int(a.flags>>5&0xF), []string{"bothSides", "left", "right", "largest"}[a.flags>>9&3]
	behind := "0"
	if wrap == 3 && a.flags&0x4000 != 0 {
		behind = "1"
	}
	element := `<wp:wrapSquare wrapText="` + side + `"/>`
	switch wrap {
	case 1:
		element = "<wp:wrapTopAndBottom/>"
	case 3:
		element = "<wp:wrapNone/>"
	}
	distance := func(id uint16, def uint32) string {
		return strconv.FormatUint(uint64(min(shape.Value(id, def), 2147483647)), 10)
	}
	return `<wp:anchor distT="` + distance(0x385, 0) + `" distB="` + distance(0x387, 0) + `" distL="` + distance(0x384, 114300) +
		`" distR="` + distance(0x386, 114300) + `" simplePos="0" relativeHeight="` + itoa(251658240+c.drawingID) + `" behindDoc="` + behind +
		`" locked="0" layoutInCell="1" allowOverlap="1"><wp:simplePos x="0" y="0"/><wp:positionH relativeFrom="` + horizontal[a.flags>>1&3] +
		`"><wp:posOffset>` + offset(a.left) + `</wp:posOffset></wp:positionH><wp:positionV relativeFrom="` + vertical[a.flags>>3&3] +
		`"><wp:posOffset>` + offset(a.top) + `</wp:posOffset></wp:positionV><wp:extent ` + extent(p.cx, p.cy) + `/>` + element + docPr + graphic +
		"</wp:anchor>"
}

// boxRange returns the text of a text box of the main text or of headers.
func (c *conversion) boxRange(header bool, i int) (from, to int, ok bool) {
	pair, kind := pairTextBoxText, StoryTextBoxes
	if header {
		pair, kind = pairHeaderBoxText, StoryHeaderTextBoxes
	}
	ranges := c.noteStories(pair, kind, 22) // FTXBXS (2.9.95)
	if i < 0 || i >= len(ranges) || ranges[i][1] <= ranges[i][0] || ranges[i][0] < 0 {
		return 0, 0, false
	}
	// The last mark only guards the story from the next one.
	from, to = ranges[i][0], ranges[i][1]
	if to-from > 1 {
		to--
	}
	return from, to, true
}

func (c *conversion) boxText(part *partWriter, header bool, from, to int) (string, error) {
	kind := StoryTextBoxes
	if header {
		kind = StoryHeaderTextBoxes
	}
	w := &partWriter{c: c, part: part.part, rels: part.rels, story: kind, box: true}
	return w.blocks(from, to, nil)
}

func (s *story) textBox(out *runs, format *runFormat, a anchor, shape *officeart.Shape, i int) error {
	c := s.w.c
	header := s.w.story == StoryHeaders
	from, to, ok := c.boxRange(header, i)
	if !ok || c.usedBoxes[from] {
		return nil // the further boxes of a chain show the first one's text
	}
	c.usedBoxes[from] = true
	blocks, err := c.boxText(s.w, header, from, to)
	if err != nil {
		return err
	}
	if blocks == "" || strings.HasSuffix(blocks, "</w:tbl>") {
		blocks += "<w:p/>"
	}
	code := "doc.text-box-frame"
	if header {
		code = "doc.header-text-box-frame"
	}
	c.lose(code, diag.Approximated, "the frame of a text box keeps only its place and size")
	c.drawingID++
	points := func(twips int) string { return strconv.FormatFloat(float64(twips)/20, 'f', -1, 64) + "pt" }
	relative := []string{"margin", "page", "text", "text"}
	wraps := []string{"square", "topAndBottom", "square", "none", "tight", "through"}
	wrap := ""
	if w := int(a.flags >> 5 & 0xF); w < len(wraps) && w != 3 {
		wrap = `<w10:wrap type="` + wraps[w] + `"/>`
	}
	out.element(c, format, `<w:pict><v:rect id="_x0000_s`+itoa(c.drawingID)+`" style="position:absolute;margin-left:`+points(a.left)+
		";margin-top:"+points(a.top)+";width:"+points(a.right-a.left)+";height:"+points(a.bottom-a.top)+
		";z-index:"+itoa(c.drawingID)+";mso-position-horizontal-relative:"+relative[a.flags>>1&3]+
		";mso-position-vertical-relative:"+relative[a.flags>>3&3]+`"><v:textbox><w:txbxContent>`+blocks+"</w:txbxContent></v:textbox>"+wrap+"</v:rect></w:pict>")
	return nil
}

// strayBoxes returns the text of the text boxes no shape showed, so that none
// of it is lost.
func (c *conversion) strayBoxes(w *partWriter) (string, error) {
	var b strings.Builder
	for _, header := range []bool{false, true} {
		kind := StoryTextBoxes
		if header {
			kind = StoryHeaderTextBoxes
		}
		if c.f.info.Legacy() || c.f.storyOf(kind).Length == 0 {
			continue
		}
		// The last entry of the table is a placeholder.
		n := len(c.region(map[bool]int{false: pairTextBoxText, true: pairHeaderBoxText}[header], "the text box table"))/26 - 1
		for i := range max(n, 0) {
			from, to, ok := c.boxRange(header, i)
			if !ok || c.usedBoxes[from] || strings.Trim(c.f.Text(from, to), "\r") == "" {
				continue
			}
			c.usedBoxes[from] = true
			blocks, err := c.boxText(w, header, from, to)
			if err != nil {
				return "", err
			}
			c.defect("doc.text-box", diag.Repaired, "table", 0, "a text box has no shape; its text follows the body")
			b.WriteString(blocks)
		}
	}
	return b.String(), nil
}
