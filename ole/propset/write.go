package propset

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/codepage"
)

// windows6 is the system identifier of Windows 6.0.
const windows6 = 0x00020006

// Marshal returns the stream. The same stream gives the same bytes. Each set
// starts with its code page, dictionary, locale and behavior, and the
// properties follow in their order; a character that the code page of a set
// does not hold becomes "?". A value that does not have the Go type of its
// property type, or a code page that is not supported, is an error matching
// [diag.ErrInvalid].
func (s *Stream) Marshal() ([]byte, error) {
	if len(s.Sets) > maxSets {
		return nil, invalid("propset.count", "too many property sets")
	}
	version := s.Version
	var sets [][]byte
	for _, set := range s.Sets {
		b, needs, err := set.marshal()
		if err != nil {
			return nil, err
		}
		version = max(version, needs)
		sets = append(sets, b)
	}
	system := cmp.Or(s.System, windows6)
	out := le.AppendUint16(nil, 0xFFFE)
	out = le.AppendUint16(out, version)
	out = le.AppendUint32(out, system)
	out = append(out, s.ClassID[:]...)
	out = le.AppendUint32(out, uint32(len(sets)))
	off := 28 + 20*len(sets)
	for i, set := range s.Sets {
		out = append(out, set.FormatID[:]...)
		out = le.AppendUint32(out, uint32(off))
		off += len(sets[i])
	}
	for _, b := range sets {
		out = append(out, b...)
	}
	if int64(len(out)) > math.MaxInt32 {
		return nil, invalid("propset.size", "a property set stream of 2 GB or more cannot be written")
	}
	return out, nil
}

func (s *Set) marshal() (out []byte, version uint16, err error) {
	page := cmp.Or(s.CodePage, codepage.UTF16)
	if !codepage.Supported(page) || page > 0xFFFF {
		return nil, 0, invalid("propset.codepage", "the code page of a set is not supported")
	}
	type value struct {
		id   uint32
		data []byte
	}
	typed := func(t Type, v any) ([]byte, error) {
		b := le.AppendUint32(nil, uint32(t))
		b, err := appendValue(b, t, v, page)
		return pad(b), err
	}
	cp, _ := typed(TypeInt16, int16(uint16(page)))
	values := []value{{idCodePage, cp}}
	if len(s.Names) > 0 {
		b := le.AppendUint32(nil, uint32(len(s.Names)))
		for _, id := range slices.Sorted(maps.Keys(s.Names)) {
			name := s.Names[id]
			if special(id) || name == "" || strings.ContainsRune(name, 0) {
				return nil, 0, invalid("propset.name", "a property name must have text, no NUL and an ordinary identifier")
			}
			text := codepage.Encode(page, name+"\x00")
			b = le.AppendUint32(b, id)
			if page == codepage.UTF16 {
				b = pad(append(le.AppendUint32(b, uint32(len(text)/2)), text...))
			} else {
				b = append(le.AppendUint32(b, uint32(len(text))), text...)
			}
		}
		values = append(values, value{idDictionary, pad(b)})
	}
	if s.Locale != nil {
		b, _ := typed(TypeUint32, *s.Locale)
		values = append(values, value{idLocale, b})
	}
	if s.Behavior != nil {
		b, _ := typed(TypeUint32, *s.Behavior)
		values = append(values, value{idBehavior, b})
		version = 1
	}
	seen := map[uint32]bool{}
	for _, p := range s.Properties {
		if special(p.ID) || seen[p.ID] {
			return nil, 0, invalid("propset.identifier", "a property identifier is special or used twice")
		}
		seen[p.ID] = true
		if err := checkValue(p.Type, p.Value); err != nil {
			return nil, 0, err
		}
		b, err := typed(p.Type, p.Value)
		if err != nil {
			return nil, 0, err
		}
		version = max(version, versionOf(p.Type, p.Value))
		values = append(values, value{p.ID, b})
	}
	off := 8 + 8*len(values)
	size := off
	for _, v := range values {
		size += len(v.data)
	}
	out = le.AppendUint32(make([]byte, 0, size), uint32(size))
	out = le.AppendUint32(out, uint32(len(values)))
	for _, v := range values {
		out = le.AppendUint32(out, v.id)
		out = le.AppendUint32(out, uint32(off))
		off += len(v.data)
	}
	for _, v := range values {
		out = append(out, v.data...)
	}
	return out, version, nil
}

// versionOf is the version of the format that a value needs (2.2).
func versionOf(t Type, v any) uint16 {
	switch base := t &^ (TypeVector | TypeArray); {
	case t&TypeArray != 0, base == TypeInt8, base == TypeInt, base == TypeUint:
		return 1
	case base == TypeVariant:
		items, _ := v.([]any)
		for _, item := range items {
			if tv, ok := item.(TypedValue); ok && versionOf(tv.Type, tv.Value) == 1 {
				return 1
			}
		}
	}
	return 0
}

