package officeart

import "recursiveai.org/go/onedocument/internal/zipio"

// Picture is the content of a blip record (2.2.23 to 2.2.31), as a file of its
// own kind.
type Picture struct {
	Data        []byte
	ContentType string
	Extension   string
}

// ReadBlip reads a blip record. maxSize bounds what a compressed metafile may
// expand to. ok is false for a record that is not a picture or cannot be read.
func ReadBlip(r Record, maxSize int64) (p Picture, ok bool, err error) {
	switch r.Type {
	case BlipEMF:
		p = Picture{ContentType: "image/x-emf", Extension: "emf"}
	case BlipWMF:
		p = Picture{ContentType: "image/x-wmf", Extension: "wmf"}
	case BlipPICT:
		p = Picture{ContentType: "image/x-pict", Extension: "pict"}
	case BlipJPEG, BlipJPEG2:
		p = Picture{ContentType: "image/jpeg", Extension: "jpeg"}
	case BlipPNG:
		p = Picture{ContentType: "image/png", Extension: "png"}
	case BlipDIB:
		p = Picture{ContentType: "image/bmp", Extension: "bmp"}
	case BlipTIFF:
		p = Picture{ContentType: "image/tiff", Extension: "tiff"}
	default:
		return p, false, nil
	}
	// The instance says whether a second unique identifier follows the first:
	// it is the odd instance of each pair.
	skip := 16
	if r.Instance&1 != 0 {
		skip = 32
	}
	switch r.Type {
	case BlipEMF, BlipWMF, BlipPICT:
		// OfficeArtMetafileHeader (2.2.31).
		if len(r.Data) < skip+34 {
			return p, false, nil
		}
		head, data := r.Data[skip:skip+34], r.Data[skip+34:]
		if head[32] == 0 { // deflated
			size := int64(le.Uint32(head))
			if size > maxSize {
				return p, false, nil
			}
			data, err = zipio.InflateZlib(data, maxSize)
			if err != nil {
				return p, false, err
			}
		}
		if r.Type == BlipPICT {
			// A PICT file starts with 512 bytes that say nothing.
			data = append(make([]byte, 512), data...)
		}
		p.Data = data
	default:
		if len(r.Data) < skip+1 {
			return p, false, nil
		}
		p.Data = r.Data[skip+1:]
		if r.Type == BlipDIB {
			if p.Data, ok = bitmapFile(p.Data); !ok {
				return p, false, nil
			}
		}
	}
	return p, len(p.Data) > 0, nil
}

// bitmapFile puts the file header before a device independent bitmap.
func bitmapFile(dib []byte) ([]byte, bool) {
	if len(dib) < 12 {
		return nil, false
	}
	header := int(le.Uint32(dib))
	var bits, colors, entry int
	switch {
	case header == 12:
		bits, entry = int(le.Uint16(dib[10:])), 3
	case header >= 40 && len(dib) >= 40:
		bits, colors, entry = int(le.Uint16(dib[14:])), int(le.Uint32(dib[32:])), 4
		if header == 40 && le.Uint32(dib[16:]) == 3 { // BI_BITFIELDS
			header += 12
		}
	default:
		return nil, false
	}
	if colors == 0 && bits <= 8 {
		colors = 1 << bits
	}
	if colors < 0 || colors > 1<<16 || header < 0 || header+colors*entry > len(dib) {
		return nil, false
	}
	out := make([]byte, 14, 14+len(dib))
	out[0], out[1] = 'B', 'M'
	le.PutUint32(out[2:], uint32(14+len(dib)))
	le.PutUint32(out[10:], uint32(14+header+colors*entry))
	return append(out, dib...), true
}

// StoreEntry is one entry of the picture store: a FBSE record (2.2.32) or a
// blip that stands in the store by itself.
type StoreEntry struct {
	// Blip is the record of the picture, when the entry holds it.
	Blip Record
	// Embedded says that Blip is set; otherwise the picture is at Offset in the
	// delay stream.
	Embedded bool
	Offset   uint32
	Size     uint32
}

// Entry reads a record of the store.
func Entry(r Record) StoreEntry {
	if r.Type != FBSE {
		return StoreEntry{Blip: r, Embedded: true}
	}
	if len(r.Data) < 36 {
		return StoreEntry{Offset: 0xFFFFFFFF}
	}
	e := StoreEntry{Size: le.Uint32(r.Data[20:]), Offset: le.Uint32(r.Data[28:])}
	at := 36 + int(r.Data[33])
	if at < len(r.Data) {
		if blip, _, ok := Next(r.Data[at:]); ok {
			e.Blip, e.Embedded = blip, true
		}
	}
	return e
}
