package propset

import (
	"slices"

	"recursiveai.org/go/onedocument/diag"
)

// Damaged reports whether something in a property set stream cannot be read.
func Damaged(b []byte, opts ...Option) bool {
	_, defects, err := Read(b, opts...)
	return err != nil || slices.ContainsFunc(defects, func(d diag.Defect) bool { return d.Severity != diag.Repaired })
}
