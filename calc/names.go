package calc

import (
	"strings"

	"recursiveai.org/go/onedocument/internal/funcnames"
)

// StoragePrefix returns the prefix a function name is given in the formula
// text of a file: "_xlfn." for functions added after Excel 2007,
// "_xlfn._xlws." for a few of those, and "" for every other name. Names are
// matched without regard to case.
func StoragePrefix(name string) string { return funcnames.Prefix(strings.ToUpper(name)) }

// isExcelName reports whether an upper-case name is a function Excel knows.
func isExcelName(upper string) bool { return funcnames.Known(upper) }

// nameSet is the set of the space-separated words of a list.
func nameSet(list string) map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(list) {
		m[n] = true
	}
	return m
}
