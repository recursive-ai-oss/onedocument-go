package presentation

import "recursiveai.org/go/onedocument/textops"

// ReplaceText replaces the phrase old with new in the slides and
// notes. It
// is [Presentation.Replace] with a plain query: the search ignores case, takes old
// as it is written and does not look for whole words only; an empty old
// matches nothing. For anything else, give Replace a [textops.Query]. The
// report lists what was replaced and what was left alone.
func (p *Presentation) ReplaceText(old, new string, opts ...SearchOption) (textops.Report, error) {
	return p.Replace(textops.Query{Find: old}, new, opts...)
}
