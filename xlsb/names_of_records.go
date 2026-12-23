package xlsb

import (
	"cmp"
	"slices"
)

// Name returns what [MS-XLSB] calls the record's type, such as "BrtRowHdr", or
// "" for a type it does not define.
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
