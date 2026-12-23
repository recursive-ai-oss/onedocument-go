package presentation

import "recursiveai.org/go/onedocument/textops"

// ReplaceText replaces the phrase old with new in the slides and
// notes. It
// is [Presentation.Replace] with a plain query that matches case, as strings.ReplaceAll
// does: old is taken as it is written, also inside longer words, and an empty
// old matches nothing. For anything else, ignoring case included, give Replace
// a [textops.Query]. The report lists what was replaced and what was left alone.
func (p *Presentation) ReplaceText(old, new string, opts ...SearchOption) (textops.Report, error) {
	return p.Replace(textops.Query{Find: old, MatchCase: true}, new, opts...)
}
