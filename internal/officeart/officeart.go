// Package officeart reads the records of the drawing layer of the binary Office
// formats ([MS-ODRAW]): shapes, their properties and the pictures they show.
// It reads only; the DOC, XLS and PPT readers each find their own roots.
package officeart

import (
	"recursiveai.org/go/onedocument/diag"

	"encoding/binary"
	"iter"
	"unicode/utf16"
)

var le = binary.LittleEndian

// Record types (2.2).
const (
	DggContainer    = 0xF000
	BStoreContainer = 0xF001
	DgContainer     = 0xF002
	SpgrContainer   = 0xF003
	SpContainer     = 0xF004
	FBSE            = 0xF007
	FSPGR           = 0xF009
	FSP             = 0xF00A
	FOPT            = 0xF00B
	ChildAnchor     = 0xF00F
	ClientAnchor    = 0xF010
	ClientData      = 0xF011
	ClientTextbox   = 0xF00D
	SecondaryFOPT   = 0xF121
	TertiaryFOPT    = 0xF122

	BlipEMF   = 0xF01A
	BlipWMF   = 0xF01B
	BlipPICT  = 0xF01C
	BlipJPEG  = 0xF01D
	BlipPNG   = 0xF01E
	BlipDIB   = 0xF01F
	BlipTIFF  = 0xF029
	BlipJPEG2 = 0xF02A
)

// Record is one record with its data.
type Record struct {
	Version  int
	Instance int
	Type     int
	Data     []byte
}

// Container reports whether the data holds records.
func (r Record) Container() bool { return r.Version == 0xF }

// Next reads the record at the start of b and returns the number of bytes it
// takes. ok is false when b does not start with a whole record; the record then
// holds what there is of it, if its header is there.
func Next(b []byte) (r Record, n int, ok bool) {
	if len(b) < 8 {
		return Record{}, 0, false
	}
	v := le.Uint16(b)
	r = Record{Version: int(v & 0xF), Instance: int(v >> 4), Type: int(le.Uint16(b[2:]))}
	length := le.Uint32(b[4:])
	if uint64(length) > uint64(len(b)-8) {
		r.Data = b[8:]
		return r, len(b), false
	}
	r.Data = b[8 : 8+int(length)]
	return r, 8 + int(length), true
}

// Records iterates over the records that stand one after another in b.
func Records(b []byte) iter.Seq[Record] {
	return func(yield func(Record) bool) {
		for len(b) >= 8 {
			r, n, _ := Next(b)
			if !yield(r) {
				return
			}
			b = b[n:]
		}
	}
}

// Child returns the first record of the type directly in b.
func Child(b []byte, typ int) (Record, bool) {
	for r := range Records(b) {
		if r.Type == typ {
			return r, true
		}
	}
	return Record{}, false
}

// Property is one entry of a property table (2.3.1).
type Property struct {
	Value uint32
	// Data is the complex data of the property, or nil.
	Data []byte
	// BlipID says that Value numbers a picture of the store.
	BlipID bool
}

// Shape is a shape of a drawing (2.2.14).
type Shape struct {
	ID    uint32
	Type  int // MSOSPT
	Flags uint32
	// Properties holds the entries of all property tables by property number.
	Properties map[uint16]Property
	// Children are the shapes of a group.
	Children []Shape
	// Data is the data of the shape's container, where the records of the host
	// format are.
	Data []byte
}

// Shape flags of the FSP record (2.2.40).
const (
	FlagGroup     = 0x001
	FlagPatriarch = 0x004
	FlagDeleted   = 0x008
	FlagFlipH     = 0x040
	FlagFlipV     = 0x080
)

// Value returns a property, or def when the shape does not set it.
func (s *Shape) Value(id uint16, def uint32) uint32 {
	if p, ok := s.Properties[id]; ok {
		return p.Value
	}
	return def
}

// String returns a string property.
func (s *Shape) String(id uint16) string {
	d := s.Properties[id].Data
	u := make([]uint16, 0, len(d)/2)
	for i := 0; i+1 < len(d); i += 2 {
		if c := le.Uint16(d[i:]); c != 0 {
			u = append(u, c)
		}
	}
	return string(utf16.Decode(u))
}

// ReadShape reads the data of a shape container.
func ReadShape(b []byte) Shape {
	s := Shape{Properties: make(map[uint16]Property, countProperties(b)), Data: b}
	for r := range Records(b) {
		switch r.Type {
		case FSP:
			if len(r.Data) >= 8 {
				s.ID, s.Flags, s.Type = le.Uint32(r.Data), le.Uint32(r.Data[4:]), r.Instance
			}
		case FOPT, SecondaryFOPT, TertiaryFOPT:
			s.addProperties(r)
		}
	}
	return s
}

func (s *Shape) addProperties(r Record) {
	n := tableLen(r)
	complexAt := 6 * n
	for i := range n {
		id := le.Uint16(r.Data[6*i:])
		p := Property{Value: le.Uint32(r.Data[6*i+2:]), BlipID: id&0x4000 != 0}
		if id&0x8000 != 0 {
			size := int(min(uint64(p.Value), uint64(len(r.Data)-complexAt)))
			p.Data = r.Data[complexAt : complexAt+size]
			complexAt += size
		}
		s.Properties[id&0x3FFF] = p
	}
}

// tableLen is the number of entries of a property table.
func tableLen(r Record) int { return min(r.Instance, len(r.Data)/6) }

// countProperties is how many entries the property tables of a shape hold, so
// that their map is made once.
func countProperties(b []byte) (n int) {
	for r := range Records(b) {
		switch r.Type {
		case FOPT, SecondaryFOPT, TertiaryFOPT:
			n += tableLen(r)
		}
	}
	// A property number has fourteen bits.
	return min(n, 1<<14)
}

// maxGroupDepth bounds the groups within groups that are walked.
const maxGroupDepth = 32

// Shapes returns the shapes of the data of a drawing container, those of a
// group as children of the group's own shape. Groups nested further than
// lim allows, 32 unless it says otherwise, are left out.
func Shapes(b []byte, lim diag.Limits) []Shape {
	maxDepth := lim.Recursion(maxGroupDepth)
	var walk func(b []byte, depth int) []Shape
	walk = func(b []byte, depth int) []Shape {
		var out []Shape
		for r := range Records(b) {
			switch r.Type {
			case SpContainer:
				out = append(out, ReadShape(r.Data))
			case SpgrContainer:
				if depth >= maxDepth {
					continue
				}
				// The first shape of a group is the group itself; the
				// patriarch is the group of the whole drawing.
				if in := walk(r.Data, depth+1); len(in) > 0 {
					if in[0].Flags&FlagPatriarch != 0 {
						out = append(out, in[1:]...)
						continue
					}
					group := in[0]
					group.Children = in[1:]
					out = append(out, group)
				}
			}
		}
		return out
	}
	return walk(b, 0)
}
