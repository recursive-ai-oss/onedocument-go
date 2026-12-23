package template

import (
	"bytes"
	"context"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
)

// Template is a parsed template. It can be rendered any number of times, from
// several goroutines at once.
type Template struct {
	cfg      config
	registry *calc.Registry
	bind     binder
	defects  []diag.Defect
}

// Report says what one rendering had to do.
type Report struct {
	// Defects lists what was missing or wrong in the data and what was left
	// out, in the order met.
	Defects []diag.Defect
	// Omitted counts the defects beyond the limit, which are not listed.
	Omitted int
}

func (t *Template) compiler() *compiler { return &compiler{&t.cfg, t.registry} }

func newTemplate(opts []Option) (*Template, error) {
	t := &Template{cfg: config{delimiters: defaultDelimiters}}
	for _, o := range opts {
		o.apply(&t.cfg)
	}
	t.cfg.lim = t.cfg.lim.withDefaults()
	if !t.cfg.delimiters.valid() {
		return nil, invalid("options.delimiters", "a delimiter is empty or one opening delimiter begins another")
	}
	if t.registry = t.cfg.functions; t.registry == nil {
		t.registry = calc.NewRegistry()
	}
	return t, nil
}

// parse reads the tags of the binder's stories.
func (t *Template) parse(b binder) (*Template, error) {
	t.bind = b
	if err := parseStories(t.compiler(), b, b.stories(), &t.defects); err != nil {
		return nil, err
	}
	if slices.ContainsFunc(t.defects, func(d diag.Defect) bool { return d.Severity == diag.Fatal }) {
		return nil, &ParseError{t.defects}
	}
	return t, nil
}

// binderFor binds a document according to what its content says it is.
func (t *Template) binderFor(document []byte) (binder, error) {
	info, err := format.Detect(bytes.NewReader(document), int64(len(document)), t.cfg.lim.File)
	if err == nil {
		switch info.Format.Kind() {
		case format.Spreadsheet:
			return newSheetBinder(t, document)
		case format.Presentation:
			return newDeckBinder(t, document)
		}
	}
	return newWordBinder(t, document)
}

// New reads a template held in memory, which must not be changed while the
// Template is in use. It takes word-processing documents (DOCX, DOCM, DOTX and
// DOTM), workbooks (XLSX, XLSM, XLTX, XLTM and XLAM) and presentations (PPTX,
// PPTM, POTX, POTM, PPSX and PPSM).
//
// In a presentation the text of the slides and their notes is filled, table
// cells included, and the targets of links. A block repeats or drops the
// paragraphs, table rows, shapes or whole slides between its tags, whichever
// its tags stand in; scope=slide, table-row, table, shape, paragraph,
// list-item or inline overrides this. An image tag that is all a shape holds
// puts the picture in the shape's place (fit=contain, the default, cover or
// stretch). html and markdown values are inserted as plain text.
//
// In a word-processing document or a presentation a chart is filled through
// the workbook it plots: tags typed into that workbook are filled as those of a workbook, and
// the series grow with the rows. Such a chart reads the data as a whole, not
// the variables of a loop around it, and a chart without tags is left as it
// is.
//
// In a workbook a tag stands in the text of a cell, a sheet name, a comment, a
// header or footer, or a text box. A block whose tags are in different cells
// repeats or drops whole rows; with scope=column it, and every other block of
// its sheet, works on columns, and with scope=sheet on the sheet. A cell that
// holds one expression and nothing else gets a typed value. References follow
// the cells as [spreadsheet.Sheet.ArrangeRows] describes, and the workbook
// asks to be calculated when opened.
//
// A template with errors in its tags fails with a [*ParseError] that lists
// them all. A file that is not a document fails with [diag.ErrFormat] and a
// limit with [diag.ErrLimit].
func New(document []byte, opts ...Option) (*Template, error) {
	t, err := newTemplate(opts)
	if err != nil {
		return nil, err
	}
	b, err := t.binderFor(document)
	if err != nil {
		return nil, err
	}
	return t.parse(b)
}

