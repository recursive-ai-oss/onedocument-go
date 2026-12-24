// Package htmlwrite writes the block tree of package flow as HTML. Every value
// that comes from a file passes through package safeout for the place it is
// written to; this is the only place such values enter a page.
package htmlwrite

import (
	"bufio"
	"encoding/base64"
	"io"
	"iter"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/flow"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/internal/safeout"
)

// Image is a picture offered to a sink.
type Image struct {
	// Name is a file name such as "image1.png", not used twice in one page.
	Name        string
	ContentType string
	Data        []byte
}

// Config is what the options of a writer set.
type Config struct {
	Fragment      bool
	IncludeHidden bool
	Title         string
	Sink          func(Image) (url string, ok bool)
	LocalLinks    bool
}

// Apply sets in c what the option o of a writer says. The public package that
// declares the options sets it.
var Apply func(o any, c *Config)

// NewConfig applies the options.
func NewConfig[O any](opts []O) Config {
	var c Config
	for _, o := range opts {
		Apply(o, &c)
	}
	return c
}

type writer struct {
	w      *bufio.Writer
	c      Config
	d      *flow.Document
	loss   *diag.LossReport
	images int
	shown  limits.Repeats // of the pictures written into the page itself
	refs   []int          // how often each note has been referred to
}

// Write writes d as an HTML5 page, or as its content alone for a fragment.
// Losses it finds are added to loss.
func Write(out io.Writer, d *flow.Document, c Config, loss *diag.LossReport) error {
	w := &writer{w: bufio.NewWriter(out), c: c, d: d, loss: loss, refs: make([]int, len(d.Notes))}
	if !c.Fragment {
		w.head()
	}
	w.blocks(d.Blocks)
	w.notes()
	if !c.Fragment {
		w.s("</body>\n</html>\n")
	}
	return w.w.Flush()
}

func (w *writer) s(parts ...string) {
	for _, p := range parts {
		w.w.WriteString(p) // the error is returned by Flush
	}
}

func (w *writer) head() {
	d := w.d
	w.s("<!DOCTYPE html>\n<html")
	if d.Lang != "" {
		w.s(` lang="`, safeout.Attr(d.Lang), `"`)
	}
	w.s(">\n<head>\n<meta charset=\"utf-8\">\n")
	title := d.Title
	if w.c.Title != "" {
		title = w.c.Title
	}
	w.s("<title>", safeout.Text(title), "</title>\n")
	for _, m := range [][2]string{{"author", d.Author}, {"description", d.Description}, {"keywords", d.Keywords}} {
		if m[1] != "" {
			w.s(`<meta name="`, m[0], `" content="`, safeout.Attr(m[1]), "\">\n")
		}
	}
	w.s("<style>\n")
	var body []string
	if d.Font != "" {
		body = append(body, "font-family:"+safeout.CSSString(d.Font))
	}
	if d.Size > 0 {
		body = append(body, "font-size:"+points(float64(d.Size)/2))
	}
	if c := color(d.Color); c != "" {
		body = append(body, "color:"+c)
	}
	if len(body) > 0 {
		w.s("body{", strings.Join(body, ";"), "}\n")
	}
	w.s("table{border-collapse:collapse}\ntd,th{vertical-align:top;text-align:start;padding:0 5.4pt}\n")
	if len(d.Notes) > 0 {
		w.s("body{counter-reset:note}\na.note-ref{counter-increment:note}\n" +
			"a.note-ref::after{content:counter(note)}\na.note-back::after{content:\"\\21a9\"}\n")
	}
	w.s("</style>\n</head>\n<body>\n")
}

func points(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) + "pt" }

// twips is a length of twentieths of a point.
func twips(v int) string { return points(float64(v) / 20) }

// color returns a CSS colour for six hexadecimal digits, else "".
func color(s string) string {
	if len(s) != 6 {
		return ""
	}
	for i := range len(s) {
		if c := s[i] | 0x20; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return ""
		}
	}
	return "#" + s
}

func border(b flow.Border) string {
	if b.Width <= 0 {
		return ""
	}
	c := color(b.Color)
	if c == "" {
		c = "#000000"
	}
	return points(float64(b.Width)/8) + " solid " + c
}

// attr writes an attribute whose value is safe to escape as it is.
func (w *writer) attr(name, value string) {
	if value != "" {
		w.s(" ", name, `="`, safeout.Attr(value), `"`)
	}
}

