// Package onedocument reads, writes and converts word-processing documents,
// spreadsheets and presentations.
//
// The shortest use: open a file, whatever it is, and save it as another format.
// Close releases the file. Opening does not recalculate a workbook. Saving
// returns a report of what the format could not hold, nil when nothing was lost.
// Use this package when the kind of file is not known; use document, spreadsheet
// or presentation to work with the content of one kind, and a format package such
// as xlsb or odf/odt to read or write one format.
//
//	f, err := onedocument.Open("report.docx")
//	if err != nil {
//		return err
//	}
//	defer f.Close()
//	fmt.Println(f.Format(), f.Kind())
//	if _, err := f.SaveFile("report.odt"); err != nil {
//		return err
//	}
//
// [Open] tells what a file is from its content and reads it into the typed
// model of its kind: [document.Document], [spreadsheet.Workbook] or
// [presentation.Presentation]. [Convert], [ExtractText] and [RenderTemplate] do
// a whole job in one call. A program that needs one kind of file only can
// import that package alone and link nothing else.
//
// Not every format of package format can be read or written: [CanOpen] and
// [CanSave] tell, and the others give an error matching [diag.ErrUnsupported].
// Errors are those of package diag, matched with [errors.Is].
package onedocument

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/rtf/rtfdoc"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/template"
	"recursiveai.org/go/onedocument/textops"
)

type config struct {
	lim      diag.Limits
	input    format.Format
	output   format.Format
	password string
	template []template.Option
	save     []officecrypt.SaveOption // the encryption of what is written
	paint    painting
	fallback format.Format // of content that shows none
}

// Option configures the functions of this package. An option that does not
// apply to a call is ignored by it.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	return c
}

// WithLimits sets the resource limits applied to the input; the default is the
// zero [diag.Limits].
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithFormat reads the input as this format instead of the one its content
// shows.
func WithFormat(f format.Format) Option { return option(func(c *config) { c.input = f }) }

// WithOutputFormat writes this format instead of the one the output's name
// shows.
func WithOutputFormat(f format.Format) Option { return option(func(c *config) { c.output = f }) }

// WithPassword opens an encrypted Office Open XML, binary Office or
// OpenDocument file. An encrypted file opened without one, or with the wrong
// one, is an error matching [diag.ErrPassword].
//
// A file opened with a password is encrypted with it again by everything that
// saves it: [File.Save], [File.SaveFile], [File.Write], [Convert] and the saves
// of its model. See [WithEncryption] and [WithoutEncryption] to change that.
// PDF files, pictures and plain text made from it are new outputs, not saved
// copies, and are not encrypted. Formats that cannot be encrypted, such as CSV,
// HTML, Markdown, RTF and Flat OPC, are refused with an error matching
// [diag.ErrUnsupported] unless [WithoutEncryption] is given.
func WithPassword(password string) Option { return option(func(c *config) { c.password = password }) }

// WithEncryption encrypts what is written with the password, whether or not the
// input was encrypted; see [officecrypt.NewProtection] for the options. Office
// Open XML packages, XLSB, XLS and OpenDocument packages can be encrypted, and
// asking for any other format is an error matching [diag.ErrUnsupported].
func WithEncryption(password string, opts ...officecrypt.Option) Option {
	return option(func(c *config) { c.save = append(c.save, officecrypt.WithEncryption(password, opts...)) })
}

// WithoutEncryption writes an input that was encrypted as an unencrypted file.
func WithoutEncryption() Option {
	return option(func(c *config) { c.save = append(c.save, officecrypt.WithoutEncryption()) })
}

// WithTemplateOptions passes options to [template.Open] in [RenderTemplate].
func WithTemplateOptions(opts ...template.Option) Option {
	return option(func(c *config) { c.template = append(c.template, opts...) })
}

// model is what the typed models of the three kinds of file have in common.
type model interface {
	WriteTextContext(context.Context, io.Writer, ...textops.ExtractOption) error
	Defects() []diag.Defect
	Encryption() *officecrypt.Protection
	SetEncryption(*officecrypt.Protection)
}

// File is a document, workbook or presentation that has been opened. Like the
// model it holds, it is safe for concurrent reads but not while it is changed,
// and saving it counts as changing it.
type File struct {
	format    format.Format
	model     model
	lim       diag.Limits
	path      string
	source    *atomicfile.Source
	delimiter rune // of delimited text
	defects   []diag.Defect
	losses    *diag.LossReport // of reading, or nil
	rtf       *rtfdoc.File     // what an RTF file was read as
	password  string           // while the file is being opened
	paint     painting         // how pages are painted when written
}

