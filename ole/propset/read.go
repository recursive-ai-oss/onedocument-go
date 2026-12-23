package propset

import (
	"encoding/binary"
	"math"
	"slices"
	"strconv"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/codepage"
)

var le = binary.LittleEndian

// maxSets bounds the property sets of one stream.
const maxSets = 64

// Read reads a property set stream such as
// SummaryInformation. Reading is tolerant: a property that is damaged is left
// out and reported, and the others are kept. An error, matching
// [diag.ErrFormat], means that the header is unusable; a stream over
// MaxPartSize matches [diag.ErrLimit].
//
// Decoded values may take four times the size of the stream in all, which a
// sound stream cannot reach: properties past that are dropped.
func Read(b []byte, opts ...Option) (*Stream, []diag.Defect, error) {
	c := configure(opts)
	if int64(len(b)) > c.lim.MaxPartSize {
		return nil, nil, &diag.LimitError{Limit: "MaxPartSize", Max: c.lim.MaxPartSize}
	}
	if len(b) < 28 || le.Uint16(b) != 0xFFFE {
		return nil, nil, diag.NewError(diag.ErrFormat, "propset.header", diag.At("", 0),
			"not a property set stream: too short or a wrong byte order mark")
	}
	r := &propReader{data: b, log: diag.NewLog(c.lim.MaxDefects), budget: 4*len(b) + 4096}
	s := &Stream{Version: le.Uint16(b[2:]), System: le.Uint32(b[4:]), ClassID: GUID(b[8:24])}
	if s.Version > 1 {
		r.defect("propset.header", diag.Repaired, 2, "a version above 1 is read as 1")
		s.Version = 1
	}
	// The list of sets ends where the first set begins.
	count, first := uint64(le.Uint32(b[24:])), uint64(len(b))
	n := 0
	for n < maxSets && uint64(n) < count && uint64(28+20*(n+1)) <= first {
		if off := uint64(le.Uint32(b[28+20*n+16:])); off >= uint64(28+20*(n+1)) {
			first = min(first, off)
		}
		n++
	}
	if uint64(n) != count {
		r.defect("propset.count", diag.Repaired, 24, "the stream does not hold the number of sets it states")
	}
	for i := range n {
		at := 28 + 20*i
		off := uint64(le.Uint32(b[at+16:]))
		if off < uint64(28+20*n) || off+8 > uint64(len(b)) {
			r.defect("propset.bad-offset", diag.Dropped, at+16, "a property set lies outside the stream")
			continue
		}
		set := r.set(int(off))
		set.FormatID = GUID(b[at : at+16])
		s.Sets = append(s.Sets, set)
	}
	return s, r.log.Defects(), nil
}

type propReader struct {
	data   []byte
	log    *diag.Log
	budget int // bytes that values may still take
}

func (r *propReader) defect(code string, sev diag.Severity, offset int, msg string) {
	r.log.Add(diag.Defect{Code: code, Severity: sev, Message: msg, Location: diag.At("", int64(offset))})
}

type entry struct {
	id         uint32
	start, end int // in the set; end is where the next property starts
}