// needsPre reports whether white space in the text would collapse.
func needsPre(b *flow.Block) bool {
	space := true // a space at the start of a block collapses away
	for _, in := range b.Inlines {
		switch in.Kind {
		case flow.Text:
			for _, r := range in.Text {
				switch r {
				case ' ':
					if space {
						return true
					}
					space = true
				case '\t', '\n', '\r':
					return true
				default:
					space = false
				}
			}
		case flow.Break:
			space = true
		case flow.Anchor:
		default:
			space = false
		}
	}
	return space && len(b.PlainText()) > 0
}

func blockStyle(b *flow.Block) string {
	p := b.Props
	var s []string
	add := func(name, value string) {
		if value != "" {
			s = append(s, name+":"+value)
		}
	}
	switch p.Align {
	case "left", "center", "right", "justify":
		add("text-align", p.Align)
	}
	if b.List == nil && b.Quote == 0 {
		if p.IndentLeft != 0 {
			add("margin-left", twips(p.IndentLeft))
		}
		if p.IndentRight != 0 {
			add("margin-right", twips(p.IndentRight))
		}
		if p.FirstLine != 0 {
			add("text-indent", twips(p.FirstLine))
		}
	}
	if p.Line > 0 && p.Line != 240 {
		add("line-height", strconv.FormatFloat(float64(p.Line)/240, 'f', -1, 64))
	}
	if c := color(p.Fill); c != "" {
		add("background-color", c)
	}
	add("border-top", border(p.BorderTop))
	add("border-left", border(p.BorderLeft))
	add("border-bottom", border(p.BorderBottom))
	add("border-right", border(p.BorderRight))
	if p.PageBreakBefore {
		add("break-before", "page")
	}
	if needsPre(b) {
		add("white-space", "pre-wrap")
	}
	return strings.Join(s, ";")
}

