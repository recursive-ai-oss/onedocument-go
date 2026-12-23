// Package propset reads and writes OLE property sets ([MS-OLEPS]), the
// streams in which compound files keep the properties of a document:
// SummaryInformation and DocumentSummaryInformation in the binary Office
// formats. [Read] and [Stream.Marshal] work on a stream, and
// [ReadDocumentProperties] and [MarshalDocumentProperties] map the two streams
// to the properties of a package.
//
// The properties of a binary file as those of a package:
//
//	file, err := ole.OpenFile("old.doc")
//	if err != nil {
//		return err
//	}
//	defer file.Close()
//	stream, err := file.ReadFile("\x05SummaryInformation")
//	if err != nil {
//		return err
//	}
//	read, _, err := propset.Read(stream)
//	if err != nil {
//		return err
//	}
//	fmt.Println(len(read.Sets))
package propset

import (
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/codepage"
	"recursiveai.org/go/onedocument/ole"
)

// GUID is a format or class identifier, in the byte order it is stored in.
type GUID = ole.CLSID

func mustGUID(s string) GUID {
	g, err := ole.ParseCLSID(s)
	if err != nil {
		panic(err)
	}
	return g
}

// The format identifiers of the property sets Office writes ([MS-OSHARED]
// 2.3.3.2).
var (
	// SummaryInformation is the set of the SummaryInformation stream.
	SummaryInformation = mustGUID("f29f85e0-4ff9-1068-ab91-08002b27b3d9")
	// DocumentSummaryInformation is the first set of the
	// DocumentSummaryInformation stream.
	DocumentSummaryInformation = mustGUID("d5cdd502-2e9c-101b-9397-08002b2cf9ae")
	// UserDefinedProperties is the second set of that stream: the custom
	// properties of a document.
	UserDefinedProperties = mustGUID("d5cdd505-2e9c-101b-9397-08002b2cf9ae")
)

// The names of the property set streams in a compound file.
const (
	SummaryStreamName         = "\x05SummaryInformation"
	DocumentSummaryStreamName = "\x05DocumentSummaryInformation"
)

// Type is the type of a property value ([MS-OLEPS] 2.2). The type of a
// vector is [TypeVector] plus that of its elements, and of an array
// [TypeArray] plus that of its elements.
type Type uint16

// The property types, with the Go type of the value each one has.
const (
	TypeEmpty           Type = 0x00 // nil
	TypeNull            Type = 0x01 // nil
	TypeInt16           Type = 0x02 // int16
	TypeInt32           Type = 0x03 // int32
	TypeFloat32         Type = 0x04 // float32
	TypeFloat64         Type = 0x05 // float64
	TypeCurrency        Type = 0x06 // Currency
	TypeDate            Type = 0x07 // Date
	TypeBSTR            Type = 0x08 // string
	TypeError           Type = 0x0A // uint32, an HRESULT
	TypeBool            Type = 0x0B // bool
	TypeVariant         Type = 0x0C // TypedValue, in a vector or array only
	TypeDecimal         Type = 0x0E // Decimal
	TypeInt8            Type = 0x10 // int8
	TypeUint8           Type = 0x11 // uint8
	TypeUint16          Type = 0x12 // uint16
	TypeUint32          Type = 0x13 // uint32
	TypeInt64           Type = 0x14 // int64
	TypeUint64          Type = 0x15 // uint64
	TypeInt             Type = 0x16 // int32
	TypeUint            Type = 0x17 // uint32
	TypeLPSTR           Type = 0x1E // string, in the code page of the set
	TypeLPWSTR          Type = 0x1F // string, stored as UTF-16
	TypeFileTime        Type = 0x40 // FileTime
	TypeBlob            Type = 0x41 // []byte
	TypeStream          Type = 0x42 // string, the name of a stream
	TypeStorage         Type = 0x43 // string, the name of a storage
	TypeStreamedObject  Type = 0x44 // string
	TypeStoredObject    Type = 0x45 // string
	TypeBlobObject      Type = 0x46 // []byte
	TypeClipboard       Type = 0x47 // Clipboard
	TypeCLSID           Type = 0x48 // GUID
	TypeVersionedStream Type = 0x49 // VersionedStream

	// TypeVector marks a vector; its value is a []any of element values.
	TypeVector Type = 0x1000
	// TypeArray marks an array; its value is an Array.
	TypeArray Type = 0x2000
)