func (r *propReader) set(off int) *Set {
	b := r.data[off:]
	size := int(le.Uint32(b))
	if size < 8 || size > len(b) {
		r.defect("propset.size", diag.Repaired, off, "the size of a property set is wrong; the rest of the stream is read")
		size = len(b)
	}
	b = b[:size]
	s := &Set{CodePage: 1252}
	if size < 8 {
		return s
	}
	n := int(min(uint64(le.Uint32(b[4:])), uint64(size)))
	if fit := (size - 8) / 8; n > fit || uint32(n) != le.Uint32(b[4:]) {
		r.defect("propset.count", diag.Repaired, off+4, "a set lists more properties than it can hold")
		n = min(n, fit)
	}
	entries := make([]entry, 0, n)
	seen := make(map[uint32]bool, n)
	starts := make([]int, 0, n)
	for i := range n {
		id := le.Uint32(b[8+8*i:])
		start := uint64(le.Uint32(b[12+8*i:]))
		if seen[id] {
			r.defect("propset.duplicate-id", diag.Dropped, off+8+8*i, "a property identifier is listed twice")
			continue
		}
		seen[id] = true
		if start < 8 || start >= uint64(size) {
			r.defect("propset.truncated", diag.Dropped, off+12+8*i, "a property lies outside its set")
			continue
		}
		entries = append(entries, entry{id: id, start: int(start)})
		starts = append(starts, int(start))
	}
	slices.Sort(starts)
	for i := range entries {
		next, _ := slices.BinarySearch(starts, entries[i].start+1)
		entries[i].end = size
		if next < len(starts) {
			entries[i].end = starts[next]
		}
	}

	// The code page says how every string is stored, so it comes first.
	declared := false
	if i := slices.IndexFunc(entries, func(e entry) bool { return e.id == idCodePage }); i >= 0 {
		e := entries[i]
		if e.start+6 <= size && Type(le.Uint16(b[e.start:])) == TypeInt16 {
			declared = true
			s.CodePage = int(le.Uint16(b[e.start+4:]))
			if !codepage.Supported(s.CodePage) {
				r.defect("encoding.code-page-unsupported", diag.Repaired, off+e.start,
					"code page "+strconv.Itoa(s.CodePage)+" is not supported; the strings are read as 1252")
				s.CodePage = 1252
			}
		} else {
			r.defect("propset.type-unsupported", diag.Dropped, off+e.start, "the code page property is not a 16-bit integer")
		}
	}
	strings := false
	for _, e := range entries {
		switch e.id {
		case idCodePage:
		case idDictionary:
			strings = true
			r.dictionary(s, b[:size], e.start, off)
		default:
			t, v, ok := r.property(b, e, s.CodePage, off)
			if !ok {
				continue
			}
			strings = strings || textual(t)
			switch e.id {
			case idLocale, idBehavior:
				u, ok := v.(uint32)
				if !ok {
					r.defect("propset.type-unsupported", diag.Dropped, off+e.start, "the locale and behavior are unsigned integers")
				} else if e.id == idLocale {
					s.Locale = &u
				} else {
					s.Behavior = &u
				}
			default:
				s.Properties = append(s.Properties, Property{ID: e.id, Type: t, Value: v})
			}
		}
	}
	if strings && !declared {
		r.defect("encoding.code-page-missing", diag.Repaired, off, "a set with text has no code page; it is read as 1252")
	}
	return s
}

func textual(t Type) bool {
	switch t &^ (TypeVector | TypeArray) {
	case TypeBSTR, TypeLPSTR, TypeVariant:
		return true
	}
	return false
}

// dictionary reads the names of the properties ([MS-OLEPS] 2.17).
func (r *propReader) dictionary(s *Set, b []byte, at, off int) {
	bad := func(msg string) { r.defect("propset.dictionary", diag.Dropped, off+at, msg) }
	if at+4 > len(b) {
		bad("the dictionary is cut short")
		return
	}
	n := uint64(le.Uint32(b[at:]))
	p := at + 4
	if n > uint64(len(b)-p)/9 {
		bad("the dictionary lists more entries than fit")
		n = uint64(len(b)-p) / 9
	}
	s.Names = make(map[uint32]string, n)
	used := map[string]bool{}
	for range n {
		if p+8 > len(b) {
			bad("the dictionary is cut short")
			return
		}
		id, length := le.Uint32(b[p:]), uint64(le.Uint32(b[p+4:]))
		p += 8
		if s.CodePage == codepage.UTF16 {
			length *= 2
		}
		if length > uint64(len(b)-p) || int(length) > r.budget {
			bad("a name runs past the set")
			return
		}
		r.budget -= int(length)
		name := trimNUL(codepage.Text(s.CodePage, b[p:p+int(length)]))
		p += int(length)
		if s.CodePage == codepage.UTF16 {
			p = align(p)
		}
		_, dup := s.Names[id]
		switch {
		case special(id):
			bad("a name is given to a special property")
		case dup:
			bad("a property is named twice")
		case used[name]:
			bad("a name is used twice")
		default:
			s.Names[id] = name
			used[name] = true
		}
	}
}

