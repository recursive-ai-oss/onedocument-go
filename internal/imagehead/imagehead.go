// Package imagehead reads the kind and size of an image from its header,
// without decoding it.
package imagehead

import "encoding/binary"

// Info describes an image.
type Info struct {
	Ext, ContentType string
	Width, Height    int // in pixels
}

// Read reads the header of a PNG, JPEG, GIF or BMP image.
func Read(b []byte) (Info, bool) {
	be, le := binary.BigEndian, binary.LittleEndian
	var p Info
	switch {
	case len(b) >= 24 && string(b[:8]) == "\x89PNG\r\n\x1a\n" && string(b[12:16]) == "IHDR":
		p = Info{"png", "image/png", int(be.Uint32(b[16:])), int(be.Uint32(b[20:]))}
	case len(b) >= 10 && (string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a"):
		p = Info{"gif", "image/gif", int(le.Uint16(b[6:])), int(le.Uint16(b[8:]))}
	case len(b) >= 26 && string(b[:2]) == "BM":
		p.Ext, p.ContentType = "bmp", "image/bmp"
		if le.Uint32(b[14:]) == 12 {
			p.Width, p.Height = int(le.Uint16(b[18:])), int(le.Uint16(b[20:]))
		} else {
			h := int(int32(le.Uint32(b[22:])))
			p.Width, p.Height = int(int32(le.Uint32(b[18:]))), max(h, -h)
		}
	case len(b) >= 4 && b[0] == 0xff && b[1] == 0xd8:
		// The size is in the start-of-frame segment (ITU-T T.81, B.2.2).
		for i := 2; i+9 < len(b) && b[i] == 0xff; {
			m := b[i+1]
			switch {
			case m == 0xff:
				i++
				continue
			case m == 0x01 || m >= 0xd0 && m <= 0xd8:
				i += 2
				continue
			case m >= 0xc0 && m <= 0xcf && m != 0xc4 && m != 0xc8 && m != 0xcc:
				p = Info{"jpeg", "image/jpeg", int(be.Uint16(b[i+7:])), int(be.Uint16(b[i+5:]))}
			}
			if p.Ext != "" {
				break
			}
			i += 2 + int(be.Uint16(b[i+2:]))
		}
	}
	return p, p.Width > 0 && p.Height > 0
}
