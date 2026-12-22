package biff

import (
	"recursiveai.org/go/onedocument/internal/officeart"
)

// note is a Note record: the cell a note is on and the object that holds its
// text ([MS-XLS] 2.4.179).
type note struct {
	at     pos
	shown  bool
	id     int
	author string
	text   richString
}

// object is an Obj record with the text of the TxO record that follows it.
type object struct {
	id, kind int
	text     richString
	// Of an object with a formula: its flags, and the number of its storage.
	formula, stored, taken bool
	flags                  int
	storage                uint32
}

// The object types of the cmo structure (2.5.143).
const (
	objectGroup   = 0x00
	objectChart   = 0x05
	objectPicture = 0x08
	objectList    = 0x14
	objectNote    = 0x19
)

func (sb *sheetBuilder) note(f *fields) {
	b, s := sb.b, sb.s
	row, col := f.u16(), f.u16()
	if b.version < 8 {
		// The text stands in the record, and in more records when long.
		n := f.u16()
		text := utf16Of(b.decode(f.take(min(n, f.left()))))
		if row == 0xFFFF {
			if i := len(s.notes) - 1; i >= 0 && len(s.notes[i].text.text) < 1<<16 {
				s.notes[i].text.text = append(s.notes[i].text.text, text...)
			}
			return
		}
		if col <= maxCol && len(s.notes) < maxItems {
			s.notes = append(s.notes, note{at: pos{row, col}, text: richString{text: text}})
		}
		return
	}
	flags, id := f.u16(), f.u16()
	author := b.str(f, 2)
	if !f.bad && col <= maxCol && len(s.notes) < maxItems {
		s.notes = append(s.notes, note{at: pos{row, col}, shown: flags&2 != 0, id: id, author: author})
	}
}

// object reads an Obj record (2.4.181), a list of parts.
func (sb *sheetBuilder) object(f *fields) {
	if sb.b.version < 8 {
		sb.b.lose("xls.drawing", "drawings of files before Excel 97 are left out")
		return
	}
	o := object{kind: -1}
	for f.left() >= 4 {
		part, size := f.u16(), f.u16()
		if part == 0 {
			break
		}
		data := fields{b: f.take(min(size, f.left()))}
		switch part {
		case 0x15:
			o.kind, o.id = data.u16(), data.u16()
		case 0x08:
			o.flags = data.u16()
		case 0x09: // a formula names the storage of an embedded object
			o.formula = true
			o.storage, o.stored = storageNumber(data.b)
		}
	}
	switch o.kind {
	case objectGroup, objectChart, objectPicture, objectList, objectNote:
	default:
		sb.b.lose("xls.shape", "shapes, text boxes and controls are left out")
	}
	if len(sb.s.shapes) < maxItems {
		sb.s.shapes = append(sb.s.shapes, o)
	}
}

// textObject reads the text of a TxO record (2.4.329): the characters and then
// their formatting, in the Continue records.
func (sb *sheetBuilder) textObject(r rec) {
	n := len(sb.s.shapes)
	if n == 0 || len(r.data) < 14 || len(r.continued) == 0 {
		return
	}
	chars, size := int(le.Uint16(r.data[10:])), int(le.Uint16(r.data[12:]))
	if chars == 0 {
		return
	}
	f := fields{b: r.continued[0], next: r.continued[1:]}
	wide := f.u8()&1 != 0
	text := richString{text: f.chars(chars, wide)}
	// Eight bytes for each run; the last one only marks the end.
	for i := 0; i+1 < size/8 && f.left() >= 8 && !f.bad; i++ {
		text.runs = append(text.runs, formatRun{f.u16(), f.u16()})
		f.skip(4)
	}
	if f.bad {
		sb.b.defect("xls.text-box", "the text of a note or text box is cut short")
	}
	sb.s.shapes[n-1].text = text
}

type blip struct {
	officeart.Picture
	ok bool
}

// readBlips reads the picture store of the drawing group ([MS-ODRAW] 2.2.20),
// whose pictures shapes name by their place in it.
func (b *book) readBlips() error {
	for r := range officeart.Records(b.drawGroup) {
		if r.Type != officeart.DggContainer {
			continue
		}
		store, ok := officeart.Child(r.Data, officeart.BStoreContainer)
		if !ok {
			continue
		}
		budget := b.lim.MaxPartSize
		for entry := range officeart.Records(store.Data) {
			if len(b.blips) >= b.lim.MaxParts {
				break
			}
			var p blip
			if e := officeart.Entry(entry); e.Embedded {
				picture, ok, err := officeart.ReadBlip(e.Blip, budget)
				if err != nil {
					return err
				}
				if ok {
					budget -= int64(len(picture.Data))
					p = blip{picture, true}
				}
			}
			b.blips = append(b.blips, p)
		}
	}
	return nil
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
	var walk func(b []byte, depth int)
	walk = func(b []byte, depth int) {
		for r := range officeart.Records(b) {
			switch r.Type {
			case officeart.DgContainer, officeart.SpgrContainer:
				if depth < 32 {
					walk(r.Data, depth+1)
				}
			case officeart.SpContainer:
				if _, ok := officeart.Child(r.Data, officeart.ClientData); !ok || len(out) >= maxItems {
					continue
				}
				s := shape{shape: officeart.ReadShape(r.Data)}
				if a, ok := officeart.Child(r.Data, officeart.ClientAnchor); ok {
					s.anchor = a.Data
				}
				out = append(out, s)
			}
		}
	}
	walk(data, 0)
	return out
}

