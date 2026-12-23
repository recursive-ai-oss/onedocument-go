package docbin

import (
	"cmp"
	"slices"
)

// SprmName returns what [MS-DOC] 2.6 calls a single property modifier, such as
// "sprmCFBold", or "" for one it does not define.
func SprmName(sprm uint16) string {
	i, ok := slices.BinarySearchFunc(sprmNames[:], sprm, func(e struct {
		id   uint16
		name string
	}, id uint16) int {
		return cmp.Compare(e.id, id)
	})
	if !ok {
		return ""
	}
	return sprmNames[i].name
}
