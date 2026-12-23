package eot

import (
	"encoding/binary"
	"math"
	"slices"
)

var be = binary.BigEndian

// reader takes values from the front of a stream; bad is set past its end.
type reader struct {
	data []byte
	bad  bool
}

func (r *reader) take(n int) []byte {
	if n < 0 || n > len(r.data) {
		r.bad, r.data = true, nil
		return make([]byte, max(0, min(n, 8)))
	}
	v := r.data[:n]
	r.data = r.data[n:]
	return v
}

func (r *reader) byte() int   { return int(r.take(1)[0]) }
func (r *reader) uint16() int { return int(be.Uint16(r.take(2))) }
func (r *reader) int16() int  { return int(int16(be.Uint16(r.take(2)))) }

// short255 reads the 255USHORT type of the format.
func (r *reader) short255() int {
	switch c := r.byte(); c {
	case 253:
		return r.uint16()
	case 254:
		return r.byte() + 506
	case 255:
		return r.byte() + 253
	default:
		return c
	}
}

func appendInt16(b []byte, v ...int) []byte {
	for _, x := range v {
		b = be.AppendUint16(b, uint16(x))
	}
	return b
}

// glyph reads one glyph of the compact format and appends it as the glyf table
// has it, without instructions.
func (r *reader) glyph(out []byte) []byte {
	contours := r.int16()
	if contours == 0 {
		return out
	}
	if contours < 0 {
		out = appendInt16(out, -1)
		out = append(out, r.take(8)...)
		instructions := false
		for {
			flags := r.uint16()
			instructions = instructions || flags&0x0100 != 0
			n := 2 + 2 // the glyph and two byte arguments
			if flags&0x0001 != 0 {
				n += 2
			}
			switch {
			case flags&0x0008 != 0:
				n += 2
			case flags&0x0040 != 0:
				n += 4
			case flags&0x0080 != 0:
				n += 8
			}
			out = appendInt16(out, flags&^0x0100)
			out = append(out, r.take(n)...)
			if flags&0x0020 == 0 || r.bad {
				break
			}
		}
		if instructions {
			r.short255()
			r.short255()
		}
		return out
	}
	var box []int
	if contours == 0x7fff {
		contours = r.int16()
		box = []int{r.int16(), r.int16(), r.int16(), r.int16()}
		if contours <= 0 {
			r.bad = true
			return out
		}
	}
	ends := make([]int, contours)
	last := 0
	for i := range ends {
		last += r.short255()
		ends[i] = last
		if last > math.MaxUint16 || r.bad {
			r.bad = true
			return out
		}
	}
	flags := r.take(last + 1)
	if r.bad {
		return out
	}
	xs, ys := make([]int, len(flags)), make([]int, len(flags))
	x, y := 0, 0
	minX, minY, maxX, maxY := math.MaxInt, math.MaxInt, math.MinInt, math.MinInt
	for i, f := range flags {
		xs[i], ys[i] = r.triplet(int(f & 0x7f))
		x, y = int(int16(x+xs[i])), int(int16(y+ys[i]))
		minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
	}
	// The lengths of the instructions that the other blocks hold.
	r.short255()
	r.short255()
	if box == nil {
		box = []int{minX, minY, maxX, maxY}
	}
	out = appendInt16(out, contours)
	out = appendInt16(out, box...)
	out = appendInt16(out, ends...)
	out = appendInt16(out, 0)
	for _, f := range flags {
		// The top bit marks a point off the curve.
		out = append(out, 1-f>>7)
	}
	out = appendInt16(out, xs...)
	return appendInt16(out, ys...)
}

// triplet reads the step to a point, whose form the index says.
func (r *reader) triplet(i int) (dx, dy int) {
	sign := func(v int, positive bool) int {
		if positive {
			return v
		}
		return -v
	}
	switch {
	case i < 10:
		return 0, sign(256*(i/2)+r.byte(), i&1 != 0)
	case i < 20:
		return sign(256*((i-10)/2)+r.byte(), i&1 != 0), 0
	case i < 84:
		b, v := i-20, r.byte()
		dx, dy = 1+16*(b/16)+v>>4, 1+16*(b%16/4)+v&15
	case i < 120:
		b := i - 84
		dx, dy = 1+256*(b/12)+r.byte(), 1+256*(b%12/4)
		dy += r.byte()
	case i < 124:
		v := r.take(3)
		dx, dy = int(v[0])<<4|int(v[1])>>4, int(v[1]&15)<<8|int(v[2])
	default:
		dx, dy = r.uint16(), r.uint16()
	}
	return sign(dx, i&1 != 0), sign(dy, i&2 != 0)
}