func align(n int) int { return (n + 3) &^ 3 }

func trimNUL(s string) string {
	for len(s) > 0 && s[len(s)-1] == 0 {
		s = s[:len(s)-1]
	}
	return s
}

// property reads one TypedPropertyValue (2.15).
func (r *propReader) property(b []byte, e entry, page, off int) (Type, any, bool) {
	at := e.start
	truncated := func() (Type, any, bool) {
		r.defect("propset.truncated", diag.Dropped, off+at, "a property value runs past its set")
		return 0, nil, false
	}
	if at+4 > len(b) {
		return truncated()
	}
	t := Type(le.Uint16(b[at:]))
	if !knownType(t) {
		r.defect("propset.type-unsupported", diag.Dropped, off+at,
			"type "+strconv.Itoa(int(t))+" is not a property type")
		return 0, nil, false
	}
	if r.budget <= 0 {
		r.defect("limit.property-bytes", diag.Dropped, off+at, "the properties share so many bytes that the rest are left out")
		return 0, nil, false
	}
	read := func(padded bool) (cursor, any, bool) {
		c := cursor{b: b, at: at + 4, page: page, padded: padded}
		v, ok := c.value(t)
		return c, v, ok
	}
	c, v, ok := read(true)
	cost := max(c.at-at, c.used)
	// The strings of a vector are padded to four bytes ([MS-OLEPS] 2.15), but
	// those of heading pairs and titles of parts may follow each other directly
	// ([MS-OSHARED] 2.3.3.1.5, 2.3.3.1.9 and 2.3.3.1.13). The padded reading is
	// taken when it is sound: every element is read, every string ends in its
	// null character and the value ends before the next one begins. Failing
	// that, a sound unpadded reading is taken. A vector of the other form does
	// not give a sound reading unless both readings give the same values,
	// because a length or type read from a shifted position is out of range.
	if t&TypeVector != 0 && textual(t) && !(ok && c.sound(e.end)) {
		u, w, good := read(false)
		cost = max(cost, u.at-at, u.used)
		if good && u.sound(e.end) {
			c, v, ok = u, w, true
		}
	}
	r.budget -= cost
	if c.unknown {
		r.defect("propset.type-unsupported", diag.Dropped, off+at, "an element has a type that is not allowed there")
		return 0, nil, false
	}
	if !ok {
		return truncated()
	}
	if c.odd {
		r.defect("propset.truncated", diag.Repaired, off+at, "a UTF-16 string has an odd number of bytes")
	}
	return t, v, true
}

// cursor reads values from a property set.
type cursor struct {
	b       []byte
	at      int
	page    int
	padded  bool // whether each CodePageString of a vector is padded to 4 bytes
	odd     bool
	open    bool // whether a string lacks its null character
	unknown bool
	used    int
}

func (c *cursor) take(n uint64) ([]byte, bool) {
	if n > uint64(len(c.b)-c.at) {
		return nil, false
	}
	out := c.b[c.at : c.at+int(n)]
	c.at += int(n)
	return out, true
}

func (c *cursor) uint32() (uint32, bool) {
	b, ok := c.take(4)
	if !ok {
		return 0, false
	}
	return le.Uint32(b), true
}

// sound reports whether every string ended in its null character and the value
// ends at or before end.
func (c *cursor) sound(end int) bool { return !c.open && c.at <= end }

