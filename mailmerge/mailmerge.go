// Package mailmerge fills a Word document's own merge fields with data, as
// Word's mail merge does (ECMA-376 Part 1, 17.14 and 17.16): one document for
// each record, or one holding them all.
//
// One document for each record. The letter itself is not changed.
//
//	letter, err := document.OpenFile("letter.docx")
//	if err != nil {
//		return err
//	}
//	defer letter.Close()
//	result, err := mailmerge.Merge(letter, []map[string]any{{"Name": "Ada"}})
//	if err != nil {
//		return err
//	}
//	fmt.Println(len(result.Documents))
//
// The fields evaluated are MERGEFIELD with its switches, IF, NEXT, NEXTIF,
// SKIPIF, MERGEREC, MERGESEQ, SET, REF, ASK, FILLIN and QUOTE, nested in one
// another, with numbers, dates and text formatted by \#, \@ and \* in US
// English. A formula field (=) holding merge fields is computed when it is
// plain arithmetic. A value of type []byte that holds a PNG, JPEG, GIF or BMP
// image is put in as a picture, by MERGEFIELD or by an INCLUDEPICTURE around
// one. ADDRESSBLOCK, GREETINGLINE, DATABASE, MERGEBARCODE and COMPARE stay as
// written and are reported. Every other field, such as PAGE, stays a field.
// Nothing is read from disk or the network: the data source the document
// names is never opened, and the merged documents do not refer to it.
//
// Each record's pages have its own headers, footers and footnotes. A
// paragraph that held only merge fields which all came out empty is removed,
// unless the document's settings ask for blank lines to be kept.
//
// # Data
//
// The data is a list of records, or one record, or nil for none: slices,
// arrays and iter.Seq values of maps with string keys, structs (a `template`
// tag renames a field) or [Record] values; JSON as a [json.RawMessage]; or XML
// read by [XML]. A field finds its member by name without regard to case, with
// spaces and underscores taken as the same, and a dot reads a member of a
// member.
//
// The template and the data may be untrusted: see [MaxRecords] and
// [MaxOutputBytes].
package mailmerge

import (
	"bytes"
	"context"
	"errors"
	"recursiveai.org/go/onedocument/officecrypt"

	"recursiveai.org/go/onedocument/databind"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
)

// Mode says how records are put into documents.
type Mode uint8

// The modes.
const (
	// PerRecord makes one document for each pass over the main document. A
	// pass reads one record, or several when the document uses NEXT.
	PerRecord Mode = iota
	// SingleDocument makes one document in which every pass begins a section
	// on a new page. A main document set up as a directory is merged as
	// [Directory] says, as Word does.
	SingleDocument
	// Directory makes one document in which the passes follow one another
	// with no break between them, as Word's directory merge does. Headers and
	// footers are those of the first record.
	Directory
)

// DefaultMaxRecords and DefaultMaxOutputBytes are the limits in force unless
// an option changes them.
const (
	DefaultMaxRecords     = 100_000
	DefaultMaxOutputBytes = 1 << 30
)

type config struct {
	ctx        context.Context
	mode       Mode
	answers    map[string]string
	maxRecords int
	maxBytes   int64
	first      int
	last       int
	filter     func(number int, field func(name string) (string, bool)) bool
}

// Option configures a merge.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithMode sets how records are put into documents. The default is
// [PerRecord].
func WithMode(m Mode) Option { return option(func(c *config) { c.mode = m }) }

// WithAnswers gives what ASK fields, by bookmark name, and FILLIN fields, by
// prompt, would have asked for. Without an answer a field takes its \d
// default, or else nothing. Nobody is ever asked.
func WithAnswers(answers map[string]string) Option {
	return option(func(c *config) { c.answers = answers })
}

// MaxRecords bounds how many records the data may hold; more fails with a
// [*diag.LimitError]. Zero or less keeps [DefaultMaxRecords].
func MaxRecords(n int) Option {
	return option(func(c *config) {
		if n > 0 {
			c.maxRecords = n
		}
	})
}