type table struct {
	tag  string
	data []byte
}

// rebuild writes the TrueType font of the first block: its tables as they are,
// but for the outlines, which are expanded and indexed again.
func rebuild(ctf []byte) ([]byte, error) {
	if len(ctf) < 12 {
		return nil, errDamaged
	}
	count := int(be.Uint16(ctf[4:]))
	if count == 0 || count > 256 || len(ctf) < 12+16*count {
		return nil, errDamaged
	}
	var tables []table
	found := map[string][]byte{}
	total := 0
	var glyphs []byte // from the start of the compact outlines
	for i := range count {
		record := ctf[12+16*i:]
		tag := string(record[:4])
		offset, length := int64(be.Uint32(record[8:])), int64(be.Uint32(record[12:]))
		switch tag {
		case "loca", "cvt ", "fpgm", "prep", "hdmx", "VDMX":
			continue
		}
		if offset > int64(len(ctf)) {
			return nil, errDamaged
		}
		if tag == "glyf" {
			glyphs = ctf[offset:]
			continue
		}
		if length > int64(len(ctf))-offset || found[tag] != nil {
			return nil, errDamaged
		}
		// Records may name the same bytes; the font does not grow with that.
		if total += int(length); total > MaxFont {
			return nil, errDamaged
		}
		data := slices.Clone(ctf[offset : offset+length])
		found[tag] = data
		tables = append(tables, table{tag, data})
	}
	head := found["head"]
	if len(head) < 54 {
		return nil, errDamaged
	}
	be.PutUint32(head[8:], 0) // checkSumAdjustment, set below
	// A font with CFF outlines keeps them as they are.
	if glyphs != nil {
		maxp := found["maxp"]
		if len(maxp) < 6 {
			return nil, errDamaged
		}
		in := &reader{data: glyphs}
		var glyf, loca []byte
		for range int(be.Uint16(maxp[4:])) {
			loca = be.AppendUint32(loca, uint32(len(glyf)))
			glyf = in.glyph(glyf)
			if len(glyf)%2 != 0 {
				glyf = append(glyf, 0)
			}
			if in.bad || len(glyf) > MaxFont {
				return nil, errDamaged
			}
		}
		loca = be.AppendUint32(loca, uint32(len(glyf)))
		be.PutUint16(head[50:], 1) // indexToLocFormat: long offsets
		tables = append(tables, table{"glyf", glyf}, table{"loca", loca})
	} else if found["CFF "] == nil {
		return nil, errDamaged
	}
	return assemble(ctf[:4], tables), nil
}

// assemble writes an sfnt file (ISO/IEC 14496-22, 4).
func assemble(version []byte, tables []table) []byte {
	slices.SortFunc(tables, func(a, b table) int { return slices.Compare([]byte(a.tag), []byte(b.tag)) })
	n := len(tables)
	selector := 0
	for 2<<selector <= n {
		selector++
	}
	out := slices.Clone(version)
	out = appendInt16(out, n, 16<<selector, selector, 16*n-16<<selector)
	out = append(out, make([]byte, 16*n)...)
	sum := func(b []byte) uint32 {
		var s uint32
		for i := 0; i < len(b); i += 4 {
			var w [4]byte
			copy(w[:], b[i:])
			s += be.Uint32(w[:])
		}
		return s
	}
	head := -1
	for i, t := range tables {
		if t.tag == "head" {
			head = len(out)
		}
		record := out[12+16*i:]
		copy(record, t.tag)
		be.PutUint32(record[4:], sum(t.data))
		be.PutUint32(record[8:], uint32(len(out)))
		be.PutUint32(record[12:], uint32(len(t.data)))
		out = append(out, t.data...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	be.PutUint32(out[head+8:], 0xb1b0afba-sum(out))
	return out
}
