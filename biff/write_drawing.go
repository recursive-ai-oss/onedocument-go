package biff

import (
	"bytes"
	"crypto/md5"
	"image"
	_ "image/gif" // sizes of pictures anchored by one cell
	_ "image/jpeg"
	_ "image/png"
	"strconv"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/officeart"
	"recursiveai.org/go/onedocument/markup"
)

const (
	nsDrawingSheet = "http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing"
	nsDrawingMain  = "http://schemas.openxmlformats.org/drawingml/2006/main"

	shapePicture = 75
	shapeTextBox = 202
)

type media struct {
	data  []byte // as the blip record holds it
	typ   int    // the blip record
	inst  int
	win   byte // btWin32
	uses  int
	emuX  int // the size at 96 pixels an inch
	emuY  int
	ident [16]byte
}

type drawn struct {
	picture     int // from 1, 0 for a note
	name, descr string
	anchor      [9]int // flags, then column, offset, row, offset of two corners

	row, col int // of a note
	author   string
	text     []uint16
}

type sheetDrawing struct {
	objects []drawn
	cluster int // the first cluster of its shape identifiers
}

func (d *sheetDrawing) clusters() int { return (len(d.objects) + 1 + 1023) / 1024 }

// drawing gathers the pictures and notes of a sheet.
func (e *exporter) drawing(s *outSheet) error {
	d := &sheetDrawing{}
	if err := e.pictures(s, d); err != nil {
		return err
	}
	var index int
	for i, x := range e.sheets {
		if x == s {
			index = i
		}
	}
	if sheet := e.wb.SheetAt(index); sheet != nil {
		for _, c := range sheet.Comments() {
			row, col := c.Ref.Row-1, c.Ref.Column-1
			if row > maxRow || col > maxCol {
				e.lose("xls.grid", s.name, "", "a note past the grid is not written")
				continue
			}
			// A box beside the cell that is moved and sized with nothing.
			left := min(col+1, maxCol-2)
			top := min(max(row-1, 0), maxRow-4)
			d.objects = append(d.objects, drawn{row: row, col: col, author: c.Author,
				text:   units(strings.ReplaceAll(c.Text, "\r\n", "\n"), 32767),
				anchor: [9]int{3, left, 240, top, 30, left + 2, 240, top + 4, 30}})
		}
	}
	if len(d.objects) > 0xFFFE {
		d.objects = d.objects[:0xFFFE]
		e.lose("xls.drawing", s.name, "", "objects past the 65,534th are not written")
	}
	if len(d.objects) > 0 {
		s.drawing = d
	}
	return nil
}

// pictures reads the anchored images of the sheet's DrawingML part.
func (e *exporter) pictures(s *outSheet, d *sheetDrawing) error {
	n := child(s.root, "drawing")
	if n.IsZero() {
		return nil
	}
	rels, err := s.part.Relationships()
	if err != nil {
		return err
	}
	rel, ok := rels.ByID(relID(n))
	if !ok {
		return nil
	}
	part := rels.Part(rel)
	if part == nil {
		return nil
	}
	root, err := e.parse(part)
	if err != nil {
		return err
	}
	inner, err := part.Relationships()
	if err != nil {
		return err
	}
	for a := range drawing.SheetAnchors(root) {
		pic := a.Child(nsDrawingSheet, "pic")
		if pic.IsZero() {
			if !a.Child(nsDrawingSheet, "graphicFrame").IsZero() {
				e.lose("xls.chart", s.name, "", "charts are not written")
			} else {
				e.lose("xls.drawing", s.name, "", "shapes and groups are not written")
			}
			continue
		}
		fill := pic.Child(nsDrawingSheet, "blipFill").Child(nsDrawingMain, "blip")
		id, ok := fill.Attr(nsRel, "embed")
		if !ok {
			id, ok = fill.Attr(nsStrictRel, "embed")
		}
		target, found := inner.ByID(id)
		if !ok || !found || inner.Part(target) == nil {
			e.lose("xls.picture", s.name, "", "a linked picture is not written")
			continue
		}
		data, err := inner.Part(target).Data()
		if err != nil {
			return err
		}
		index := e.picture(data)
		if index == 0 {
			e.lose("xls.picture", s.name, "", "a picture of a kind the format does not hold is not written")
			continue
		}
		props := pic.Child(nsDrawingSheet, "nvPicPr").Child(nsDrawingSheet, "cNvPr")
		o := drawn{picture: index, name: attr(props, "name"), descr: attr(props, "descr")}
		if o.anchor, ok = e.anchor(s, a, e.media[index-1]); !ok {
			e.lose("xls.picture", s.name, "", "a picture past the grid is not written")
			continue
		}
		d.objects = append(d.objects, o)
	}
	return nil
}