// Currency is a VT_CY value: the number of ten-thousandths.
type Currency int64

// Date is a VT_DATE value: days since 30 December 1899, the fraction being the
// time of day.
type Date float64

// Time returns the date in UTC. It reports false for a date outside the years
// 100 to 9999.
func (d Date) Time() (time.Time, bool) {
	f := float64(d)
	if !(f >= -657434 && f < 2958466) {
		return time.Time{}, false
	}
	days := int(f)
	// The fraction of a date before the epoch counts forwards in its day too.
	part := f - float64(days)
	if part < 0 {
		part = -part
	}
	ms := int64(float64(part*86400000) + 0.5)
	return time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC).AddDate(0, 0, days).Add(time.Duration(ms) * time.Millisecond), true
}

// FileTime is a VT_FILETIME value: 100-nanosecond ticks since 1601, or a
// duration in such ticks, as the editing time of a document is.
type FileTime uint64

const ticksToUnix = 11644473600 // seconds from 1601 to 1970

// NewFileTime returns t as ticks; a time before 1601 is zero.
func NewFileTime(t time.Time) FileTime {
	s := t.Unix() + ticksToUnix
	if s < 0 {
		return 0
	}
	return FileTime(uint64(s)*1e7 + uint64(t.Nanosecond()/100))
}

// Time returns the ticks as a time in UTC. Zero ticks, which stand for no
// time, give the zero time.
func (f FileTime) Time() time.Time {
	if f == 0 {
		return time.Time{}
	}
	return time.Unix(int64(uint64(f)/1e7)-ticksToUnix, int64(uint64(f)%1e7)*100).UTC()
}

// Decimal is a VT_DECIMAL value: (High·2⁶⁴ + Low) / 10^Scale, negative when
// Sign is 0x80.
type Decimal struct {
	Scale, Sign byte
	High        uint32
	Low         uint64
}

// Clipboard is a VT_CF value: data in a clipboard format.
type Clipboard struct {
	Format uint32
	Data   []byte
}

// VersionedStream is a VT_VERSIONED_STREAM value.
type VersionedStream struct {
	VersionID GUID
	Name      string
}

// TypedValue is an element of a vector or array of variants.
type TypedValue struct {
	Type  Type
	Value any
}

// Dimension is one dimension of an array.
type Dimension struct {
	Size   uint32
	Offset int32 // the index of the first element
}

// Array is the value of an array property: the elements in row-major order.
type Array struct {
	Dimensions []Dimension
	Items      []any
}

// Property is one property of a set. Value has the Go type that
// [Type] lists for Type.
type Property struct {
	ID    uint32
	Type  Type
	Value any
}

// The identifiers of the properties that have a field of [Set]
// instead.
const (
	idDictionary = 0
	idCodePage   = 1
	idLocale     = 0x80000000
	idBehavior   = 0x80000003
)

func special(id uint32) bool {
	return id == idDictionary || id == idCodePage || id == idLocale || id == idBehavior
}

// Set is one property set of a stream.
type Set struct {
	// FormatID says what the identifiers of the properties mean.
	FormatID GUID
	// CodePage is the encoding of the strings and names; 0 is written as 1200,
	// UTF-16.
	CodePage int
	// Locale is the locale identifier, or nil.
	Locale *uint32
	// Behavior is nil, 0 for names that are matched without regard to case,
	// or 1 for names that are case-sensitive.
	Behavior *uint32
	// Names names properties: the dictionary of the set.
	Names map[uint32]string
	// Properties are the properties in stored order.
	Properties []Property
}