// value reads the value of a type, without the padding after it.
func (c *cursor) value(t Type) (any, bool) {
	base := t &^ (TypeVector | TypeArray)
	switch {
	case t&TypeVector != 0:
		n, ok := c.uint32()
		// Every element takes at least one byte.
		if !ok || uint64(n) > uint64(len(c.b)-c.at) {
			return nil, false
		}
		return c.elements(base, int(n))
	case t&TypeArray != 0:
		head, ok := c.take(8)
		if !ok {
			return nil, false
		}
		dims := le.Uint32(head[4:])
		if Type(le.Uint32(head)) != base || dims < 1 || dims > 31 {
			return nil, false
		}
		a := Array{Dimensions: make([]Dimension, dims)}
		total := uint64(1)
		for i := range a.Dimensions {
			d, ok := c.take(8)
			if !ok {
				return nil, false
			}
			a.Dimensions[i] = Dimension{le.Uint32(d), int32(le.Uint32(d[4:]))}
			total *= uint64(a.Dimensions[i].Size)
			if total > uint64(len(c.b)) {
				return nil, false
			}
		}
		if total > uint64(len(c.b)-c.at) {
			return nil, false
		}
		items, ok := c.elements(base, int(total))
		if !ok {
			return nil, false
		}
		a.Items = items
		return a, true
	}
	return c.scalar(t)
}

func (c *cursor) elements(base Type, n int) ([]any, bool) {
	out := make([]any, 0, min(n, 1024))
	// Padding is counted from the start of its element, so a vector reads the
	// same wherever it stands. It is skipped before the next element only: the
	// last one need not be followed by any.
	padding := 0
	for range n {
		c.at = min(c.at+padding, len(c.b))
		start, padded := c.at, false
		var v any
		var ok bool
		if base == TypeVariant {
			head, good := c.take(4)
			if !good {
				return nil, false
			}
			t := Type(le.Uint16(head))
			if !elementType(t) || t == TypeVariant {
				c.unknown = true
				return nil, false
			}
			v, ok = c.scalar(t)
			v = TypedValue{t, v}
			padded = c.padded || t != TypeLPSTR && t != TypeBSTR
		} else {
			v, ok = c.scalar(base)
			switch base {
			case TypeBSTR, TypeLPSTR:
				padded = c.padded
			case TypeLPWSTR, TypeClipboard:
				padded = true
			}
		}
		if !ok {
			return nil, false
		}
		out = append(out, v)
		padding = 0
		if padded {
			padding = align(c.at-start) - (c.at - start)
		}
	}
	return out, true
}

func (c *cursor) fixed(n int) ([]byte, bool) { return c.take(uint64(n)) }

func (c *cursor) codePageString() (string, bool) {
	n, ok := c.uint32()
	if !ok {
		return "", false
	}
	b, ok := c.take(uint64(n))
	if !ok {
		return "", false
	}
	if c.page == codepage.UTF16 && len(b)%2 != 0 {
		c.odd = true
		b = b[:len(b)-1]
	}
	if n := len(b); n > 0 && (b[n-1] != 0 || c.page == codepage.UTF16 && n > 1 && b[n-2] != 0) {
		c.open = true
	}
	c.used += len(b)
	return trimNUL(codepage.Text(c.page, b)), true
}

// sizes are the lengths of the values of a fixed size.
var sizes = map[Type]int{TypeEmpty: 0, TypeNull: 0, TypeInt16: 2, TypeInt32: 4, TypeFloat32: 4,
	TypeFloat64: 8, TypeCurrency: 8, TypeDate: 8, TypeError: 4, TypeBool: 2, TypeDecimal: 16, TypeInt8: 1,
	TypeUint8: 1, TypeUint16: 2, TypeUint32: 4, TypeInt64: 8, TypeUint64: 8, TypeInt: 4, TypeUint: 4,
	TypeFileTime: 8, TypeCLSID: 16}