// className makes a class of a style name: letters, digits, "-" and "_".
func className(style string) string {
	if style == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("s-")
	for _, r := range style {
		if r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 0xA0 && r != 0x2028 && r != 0x2029 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (w *writer) open(tag string, b *flow.Block) {
	w.s("<", tag)
	w.attr("class", className(b.Style))
	if b.Props.RTL {
		w.s(` dir="rtl"`)
	}
	w.attr("style", blockStyle(b))
	w.s(">")
}

// paragraph writes a paragraph as an element of its own.
func (w *writer) paragraph(b *flow.Block) {
	tag := "p"
	if b.Heading >= 1 && b.Heading <= 6 {
		tag = "h" + strconv.Itoa(b.Heading)
	}
	w.open(tag, b)
	if b.Empty() {
		w.inlines(b)
		w.s("<br>")
	} else {
		w.inlines(b)
	}
	w.s("</", tag, ">")
}

// bare reports whether a paragraph needs no element of its own inside a list
// item or a table cell.
func bare(b *flow.Block) bool {
	return b.Kind == flow.Paragraph && b.Heading == 0 && !b.Code && b.Quote == 0 && !b.Props.RTL && b.Style == "" &&
		!b.Empty() && blockStyle(b) == ""
}

type openList struct {
	list    int
	ordered bool
	typ     string
	next    int
	item    bool // an li is open
}

// blocks writes a sequence of blocks, gathering list items, quotations and
// lines of code into their elements.
func (w *writer) blocks(list []*flow.Block) {
	var lists []*openList
	quote := 0
	closeLists := func(depth int) {
		for len(lists) > depth {
			l := lists[len(lists)-1]
			if l.item {
				w.s("</li>\n")
			}
			if l.ordered {
				w.s("</ol>\n")
			} else {
				w.s("</ul>\n")
			}
			lists = lists[:len(lists)-1]
		}
	}
	setQuote := func(n int) {
		n = min(n, 32)
		if n == quote {
			return
		}
		closeLists(0)
		for ; quote < n; quote++ {
			w.s("<blockquote>\n")
		}
		for ; quote > n; quote-- {
			w.s("</blockquote>\n")
		}
	}
	for i := 0; i < len(list); i++ {
		b := list[i]
		if b.Kind == flow.Paragraph {
			setQuote(b.Quote)
		} else {
			setQuote(0)
		}
		if b.Kind == flow.Paragraph && b.List != nil {
			w.item(b, &lists, closeLists)
			continue
		}
		closeLists(0)
		switch b.Kind {
		case flow.Paragraph:
			if b.Code {
				w.s("<pre><code>")
				for first := true; ; first = false {
					if !first {
						w.s("\n")
					} else if strings.HasPrefix(list[i].PlainText(), "\n") || list[i].Empty() {
						w.s("\n") // the parser drops a line break after <pre>
					}
					w.inlines(list[i])
					if i+1 >= len(list) || !sameCode(b, list[i+1]) {
						break
					}
					i++
				}
				w.s("</code></pre>\n")
				continue
			}
			w.paragraph(b)
			w.s("\n")
		case flow.Table:
			w.table(b.Table)
		case flow.Rule:
			w.s("<hr>\n")
		case flow.PageBreak:
			w.s("<div style=\"break-after:page\"></div>\n")
		case flow.Section:
			if b.Hidden {
				w.s("<section hidden>\n")
			} else {
				w.s("<section>\n")
			}
			w.blocks(b.Blocks)
			w.s("</section>\n")
		case flow.Aside:
			w.s("<aside>\n")
			w.blocks(b.Blocks)
			w.s("</aside>\n")
		}
	}
	closeLists(0)
	setQuote(0)
}

func sameCode(a, b *flow.Block) bool {
	return b.Kind == flow.Paragraph && b.Code && b.List == nil && b.Quote == a.Quote && b.Lang == a.Lang
}

func (w *writer) item(b *flow.Block, lists *[]*openList, closeLists func(int)) {
	it := b.List
	level := min(max(it.Level, 0), 8)
	if len(*lists) > level+1 {
		closeLists(level + 1)
	}
	if len(*lists) == level+1 {
		if l := (*lists)[level]; !it.Continued && (l.list != it.List || l.ordered != it.Ordered || l.typ != it.Type) {
			closeLists(level)
		}
	}
	for len(*lists) < level+1 {
		if n := len(*lists); n > 0 && !(*lists)[n-1].item {
			w.s(`<li style="list-style-type:none">`)
			(*lists)[n-1].item = true
		}
		l := &openList{list: it.List, ordered: it.Ordered, typ: it.Type, next: it.Number}
		tag := "ul"
		if it.Ordered {
			tag = "ol"
		}
		w.s("<", tag)
		switch {
		case it.Ordered:
			if it.Number != 1 {
				w.s(` start="`, strconv.Itoa(it.Number), `"`)
			}
			switch it.Type {
			case "a", "A", "i", "I":
				w.s(` type="`, it.Type, `"`)
			}
		case it.Type == "circle" || it.Type == "square":
			w.s(` style="list-style-type:`, it.Type, `"`)
		}
		w.s(">\n")
		*lists = append(*lists, l)
	}
	l := (*lists)[level]
	if it.Continued && l.item {
		w.s("\n")
		w.paragraph(b)
		return
	}
	if l.item {
		w.s("</li>\n")
	}
	w.s("<li")
	if l.ordered && it.Number != l.next {
		w.s(` value="`, strconv.Itoa(it.Number), `"`)
	}
	l.next = it.Number + 1
	l.item = true
	w.s(">")
	if bare(b) {
		w.inlines(b)
	} else {
		w.paragraph(b)
	}
}

func (w *writer) table(t *flow.Grid) {
	w.s("<table")
	var style []string
	switch {
	case t.Width > 0:
		style = append(style, "width:"+twips(t.Width))
	case t.Percent > 0:
		style = append(style, "width:"+strconv.FormatFloat(float64(t.Percent)/100, 'f', -1, 64)+"%")
	}
	switch t.Align {
	case "center":
		style = append(style, "margin-left:auto", "margin-right:auto")
	case "right":
		style = append(style, "margin-left:auto")
	}
	if b := border(t.Border); b != "" {
		style = append(style, "border:"+b)
	}
	w.attr("style", strings.Join(style, ";"))
	w.s(">\n")
	known := false
	for _, v := range t.Widths {
		known = known || v > 0
	}
	if known {
		w.s("<colgroup>")
		for _, v := range t.Widths {
			if v > 0 {
				w.s(`<col style="width:`, twips(v), `">`)
			} else {
				w.s("<col>")
			}
		}
		w.s("</colgroup>\n")
	}
	head := 0
	for head < len(t.Rows) && t.Rows[head].Header {
		head++
	}
	rows := func(tag string, list iter.Seq[*flow.Row]) {
		open := false
		for r := range list {
			if !open {
				w.s("<", tag, ">\n")
				open = true
			}
			w.s("<tr>")
			for _, c := range r.Cells {
				w.cell(t, c, r.Header)
			}
			w.s("</tr>\n")
		}
		if open {
			w.s("</", tag, ">\n")
		}
	}
	if t.Make != nil {
		rows("tbody", t.Make)
	} else {
		rows("thead", slices.Values(t.Rows[:head]))
		rows("tbody", slices.Values(t.Rows[head:]))
	}
	w.s("</table>\n")
}

func (w *writer) cell(t *flow.Grid, c *flow.Cell, header bool) {
	tag := "td"
	if header || c.Header {
		tag = "th"
	}
	w.s("<", tag)
	if c.ColSpan > 1 {
		w.s(` colspan="`, strconv.Itoa(c.ColSpan), `"`)
	}
	if c.RowSpan > 1 {
		w.s(` rowspan="`, strconv.Itoa(c.RowSpan), `"`)
	}
	var style []string
	b := c.Border
	if b.Width == 0 {
		b = t.Border
	}
	if s := border(b); s != "" {
		style = append(style, "border:"+s)
	}
	if s := color(c.Fill); s != "" {
		style = append(style, "background-color:"+s)
	}
	switch c.VAlign {
	case "center":
		style = append(style, "vertical-align:middle")
	case "bottom":
		style = append(style, "vertical-align:bottom")
	}
	if c.Numeric {
		style = append(style, "text-align:right")
	}
	if c.Padding > 0 {
		style = append(style, "padding:"+twips(c.Padding))
	}
	w.attr("style", strings.Join(style, ";"))
	w.s(">")
	if len(c.Blocks) == 1 && bare(c.Blocks[0]) && c.Blocks[0].List == nil {
		w.inlines(c.Blocks[0])
	} else if !(len(c.Blocks) == 1 && c.Blocks[0].Kind == flow.Paragraph && c.Blocks[0].Empty()) {
		w.blocks(c.Blocks)
	}
	w.s("</", tag, ">")
}

func (w *writer) inlines(b *flow.Block) {
	list := b.Inlines
	for i := 0; i < len(list); {
		link := list[i].Link
		j := i + 1
		for j < len(list) && list[j].Link == link {
			j++
		}
		href := ""
		if link != nil {
			href = w.href(link)
		}
		if href != "" {
			w.s(`<a href="`, safeout.Attr(href), `"`)
			w.attr("title", link.Title)
			w.s(">")
		}
		for ; i < j; i++ {
			w.inline(list[i])
		}
		if href != "" {
			w.s("</a>")
		}
	}
}

// href is the address of a link, or "" where it may not be followed.
func (w *writer) href(l *flow.Link) string {
	if l.URL == "" {
		if l.Anchor == "" {
			return ""
		}
		return "#" + l.Anchor
	}
	u, ok := safeout.Link(l.URL, w.c.LocalLinks)
	if !ok {
		w.loss.Add("html.unsafe-link", diag.Omitted, diag.Location{}, "a link with a target that may not be followed is written as its text")
		return ""
	}
	if l.Anchor != "" && !strings.Contains(u, "#") {
		u += "#" + l.Anchor
	}
	return u
}

func (w *writer) inline(in *flow.Inline) {
	switch in.Kind {
	case flow.Break:
		w.s("<br>")
	case flow.Anchor:
		w.s(`<span id="`, safeout.Attr(in.Text), `"></span>`)
	case flow.NoteRef:
		if in.Note < 0 || in.Note >= len(w.refs) {
			return
		}
		n := strconv.Itoa(in.Note + 1)
		w.refs[in.Note]++
		w.s(`<sup><a class="note-ref" href="#fn`, n, `"`)
		if w.refs[in.Note] == 1 {
			w.s(` id="fnref`, n, `"`)
		}
		w.s(">")
		if w.c.Fragment {
			w.s(n) // there is no style sheet to number it
		}
		w.s("</a></sup>")
	case flow.Picture:
		w.picture(in.Image)
	case flow.Math:
		w.s(`<span class="math">`, safeout.Text(in.Text), "</span>")
	case flow.Text:
		w.text(in)
	}
}

func (w *writer) text(in *flow.Inline) {
	f := in.Format
	var style []string
	if c := color(f.Color); c != "" && !strings.EqualFold(f.Color, w.d.Color) {
		style = append(style, "color:"+c)
	}
	if c := color(f.Fill); c != "" {
		style = append(style, "background-color:"+c)
	}
	if f.Size > 0 && f.Size != w.d.Size {
		style = append(style, "font-size:"+points(float64(f.Size)/2))
	}
	if f.Font != "" && f.Font != w.d.Font {
		style = append(style, "font-family:"+safeout.CSSString(f.Font))
	}
	if f.Caps {
		style = append(style, "text-transform:uppercase")
	}
	if f.SmallCaps {
		style = append(style, "font-variant:small-caps")
	}
	var closing []string
	span := len(style) > 0 || f.Lang != "" && f.Lang != w.d.Lang || f.RTL
	if span {
		w.s("<span")
		if f.RTL {
			w.s(` dir="rtl"`)
		}
		if f.Lang != w.d.Lang {
			w.attr("lang", f.Lang)
		}
		w.attr("style", strings.Join(style, ";"))
		w.s(">")
		closing = append(closing, "span")
	}
	wrap := func(on bool, tag string) {
		if on {
			w.s("<", tag, ">")
			closing = append(closing, tag)
		}
	}
	wrap(f.Bold, "strong")
	wrap(f.Italic, "em")
	wrap(f.Underline, "u")
	wrap(f.Strike, "s")
	wrap(f.Vert > 0, "sup")
	wrap(f.Vert < 0, "sub")
	if in.Ruby != "" {
		w.s("<ruby>", safeout.Text(in.Text), "<rt>", safeout.Text(in.Ruby), "</rt></ruby>")
	} else {
		w.s(safeout.Text(in.Text))
	}
	for i := len(closing) - 1; i >= 0; i-- {
		w.s("</", closing[i], ">")
	}
}

// shown reports the content types browsers show.
func shown(contentType string) bool {
	switch contentType {
	case "image/png", "image/jpeg", "image/gif", "image/bmp":
		return true
	}
	return false
}

func (w *writer) picture(img *flow.Image) {
	if img == nil {
		return
	}
	if !shown(img.ContentType) || len(img.Data) == 0 {
		w.loss.Add("html.metafile", diag.Omitted, diag.Location{}, "a picture browsers do not show is written as its description")
		w.s(safeout.Text(img.Alt))
		return
	}
	w.images++
	src := ""
	if w.c.Sink != nil {
		if u, ok := w.c.Sink(Image{Name: "image" + strconv.Itoa(w.images) + "." + img.Ext, ContentType: img.ContentType, Data: img.Data}); ok {
			src = safeout.Attr(u)
		}
	}
	if src == "" && !w.shown.Allow(img.Data) {
		w.loss.Add("html.repeated-picture", diag.Omitted, diag.Location{}, "a picture shown very many times is written as its description after the first times")
		w.s(safeout.Text(img.Alt))
		return
	}
	w.s(`<img src="`)
	if src != "" {
		w.s(src)
	} else {
		w.s("data:", img.ContentType, ";base64,", base64.StdEncoding.EncodeToString(img.Data))
	}
	w.s(`" alt="`, safeout.Attr(img.Alt), `"`)
	if img.Width > 0 && img.Height > 0 {
		w.s(` width="`, strconv.Itoa(img.Width), `" height="`, strconv.Itoa(img.Height), `"`)
	}
	w.s(">")
}

func (w *writer) notes() {
	if len(w.d.Notes) == 0 {
		return
	}
	w.s("<section role=\"doc-endnotes\">\n<ol>\n")
	for i, n := range w.d.Notes {
		id := strconv.Itoa(i + 1)
		w.s(`<li id="fn`, id, `">`)
		back := `<a class="note-back" href="#fnref` + id + `">`
		if w.c.Fragment {
			back += "\u21a9"
		}
		back += "</a>"
		if w.refs[i] == 0 {
			back = ""
		}
		if len(n.Blocks) == 1 && bare(n.Blocks[0]) && n.Blocks[0].List == nil {
			w.inlines(n.Blocks[0])
		} else {
			w.blocks(n.Blocks)
		}
		w.s(back, "</li>\n")
	}
	w.s("</ol>\n</section>\n")
}
