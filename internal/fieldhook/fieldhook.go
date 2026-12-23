// Package fieldhook lets layout compute Word fields with the engine of package
// document, without that engine being part of the public API. Package document
// sets [New].
package fieldhook

import (
	"time"

	"recursiveai.org/go/onedocument/markup"
)

// Env is what a field needs that the document does not say.
type Env struct {
	// Time is the current date and time; zero computes no DATE or TIME.
	Time time.Time
	// FileName is the path of the file; "" computes no FILENAME.
	FileName string
}

// Value is the result of a field.
type Value struct {
	Text string
	// Font is the font the result has to be set in, for SYMBOL; "" keeps the
	// font of the field.
	Font string
}

// Status says what [Engine.Value] made of a field.
type Status uint8

// The statuses.
const (
	// Stored: the field keeps the result it stores.
	Stored Status = iota
	// Computed: the value is to be shown.
	Computed
	// Missing: what the field refers to is not there.
	Missing
)

// Match is a piece of text that a STYLEREF field can show, in document order.
type Match struct {
	// Paragraph is the w:p element, and Run the first w:r of the text of a
	// character style, else zero.
	Paragraph, Run markup.Node
	Text           string
}

// Note is the note a NOTEREF field names.
type Note struct {
	// Reference is the w:footnoteReference or w:endnoteReference element.
	Reference markup.Node
	// Mark is the mark of a reference that has its own, else "".
	Mark string
	// Above says that the bookmark stands before the field.
	Above bool
}

// Pages says where content lands; it is [document.Pages].
type Pages interface {
	PageCount() int
	PageLabel(paragraph markup.Node) (string, bool)
}

// Engine computes the fields of one document. It only reads it. A field is
// named by its first element: the w:fldSimple, or the w:fldChar that begins it.
type Engine interface {
	// Value computes a field whose instruction, with the results of the fields
	// nested in it, is instr. PAGE, NUMPAGES, SECTION, SECTIONPAGES, PAGEREF
	// and NOTEREF are the caller's.
	Value(id markup.Node, instr string) (Value, Status)
	// Stored returns the result the field stores.
	Stored(id markup.Node) string
	// Styled returns what a STYLEREF field in a header or footer can show.
	Styled(id markup.Node, instr string) []Match
	// Note returns the note in the bookmark of a NOTEREF field.
	Note(id markup.Node, bookmark string) (Note, bool)
	// List returns the paragraphs of an INDEX or TOA field as WordprocessingML
	// with the prefix w, for a text width in twips. It reports false for one
	// that cannot be built.
	List(instr string, pages Pages, width int) (string, bool)
	// HeaderRuns returns the runs that STYLEREF fields of headers and footers
	// can show, whose pages a layout has to note.
	HeaderRuns() []markup.Node
}

// New returns the engine of a *document.Document.
var New func(doc any, env Env) Engine
