// Package textops holds what operations on the text of documents, workbooks and
// presentations share: the options and results of text extraction, and the
// search and replace engine with its report. It imports none of the models, so
// that each of them, and the readers of other formats, can implement it.
package textops

import (
	"context"
	"io"
)

// ExtractOptions is what an [ExtractOption] sets. The zero value is the
// default: everything that reads as current text, without list labels.
type ExtractOptions struct {
	// Deleted includes text that a tracked change deleted or moved away.
	Deleted bool
	// SkipHeadersFooters, SkipNotes and SkipComments leave out headers and
	// footers, footnotes, endnotes and speaker notes, and comments.
	SkipHeadersFooters, SkipNotes, SkipComments bool
	// ListLabels writes the number or bullet of a list paragraph before it.
	ListLabels bool
}

// ExtractOption configures text extraction. An option that does not apply to a
// kind of file is ignored by it.
type ExtractOption interface{ apply(*ExtractOptions) }

type extractOption func(*ExtractOptions)

func (f extractOption) apply(o *ExtractOptions) { f(o) }

// IncludeDeleted includes deleted and moved-from text.
func IncludeDeleted() ExtractOption {
	return extractOption(func(o *ExtractOptions) { o.Deleted = true })
}

// WithoutHeadersFooters leaves out headers and footers.
func WithoutHeadersFooters() ExtractOption {
	return extractOption(func(o *ExtractOptions) { o.SkipHeadersFooters = true })
}

// WithoutNotes leaves out footnotes, endnotes and speaker notes.
func WithoutNotes() ExtractOption {
	return extractOption(func(o *ExtractOptions) { o.SkipNotes = true })
}

// WithoutComments leaves out comments.
func WithoutComments() ExtractOption {
	return extractOption(func(o *ExtractOptions) { o.SkipComments = true })
}

// WithListLabels writes list numbers and bullets.
func WithListLabels() ExtractOption {
	return extractOption(func(o *ExtractOptions) { o.ListLabels = true })
}

// NewExtractOptions applies opts to the defaults.
func NewExtractOptions(opts ...ExtractOption) ExtractOptions {
	var o ExtractOptions
	for _, f := range opts {
		f.apply(&o)
	}
	return o
}

// Extractor is a file whose text can be written out: a line for each paragraph
// and each table or sheet row, with tabs between cells.
type Extractor interface {
	WriteTextContext(ctx context.Context, w io.Writer, opts ...ExtractOption) error
}

// Paragraph is one paragraph, or one cell of a sheet, in the normalized form of
// a file's text: the same however the producer split it into runs.
type Paragraph struct {
	// Text is the current text, with tabs and line breaks as "\t" and "\n".
	Text string
	// Part is the name of the part that holds the paragraph, and Offset the
	// byte offset of its start tag (a cell's, on a sheet) in the part as it
	// was read.
	Part   string
	Offset int64
	// InTable and InTextBox say where the paragraph stands.
	InTable, InTextBox bool
}

// Normalizer is a file that can list its paragraphs in the normalized form.
// Empty paragraphs are left out.
type Normalizer interface {
	NormalizedText(ctx context.Context) ([]Paragraph, error)
}