// MaxOutputBytes bounds how many bytes of markup the fields of one merge may
// write, in all documents together. Zero or less keeps
// [DefaultMaxOutputBytes].
func MaxOutputBytes(n int64) Option {
	return option(func(c *config) {
		if n > 0 {
			c.maxBytes = n
		}
	})
}

// WithRange merges only the records from first to last, counting from 1 in the
// order of the data. A first below 1 starts at the beginning and a last below 1
// runs to the end.
func WithRange(first, last int) Option {
	return option(func(c *config) { c.first, c.last = first, last })
}

// WithFilter merges only the records keep accepts. It is given the number of
// each record, counting from 1 in the order of the data, and reads the record's
// values as text by field name, as a merge field finds them. MERGEREC gives the
// same number, and MERGESEQ counts the documents actually made.
func WithFilter(keep func(number int, field func(name string) (string, bool)) bool) Option {
	return option(func(c *config) { c.filter = keep })
}

// Record is data with named members. A value that implements it is read
// through it rather than by its fields.
type Record = databind.Record

// Data is data read from an XML document by [XML].
type Data = databind.XMLData

// XML reads data from an XML document, which has no document type definition.
// The child elements of the root that repeat under one name are reached by
// that name; to merge them as records, give the root element's member holding
// them.
func XML(document []byte) (Data, error) { return databind.XML(document) }

// Result is what [Merge] made.
type Result struct {
	// Documents are the merged documents as files, in order; there are none
	// when there are no records.
	Documents [][]byte
	// Defects are the fields that could not be merged as written, with codes
	// beginning "mailmerge.", located in the template. Each is told once.
	Defects []diag.Defect
}

// Merge merges data into doc, which is not changed. The documents have the
// format of doc, and are encrypted as it is (see [document.Document.Encryption]).
func Merge(doc *document.Document, data any, opts ...Option) (*Result, error) {
	return MergeContext(context.Background(), doc, data, opts...)
}

// MergeContext is [Merge] that ends with the error of ctx once ctx is done.
func MergeContext(ctx context.Context, doc *document.Document, data any, opts ...Option) (*Result, error) {
	out := &Result{}
	defects, err := MergeFuncContext(ctx, doc, data, func(b []byte) error {
		out.Documents = append(out.Documents, b)
		return nil
	}, opts...)
	if err != nil {
		return nil, err
	}
	out.Defects = defects
	return out, nil
}

// MergeFunc is [Merge] handing over each document as it is made, so that many
// need not be held at once. An error from emit stops the merge and is
// returned.
func MergeFunc(doc *document.Document, data any, emit func([]byte) error, opts ...Option) ([]diag.Defect, error) {
	return MergeFuncContext(context.Background(), doc, data, emit, opts...)
}

// MergeFuncContext is [MergeFunc] that ends with the error of ctx once ctx is
// done: emit is not called again, and the documents already handed over are
// whole.
func MergeFuncContext(ctx context.Context, doc *document.Document, data any, emit func([]byte) error, opts ...Option) ([]diag.Defect, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if doc == nil || emit == nil {
		return nil, errors.New("onedocument: no document to merge or nowhere to put it")
	}
	cfg := config{ctx: ctx, maxRecords: DefaultMaxRecords, maxBytes: DefaultMaxOutputBytes}
	for _, o := range opts {
		o.apply(&cfg)
	}
	var src bytes.Buffer
	// What is made from a protected document is protected as it is.
	if p := doc.Encryption(); p != nil {
		plain := emit
		emit = func(made []byte) error {
			var sealed bytes.Buffer
			if err := p.Seal(ctx, &sealed, made); err != nil {
				return err
			}
			return plain(sealed.Bytes())
		}
	}
	if _, err := doc.WriteToContext(ctx, &src, officecrypt.WithoutEncryption()); err != nil {
		return nil, err
	}
	m, err := newMerger(src.Bytes(), data, cfg)
	if err != nil {
		return nil, err
	}
	if err := m.run(emit); err != nil {
		return nil, err
	}
	return m.defects, nil
}