// Open reads the file at path, telling its format from its content, not from
// its name. There are two exceptions. Delimited text that the content cannot
// show, such as a single column, is read as such: text in no other format, in a
// file named ".csv" or ".tsv". And Markdown cannot be told from other text, so
// text or HTML in a file named ".md" or ".markdown" is read as Markdown. HTML
// and Markdown are read into a document. [File.Close] releases the file.
//
// Content in no known format gives an error matching [diag.ErrFormat], a format
// that cannot be read one matching [diag.ErrUnsupported], and an encrypted
// file without its password one matching [diag.ErrPassword].
func Open(path string, opts ...Option) (*File, error) {
	return OpenContext(context.Background(), path, opts...)
}

// OpenContext is [Open], abandoned with the error of ctx when ctx is done.
func OpenContext(ctx context.Context, path string, opts ...Option) (*File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	source, err := atomicfile.Open(path)
	if err != nil {
		return nil, err
	}
	c := newConfig(opts)
	if c.input == format.Unknown {
		c.fallback = byName(path, source)
	}
	f, err := open(ctx, source, source.Size(), c)
	if err != nil {
		source.Close()
		return nil, err
	}
	f.path, f.source = path, source
	return f, nil
}

// OpenBytes is [Open] of a file held in memory, which must not be changed while
// the File is in use.
func OpenBytes(data []byte, opts ...Option) (*File, error) {
	return OpenReader(bytes.NewReader(data), int64(len(data)), opts...)
}

// OpenReader is [Open] of a file of the given size in r, which must stay usable
// while the File is. It is the caller's to close.
func OpenReader(r io.ReaderAt, size int64, opts ...Option) (*File, error) {
	return OpenReaderContext(context.Background(), r, size, opts...)
}

// OpenReaderContext is [OpenReader], abandoned with the error of ctx when ctx
// is done.
func OpenReaderContext(ctx context.Context, r io.ReaderAt, size int64, opts ...Option) (*File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return open(ctx, r, size, newConfig(opts))
}

// gate stops reads once ctx is done, until it is lifted: the models go on
// reading their input after they have been opened.
type gate struct {
	ctx context.Context
	r   io.ReaderAt
}

func (g *gate) ReadAt(p []byte, off int64) (int, error) {
	if g.ctx != nil {
		if err := g.ctx.Err(); err != nil {
			return 0, err
		}
	}
	return g.r.ReadAt(p, off)
}

func unsupported(f format.Format, verb string) error {
	name := f.String()
	if f.IsFlat() {
		name = "flat " + f.Kind().String() + " XML"
	}
	return diag.NewError(diag.ErrUnsupported, "unsupported.format", diag.Location{},
		"files of format "+name+" cannot be "+verb)
}

func open(ctx context.Context, r io.ReaderAt, size int64, c config) (*File, error) {
	g := &gate{ctx, r}
	var sealed *officecrypt.Protection // what the input was encrypted with
	defer func() { g.ctx = nil }()
	f := &File{lim: c.lim, format: c.input, paint: c.paint}
	var input io.ReaderAt = g
	info, err := format.Detect(input, size, c.lim)
	if err == nil && info.Encrypted {
		if c.password == "" {
			return nil, diag.NewError(diag.ErrPassword, "encryption.password-required", diag.Location{},
				"the file is encrypted and no password was given")
		}
		pkg, err := officecrypt.OpenContext(ctx, g, size, c.password, officecrypt.WithLimits(c.lim))
		if err != nil {
			return nil, err
		}
		data, err := pkg.Bytes()
		if err != nil {
			return nil, err
		}
		sealed, f.defects = officecrypt.NewProtection(c.password), pkg.Defects()
		input, size = bytes.NewReader(data), int64(len(data))
		info, err = format.Detect(input, size, c.lim)
		if err != nil && f.format == format.Unknown {
			return nil, err
		}
	}
	// Markdown is told from other text by its name alone.
	if f.format == format.Unknown && c.fallback == format.Markdown && (errors.Is(err, diag.ErrFormat) ||
		err == nil && slices.Contains([]format.Format{format.Text, format.CSV, format.TSV, format.HTML}, info.Format)) {
		f.format, err = format.Markdown, nil
	}
	if f.format == format.Unknown && errors.Is(err, diag.ErrFormat) && c.fallback != format.Unknown {
		f.format, err = c.fallback, nil
	}
	if f.format == format.Unknown {
		if err != nil {
			if e := ctx.Err(); e != nil {
				return nil, e
			}
			return nil, err
		}
		f.format = info.Exact()
	}
	codec := codecs[f.format]
	if codec.open == nil {
		return nil, unsupported(f.format, "read")
	}
	f.password = c.password
	err = codec.open(ctx, f, input, size)
	f.password = ""
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if err != nil {
		return nil, err
	}
	// The readers of binary and OpenDocument files decrypt for themselves and
	// mark their models; an encrypted package was opened above.
	if sealed != nil {
		f.model.SetEncryption(sealed)
	}
	return f, nil
}

