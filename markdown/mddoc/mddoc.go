// Package mddoc reads Markdown into a word-processing document and writes a
// document as Markdown.
//
// Look at the report for what the text form leaves out.
//
//	m, err := document.OpenFile("report.docx")
//	if err != nil {
//		return err
//	}
//	defer m.Close()
//	lost, err := mddoc.WriteFile("out.md", m)
//	if err != nil {
//		return err
//	}
//	fmt.Println(lost.Losses())
package mddoc

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/internal/docflow"
	"recursiveai.org/go/onedocument/internal/flow"
	"recursiveai.org/go/onedocument/internal/flowdocx"
	"recursiveai.org/go/onedocument/internal/htmlread"
	"recursiveai.org/go/onedocument/internal/mdwrite"
	"recursiveai.org/go/onedocument/internal/source"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/internal/unseal"
	"recursiveai.org/go/onedocument/markdown"
	"recursiveai.org/go/onehtml"
)

// Write writes d as Markdown (CommonMark with the GFM extensions and
// footnotes) and reports what Markdown cannot hold: formatting other than
// bold, italic, strikethrough and code, merged cells, comments, headers and
// footers, equations, shapes, pictures without a sink and links that may not
// be followed. Text is escaped so that it never reads as markup. Hidden text is
// left out and reported unless [markdown.IncludeHidden] is given. The output
// depends only on d and the options.
func Write(w io.Writer, d *document.Document, opts ...markdown.WriteOption) (*diag.LossReport, error) {
	return WriteContext(context.Background(), w, d, opts...)
}

// WriteContext is [Write], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func WriteContext(ctx context.Context, w io.Writer, d *document.Document, opts ...markdown.WriteOption) (*diag.LossReport, error) {
	if err := unseal.Refuse(d.Encryption(), "Markdown"); err != nil {
		return nil, err
	}
	check := stop.New(ctx)
	w = atomicfile.Writer(ctx, w)
	c := mdwrite.NewConfig(opts)
	loss := &diag.LossReport{}
	text, err := docflow.Convert(d, "markdown", c.IncludeHidden, loss, check)
	if err != nil {
		return nil, err
	}
	if err := check.Err(); err != nil {
		return nil, err
	}
	if err := mdwrite.Write(w, text, c, loss); err != nil {
		return nil, err
	}
	return loss, nil
}

// WriteFile is [Write] to the file at path, which is replaced in one step and
// only when writing succeeds.
func WriteFile(path string, d *document.Document, opts ...markdown.WriteOption) (*diag.LossReport, error) {
	return WriteFileContext(context.Background(), path, d, opts...)
}

// WriteFileContext is [WriteFile], abandoned with the error of ctx when ctx is
// done. An existing file is then left as it was, and no temporary file
// remains.
func WriteFileContext(ctx context.Context, path string, d *document.Document, opts ...markdown.WriteOption) (*diag.LossReport, error) {
	return atomicfile.WriteReportContext(ctx, path, func(w io.Writer) (*diag.LossReport, error) {
		return WriteContext(ctx, w, d, opts...)
	})
}

// Option changes how Markdown is read.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

type config struct {
	resolve       func(string) ([]byte, bool)
	noFrontMatter bool
	localLinks    bool
	lim           diag.Limits
	stop          *stop.Check // of a read under a context
}

// WithImageResolver gives the bytes of the pictures the source links to.
// resolve is handed each address that is not a data: one, as written; it
// returns false for one it does not give. Without it no linked picture is
// read: nothing is ever opened or fetched by this package.
func WithImageResolver(resolve func(address string) ([]byte, bool)) Option {
	return option(func(c *config) { c.resolve = resolve })
}

// NoFrontMatter reads a leading "---" block as Markdown, not as the
// properties of the document.
func NoFrontMatter() Option { return option(func(c *config) { c.noFrontMatter = true }) }

// KeepLocalLinks makes links of targets that name a file of this computer or
// of another one: file: addresses, drive paths, network paths such as
// \\host\share or //host and paths that begin with a backslash. Without it such a
// link is kept as its text.
func KeepLocalLinks() Option { return option(func(c *config) { c.localLinks = true }) }

// WithLimits bounds what reading may use; see [markdown.WithLimits].
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// File is a source read.
type File struct {
	Document *document.Document
	// Loss lists what was left out or approximated, and Defects what was wrong
	// with the source.
	Loss    *diag.LossReport
	Defects []diag.Defect
}

