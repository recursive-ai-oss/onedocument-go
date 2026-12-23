package document

import "recursiveai.org/go/onedocument/textops"

// ReplaceText replaces the phrase old with new wherever
// [Document.Find] looks. It
// is [Document.Replace] with a plain query that matches case, as strings.ReplaceAll
// does: old is taken as it is written, also inside longer words, and an empty
// old matches nothing. For anything else, ignoring case included, give Replace
// a [textops.Query]. The report lists what was replaced and what was left alone.
func (d *Document) ReplaceText(old, new string, opts ...SearchOption) (textops.Report, error) {
	return d.Replace(textops.Query{Find: old, MatchCase: true}, new, opts...)
}
