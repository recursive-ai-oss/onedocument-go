package officeart

import (
	"cmp"
	"encoding/binary"
	"slices"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/officeart"
)

var le = binary.LittleEndian

// Property is one entry of a property table (2.3.1).
type Property struct {
	ID uint16
	// Blip says that Value numbers a picture of the store.
	Blip bool
	// Complex says that Data holds the value, and Value its length.
	Complex bool
	Value   uint32
	Data    []byte
}

// Properties are the properties of a shape, sorted by ID, those of the
// primary, secondary and tertiary tables together.
type Properties []Property

// Get returns the property with the ID.
func (p Properties) Get(id uint16) (Property, bool) {
	i, ok := slices.BinarySearchFunc(p, id, func(x Property, id uint16) int { return cmp.Compare(x.ID, id) })
	if !ok {
		return Property{}, false
	}
	return p[i], true
}

// Int returns the value of a property as a signed number, or fallback.
func (p Properties) Int(id uint16, fallback int32) int32 {
	if x, ok := p.Get(id); ok {
		return int32(x.Value)
	}
	return fallback
}

// Flag returns one switch of a set of boolean properties, such as fFilled,
// mask 0x10 of property 447. It is fallback unless the "use" bit, 16 places
// above the switch, says the set states it (2.3.7.43).
func (p Properties) Flag(id, mask uint16, fallback bool) bool {
	if x, ok := p.Get(id); ok && x.Value&(uint32(mask)<<16) != 0 {
		return x.Value&uint32(mask) != 0
	}
	return fallback
}

// Color is a colour as a property states it (2.2.2). When Scheme or System is
// set, Red is an index that the host document resolves.
type Color struct {
	Red, Green, Blue byte
	Scheme, System   bool
}

// Color returns a colour property.
func (p Properties) Color(id uint16) (Color, bool) {
	x, ok := p.Get(id)
	if !ok {
		return Color{}, false
	}
	v := x.Value
	return Color{Red: byte(v), Green: byte(v >> 8), Blue: byte(v >> 16),
		Scheme: v&0x08000000 != 0, System: v&0x10000000 != 0}, true
}

// Text returns a string property, such as the name of a shape, 896.
func (p Properties) Text(id uint16) (string, bool) {
	x, ok := p.Get(id)
	if !ok || !x.Complex {
		return "", false
	}
	return utf16Text(x.Data), true
}

func utf16Text(b []byte) string {
	var u []uint16
	for i := 0; i+1 < len(b); i += 2 {
		c := le.Uint16(b[i:])
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return string(utf16.Decode(u))
}

// Array returns the elements of an array property and the size of each
// (2.2.51). Elements the data is too short for are left out.
func (p Properties) Array(id uint16) (size int, elements [][]byte, ok bool) {
	x, ok := p.Get(id)
	if !ok || !x.Complex || len(x.Data) < 6 {
		return 0, nil, false
	}
	n := int(le.Uint16(x.Data))
	size = int(le.Uint16(x.Data[4:]))
	if size == 0xFFF0 {
		size = 4
	}
	if size == 0 {
		return 0, nil, true
	}
	for b := x.Data[6:]; len(elements) < n && len(b) >= size; b = b[size:] {
		elements = append(elements, b[:size])
	}
	return size, elements, true
}

// table adds the entries of one property table record to the map.
func (rd *reader) table(into map[uint16]Property, r Record) {
	n := min(r.Instance, len(r.Data)/6)
	if n < r.Instance {
		rd.defect("art.property-overrun", diag.Repaired, r.Offset, "a table claims more properties than it holds")
	}
	at := 6 * n
	for i := range n {
		id := le.Uint16(r.Data[6*i:])
		p := Property{ID: id & 0x3FFF, Blip: id&0x4000 != 0, Complex: id&0x8000 != 0, Value: le.Uint32(r.Data[6*i+2:])}
		if p.Complex {
			size := int(min(uint64(p.Value), uint64(len(r.Data)-at)))
			if uint64(size) < uint64(p.Value) {
				rd.defect("art.property-overrun", diag.Repaired, r.Offset, "a property claims more data than its table holds")
			}
			p.Data = r.Data[at : at+size]
			at += size
		}
		into[p.ID] = p
	}
}

func isTable(typ int) bool {
	return typ == officeart.FOPT || typ == officeart.SecondaryFOPT || typ == officeart.TertiaryFOPT
}

func sorted(m map[uint16]Property) Properties {
	var out Properties
	for _, p := range m {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Property) int { return cmp.Compare(a.ID, b.ID) })
	return out
}
