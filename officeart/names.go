package officeart

import (
	"cmp"
	"slices"
)

// Name returns what [MS-ODRAW] calls the record's type, such as
// "OfficeArtSpContainer", or "" for a type it does not define. The records an
// application keeps among them, such as those of a presentation, have names of
// their own.
func (r Record) Name() string {
	i, ok := slices.BinarySearchFunc(recordNames[:], r.Type, func(e struct {
		id   int
		name string
	}, t int) int {
		return cmp.Compare(e.id, t)
	})
	if !ok {
		return ""
	}
	return recordNames[i].name
}

// Name returns what [MS-ODRAW] 2.3 calls the property, such as "fillColor" or
// "Protection Boolean Properties", or "" for one it does not define.
func (p Property) Name() string {
	i, ok := slices.BinarySearchFunc(propertyNames[:], p.ID, func(e struct {
		id   uint16
		name string
	}, id uint16) int {
		return cmp.Compare(e.id, id)
	})
	if !ok {
		return ""
	}
	return propertyNames[i].name
}