// picture adds an image to the store and returns its number, 0 for a kind the
// store does not take.
func (e *exporter) picture(data []byte) int {
	m := media{uses: 1}
	if c, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		m.emuX, m.emuY = min(c.Width, 1<<16)*9525, min(c.Height, 1<<16)*9525
	}
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG")):
		m.typ, m.inst, m.win, m.data = officeart.BlipPNG, 0x6E0, 6, data
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8}):
		m.typ, m.inst, m.win, m.data = officeart.BlipJPEG, 0x46A, 5, data
	case bytes.HasPrefix(data, []byte("BM")) && len(data) > 14:
		m.typ, m.inst, m.win, m.data = officeart.BlipDIB, 0x7A8, 7, data[14:]
	default:
		return 0
	}
	m.ident = md5.Sum(m.data)
	for i := range e.media {
		if e.media[i].ident == m.ident {
			e.media[i].uses++
			return i + 1
		}
	}
	e.media = append(e.media, m)
	return len(e.media)
}

// sheetSizes gives the widths of columns and heights of rows in EMUs.
func sheetSizes(root markup.Node) *sizes {
	z := &sizes{heights: map[int]int{}}
	for _, c := range children(child(root, "cols"), "col") {
		width := int(max(0, min(attrFloat(c, "width", 0), 255)) * 256)
		for col := max(attrInt(c, "min", 1)-1, 0); col <= min(attrInt(c, "max", 1)-1, maxCol); col++ {
			z.widths[col] = width
		}
	}
	for _, r := range children(child(root, "sheetData"), "row") {
		if attr(r, "ht") != "" {
			z.heights[attrInt(r, "r", 1)-1] = twips(attrFloat(r, "ht", 15))
		}
	}
	return z
}

// anchor converts a DrawingML anchor into the cells and fractions of cells of
// a client anchor.
func (e *exporter) anchor(s *outSheet, a markup.Node, m media) ([9]int, bool) {
	z := sheetSizes(s.root)
	number := func(n markup.Node, name string) int {
		v, _ := strconv.Atoi(strings.TrimSpace(n.Child(nsDrawingSheet, name).Text()))
		return min(max(v, 0), 1<<40)
	}
	corner := func(col, dx, row, dy int) (int, int, int, int) {
		for col < maxCol && dx >= z.column(col) && z.column(col) > 0 {
			dx -= z.column(col)
			col++
		}
		for row < maxRow && dy >= z.row(row) && z.row(row) > 0 {
			dy -= z.row(row)
			row++
		}
		fraction := func(v, whole, parts int) int {
			if whole <= 0 {
				return 0
			}
			return min((v*parts+whole/2)/whole, parts)
		}
		return col, fraction(dx, z.column(col), 1024), row, fraction(dy, z.row(row), 256)
	}
	var out [9]int
	from := a.Child(nsDrawingSheet, "from")
	fc, fx, fr, fy := number(from, "col"), number(from, "colOff"), number(from, "row"), number(from, "rowOff")
	size := a.Child(nsDrawingSheet, "ext")
	cx, cy := m.emuX, m.emuY
	if !size.IsZero() {
		cx, cy = attrInt(size, "cx", cx), attrInt(size, "cy", cy)
	}
	to := a.Child(nsDrawingSheet, "to")
	switch {
	case !to.IsZero():
		out[0] = 0
		switch attr(a, "editAs") {
		case "oneCell":
			out[0] = 2
		case "absolute":
			out[0] = 3
		}
	case !from.IsZero():
		out[0] = 2
	default: // an absolute anchor
		out[0] = 3
		at := a.Child(nsDrawingSheet, "pos")
		fx, fy = attrInt(at, "x", 0), attrInt(at, "y", 0)
	}
	if fc > maxCol || fr > maxRow {
		return out, false
	}
	c1, x1, r1, y1 := corner(fc, fx, fr, fy)
	var c2, x2, r2, y2 int
	if to.IsZero() {
		c2, x2, r2, y2 = corner(c1, z.column(c1)*x1/1024+max(cx, 0), r1, z.row(r1)*y1/256+max(cy, 0))
	} else {
		c2, x2, r2, y2 = corner(min(number(to, "col"), maxCol), number(to, "colOff"), min(number(to, "row"), maxRow), number(to, "rowOff"))
	}
	out = [9]int{out[0], c1, x1, r1, y1, c2, x2, r2, y2}
	return out, true
}

