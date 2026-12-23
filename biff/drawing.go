package biff

import (
	"strconv"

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
	// Of the common properties: the flags, and whether a macro is assigned.
	cmo   int
	macro bool
	// Of the TxO record: that there is one, the alignment of the text and its
	// direction, and the tokens of the cell it shows.
	hasText             bool
	align, anchor, turn int
	link                []byte
	// Of an object with a formula: its flags, and the number of its storage.
	formula, stored, taken bool
	flags                  int
	storage                uint32
}

// The object types of the cmo structure (2.5.143).
const (
	objectGroup   = 0x00
	objectText    = 0x06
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
func (sb *sheetBuilder) object(r rec, f *fields) error {
	if sb.b.version < 8 {
		sb.b.lose("xls.drawing", "drawings of files before Excel 97 are left out")
		return nil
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
			o.kind, o.id, o.cmo = data.u16(), data.u16(), data.u16()
		case 0x04: // the macro of the object (2.5.148)
			o.macro = size > 2
		case 0x08:
			o.flags = data.u16()
		case 0x09: // a formula names the storage of an embedded object
			o.formula = true
			o.storage, o.stored = storageNumber(data.b)
		}
	}
	if len(sb.s.shapes) < maxItems {
		sb.s.shapes = append(sb.s.shapes, o)
	}
	// What continues the record is more of the drawing, but for the items of
	// a long list.
	for _, more := range r.continued {
		if o.kind == objectList && (len(more) < 8 || more[3]&0xF0 != 0xF0) {
			break
		}
		if err := sb.drawingData(more); err != nil {
			return err
		}
	}
	return nil
}

// drawingData adds to the records of the sheet's drawing, which stand in
// MsoDrawing records and in records that continue others.
func (sb *sheetBuilder) drawingData(data []byte) error {
	if int64(len(sb.s.drawing))+int64(len(data)) > sb.b.lim.MaxPartSize {
		return sb.b.count(sb.b.lim.MaxCells + 1)
	}
	sb.s.drawing = append(sb.s.drawing, data...)
	return nil
}

// textObject reads a TxO record (2.4.329): how the text stands, the cell it
// shows, and in the Continue records the characters and their formatting.
func (sb *sheetBuilder) textObject(r rec) error {
	n := len(sb.s.shapes)
	if n == 0 || len(r.data) < 14 {
		return nil
	}
	o := &sb.s.shapes[n-1]
	flags := int(le.Uint16(r.data))
	o.hasText, o.align, o.anchor, o.turn = true, flags>>1&7, flags>>4&7, int(le.Uint16(r.data[2:]))
	// An ObjFmla: its size, the size of the tokens, four unused bytes and
	// the tokens (2.5.187, 2.5.198.56).
	if len(r.data) >= 24 && le.Uint16(r.data[16:]) >= 6 {
		if size := int(le.Uint16(r.data[18:]) & 0x7FFF); size <= len(r.data)-24 {
			o.link = r.data[24 : 24+size]
		}
	}
	chars, size := int(le.Uint16(r.data[10:])), int(le.Uint16(r.data[12:]))
	f := fields{next: r.continued}
	if chars > 0 && f.advance() {
		wide := f.u8()&1 != 0
		text := richString{text: f.chars(chars, wide)}
		// Eight bytes for each run; the last one only marks the end.
		runs := fields{b: f.take(min(size, f.left()))}
		for i := 0; i+1 < size/8 && runs.left() >= 8; i++ {
			text.runs = append(text.runs, formatRun{runs.u16(), runs.u16()})
			runs.skip(4)
		}
		if f.bad {
			sb.b.defect("xls.text-box", "the text of a note or text box is cut short")
		}
		o.text = text
	}
	// The records after those of the text continue the drawing.
	for _, more := range f.next {
		if err := sb.drawingData(more); err != nil {
			return err
		}
	}
	return nil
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

// The shape properties of a picture ([MS-ODRAW] 2.3.23).
const (
	propBlip        = 0x0104
	propName        = 0x0380
	propDescription = 0x0381
)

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
	// Of columns and rows that have no size of their own; zero for the usual
	// ones.
	width, height int
	// Of offset: the left edge of each column, the rows of their own height
	// in order, and what they add to rows of the common height.
	lefts, extra []int64
	custom       []int
}

func (s *sheet) sizes() *sizes {
	z := &sizes{heights: map[int]int{}}
	for i := 0; i+1 < len(s.format); i += 2 {
		v, err := strconv.ParseFloat(s.format[i+1], 64)
		switch {
		case err != nil:
		case s.format[i] == "defaultRowHeight":
			z.height = twips(v)
		case s.format[i] == "defaultColWidth":
			z.width = int(max(0, min(v, 255)) * 256)
		}
	}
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
	if z.width > 0 {
		width = float64(z.width) / 256
	}
	if col <= maxCol && z.widths[col] > 0 {
		width = float64(z.widths[col]) / 256
	}
	return int(width*7+0.5) * 9525
}

// common is the height of the rows that have none of their own, in twips.
func (z *sizes) common() int {
	if z.height > 0 {
		return z.height
	}
	return defaultRowTwips
}

// defaultRowTwips is the height of a row that has none of its own.
const defaultRowTwips = 255

func (z *sizes) row(row int) int {
	height, ok := z.heights[row]
	if !ok {
		height = z.common()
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
