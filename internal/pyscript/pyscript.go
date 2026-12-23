// Package pyscript tells what a formula that calls PY needs: the scripts of
// the workbook's Python part, which its first argument numbers ([MS-XLSX]
// 2.1.23 and 2.2.2, py-params).
package pyscript

import (
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/opc"
)

// ContentType is the content type of the part that holds the scripts.
const ContentType = "application/vnd.ms-excel.python+xml"

// Present reports whether the workbook's package holds scripts.
func Present(pkg *opc.Package) bool {
	for p := range pkg.Parts() {
		if p.ContentType() == ContentType {
			return true
		}
	}
	return false
}

// Called reports whether a formula calls PY.
func Called(formula string) bool {
	// Most formulas do not name it at all.
	if !strings.Contains(strings.ToUpper(formula), "PY") {
		return false
	}
	f, err := calc.Parse(formula)
	if err != nil {
		return false
	}
	found := false
	calc.Walk(f.Root, func(n calc.Node) bool {
		if c, ok := n.(*calc.CallNode); ok && strings.EqualFold(c.Name, "PY") {
			found = true
		}
		return !found
	})
	return found
}