// -- the records of [MS-ODRAW]

func artHeader(b *body, version, instance, typ, length int) {
	b.u16(version|instance<<4, typ)
	b.u32(length)
}

func officeArt(version, instance, typ int, data []byte) body {
	var b body
	artHeader(&b, version, instance, typ, len(data))
	b.bytes(data)
	return b
}

// drawingGroup writes the MsoDrawingGroup record: the shape identifiers and
// the pictures ([MS-ODRAW] 2.2.12, 2.2.20).
func (e *exporter) drawingGroup(r *records) {
	var clusters body
	drawings, shapes, last, top := 0, 0, 0, 1
	for _, s := range e.sheets {
		d := s.drawing
		if d == nil {
			continue
		}
		drawings++
		n := len(d.objects) + 1
		shapes += n
		for i := range d.clusters() {
			clusters.u32(drawings, min(n-1024*i, 1024))
			last = (d.cluster+i)*1024 + min(n-1024*i, 1024)
			top = d.cluster + i + 1
		}
	}
	if drawings == 0 {
		return
	}
	var dgg body
	dgg.u32(last, top, shapes, drawings)
	dgg.bytes(clusters)
	content := officeArt(0, 0, 0xF006, dgg)
	if len(e.media) > 0 {
		var store body
		for _, m := range e.media {
			var blip body
			blip.bytes(m.ident[:])
			blip.u8(0xFF)
			blip.bytes(m.data)
			record := officeArt(0, m.inst, m.typ, blip)
			var entry body
			entry.u8(int(m.win), int(m.win))
			entry.bytes(m.ident[:])
			entry.u16(0xFF)
			entry.u32(len(record), m.uses, 0)
			entry.u8(0, 0, 0, 0)
			entry.bytes(record)
			store.bytes(officeArt(2, int(m.win), officeart.FBSE, entry))
		}
		content.bytes(officeArt(0xF, len(e.media), officeart.BStoreContainer, store))
	}
	r.put(recDrawingGroup, officeArt(0xF, 0, officeart.DggContainer, content))
}

type shapeProperty struct {
	id, value int
	data      []byte // of a complex property
}

func propertyTable(list []shapeProperty) body {
	var table, complex body
	for _, p := range list {
		id, value := p.id, p.value
		if p.data != nil {
			id, value = id|0x8000, len(p.data)
			complex.bytes(p.data)
		}
		table.u16(id)
		table.u32(value)
	}
	table.bytes(complex)
	return officeArt(3, len(list), officeart.FOPT, table)
}

func wideString(s string) []byte {
	var b body
	for _, c := range append(utf16.Encode([]rune(s)), 0) {
		b.u16(int(c))
	}
	return b
}

