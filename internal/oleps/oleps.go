// Package oleps reads the property set streams of compound files ([MS-OLEPS]),
// in which the binary Office formats keep their document properties.
package oleps

import (
	"encoding/binary"
	"math"
	"time"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/internal/codepage"
)

var le = binary.LittleEndian

// Property is one property of a set.
type Property struct {
	ID uint32
	// Name is set for the properties that a dictionary names.
	Name string
	// Value is a string, a bool, an int64, a float64, a time.Time, or nil for a
	// type that is not read.
	Value any
}

// Set is one property set.
type Set struct {
	// FMTID identifies the set, as the bytes of the stream.
	FMTID      [16]byte
	Properties []Property
}

// The format identifiers of the sets Office writes ([MS-OSHARED] 2.3.3), as
// stored.
var (
	SummaryInformation    = [16]byte{0xE0, 0x85, 0x9F, 0xF2, 0xF9, 0x4F, 0x68, 0x10, 0xAB, 0x91, 0x08, 0x00, 0x2B, 0x27, 0xB3, 0xD9}
	DocSummaryInformation = [16]byte{0x02, 0xD5, 0xCD, 0xD5, 0x9C, 0x2E, 0x1B, 0x10, 0x93, 0x97, 0x08, 0x00, 0x2B, 0x2C, 0xF9, 0xAE}
	UserDefined           = [16]byte{0x05, 0xD5, 0xCD, 0xD5, 0x9C, 0x2E, 0x1B, 0x10, 0x93, 0x97, 0x08, 0x00, 0x2B, 0x2C, 0xF9, 0xAE}
)

const maxProperties = 4096

// Read returns the property sets of a stream. ok is false when something in the
// stream could not be read; what could be is returned all the same.
func Read(b []byte) (sets []Set, ok bool) {
	// PropertySetStream (2.21).
	if len(b) < 28 || le.Uint16(b) != 0xFFFE {
		return nil, false
	}
	n := le.Uint32(b[24:])
	if n < 1 || n > 2 || len(b) < 28+20*int(n) {
		return nil, false
	}
	ok = true
	for i := range int(n) {
		var s Set
		copy(s.FMTID[:], b[28+20*i:])
		off := le.Uint32(b[28+20*i+16:])
		if uint64(off)+8 > uint64(len(b)) {
			ok = false
			continue
		}
		props, good := readSet(b[off:])
		s.Properties = props
		ok = ok && good
		sets = append(sets, s)
	}
	return sets, ok
}

func readSet(b []byte) ([]Property, bool) {
	n := le.Uint32(b[4:])
	if n > maxProperties || 8+8*int(n) > len(b) {
		return nil, false
	}
	page := 1252
	type ref struct{ id, off uint32 }
	refs := make([]ref, 0, n)
	var names map[uint32]string
	ok := true
	for i := range int(n) {
		r := ref{le.Uint32(b[8+8*i:]), le.Uint32(b[12+8*i:])}
		if uint64(r.off)+4 > uint64(len(b)) {
			ok = false
			continue
		}
		// PID_CODEPAGE (2.18.2) decides how strings are read.
		if r.id == 1 && len(b) >= int(r.off)+6 && le.Uint16(b[r.off:]) == 2 {
			page = int(le.Uint16(b[r.off+4:]))
			continue
		}
		refs = append(refs, r)
	}
	// Strings and names together may not grow past a small multiple of the set,
	// however many properties point at the same bytes.
	budget := 4*len(b) + 1024
	var out []Property
	for _, r := range refs {
		if r.id == 0 { // the dictionary (2.17)
			var good bool
			names, good = dictionary(b[r.off:], page)
			ok = ok && good
			continue
		}
		if r.id >= 0x80000000 {
			continue
		}
		v, good := value(b[r.off:], page)
		ok = ok && good
		if s, is := v.(string); is {
			if budget -= len(s); budget < 0 {
				return out, false
			}
		}
		out = append(out, Property{ID: r.id, Value: v})
	}
	for i := range out {
		out[i].Name = names[out[i].ID]
	}
	return out, ok
}

func dictionary(b []byte, page int) (map[uint32]string, bool) {
	n := le.Uint32(b)
	if n > maxProperties {
		return nil, false
	}
	m := map[uint32]string{}
	at := 4
	for range n {
		if at+8 > len(b) {
			return m, false
		}
		id, length := le.Uint32(b[at:]), int(le.Uint32(b[at+4:]))
		at += 8
		if length < 0 || length > len(b) {
			return m, false
		}
		size := length
		if page == 1200 {
			size = 2 * length
		}
		if size > len(b)-at {
			return m, false
		}
		m[id] = text(b[at:at+size], page)
		at += size
		if page == 1200 {
			at += (4 - size%4) % 4
		}
	}
	return m, true
}

// text decodes a string of a code page up to its terminator.
func text(b []byte, page int) string {
	switch page {
	case 1200:
		u := make([]uint16, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			c := le.Uint16(b[i:])
			if c == 0 {
				break
			}
			u = append(u, c)
		}
		return string(utf16.Decode(u))
	}
	for i, c := range b {
		if c == 0 {
			b = b[:i]
			break
		}
	}
	if page == 65001 {
		return string([]rune(string(b)))
	}
	return codepage.Decode(page, b)
}

// value reads a TypedPropertyValue (2.15).
func value(b []byte, page int) (any, bool) {
	if len(b) < 4 {
		return nil, false
	}
	t, d := le.Uint16(b), b[4:]
	need := func(n int) bool { return len(d) >= n }
	switch t {
	case 0x02, 0x0B: // VT_I2, VT_BOOL
		if !need(2) {
			return nil, false
		}
		if t == 0x0B {
			return le.Uint16(d) != 0, true
		}
		return int64(int16(le.Uint16(d))), true
	case 0x12: // VT_UI2
		if !need(2) {
			return nil, false
		}
		return int64(le.Uint16(d)), true
	case 0x03, 0x16: // VT_I4, VT_INT
		if !need(4) {
			return nil, false
		}
		return int64(int32(le.Uint32(d))), true
	case 0x13, 0x17: // VT_UI4, VT_UINT
		if !need(4) {
			return nil, false
		}
		return int64(le.Uint32(d)), true
	case 0x14: // VT_I8
		if !need(8) {
			return nil, false
		}
		return int64(le.Uint64(d)), true
	case 0x04: // VT_R4
		if !need(4) {
			return nil, false
		}
		return float64(math.Float32frombits(le.Uint32(d))), true
	case 0x05: // VT_R8
		if !need(8) {
			return nil, false
		}
		return math.Float64frombits(le.Uint64(d)), true
	case 0x1E, 0x1F: // VT_LPSTR, VT_LPWSTR
		if !need(4) {
			return nil, false
		}
		n := int(le.Uint32(d))
		if t == 0x1F {
			page = 1200
			if n > len(d)/2 {
				return nil, false
			}
			n *= 2
		}
		if n < 0 || n > len(d)-4 {
			return nil, false
		}
		return text(d[4:4+n], page), true
	case 0x40: // VT_FILETIME
		if !need(8) {
			return nil, false
		}
		ticks := le.Uint64(d)
		if ticks == 0 {
			return nil, true
		}
		// 100 nanosecond intervals since 1601.
		const epoch = 11644473600
		sec := int64(ticks/10_000_000) - epoch
		return time.Unix(sec, int64(ticks%10_000_000)*100).UTC(), true
	}
	return nil, true
}
