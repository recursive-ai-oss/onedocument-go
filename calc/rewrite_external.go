package calc

import (
	"slices"
	"strings"
)

// Externalize adjusts a formula that is taken to another workbook, as when a
// sheet is copied there: a reference to a sheet that stays behind becomes one
// to the workbook it stays in.
type Externalize struct {
	// Book is how the formula is to name the workbook left behind, the text
	// between the brackets: the number of an external link in a stored formula.
	Book string
	// Keep are the sheets that are taken along. References that name no other
	// sheet are left as they are.
	Keep []string
	// Books renumbers the other workbooks the formula already refers to, by
	// what stands between the brackets; one that is not listed stays.
	Books map[string]string
}

func (Externalize) edit() {}

func (e Externalize) adjust(s SheetSpec) SheetSpec {
	if s.Book != "" {
		if to, ok := e.Books[s.Book]; ok && s.Path == "" {
			s.Book = to
		}
		return s
	}
	kept := func(name string) bool {
		return name == "" || slices.ContainsFunc(e.Keep, func(k string) bool { return strings.EqualFold(k, name) })
	}
	if !kept(s.First) || !kept(s.Last) {
		s.Book = e.Book
	}
	return s
}