// shapeContainer is the SpContainer of an object, without the text box record
// that stands in a later MsoDrawing.
func shapeContainer(o *drawn, id int) (container body) {
	kind := shapeTextBox
	props := []shapeProperty{{id: 0x0080, value: id}, {id: 0x00BF, value: 0x00080008},
		{id: 0x0181, value: 0x08000050}, {id: 0x0183, value: 0x08000050}, {id: 0x023F, value: 0x00030003},
		{id: 0x03BF, value: 0x00020002}}
	length := 8 // of the text box record
	if o.picture > 0 {
		kind, length = shapePicture, 0
		props = []shapeProperty{{id: 0x4104, value: o.picture}}
		if o.name != "" {
			props = append(props, shapeProperty{id: 0x0380, data: wideString(o.name)})
		}
		if o.descr != "" {
			props = append(props, shapeProperty{id: 0x0381, data: wideString(o.descr)})
		}
	}
	var fsp body
	fsp.u32(id, 0xA00)
	content := officeArt(2, kind, officeart.FSP, fsp)
	content.bytes(propertyTable(props))
	var anchor body
	anchor.u16(o.anchor[:]...)
	content.bytes(officeArt(0, 0, officeart.ClientAnchor, anchor))
	content.bytes(officeArt(0, 0, officeart.ClientData, nil))
	var b body
	artHeader(&b, 0xF, 0, officeart.SpContainer, len(content)+length)
	b.bytes(content)
	return b
}

// drawingRecords writes the MsoDrawing, Obj, TxO and Note records of a sheet
// ([MS-XLS] 2.1.7.20.5).
func (e *exporter) drawingRecords(r *records, s *outSheet) {
	d := s.drawing
	if d == nil {
		return
	}
	// The drawing's number and clusters follow those of the sheets before it.
	number, cluster := 1, 1
	for _, x := range e.sheets {
		if x == s {
			break
		}
		if x.drawing != nil {
			number++
			cluster += x.drawing.clusters()
		}
	}
	d.cluster = cluster
	first := cluster * 1024

	shapes := make([]body, len(d.objects))
	length := 0
	for i := range d.objects {
		shapes[i] = shapeContainer(&d.objects[i], first+1+i)
		length += len(shapes[i])
		if d.objects[i].picture == 0 {
			length += 8
		}
	}
	var fspgr, fsp body
	fspgr.zero(16)
	fsp.u32(first, 5)
	patriarch := officeArt(1, 0, officeart.FSPGR, fspgr)
	patriarch.bytes(officeArt(2, 0, officeart.FSP, fsp))
	patriarch = officeArt(0xF, 0, officeart.SpContainer, patriarch)
	var dg body
	dg.u32(len(d.objects)+1, first+len(d.objects))
	head := officeArt(0, number, 0xF008, dg)
	var group body
	artHeader(&group, 0xF, 0, officeart.SpgrContainer, len(patriarch)+length)
	var out body
	artHeader(&out, 0xF, 0, officeart.DgContainer, len(head)+len(group)+len(patriarch)+length)
	out.bytes(head)
	out.bytes(group)
	out.bytes(patriarch)

	for i := range d.objects {
		o := &d.objects[i]
		out.bytes(shapes[i])
		r.put(recDrawing, out)
		out = out[:0]
		id := i + 1
		var obj body
		if o.picture > 0 {
			obj.u16(0x15, 0x12, objectPicture, id, 0x6011)
			obj.zero(12)
			obj.u16(0x07, 2, 0xFFFF, 0x08, 2, 1, 0, 0)
			r.put(recObj, obj)
			continue
		}
		obj.u16(0x15, 0x12, objectNote, id, 0x4011)
		obj.zero(12)
		obj.u16(0x0D, 0x16)
		obj.zero(22)
		obj.u16(0, 0)
		r.put(recObj, obj)
		r.put(recDrawing, officeArt(0, 0, officeart.ClientTextbox, nil))
		var txo body
		runs := 0
		if len(o.text) > 0 {
			runs = 16
		}
		txo.u16(0x0212, 0, 0, 0, 0, len(o.text), runs, 0, 0)
		r.put(recTxO, txo)
		if len(o.text) > 0 {
			text := splitter{r: r, typ: recContinue}
			text.b.u8(boolInt(wideChars(o.text)))
			text.chars(o.text)
			text.flush()
			var list body
			list.u16(0, 0, 0, 0, len(o.text), 0, 0, 0)
			r.put(recContinue, list)
		}
	}
	for i := range d.objects {
		o := &d.objects[i]
		if o.picture > 0 {
			continue
		}
		var b body
		b.u16(o.row, o.col, 0, i+1)
		b.long(string(utf16.Decode(units(o.author, 54))))
		b.u8(0)
		r.put(recNote, b)
	}
}
