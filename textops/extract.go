// Package textops holds what operations on the text of documents, workbooks and
// presentations share: the options and results of text extraction, and the
// search and replace engine with its report. It imports none of the models, so
// that each of them, and the readers of other formats, can implement it.
//
// The options and results are used through the models:
//
//	doc := document.New()
//	text, err := doc.ExtractText(textops.WithListLabels())
//	if err != nil {
//		return err
//	}
//	fmt.Println(text)
package textops

import (
	"context"
	"io"

	"recursiveai.org/go/onedocument/internal/extract"
)

// ExtractOption configures text extraction. An option that does not apply to a
// kind of file is ignored by it.
type ExtractOption interface{ apply(*extract.Options) }

type extractOption func(*extract.Options)

func (f extractOption) apply(o *extract.Options) { f(o) }

// IncludeDeleted includes deleted and moved-from text.
func IncludeDeleted() ExtractOption {
	return extractOption(func(o *extract.Options) { o.Deleted = true })
}

// WithoutHeadersFooters leaves out headers and footers.
func WithoutHeadersFooters() ExtractOption {
	return extractOption(func(o *extract.Options) { o.SkipHeadersFooters = true })
}

// WithoutNotes leaves out footnotes, endnotes and speaker notes.
func WithoutNotes() ExtractOption {
	return extractOption(func(o *extract.Options) { o.SkipNotes = true })
}

// WithoutComments leaves out comments.
func WithoutComments() ExtractOption {
	return extractOption(func(o *extract.Options) { o.SkipComments = true })
}

// WithListLabels writes list numbers and bullets.
func WithListLabels() ExtractOption {
	return extractOption(func(o *extract.Options) { o.ListLabels = true })
}

func init() {
	extract.Resolve = func(opts any) extract.Options {
		var o extract.Options
		for _, f := range opts.([]ExtractOption) {
			f.apply(&o)
		}
		return o
	}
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