// NewSet returns an empty set whose strings are stored as UTF-16.
func NewSet(formatID GUID) *Set {
	return &Set{FormatID: formatID, CodePage: codepage.UTF16}
}

// Get returns the property with the identifier.
func (s *Set) Get(id uint32) (Property, bool) {
	if s == nil {
		return Property{}, false
	}
	for _, p := range s.Properties {
		if p.ID == id {
			return p, true
		}
	}
	return Property{}, false
}

func (s *Set) sameName(a, b string) bool {
	if s.Behavior != nil && *s.Behavior == 1 {
		return a == b
	}
	return strings.EqualFold(a, b)
}

// id returns the identifier that has the name.
func (s *Set) id(name string) (uint32, bool) {
	var best uint32
	found := false
	for id, n := range s.Names {
		if s.sameName(n, name) && (!found || id < best) {
			best, found = id, true
		}
	}
	return best, found
}

// Named returns the property with the name in the dictionary.
func (s *Set) Named(name string) (Property, bool) {
	if s == nil {
		return Property{}, false
	}
	id, ok := s.id(name)
	if !ok {
		return Property{}, false
	}
	return s.Get(id)
}

// Set adds a property or replaces the one with the identifier. The value must
// have the Go type of the property type. The identifiers of the code page,
// dictionary, locale and behavior are refused: they are fields of the set.
func (s *Set) Set(id uint32, t Type, value any) error {
	if special(id) {
		return invalid("propset.identifier", "the identifier is that of a special property")
	}
	if err := checkValue(t, value); err != nil {
		return err
	}
	p := Property{ID: id, Type: t, Value: value}
	if i := slices.IndexFunc(s.Properties, func(q Property) bool { return q.ID == id }); i >= 0 {
		s.Properties[i] = p
	} else {
		s.Properties = append(s.Properties, p)
	}
	return nil
}

// SetNamed adds a named property, or replaces the one of that name, and
// returns its identifier.
func (s *Set) SetNamed(name string, t Type, value any) (uint32, error) {
	if name == "" || strings.ContainsRune(name, 0) {
		return 0, invalid("propset.name", "a property name must have text and no NUL")
	}
	id, ok := s.id(name)
	if !ok {
		id = 1
		for _, p := range s.Properties {
			if !special(p.ID) && p.ID < 0x7FFFFFFF {
				id = max(id, p.ID)
			}
		}
		for n := range s.Names {
			if n < 0x7FFFFFFF {
				id = max(id, n)
			}
		}
		id++
	}
	if err := s.Set(id, t, value); err != nil {
		return 0, err
	}
	if s.Names == nil {
		s.Names = map[uint32]string{}
	}
	s.Names[id] = name
	return id, nil
}

// Remove removes a property and its name, and reports whether it was there.
func (s *Set) Remove(id uint32) bool {
	n := len(s.Properties)
	s.Properties = slices.DeleteFunc(s.Properties, func(p Property) bool { return p.ID == id })
	delete(s.Names, id)
	return len(s.Properties) != n
}

// Stream is a property set stream ([MS-OLEPS] 2.21).
type Stream struct {
	// Version is 0, or 1 for a stream with features of that version; writing
	// raises it as needed.
	Version uint16
	// System names the system that wrote the stream; 0 is written as Windows
	// 6.0.
	System  uint32
	ClassID GUID
	Sets    []*Set
}

// Set returns the first set with the format identifier, or nil. It may be
// called on a nil stream.
func (s *Stream) Set(formatID GUID) *Set {
	if s == nil {
		return nil
	}
	for _, set := range s.Sets {
		if set.FormatID == formatID {
			return set
		}
	}
	return nil
}

func invalid(code, msg string) error {
	return diag.NewError(diag.ErrInvalid, code, diag.Location{}, msg)
}

type config struct{ lim diag.Limits }

// Option configures reading.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits for reading untrusted data.
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

func configure(opts []Option) config {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	c.lim = c.lim.WithDefaults()
	return c
}
