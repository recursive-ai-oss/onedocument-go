package officeart

import (
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/officeart"
)

// Entry is one entry of the picture store (2.2.32).
type Entry struct {
	// Type is the MSOBLIPTYPE of the picture.
	Type int
	// Size is the length of the picture's record.
	Size, RefCount uint32
	UID            [16]byte
	Name           string
	// Delayed says that the picture is not in the drawing group, but at
	// DelayOffset of a separate stream.
	Delayed     bool
	DelayOffset uint32

	blip      Record
	truncated bool
}

// DrawingGroup is what the drawings of one file share (2.2.12).
type DrawingGroup struct {
	// ShapeIDMax is one more than the highest shape identifier in use.
	ShapeIDMax uint32
	// Defaults are the properties a shape has when it does not say.
	Defaults Properties
	// Entries are the picture store. Shapes name a picture by its place,
	// counted from 1.
	Entries []Entry

	delay []byte
	lim   Limits
}

// ReadDrawingGroup reads a drawing group container. delay is the stream that
// holds the pictures the container does not, such as PowerPoint's Pictures, or
// nil. Both are retained.
func ReadDrawingGroup(data, delay []byte, opts ...Option) (*DrawingGroup, []diag.Defect, error) {
	rd := newReader(opts)
	c, err := rd.container(data, officeart.DggContainer, "drawing group container")
	if err != nil {
		return nil, rd.defects, err
	}
	g := &DrawingGroup{delay: delay, lim: rd.lim}
	defaults := map[uint16]Property{}
	for _, r := range c.Children {
		switch {
		case r.Type == fdgg && len(r.Data) >= 4:
			g.ShapeIDMax = le.Uint32(r.Data)
		case r.Type == officeart.BStoreContainer:
			for _, e := range r.Children {
				g.Entries = append(g.Entries, rd.entry(e))
			}
		case isTable(r.Type):
			rd.table(defaults, r)
		}
	}
	g.Defaults = sorted(defaults)
	return g, rd.defects, nil
}

// blipTypes is the MSOBLIPTYPE of each picture record (2.4.1).
var blipTypes = map[int]int{officeart.BlipEMF: 2, officeart.BlipWMF: 3, officeart.BlipPICT: 4,
	officeart.BlipJPEG: 5, officeart.BlipJPEG2: 5, officeart.BlipPNG: 6, officeart.BlipDIB: 7, officeart.BlipTIFF: 0x11}

func (rd *reader) entry(r Record) Entry {
	if r.Type != officeart.FBSE {
		e := Entry{Type: blipTypes[r.Type], Size: uint32(8 + len(r.Data)), RefCount: 1, blip: r}
		if len(r.Data) >= 16 {
			e.UID = [16]byte(r.Data)
		}
		return e
	}
	if len(r.Data) < 36 {
		rd.defect("art.bse-truncated", diag.Repaired, r.Offset, "a picture store entry is cut short")
		return Entry{truncated: true}
	}
	e := Entry{Type: int(r.Data[0]), UID: [16]byte(r.Data[2:]), Size: le.Uint32(r.Data[20:]), RefCount: le.Uint32(r.Data[24:])}
	at := min(36+int(r.Data[33]), len(r.Data))
	e.Name = utf16Text(r.Data[36:at])
	if blip, _, ok := officeart.Next(r.Data[at:]); ok {
		e.blip = Record{Type: blip.Type, Instance: blip.Instance, Version: blip.Version, Offset: r.Offset + 8 + at, Data: blip.Data}
	} else {
		e.Delayed, e.DelayOffset = true, le.Uint32(r.Data[28:])
	}
	return e
}

// Picture is a picture of the store as a file of its own kind.
type Picture struct {
	// Format is "png", "jpeg", "dib", "tiff", "emf", "wmf" or "pict".
	Format, MediaType string
	// Data is the file: a metafile decompressed as it was stored, a DIB with
	// the header of a bitmap file before it.
	Data []byte
	UID  [16]byte
}

var formats = map[int]string{officeart.BlipEMF: "emf", officeart.BlipWMF: "wmf", officeart.BlipPICT: "pict",
	officeart.BlipJPEG: "jpeg", officeart.BlipJPEG2: "jpeg", officeart.BlipPNG: "png", officeart.BlipDIB: "dib",
	officeart.BlipTIFF: "tiff"}

// Picture reads the picture with the index, counted from 1. It is nil, with a
// defect saying why, when there is none to read.
func (g *DrawingGroup) Picture(index int) (*Picture, []diag.Defect) {
	rd := &reader{lim: g.lim}
	fail := func(code string, sev diag.Severity, msg string) (*Picture, []diag.Defect) {
		rd.defect(code, sev, index, msg)
		rd.defects[0].Location = diag.Location{}
		return nil, rd.defects
	}
	if index < 1 || index > len(g.Entries) {
		return fail("art.blip-index", diag.Repaired, "there is no picture with that index")
	}
	e := g.Entries[index-1]
	if e.truncated {
		return fail("art.bse-truncated", diag.Repaired, "the picture's entry is cut short")
	}
	blip := officeart.Record{Type: e.blip.Type, Instance: e.blip.Instance, Version: e.blip.Version, Data: e.blip.Data}
	if e.Delayed {
		ok := uint64(e.DelayOffset) < uint64(len(g.delay))
		if ok {
			blip, _, ok = officeart.Next(g.delay[e.DelayOffset:])
		}
		if !ok {
			return fail("art.blip-missing", diag.Repaired, "the picture is neither in the entry nor in the delay stream")
		}
	}
	invalid := func() (*Picture, []diag.Defect) {
		return fail("art.blip-invalid", diag.Dropped, "the picture is damaged, of an unknown type or compressed in an unknown way")
	}
	if int64(len(blip.Data)) > g.lim.RecordSize {
		return invalid()
	}
	// The compression byte of a metafile header (2.2.31) is deflate or none.
	metafile := blip.Type == officeart.BlipEMF || blip.Type == officeart.BlipWMF || blip.Type == officeart.BlipPICT
	if metafile {
		skip := 16 + 16*(blip.Instance&1)
		if len(blip.Data) < skip+34 || blip.Data[skip+32] != 0 && blip.Data[skip+32] != 0xFE {
			return invalid()
		}
	}
	p, ok, err := officeart.ReadBlip(blip, g.lim.RecordSize)
	if err != nil || !ok {
		return invalid()
	}
	if blip.Type == officeart.BlipPICT {
		p.Data = p.Data[512:] // the header of a PICT file, which is not stored
	}
	return &Picture{Format: formats[blip.Type], MediaType: p.ContentType, Data: p.Data, UID: [16]byte(blip.Data)}, nil
}