// Read reads Markdown of the given size in r into a document; what it left out is
// in the report and in the document's Defects. [Parse] keeps the file beside
// the document.
func Read(r io.ReaderAt, size int64, opts ...Option) (*document.Document, *diag.LossReport, error) {
	return ReadContext(context.Background(), r, size, opts...)
}

// ReadContext is [Read] that ends with the error of ctx once ctx is done. What
// it returns does not depend on ctx.
func ReadContext(ctx context.Context, r io.ReaderAt, size int64, opts ...Option) (*document.Document, *diag.LossReport, error) {
	c := newConfig(opts)
	c.stop = stop.New(ctx)
	if err := c.stop.Err(); err != nil {
		return nil, nil, err
	}
	data, err := source.ReadAll(r, size, c.lim.WithDefaults().MaxPartSize)
	if err != nil {
		return nil, nil, err
	}
	f, err := parse(data, c)
	if err != nil {
		return stop.Result[*document.Document](c.stop, nil, nil, err)
	}
	bridge.AddDocumentDefects(f.Document, f.Defects)
	return stop.Result(c.stop, f.Document, f.Loss, nil)
}

// ReadBytes is [Read] of a file held in memory.
func ReadBytes(b []byte, opts ...Option) (*document.Document, *diag.LossReport, error) {
	return ReadContext(context.Background(), bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadBytesContext is [ReadBytes] under a context, as [ReadContext].
func ReadBytesContext(ctx context.Context, b []byte, opts ...Option) (*document.Document, *diag.LossReport, error) {
	return ReadContext(ctx, bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadFile is [Read] of the file at path.
func ReadFile(path string, opts ...Option) (*document.Document, *diag.LossReport, error) {
	return ReadFileContext(context.Background(), path, opts...)
}

// ReadFileContext is [ReadFile] under a context, as [ReadContext].
func ReadFileContext(ctx context.Context, path string, opts ...Option) (*document.Document, *diag.LossReport, error) {
	b, err := source.File(path, newConfig(opts).lim.WithDefaults().MaxPartSize)
	if err != nil {
		return nil, nil, err
	}
	return ReadContext(ctx, bytes.NewReader(b), int64(len(b)), opts...)
}

// Parse reads Markdown. Headings get the heading styles and a bookmark that
// "#slug" links lead to, quotations the style Quote, code a monospaced font,
// footnotes become footnotes and front matter the properties of the document.
// Raw HTML is read as package html/htmldoc reads it: nothing that runs is
// kept. Targets with other schemes than the usual ones are not made links. A
// source beyond the limits is an error matching diag.ErrLimit.
func Parse(source []byte, opts ...Option) (*File, error) {
	return ParseContext(context.Background(), source, opts...)
}

// ParseContext is [Parse] that ends with the error of ctx once ctx is done.
func ParseContext(ctx context.Context, source []byte, opts ...Option) (*File, error) {
	c := newConfig(opts)
	c.stop = stop.New(ctx)
	if err := c.stop.Err(); err != nil {
		return nil, err
	}
	f, err := parse(source, c)
	if e := c.stop.Err(); e != nil {
		return nil, e
	}
	return f, err
}

func parse(source []byte, c config) (*File, error) {
	parse := []markdown.Option{markdown.WithLimits(c.lim)}
	if c.noFrontMatter {
		parse = append(parse, markdown.NoFrontMatter())
	}
	parsed, err := markdown.Parse(source, parse...)
	if err != nil {
		return nil, err
	}
	lim := c.lim.WithDefaults()
	r := &reader{c: c, lim: lim, loss: &diag.LossReport{}, out: &flow.Document{Styles: map[string]flow.Format{}, Size: 22},
		notes: map[string]*markdown.Node{}, noted: map[string]int{}, slugs: map[string]string{}, names: map[string]bool{}, suffixes: map[string]int{},
		headings: map[*markdown.Node]string{}}
	for i, size := range []int{32, 28, 26, 24, 22, 22} {
		r.out.Styles["heading "+strconv.Itoa(i+1)] = flow.Format{Bold: true, Size: size}
	}
	r.out.Styles["Source Code"] = flow.Format{Font: "Consolas"}
	for _, f := range parsed.FrontMatter {
		switch f.Key {
		case "title":
			r.out.Title = f.Value
		case "author":
			r.out.Author = f.Value
		case "subject":
			r.out.Subject = f.Value
		case "description":
			r.out.Description = f.Value
		case "keywords":
			r.out.Keywords = f.Value
		default:
			r.loss.Add("markdown.front-matter", diag.Omitted, diag.Location{}, "a line of front matter that names no property is left out")
		}
	}
	r.collect(parsed.Root)
	r.blocks(&r.out.Blocks, parsed.Root, place{}, 0)
	for i := 0; i < len(r.pending); i++ {
		var list []*flow.Block
		r.blocks(&list, r.pending[i], place{}, 0)
		r.out.Notes[i].Blocks = list
	}
	d, err := flowdocx.Build(r.out, lim, c.stop, "markdown", r.loss)
	if err != nil {
		return nil, err
	}
	return &File{Document: d, Loss: r.loss, Defects: parsed.Defects}, nil
}

type reader struct {
	c     config
	lim   diag.Limits
	loss  *diag.LossReport
	out   *flow.Document
	lists int

	notes   map[string]*markdown.Node
	noted   map[string]int
	pending []*markdown.Node

	slugs    map[string]string // bookmark by heading slug
	names    map[string]bool
	suffixes map[string]int // the next to try for a name
	headings map[*markdown.Node]string
	pictures int64
}

// place is where a block stands.
type place struct {
	quote int
	item  *flow.Item // the list item around, until its first paragraph
	level int        // of lists
}

func (r *reader) lose(name, message string) {
	r.loss.Add("markdown."+name, diag.Omitted, diag.Location{}, message)
}

// plain is the text of a node.
func plain(n *markdown.Node) string {
	var b strings.Builder
	stack := []*markdown.Node{n}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch n.Kind {
		case markdown.Text, markdown.Code:
			b.WriteString(n.Literal)
		case markdown.SoftBreak, markdown.HardBreak:
			b.WriteByte(' ')
		}
		at := len(stack)
		for c := range n.Children() {
			stack = append(stack, c)
		}
		slices.Reverse(stack[at:])
	}
	return b.String()
}

// collect finds the footnotes and names the headings.
func (r *reader) collect(root *markdown.Node) {
	seen := map[string]int{}
	stack := []*markdown.Node{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch n.Kind {
		case markdown.FootnoteDefinition:
			if key := strings.ToUpper(n.Label); r.notes[key] == nil {
				r.notes[key] = n
			}
		case markdown.Heading:
			slug := mdwrite.Unique(mdwrite.Slug(plain(n)), seen)
			name := r.bookmark("md_" + slug)
			r.slugs[slug] = name
			r.headings[n] = name
			continue
		case markdown.Paragraph, markdown.Table:
			continue
		}
		at := len(stack)
		for c := range n.Children() {
			stack = append(stack, c)
		}
		slices.Reverse(stack[at:])
	}
}

// bookmark makes a name Word takes: letters, digits and underscores, at most
// 40 characters.
func (r *reader) bookmark(s string) string {
	b := make([]rune, 0, 40)
	for _, c := range s {
		if !unicode.IsLetter(c) && !unicode.IsDigit(c) {
			c = '_'
		}
		if b = append(b, c); len(b) == 36 {
			break
		}
	}
	name := string(b)
	base := strings.ToLower(string(b))
	for i := max(r.suffixes[base], 2); r.names[strings.ToLower(name)]; i++ {
		name = string(b) + "_" + strconv.Itoa(i)
		r.suffixes[base] = i + 1
	}
	r.names[strings.ToLower(name)] = true
	return name
}

// paragraph makes the paragraph of a block at a place.
func (r *reader) paragraph(at *place) *flow.Block {
	p := &flow.Block{Kind: flow.Paragraph, Quote: at.quote}
	if at.quote > 0 {
		p.Style = "Quote"
		p.Props.IndentLeft = 720 * at.quote
	}
	switch {
	case at.item != nil:
		it := *at.item
		p.List = &it
		if !it.Continued {
			at.item.Continued = true
			at.item.Task = 0
		} else {
			if p.Style == "" {
				p.Style = "List Paragraph"
			}
			p.Props.IndentLeft = 720 * (it.Level + 1 + at.quote)
		}
	}
	return p
}

// blocks converts the blocks of n. The recursion is as deep as blocks nest,
// which the parser bounds.
func (r *reader) blocks(dst *[]*flow.Block, n *markdown.Node, at place, depth int) {
	for c := range n.Children() {
		if r.c.stop.Stopped() {
			return
		}
		switch c.Kind {
		case markdown.Paragraph:
			p := r.paragraph(&at)
			r.inlines(p, c, flow.Format{})
			*dst = append(*dst, p)
		case markdown.Heading:
			p := r.paragraph(&at)
			p.Heading, p.Style = c.Level, "heading "+strconv.Itoa(c.Level)
			p.Inlines = append(p.Inlines, &flow.Inline{Kind: flow.Anchor, Text: r.headings[c]})
			r.inlines(p, c, r.out.Styles[p.Style])
			*dst = append(*dst, p)
		case markdown.BlockQuote:
			inner := at
			inner.quote++
			r.blocks(dst, c, inner, depth+1)
			if at.item != nil && inner.item != nil {
				at.item = inner.item
			}
		case markdown.List:
			if at.item != nil && !at.item.Continued {
				// The item around begins with a list: its marker stands alone.
				*dst = append(*dst, r.paragraph(&at))
			}
			r.list(dst, c, at, depth)
		case markdown.CodeBlock:
			p := r.paragraph(&at)
			p.Code, p.Style = true, "Source Code"
			if c.Info != "" {
				r.lose("code-language", "the language of a code block is left out")
			}
			// A paragraph for each line.
			for i, line := range strings.Split(strings.TrimSuffix(c.Literal, "\n"), "\n") {
				if i > 0 {
					p = r.paragraph(&at)
					p.Code, p.Style = true, "Source Code"
				}
				p.AddText(line, r.out.Styles["Source Code"], nil)
				*dst = append(*dst, p)
			}
		case markdown.ThematicBreak:
			*dst = append(*dst, &flow.Block{Kind: flow.Rule})
		case markdown.HTMLBlock:
			r.html(dst, c.Literal, &at)
		case markdown.Table:
			*dst = append(*dst, r.table(c))
		}
	}
}

func (r *reader) list(dst *[]*flow.Block, n *markdown.Node, at place, depth int) {
	r.lists++
	id := r.lists
	number := 1
	if n.Ordered {
		number = n.Start
	}
	for item := range n.Children() {
		it := &flow.Item{List: id, Level: min(at.level, 8), Ordered: n.Ordered, Number: number, Type: "disc"}
		if n.Ordered {
			it.Type = [...]string{"1", "a", "i"}[min(at.level, 8)%3]
		}
		switch item.Task {
		case markdown.Unchecked:
			it.Task = 1
		case markdown.Checked:
			it.Task = 2
		}
		number++
		inner := place{quote: at.quote, item: it, level: at.level + 1}
		if item.FirstChild() == nil {
			*dst = append(*dst, r.paragraph(&inner))
			continue
		}
		r.blocks(dst, item, inner, depth+1)
	}
}

func (r *reader) table(n *markdown.Node) *flow.Block {
	g := &flow.Grid{Border: flow.Border{Width: 4}, Widths: make([]int, len(n.Align))}
	for row := range n.Children() {
		out := &flow.Row{Header: row.Header}
		column := 0
		for cell := range row.Children() {
			p := &flow.Block{Kind: flow.Paragraph}
			p.Props.Align = [...]string{"", "left", "center", "right"}[n.Align[column]]
			r.inlines(p, cell, flow.Format{})
			if row.Header {
				for _, in := range p.Inlines {
					in.Bold = true
				}
			}
			out.Cells = append(out.Cells, &flow.Cell{Column: column, ColSpan: 1, RowSpan: 1, Blocks: []*flow.Block{p}})
			column++
		}
		g.Rows = append(g.Rows, out)
	}
	return &flow.Block{Kind: flow.Table, Table: g}
}

// html reads a block of raw HTML as the HTML reader does.
func (r *reader) html(dst *[]*flow.Block, source string, at *place) {
	res, err := htmlread.Read([]byte(source), htmlread.Options{UTF8: true, Resolve: r.c.resolve, Limits: r.lim, LocalLinks: r.c.localLinks})
	if err != nil {
		r.lose("raw-html", "raw HTML beyond the limits is left out")
		return
	}
	if len(res.Defects) > 0 {
		r.lose("raw-html", "parts of raw HTML that could run or be fetched are left out")
	}
	for name, f := range res.Document.Styles {
		if _, ok := r.out.Styles[name]; !ok {
			r.out.Styles[name] = f
		}
	}
	// The lists of the fragment are numbered apart from those of the source.
	base := r.lists
	highest := 0
	stack := slices.Clone(res.Document.Blocks)
	for len(stack) > 0 {
		b := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		b.Props.SpaceBefore, b.Props.SpaceAfter, b.Props.Line = 0, 0, 0
		if b.Kind == flow.Paragraph {
			b.Quote += at.quote
			b.Props.IndentLeft += 720 * at.quote
			if b.List != nil {
				highest = max(highest, b.List.List)
				b.List.List += base
			}
			for _, in := range b.Inlines {
				// The body text of the fragment is that of the document.
				if in.Size == 24 {
					in.Size = 0
				}
			}
		}
		if b.Table != nil {
			for _, row := range b.Table.Rows {
				for _, c := range row.Cells {
					stack = append(stack, c.Blocks...)
				}
			}
		}
	}
	r.lists = base + highest
	*dst = append(*dst, res.Document.Blocks...)
}

// tag is an element that raw HTML in a line has opened.
type tag struct {
	name   string
	format flow.Format
	link   *flow.Link
	skip   bool // its content is left out
}

// dropped are the elements whose content is left out with them.
var dropped = map[string]bool{"script": true, "style": true, "svg": true, "math": true, "iframe": true, "object": true,
	"template": true, "textarea": true, "select": true, "button": true, "canvas": true, "audio": true, "video": true,
	"noembed": true, "noframes": true, "title": true, "xmp": true, "plaintext": true, "frameset": true, "applet": true}

var lineEndings = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")

// inlines converts the content of a block whose text is formatted as base.
func (r *reader) inlines(p *flow.Block, n *markdown.Node, base flow.Format) {
	var open []tag
	current := func(f flow.Format, link *flow.Link) (flow.Format, *flow.Link, bool) {
		if len(open) == 0 {
			return f, link, false
		}
		t := open[len(open)-1]
		f.Bold = f.Bold || t.format.Bold
		f.Italic = f.Italic || t.format.Italic
		f.Underline = f.Underline || t.format.Underline
		f.Strike = f.Strike || t.format.Strike
		f.Mono = f.Mono || t.format.Mono
		if t.format.Vert != 0 {
			f.Vert = t.format.Vert
		}
		if t.link != nil {
			link = t.link
		}
		return f, link, t.skip
	}
	var walk func(n *markdown.Node, f flow.Format, link *flow.Link, depth int)
	walk = func(n *markdown.Node, f flow.Format, link *flow.Link, depth int) {
		for c := range n.Children() {
			format, to, skip := current(f, link)
			if c.Kind == markdown.RawHTML {
				open = r.rawTag(p, c.Literal, open, format, to)
				continue
			}
			if skip {
				continue
			}
			switch c.Kind {
			case markdown.Text:
				// A line ending written as a reference is white space.
				p.AddText(lineEndings.Replace(c.Literal), format, to)
			case markdown.SoftBreak:
				p.AddText(" ", format, to)
			case markdown.HardBreak:
				p.Inlines = append(p.Inlines, &flow.Inline{Kind: flow.Break, Format: format, Link: to})
			case markdown.Code:
				format.Mono = true
				p.AddText(c.Literal, format, to)
			case markdown.Emphasis:
				f := f
				f.Italic = true
				walk(c, f, link, depth+1)
			case markdown.Strong:
				f := f
				f.Bold = true
				walk(c, f, link, depth+1)
			case markdown.Strikethrough:
				f := f
				f.Strike = true
				walk(c, f, link, depth+1)
			case markdown.Link:
				l := r.link(c.Destination, c.Title)
				if l == nil {
					l = link
				}
				walk(c, f, l, depth+1)
				if c.FirstChild() == nil && l != nil {
					// A link without text is a link all the same.
					p.Inlines = append(p.Inlines, &flow.Inline{Kind: flow.Text, Format: format, Link: l})
				}
			case markdown.Image:
				r.image(p, c.Destination, plain(c), format, to)
			case markdown.FootnoteReference:
				key := strings.ToUpper(c.Label)
				def := r.notes[key]
				if def == nil {
					p.AddText("[^"+c.Label+"]", format, to)
					continue
				}
				i, ok := r.noted[key]
				if !ok {
					i = len(r.out.Notes)
					r.noted[key] = i
					r.out.Notes = append(r.out.Notes, &flow.Note{})
					r.pending = append(r.pending, def)
				}
				p.Inlines = append(p.Inlines, &flow.Inline{Kind: flow.NoteRef, Note: i, Format: format})
			}
		}
	}
	walk(n, base, nil, 0)
}

func (r *reader) link(destination, title string) *flow.Link {
	if slug, ok := strings.CutPrefix(destination, "#"); ok {
		if slug == "" {
			return nil
		}
		name, ok := r.slugs[slug]
		if !ok {
			name = slug
		}
		return &flow.Link{Anchor: name, Title: title}
	}
	u, ok := htmlread.Link(destination, false, r.c.localLinks)
	if !ok {
		if destination != "" {
			r.lose("link-target", "a link with a target that may not be followed is kept as its text")
		}
		return nil
	}
	return &flow.Link{URL: u, Title: title}
}

func (r *reader) image(p *flow.Block, src, alt string, f flow.Format, link *flow.Link) {
	img, _ := htmlread.Picture(src, r.c.resolve)
	if img != nil {
		if r.pictures += int64(len(img.Data)); r.pictures > r.lim.MaxPartSize {
			img = nil
		}
	}
	if img == nil {
		r.lose("image", "a picture that is not given is kept as its description")
		p.AddText(alt, f, link)
		return
	}
	img.Alt = alt
	p.Inlines = append(p.Inlines, &flow.Inline{Kind: flow.Picture, Image: img, Format: f, Link: link})
}

const maxTags = 32

// rawTag applies a piece of raw HTML in a line: the usual inline elements
// format the text up to their end tags.
func (r *reader) rawTag(p *flow.Block, source string, open []tag, f flow.Format, link *flow.Link) []tag {
	if strings.HasPrefix(source, "<!") || strings.HasPrefix(source, "<?") {
		return open
	}
	if rest, ok := strings.CutPrefix(source, "</"); ok {
		name := strings.ToLower(strings.TrimRight(rest, "> \t\n"))
		for i := len(open) - 1; i >= 0; i-- {
			if open[i].name == name {
				return open[:i]
			}
		}
		return open
	}
	doc, err := onehtml.ParseFragmentBytes([]byte(source), onehtml.FragmentContext{Namespace: onehtml.HTML, Name: "body"})
	var el onehtml.Node
	if err == nil {
		for n := range doc.Root().Descendants() {
			if n.IsElement() && !n.Synthetic() {
				el = n
				break
			}
		}
	}
	name := strings.ToLower(strings.TrimLeft(source, "<"))
	if i := strings.IndexAny(name, " \t\n/>"); i >= 0 {
		name = name[:i]
	}
	if el.Valid() {
		for a := range el.Attrs() {
			if strings.HasPrefix(strings.ToLower(a.Name()), "on") {
				r.lose("raw-html", "an event handler is left out")
			}
		}
	}
	t := tag{name: name}
	if len(open) > 0 {
		t = open[len(open)-1]
		t.name = name
	}
	switch name {
	case "br":
		if !t.skip {
			p.Inlines = append(p.Inlines, &flow.Inline{Kind: flow.Break, Format: f, Link: link})
		}
		return open
	case "img":
		if !t.skip && el.Valid() {
			src, _ := el.Get("src")
			alt, _ := el.Get("alt")
			r.image(p, src, alt, f, link)
		}
		return open
	case "b", "strong":
		t.format.Bold = true
	case "i", "em":
		t.format.Italic = true
	case "u", "ins":
		t.format.Underline = true
	case "s", "del", "strike":
		t.format.Strike = true
	case "code", "kbd", "samp", "tt":
		t.format.Mono = true
	case "sup":
		t.format.Vert = 1
	case "sub":
		t.format.Vert = -1
	case "a":
		if el.Valid() {
			if href, ok := el.Get("href"); ok {
				title, _ := el.Get("title")
				t.link = r.link(href, title)
			}
		}
	case "span", "small", "big", "mark", "font", "abbr", "cite", "q", "var", "dfn", "time", "label":
	default:
		r.lose("raw-html", "raw HTML that a document cannot hold is left out")
		if !dropped[name] {
			return open
		}
		t.skip = true
	}
	if strings.HasSuffix(source, "/>") || len(open) >= maxTags {
		return open
	}
	return append(open, t)
}

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	return c
}