func pad(b []byte) []byte {
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

// checkValue reports whether the value has the Go type of the property type.
func checkValue(t Type, v any) error {
	if !knownType(t) {
		return invalid("propset.type", "not a property type")
	}
	if _, err := appendValue(nil, t, v, codepage.UTF16); err != nil {
		return err
	}
	return nil
}

var errValue = diag.NewError(diag.ErrInvalid, "propset.value", diag.Location{},
	"a value does not have the Go type of its property type")

func appendValue(b []byte, t Type, v any, page int) ([]byte, error) {
	switch {
	case t&TypeVector != 0:
		items, ok := v.([]any)
		if !ok {
			return nil, errValue
		}
		return appendElements(le.AppendUint32(b, uint32(len(items))), t&^TypeVector, items, page)
	case t&TypeArray != 0:
		a, ok := v.(Array)
		if !ok || len(a.Dimensions) < 1 || len(a.Dimensions) > 31 {
			return nil, errValue
		}
		b = le.AppendUint32(b, uint32(t&^TypeArray))
		b = le.AppendUint32(b, uint32(len(a.Dimensions)))
		total := uint64(1)
		for _, d := range a.Dimensions {
			b = le.AppendUint32(le.AppendUint32(b, d.Size), uint32(d.Offset))
			if total *= uint64(d.Size); total > uint64(len(a.Items)) {
				break
			}
		}
		if total != uint64(len(a.Items)) {
			return nil, invalid("propset.value", "an array does not have the elements its dimensions say")
		}
		return appendElements(b, t&^TypeArray, a.Items, page)
	}
	return appendScalar(b, t, v, page)
}

func appendElements(b []byte, base Type, items []any, page int) ([]byte, error) {
	var err error
	for _, item := range items {
		if base == TypeVariant {
			tv, ok := item.(TypedValue)
			if !ok || tv.Type == TypeVariant || !elementType(tv.Type) {
				return nil, errValue
			}
			b = le.AppendUint32(b, uint32(tv.Type))
			if b, err = appendScalar(b, tv.Type, tv.Value, page); err != nil {
				return nil, err
			}
			b = pad(b)
			continue
		}
		if b, err = appendScalar(b, base, item, page); err != nil {
			return nil, err
		}
		switch base {
		case TypeBSTR, TypeLPSTR, TypeLPWSTR, TypeClipboard:
			b = pad(b)
		}
	}
	return b, nil
}

func codePageString(b []byte, s string, page int) []byte {
	text := codepage.Encode(page, s+"\x00")
	return append(le.AppendUint32(b, uint32(len(text))), text...)
}

func appendScalar(b []byte, t Type, v any, page int) ([]byte, error) {
	ok := false
	switch t {
	case TypeEmpty, TypeNull:
		ok = v == nil
	case TypeInt16:
		var x int16
		x, ok = v.(int16)
		b = le.AppendUint16(b, uint16(x))
	case TypeInt32, TypeInt:
		var x int32
		x, ok = v.(int32)
		b = le.AppendUint32(b, uint32(x))
	case TypeFloat32:
		var x float32
		x, ok = v.(float32)
		b = le.AppendUint32(b, math.Float32bits(x))
	case TypeFloat64:
		var x float64
		x, ok = v.(float64)
		b = le.AppendUint64(b, math.Float64bits(x))
	case TypeCurrency:
		var x Currency
		x, ok = v.(Currency)
		b = le.AppendUint64(b, uint64(x))
	case TypeDate:
		var x Date
		x, ok = v.(Date)
		b = le.AppendUint64(b, math.Float64bits(float64(x)))
	case TypeError, TypeUint32, TypeUint:
		var x uint32
		x, ok = v.(uint32)
		b = le.AppendUint32(b, x)
	case TypeBool:
		var x bool
		x, ok = v.(bool)
		if x {
			b = append(b, 0xFF, 0xFF)
		} else {
			b = append(b, 0, 0)
		}
	case TypeDecimal:
		var x Decimal
		x, ok = v.(Decimal)
		b = append(b, 0, 0, x.Scale, x.Sign)
		b = le.AppendUint64(le.AppendUint32(b, x.High), x.Low)
	case TypeInt8:
		var x int8
		x, ok = v.(int8)
		b = append(b, byte(x))
	case TypeUint8:
		var x uint8
		x, ok = v.(uint8)
		b = append(b, x)
	case TypeUint16:
		var x uint16
		x, ok = v.(uint16)
		b = le.AppendUint16(b, x)
	case TypeInt64:
		var x int64
		x, ok = v.(int64)
		b = le.AppendUint64(b, uint64(x))
	case TypeUint64:
		var x uint64
		x, ok = v.(uint64)
		b = le.AppendUint64(b, x)
	case TypeFileTime:
		var x FileTime
		x, ok = v.(FileTime)
		b = le.AppendUint64(b, uint64(x))
	case TypeCLSID:
		var x GUID
		x, ok = v.(GUID)
		b = append(b, x[:]...)
	case TypeBSTR, TypeLPSTR, TypeStream, TypeStorage, TypeStreamedObject, TypeStoredObject:
		var x string
		x, ok = v.(string)
		b = codePageString(b, x, page)
	case TypeLPWSTR:
		var x string
		x, ok = v.(string)
		u := append(utf16.Encode([]rune(x)), 0)
		b = le.AppendUint32(b, uint32(len(u)))
		for _, c := range u {
			b = le.AppendUint16(b, c)
		}
	case TypeBlob, TypeBlobObject:
		var x []byte
		x, ok = v.([]byte)
		b = append(le.AppendUint32(b, uint32(len(x))), x...)
	case TypeClipboard:
		var x Clipboard
		x, ok = v.(Clipboard)
		b = le.AppendUint32(le.AppendUint32(b, uint32(len(x.Data)+4)), x.Format)
		b = append(b, x.Data...)
	case TypeVersionedStream:
		var x VersionedStream
		x, ok = v.(VersionedStream)
		b = codePageString(append(b, x.VersionID[:]...), x.Name, page)
	}
	if !ok {
		return nil, errValue
	}
	return b, nil
}