// The shape properties of a picture ([MS-ODRAW] 2.3.23).
const (
	propBlip        = 0x0104
	propName        = 0x0380
	propDescription = 0x0381
)

// drawingPart writes the pictures of a sheet as a DrawingML drawing and
// returns the pictures it shows, in the order of their relationships.
func (b *book) drawingPart(s *sheet) (data []byte, pictures []int) {
	var w xmlWriter
	shapes := clientShapes(s.drawing)
	relation := map[int]int{}
	sizes := s.sizes()
	for i, sh := range shapes {
		if i >= len(s.shapes) || s.shapes[i].kind != objectPicture || s.shapes[i].taken {
			continue
		}
		index := int(sh.shape.Value(propBlip, 0))
		if index < 1 || index > len(b.blips) || !b.blips[index-1].ok || len(sh.anchor) < 18 {
			b.lose("xls.picture", "a picture that cannot be read is left out")
			continue
		}
		rel, ok := relation[index]
		if !ok {
			pictures = append(pictures, index-1)
			rel = len(pictures)
			relation[index] = rel
		}
		var a [9]int // flags, then column, offset, row, offset of two corners
		for j := range a {
			a[j] = int(le.Uint16(sh.anchor[2*j:]))
		}
		marker := func(name string, col, dx, row, dy int) {
			// Offsets are in 1024ths of the column and 256ths of the row.
			width, height := sizes.column(col), sizes.row(row)
			w.open("xdr:" + name)
			w.elem("xdr:col", itoa(min(col, maxCol)))
			w.elem("xdr:colOff", itoa(width*min(dx, 1024)/1024))
			w.elem("xdr:row", itoa(row))
			w.elem("xdr:rowOff", itoa(height*min(dy, 256)/256))
			w.close("xdr:" + name)
		}
		editAs := ""
		switch a[0] & 3 {
		case 2:
			editAs = "oneCell"
		case 3:
			editAs = "absolute"
		}
		w.open("xdr:twoCellAnchor", "editAs", editAs)
		marker("from", a[1], a[2], a[3], a[4])
		marker("to", a[5], a[6], a[7], a[8])
		name := sh.shape.String(propName)
		if name == "" {
			name = "Picture " + itoa(i+1)
		}
		w.open("xdr:pic")
		w.open("xdr:nvPicPr")
		w.tag("xdr:cNvPr", []string{"id", itoa(i + 2), "name", name, "descr", sh.shape.String(propDescription)})
		w.b = append(w.b, `/><xdr:cNvPicPr/></xdr:nvPicPr><xdr:blipFill><a:blip r:embed="rId`...)
		w.b = append(w.b, itoa(rel)...)
		w.b = append(w.b, `"/><a:stretch><a:fillRect/></a:stretch></xdr:blipFill>`+
			`<xdr:spPr><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></xdr:spPr></xdr:pic><xdr:clientData/></xdr:twoCellAnchor>`...)
	}
	if len(pictures) == 0 {
		return nil, nil
	}
	return drawingDocument(w.b), pictures
}

func drawingDocument(content []byte) []byte {
	out := []byte(xmlHeader + `<xdr:wsDr xmlns:xdr="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing"` +
		` xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="` + nsRel + `">`)
	return append(append(out, content...), "</xdr:wsDr>"...)
}

// sizes gives the widths of columns and heights of rows in EMUs, for offsets
// within a cell.
type sizes struct {
	widths  [maxCol + 1]int // in 256ths of a character
	heights map[int]int     // in twips
}

func (s *sheet) sizes() *sizes {
	z := &sizes{heights: map[int]int{}}
	for _, c := range s.cols {
		for col := c.first; col <= c.last; col++ {
			z.widths[col] = c.width
		}
	}
	for _, r := range s.rows {
		if r.height&0x8000 == 0 {
			z.heights[r.row] = r.height
		}
	}
	return z
}

func (z *sizes) column(col int) int {
	width := 8.43 + 0.71
	if col <= maxCol && z.widths[col] > 0 {
		width = float64(z.widths[col]) / 256
	}
	return int(width*7+0.5) * 9525
}

func (z *sizes) row(row int) int {
	height, ok := z.heights[row]
	if !ok {
		height = 255
	}
	return height * 635
}

// noteTexts gives each note of the sheet the text of its object.
func (s *sheet) noteTexts() {
	texts := map[int]richString{}
	for _, o := range s.shapes {
		if o.kind == objectNote {
			texts[o.id] = o.text
		}
	}
	for i := range s.notes {
		if s.notes[i].id != 0 {
			s.notes[i].text = texts[s.notes[i].id]
		}
	}
}
