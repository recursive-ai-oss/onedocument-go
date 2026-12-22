package template

import (
	"encoding/base64"
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/imagehead"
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
	h, ok := imagehead.Read(b)
	return picture{data: b, ext: h.Ext, contentType: h.ContentType, width: h.Width, height: h.Height}, ok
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