// byName is the delimited or Markdown format the name of a file of text shows,
// or Unknown.
func byName(path string, r io.ReaderAt) format.Format {
	to := format.ByExtension(path)
	if to != format.CSV && to != format.TSV && to != format.Markdown {
		return format.Unknown
	}
	head := make([]byte, 4096)
	n, _ := r.ReadAt(head, 0)
	head = head[:n]
	// UTF-16 starts with a byte order mark; other text has no such bytes.
	if !bytes.HasPrefix(head, []byte{0xFF, 0xFE}) && !bytes.HasPrefix(head, []byte{0xFE, 0xFF}) &&
		slices.ContainsFunc(head, func(b byte) bool { return b < ' ' && b != '\t' && b != '\r' && b != '\n' && b != '\f' }) {
		return format.Unknown
	}
	return to
}

// Format returns the format the file was read as: FlatDOCX, FlatXLSX or
// FlatPPTX for Flat OPC.
func (f *File) Format() format.Format { return f.format }

// Kind returns the family of the file's format, and for HTML and Markdown,
// which hold any, that of the model.
func (f *File) Kind() format.Kind {
	if f.format == format.HTML || f.format == format.Markdown {
		if _, ok := f.model.(*document.Document); ok {
			return format.Document
		}
	}
	return f.format.Kind()
}

// Document returns the model of a word-processing file, or nil for another
// kind.
func (f *File) Document() *document.Document {
	d, _ := f.model.(*document.Document)
	return d
}

// Workbook returns the model of a spreadsheet, or nil for another kind.
func (f *File) Workbook() *spreadsheet.Workbook {
	w, _ := f.model.(*spreadsheet.Workbook)
	return w
}

// Presentation returns the model of a presentation, or nil for another kind.
func (f *File) Presentation() *presentation.Presentation {
	p, _ := f.model.(*presentation.Presentation)
	return p
}

// Defects returns what was repaired or dropped while reading, so far.
func (f *File) Defects() []diag.Defect { return append(slices.Clone(f.defects), f.model.Defects()...) }

// Encrypted reports whether saving the file encrypts it, which it does when it
// was opened with a password.
func (f *File) Encrypted() bool { return f.model.Encryption() != nil }

// Losses reports what the file holds that its model does not, as when a binary
// or other older format is read. It is nil for a format whose model keeps the
// whole file. Saving does not report these again; [Convert] does.
func (f *File) Losses() *diag.LossReport { return f.losses }

// WriteText writes the text of the file, as the WriteText method of its model
// does.
func (f *File) WriteText(w io.Writer, opts ...textops.ExtractOption) error {
	return f.WriteTextContext(context.Background(), w, opts...)
}

// WriteTextContext is [File.WriteText], abandoned with the error of ctx when
// ctx is done.
func (f *File) WriteTextContext(ctx context.Context, w io.Writer, opts ...textops.ExtractOption) error {
	return f.model.WriteTextContext(ctx, w, opts...)
}

// ExtractText returns what [File.WriteText] writes.
func (f *File) ExtractText(opts ...textops.ExtractOption) (string, error) {
	var b strings.Builder
	err := f.WriteText(&b, opts...)
	return b.String(), err
}

// Close releases the file that [Open] opened, after which what has not been
// read cannot be. It closes nothing the caller passed in.
func (f *File) Close() error { return f.source.Close() }

// ExtractText returns the text of the file at path.
func ExtractText(path string, opts ...Option) (string, error) {
	return ExtractTextContext(context.Background(), path, opts...)
}

// ExtractTextContext is [ExtractText], abandoned with the error of ctx when ctx
// is done.
func ExtractTextContext(ctx context.Context, path string, opts ...Option) (string, error) {
	f, err := OpenContext(ctx, path, opts...)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var b strings.Builder
	if err := f.WriteTextContext(ctx, &b); err != nil {
		return "", err
	}
	return b.String(), nil
}
