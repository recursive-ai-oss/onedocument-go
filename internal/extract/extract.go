// Package extract holds what the text extraction options set, for the packages
// that extract.
package extract

// Options is what a textops.ExtractOption sets. The zero value is the default:
// everything that reads as current text, without list labels.
type Options struct {
	// Deleted includes text that a tracked change deleted or moved away.
	Deleted bool
	// SkipHeadersFooters, SkipNotes and SkipComments leave out headers and
	// footers, footnotes, endnotes and speaker notes, and comments.
	SkipHeadersFooters, SkipNotes, SkipComments bool
	// ListLabels writes the number or bullet of a list paragraph before it.
	ListLabels bool
}

// Resolve applies a []textops.ExtractOption to the defaults. Package textops
// sets it.
var Resolve func(opts any) Options
