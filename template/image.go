package template

import (
	"encoding/base64"
	"encoding/binary"
	"math"
	"strconv"
	"strings"
)

const emuPerInch = 914400

// maxEMU keeps a size within what the formats can state.
const maxEMU = 27_273_042_316_900

// parseLength reads a picture size in EMUs: a number is pixels at 96 to the
// inch, and may have one of the units px, pt, in, cm, mm and emu.
func parseLength(s string) (float64, bool) {
	scale := float64(emuPerInch / 96)
	for _, u := range []struct {
		suffix string
		emu    float64
	}{{"emu", 1}, {"px", emuPerInch / 96}, {"pt", emuPerInch / 72}, {"in", emuPerInch}, {"cm", 360000}, {"mm", 36000}} {
		if n, ok := strings.CutSuffix(s, u.suffix); ok {
			s, scale = n, u.emu
			break
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	f *= scale
	if err != nil || !(f >= 1 && f <= maxEMU) {
		return 0, false
	}
	return f, true
}

// pictureData takes bytes, base64 text or a data URI.
func pictureData(v value) []byte {
	if v.kind == vBytes {
		return v.b
	}
	if v.kind != vText {
		return nil
	}
	s := v.str
	if rest, ok := strings.CutPrefix(s, "data:"); ok {
		head, data, ok := strings.Cut(rest, ",")
		if !ok || !strings.HasSuffix(head, ";base64") {
			return nil
		}
		s = data
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return nil
	}
	return b
}

// picture is an image as its header describes it.
type picture struct {
	data             []byte
	ext, contentType string
	width, height    int // in pixels
}

// sniffPicture reads the header of a PNG, JPEG, GIF or BMP image, which is not
// decoded.
func sniffPicture(b []byte) (picture, bool) {
	be, le := binary.BigEndian, binary.LittleEndian
	p := picture{data: b}
	switch {
	case len(b) >= 24 && string(b[:8]) == "\x89PNG\r\n\x1a\n" && string(b[12:16]) == "IHDR":
		p.ext, p.contentType, p.width, p.height = "png", "image/png", int(be.Uint32(b[16:])), int(be.Uint32(b[20:]))
	case len(b) >= 10 && (string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a"):
		p.ext, p.contentType, p.width, p.height = "gif", "image/gif", int(le.Uint16(b[6:])), int(le.Uint16(b[8:]))
	case len(b) >= 26 && string(b[:2]) == "BM":
		p.ext, p.contentType = "bmp", "image/bmp"
		if le.Uint32(b[14:]) == 12 {
			p.width, p.height = int(le.Uint16(b[18:])), int(le.Uint16(b[20:]))
		} else {
			h := int(int32(le.Uint32(b[22:])))
			p.width, p.height = int(int32(le.Uint32(b[18:]))), max(h, -h)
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
				p.ext, p.contentType = "jpeg", "image/jpeg"
				p.width, p.height = int(be.Uint16(b[i+7:])), int(be.Uint16(b[i+5:]))
			}
			if p.ext != "" {
				break
			}
			i += 2 + int(be.Uint16(b[i+2:]))
		}
	}
	return p, p.width > 0 && p.height > 0
}

// size applies the width, height and fit options.
func (p picture) size(opts map[string]string) (cx, cy int64) {
	w, _ := parseLength(opts["width"])
	h, _ := parseLength(opts["height"])
	nw, nh := float64(p.width)*(emuPerInch/96), float64(p.height)*(emuPerInch/96)
	switch {
	case w == 0 && h == 0:
		w, h = nw, nh
		if limit := float64(6 * emuPerInch); w > limit {
			w, h = limit, nh*limit/nw
		}
	case w == 0:
		w = h * nw / nh
	case h == 0:
		h = w * nh / nw
	case opts["fit"] != "stretch":
		if w*nh < h*nw {
			h = w * nh / nw
		} else {
			w = h * nw / nh
		}
	}
	emu := func(f float64) int64 { return int64(math.Round(min(max(f, 1), maxEMU))) }
	return emu(w), emu(h)
}
