package biff

import (
	"bytes"
	"errors"
	"fmt"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/ole"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// Bits of FtPioGrbit ([MS-XLS] 2.5.151).
const (
	pioDDE     = 0x02
	pioControl = 0x10
	pioStream  = 0x20 // the data is in the control stream, not in a storage
)

// maxObjects bounds the embedded objects of one workbook.
const maxObjects = 1024

// storageNumber reads the number that names an object's storage from an
// FtPictFmla (2.5.150): it follows a formula that is a PtgTbl.
func storageNumber(b []byte) (uint32, bool) {
	if len(b) < 9 || le.Uint16(b[2:])&0x7FFF == 0 || b[8] != 0x02 {
		return 0, false
	}
	at := 2 + int(le.Uint16(b))
	if at+4 > len(b) {
		return 0, false
	}
	return le.Uint32(b[at:]), true
}

type embedded struct {
	sheet         *sheet
	at            spreadsheet.Ref
	width, height int64
	object        ole.Embedding
}

// readObjects takes the embedded objects of the worksheets out of their
// storages (2.1.7.5). The shape of an object that is taken is marked, so that
// its picture is not written a second time.
func (b *book) readObjects() ([]embedded, error) {
	var (
		out   []embedded
		file  *ole.File
		taken = map[uint32]bool{}
		total int64
	)
	left := func() {
		b.lose("xls.embedded-object", "a linked object, a control or an object that cannot be read is left out; its picture is kept")
	}
	for _, s := range b.sheets {
		var shapes []shape
		// Made once for the sheet: it takes a look at every row, and a sheet
		// may hold many objects.
		var z *sizes
		for i := range s.shapes {
			o := &s.shapes[i]
			if !o.formula {
				continue
			}
			if shapes == nil {
				shapes = clientShapes(s.drawing)
			}
			if !o.stored || o.flags&(pioDDE|pioControl|pioStream) != 0 || s.kind != kindWorksheet || b.src.raw == nil ||
				i >= len(shapes) || len(shapes[i].anchor) < 18 || taken[o.storage] || len(out) >= maxObjects {
				left()
				continue
			}
			if file == nil {
				var err error
				if file, err = ole.Open(b.src.raw, b.src.size, ole.WithLimits(b.lim)); err != nil {
					return nil, err
				}
			}
			data, progID, err := objectData(file, fmt.Sprintf("MBD%08X", o.storage))
			if errors.Is(err, diag.ErrLimit) {
				return nil, err
			}
			if err != nil {
				left()
				continue
			}
			if total += int64(len(data)); total > b.lim.MaxTotalSize {
				return nil, &diag.LimitError{Limit: "MaxTotalSize", Max: b.lim.MaxTotalSize}
			}
			e := embedded{sheet: s, object: ole.Embedding{ProgID: progID, Data: data}}
			sh := shapes[i]
			if n := int(sh.shape.Value(propBlip, 0)); n >= 1 && n <= len(b.blips) && b.blips[n-1].ok && b.blips[n-1].Extension != "pict" {
				e.object.Preview = b.blips[n-1].Data
			} else {
				b.lose("xls.embedded-object-preview", "an object without a usable picture is shown as a grey box")
			}
			if sh.shape.String(propName) != "" {
				b.lose("xls.embedded-object-name", "the names of embedded objects are not carried over")
			}
			if z == nil {
				z = s.sizes()
			}
			e.place(b, z, sh.anchor)
			o.taken, taken[o.storage] = true, true
			out = append(out, e)
		}
	}
	return out, nil
}

// objectData copies an object's storage into a compound file of its own.
func objectData(file *ole.File, path string) ([]byte, string, error) {
	o, err := file.ObjectStorage(path)
	if err != nil {
		return nil, "", err
	}
	progID := o.Info().ProgID
	if progID == "" {
		progID = "Package"
	}
	c, err := o.Compound()
	if err != nil {
		return nil, "", err
	}
	var w bytes.Buffer
	if _, err := c.WriteTo(&w); err != nil {
		return nil, "", err
	}
	return w.Bytes(), progID, nil
}

// place sets the cell and size of an object from its anchor: flags, then the
// column, offset, row and offset of two corners, offsets in 1024ths of the
// column and 256ths of the row.
func (e *embedded) place(b *book, z *sizes, anchor []byte) {
	var a [9]int
	for i := range a {
		a[i] = int(le.Uint16(anchor[2*i:]))
	}
	col, row := min(a[1], maxCol), a[3]
	// The far corner is not before the near one in a sound file.
	left, top := z.offset(col, row)
	right, bottom := z.offset(min(a[5], maxCol), a[7])
	e.width = max(right-left, 0)
	e.width += int64(z.column(min(a[5], maxCol))*min(a[6], 1024)/1024) - int64(z.column(col)*min(a[2], 1024)/1024)
	e.height = max(bottom-top, 0)
	e.height += int64(z.row(a[7])*min(a[8], 256)/256) - int64(z.row(row)*min(a[4], 256)/256)
	e.width, e.height = max(e.width, 0), max(e.height, 0)
	if a[2] != 0 || a[4] != 0 {
		b.loss.Add("xls.embedded-object-position", diag.Approximated, diag.Location{},
			"an embedded object begins at the corner of its first cell")
	}
	e.at = spreadsheet.Ref{Column: col + 1, Row: row + 1}
}

// addObjects puts the objects into the finished workbook.
func addObjects(w *spreadsheet.Workbook, objects []embedded) error {
	for _, e := range objects {
		s := w.Sheet(e.sheet.name)
		if s == nil {
			return formatError("xls.embedded-object", "the sheet of an object is missing")
		}
		if err := s.AddObject(e.at, e.object, drawing.EMU(e.width), drawing.EMU(e.height)); err != nil {
			return err
		}
	}
	return nil
}