func (c *cursor) scalar(t Type) (any, bool) {
	if n, fixed := sizes[t]; fixed {
		b, ok := c.fixed(n)
		if !ok {
			return nil, false
		}
		switch t {
		case TypeInt16:
			return int16(le.Uint16(b)), true
		case TypeInt32, TypeInt:
			return int32(le.Uint32(b)), true
		case TypeFloat32:
			return math.Float32frombits(le.Uint32(b)), true
		case TypeFloat64:
			return math.Float64frombits(le.Uint64(b)), true
		case TypeCurrency:
			return Currency(le.Uint64(b)), true
		case TypeDate:
			return Date(math.Float64frombits(le.Uint64(b))), true
		case TypeError, TypeUint32, TypeUint:
			return le.Uint32(b), true
		case TypeBool:
			return le.Uint16(b) != 0, true
		case TypeDecimal:
			return Decimal{Scale: b[2], Sign: b[3], High: le.Uint32(b[4:]), Low: le.Uint64(b[8:])}, true
		case TypeInt8:
			return int8(b[0]), true
		case TypeUint8:
			return b[0], true
		case TypeUint16:
			return le.Uint16(b), true
		case TypeInt64:
			return int64(le.Uint64(b)), true
		case TypeUint64:
			return le.Uint64(b), true
		case TypeFileTime:
			return FileTime(le.Uint64(b)), true
		case TypeCLSID:
			return GUID(b), true
		}
		return nil, true
	}
	switch t {
	case TypeBSTR, TypeLPSTR, TypeStream, TypeStorage, TypeStreamedObject, TypeStoredObject:
		return c.codePageString()
	case TypeLPWSTR:
		n, ok := c.uint32()
		if !ok {
			return nil, false
		}
		b, ok := c.take(2 * uint64(n))
		if !ok {
			return nil, false
		}
		u := make([]uint16, n)
		for i := range u {
			u[i] = le.Uint16(b[2*i:])
		}
		c.used += len(b)
		return trimNUL(string(utf16.Decode(u))), true
	case TypeBlob, TypeBlobObject:
		n, ok := c.uint32()
		if !ok {
			return nil, false
		}
		b, ok := c.take(uint64(n))
		if !ok {
			return nil, false
		}
		return append([]byte{}, b...), true
	case TypeClipboard:
		n, ok := c.uint32()
		if !ok || n < 4 {
			return nil, false
		}
		b, ok := c.take(uint64(n))
		if !ok {
			return nil, false
		}
		return Clipboard{Format: le.Uint32(b), Data: append([]byte{}, b[4:]...)}, true
	case TypeVersionedStream:
		b, ok := c.take(16)
		if !ok {
			return nil, false
		}
		name, ok := c.codePageString()
		if !ok {
			return nil, false
		}
		return VersionedStream{GUID(b), name}, true
	}
	c.unknown = true
	return nil, false
}

// elementType reports whether a vector or array may hold the type.
func elementType(t Type) bool {
	switch t {
	case TypeInt16, TypeInt32, TypeFloat32, TypeFloat64, TypeCurrency, TypeDate, TypeBSTR, TypeError, TypeBool,
		TypeVariant, TypeDecimal, TypeInt8, TypeUint8, TypeUint16, TypeUint32, TypeInt64, TypeUint64, TypeInt,
		TypeUint, TypeLPSTR, TypeLPWSTR, TypeFileTime, TypeClipboard, TypeCLSID:
		return true
	}
	return false
}

func knownType(t Type) bool {
	switch {
	case t&(TypeVector|TypeArray) == TypeVector|TypeArray:
		return false
	case t&(TypeVector|TypeArray) != 0:
		return elementType(t &^ (TypeVector | TypeArray))
	case t == TypeVariant:
		return false
	}
	_, fixed := sizes[t]
	return fixed || elementType(t) || t >= TypeBlob && t <= TypeBlobObject || t == TypeVersionedStream
}