// Open is [New] on the content of a file.
func Open(path string, opts ...Option) (*Template, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return New(b, opts...)
}

// ParseText makes a template of plain text, in which every line is a
// paragraph. It renders to text. The tags image, html and markdown write
// nothing, and link writes its text.
func ParseText(text string, opts ...Option) (*Template, error) {
	t, err := newTemplate(opts)
	if err != nil {
		return nil, err
	}
	root := parseText(strings.Clone(text))
	return t.parse(textBinder{root})
}

// Defects returns what parsing found that does not stop rendering, such as a
// call to a function that does not exist.
func (t *Template) Defects() []diag.Defect { return slices.Clone(t.defects) }

// Fields returns the data the template reads: dotted paths from the root of
// the data, sorted, each once. A loop variable stands for what the loop goes
// over, so item.price in a loop over order.items is order.items.price. Included
// templates are not read.
func (t *Template) Fields() []string {
	f := &fields{map[string]bool{}}
	for _, s := range t.bind.stories() {
		var env *binding
		var open []*binding
		f.walk(s, &env, &open)
	}
	var charts []*officeChart
	switch b := t.bind.(type) {
	case *wordBinder:
		charts = b.charts
	case *deckBinder:
		for _, c := range b.charts {
			charts = append(charts, c.fill)
		}
	}
	for _, c := range charts {
		for _, name := range c.fill.Fields() {
			f.seen[name] = true
		}
	}
	return slices.Sorted(maps.Keys(f.seen))
}

// Render fills the template with data and writes the result to w. Nothing is
// written when it fails.
//
// The data is read by name, ignoring case where no name is spelt exactly so:
// the exported fields of structs (a `template:"name"` tag renames one and "-"
// hides it), maps with string keys, values that are a [Record], slices, arrays
// and iter.Seq functions as sequences, []byte, io.Reader and time.Time,
// numbers, strings, booleans, json.RawMessage, and [Data].
//
// The rows of a database query, such as *sql.Rows ([spreadsheet.SQLRows]), are
// a sequence of records with a member for each column; NULL is null, and
// bytes that are UTF-8 are text. They are read once, so they serve one
// rendering, and are not closed.
//
// In strict mode the first problem with the data fails with a [*diag.Error]
// matching [diag.ErrInvalid]. A limit fails with [diag.ErrLimit]. An
// io.Reader in the data is read to its end, so it serves one rendering.
func (t *Template) Render(w io.Writer, data any) (*Report, error) {
	return t.RenderContext(context.Background(), w, data)
}

// RenderContext is [Template.Render], abandoned with the error of ctx when ctx
// is done.
func (t *Template) RenderContext(ctx context.Context, w io.Writer, data any) (*Report, error) {
	r := &run{ctx: ctx, t: t, data: source{maxRows: t.cfg.lim.MaxRows}, log: diag.NewLog(t.cfg.lim.File.MaxDefects),
		active: map[*block]bool{}, includes: map[string]*node{}}
	r.root = r.data.convert(data, 0)
	for _, d := range t.defects {
		if d.Severity != diag.Fatal && d.Code != codeUnknownFunction {
			r.log.Add(d)
		}
	}
	var buf bytes.Buffer
	if !r.stopped() {
		if err := t.bind.render(r, &buf); err != nil {
			r.fail(err)
		}
	}
	if r.stopped() {
		return nil, r.err
	}
	if _, err := w.Write(buf.Bytes()); err != nil {
		return nil, err
	}
	return &Report{r.log.Defects(), r.log.Omitted()}, nil
}

// RenderFile renders to a file, which is replaced only when rendering
// succeeds. The format is the template's, or that of [WithOutputFormat],
// whatever the name of the file ends in.
func (t *Template) RenderFile(path string, data any) (report *Report, err error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".template-*")
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Rename(f.Name(), path)
		}
		if err != nil {
			os.Remove(f.Name())
		}
	}()
	if err := f.Chmod(0o644); err != nil {
		return nil, err
	}
	return t.Render(f, data)
}
