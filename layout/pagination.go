package layout

import (
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/markup"
)

// A Result tells [document.Document.UpdateFields] where content landed.
var _ document.Pages = (*Result)(nil)

// PageCount returns the number of pages.
func (r *Result) PageCount() int { return len(r.Pages) }

// PageLabel returns the number, as it prints, of the page on which the body,
// table or note paragraph with this w:p element starts. It reports false for a
// paragraph that is on none of the pages.
func (r *Result) PageLabel(paragraph markup.Node) (string, bool) {
	i, ok := r.paras[paragraph]
	if !ok || i >= len(r.Pages) {
		return "", false
	}
	return r.Pages[i].Printed, true
}
