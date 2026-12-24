// Package htmlread reads HTML as the block tree of package flow. The page is
// parsed and its cascade computed as the HTML and CSS standards say (package
// onehtml); this package maps the computed styles to document formatting and
// leaves out, and reports, everything that could run or be fetched.
package htmlread

import (
	"bytes"
	"encoding/base64"
	"errors"
	"math"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/docflow"
	"recursiveai.org/go/onedocument/internal/flow"
	"recursiveai.org/go/onedocument/internal/safeout"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onehtml"
)

// Options say how a page is read.
type Options struct {
	Stop *stop.Check // nil where nothing ends the work
	// Resolve gives the bytes of a picture the page links to. It is handed
	// the address as written.
	Resolve func(address string) ([]byte, bool)
	// KeepInert also keeps the text of controls and fallbacks and links of
	// other schemes.
	KeepInert bool
	// LocalLinks keeps links to files of this computer or of another one.
	LocalLinks bool
	// Language is that of a page that names none.
	Language string
	// UTF8 says the input is a string, whatever it declares.
	UTF8 bool
	// Limits bound the input.
	Limits diag.Limits
}

// Result is a page read.
type Result struct {
	Document *flow.Document
	Loss     diag.LossReport
	Defects  []diag.Defect
}

const (
	maxCells = 200_000
	// maxGrid bounds the rows times the columns of all tables together. A span
	// claims room without content, and whatever writes a table visits every
	// place of it, so the cells alone do not bound the work. A table with no
	// gaps has as many places as cells; the quarter more is for short rows.
	maxGrid = maxCells + maxCells/4
	maxSpan = 1000
	// bodySize is the size of text in half points that needs no naming: 16px.
	bodySize = 24
)

type reader struct {
	o      Options
	data   []byte
	styles *onehtml.Styles
	out    *flow.Document
	res    *Result

	// Text position, to report where an element was left out.
	countedBytes, countedChars int

	targets map[string]string // bookmark name by the id a fragment names
	names   map[string]bool

	lists    int
	cells    int
	grid     int // places taken by the tables read so far
	pictures int64

	dst        *[]*flow.Block
	cur        *flow.Block
	space      bool // the next collapsible space is dropped
	pending    int  // the margin before the next paragraph, twips
	after      int  // the space after the paragraph before
	pageBreak  bool
	anchors    []string
	curOwner   onehtml.Node
	curMargin  int // margin below the element that owns the paragraph
	styleKnown map[string]bool
}

// list is a list element being read.
type list struct {
	id      int
	ordered bool
	typ     string
	next    int
	level   int
}

// item is the list item being read.
type item struct {
	list    *list
	number  int
	started bool
}

// context is what an element inherits from those around it.
type context struct {
	left, right int // indents, twips
	quote       int
	list        *list
	item        *item
	depth       int // of lists
	link        *flow.Link
	underline   bool
	strike      bool
	vert        int
	inlineFill  string
	fill        string
	borders     [4]flow.Border
	lang        string
	heading     int
	class       string
	code        bool
	block       onehtml.Node // the nearest block element
}

// Read reads a page. A page beyond the limits is an error matching
// diag.ErrLimit.
func Read(data []byte, o Options) (*Result, error) {
	o.Limits = o.Limits.WithDefaults()
	lim := o.Limits
	if int64(len(data)) > lim.MaxPartSize {
		return nil, &diag.LimitError{Limit: "MaxPartSize", Max: lim.MaxPartSize}
	}
	opts := []onehtml.ParseOption{onehtml.WithLimits(onehtml.Limits{
		MaxInputBytes: int(min(lim.MaxPartSize, math.MaxInt32)), MaxDepth: lim.MaxXMLDepth,
		MaxAttributes: min(lim.MaxXMLAttributes, 65535), MaxNodes: min(lim.MaxXMLNodes, 4<<20)})}
	switch {
	case o.UTF8:
		opts = append(opts, onehtml.WithEncoding("utf-8"))
	case utf8.Valid(data):
		opts = append(opts, onehtml.WithDefaultEncoding("utf-8"))
	}
	doc, err := onehtml.ParseBytes(data, opts...)
	if err != nil {
		var le *onehtml.LimitError
		if errors.As(err, &le) {
			name := "MaxXMLNodes"
			switch le.Limit {
			case onehtml.LimitDepth:
				name = "MaxXMLDepth"
			case onehtml.LimitAttributes:
				name = "MaxXMLAttributes"
			case onehtml.LimitInputSize:
				name = "MaxPartSize"
			}
			return nil, &diag.LimitError{Limit: name, Max: int64(le.Max)}
		}
		return nil, diag.ErrFormat
	}
	res := &Result{Document: &flow.Document{Size: bodySize, Styles: map[string]flow.Format{}, Lang: o.Language}}
	r := &reader{o: o, data: data, styles: doc.Style(), out: res.Document, res: res, targets: map[string]string{},
		names: map[string]bool{}, styleKnown: map[string]bool{}, space: true}
	r.dst = &r.out.Blocks
	root := doc.DocumentElement()
	r.collectTargets(root)
	ctx := context{block: root}
	if root.Valid() {
		if v, ok := root.Get("lang"); ok && v != "" {
			r.out.Lang = v
		}
		r.element(root, ctx)
	}
	r.flush()
	return res, nil
}

func (r *reader) collectTargets(root onehtml.Node) {
	for n := range root.Descendants() {
		if n.Is("a") || n.Is("area") {
			href, ok := n.Get("href")
			href = trimURL(href)
			if id, found := strings.CutPrefix(href, "#"); ok && found && id != "" {
				r.bookmark(fragment(id))
			}
		}
	}
}

func fragment(s string) string {
	if d, err := url.PathUnescape(s); err == nil {
		return d
	}
	return s
}

// bookmark is the name Word takes for an id: letters, digits and underscores,
// at most 40 characters, starting with a letter.
func (r *reader) bookmark(id string) string {
	if name, ok := r.targets[id]; ok {
		return name
	}
	var b []rune
	for _, c := range id {
		if !unicode.IsLetter(c) && !unicode.IsDigit(c) {
			c = '_'
		}
		if len(b) == 0 && !unicode.IsLetter(c) {
			b = append(b, 'b')
		}
		if b = append(b, c); len(b) >= 36 {
			break
		}
	}
	name := string(b[:min(len(b), 40)])
	if name == "" {
		name = "b"
	}
	for i, base := 2, name; r.names[strings.ToLower(name)]; i++ {
		name = base + "_" + strconv.Itoa(i)
	}
	r.names[strings.ToLower(name)] = true
	r.targets[id] = name
	return name
}

// trimURL removes what a browser removes from an address before reading it
// (URL Standard, basic URL parser).
func trimURL(s string) string {
	s = strings.TrimFunc(s, func(c rune) bool { return c <= ' ' })
	return strings.Map(func(c rune) rune {
		if c == '\t' || c == '\n' || c == '\r' {
			return -1
		}
		return c
	}, s)
}

// Link reads the address of a link: ok is false for one that is not kept.
// Relative addresses and fragments are kept, and of the schemes those of
// safeout.Link; with inert every scheme but those that run or read. Links to
// local files are kept only with local.
func Link(href string, inert, local bool) (string, bool) {
	href = trimURL(href)
	if href == "" {
		return "", false
	}
	if u, ok := safeout.Link(href, local); ok {
		return u, true
	}
	if safeout.Local(href) {
		return "", false
	}
	scheme, rest, found := strings.Cut(href, ":")
	if i := strings.IndexAny(href, "/?#"); found && (i < 0 || i > len(scheme)) {
		switch s := strings.ToLower(scheme); s {
		case "javascript", "vbscript", "data", "blob", "file":
			return "", false
		case "sms":
			return href, rest != ""
		default:
			for _, c := range s {
				if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.') {
					return "", false
				}
			}
			return href, inert && s != ""
		}
	}
	return "", false
}

func (r *reader) drop(n onehtml.Node, code, message string) {
	loc := diag.Location{}
	if start := n.StartTagSpan().Start; start >= 0 && start <= len(r.data) {
		if start < r.countedBytes {
			r.countedBytes, r.countedChars = 0, 0
		}
		r.countedChars += utf8.RuneCount(r.data[r.countedBytes:start])
		r.countedBytes = start
		loc.Offset, loc.HasOffset = int64(r.countedChars), true
	}
	r.res.Loss.Add("html."+code, diag.Omitted, loc, message)
	if len(r.res.Defects) < r.o.Limits.MaxDefects {
		r.res.Defects = append(r.res.Defects, diag.Defect{Code: "html.dropped", Severity: diag.Repaired, Message: message, Location: loc})
	}
}

// px parses a computed length in pixels.
func px(v string) (float64, bool) {
	s, ok := strings.CutSuffix(v, "px")
	if !ok {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) {
		return 0, false
	}
	return max(-100_000, min(f, 100_000)), true
}

// twips of a computed length; 15 twips are a pixel.
func twips(v string) int {
	f, _ := px(v)
	return int(math.Round(f * 15))
}

// color reads a computed colour as six hexadecimal digits, "" for none or
// transparent.
func color(v string) string {
	s, ok := strings.CutPrefix(v, "rgb(")
	alpha := false
	if !ok {
		s, ok = strings.CutPrefix(v, "rgba(")
		alpha = true
	}
	if !ok {
		return ""
	}
	parts := strings.FieldsFunc(strings.TrimSuffix(s, ")"), func(c rune) bool { return c == ',' || c == ' ' || c == '/' })
	if len(parts) < 3 {
		return ""
	}
	if alpha && len(parts) > 3 {
		if a, err := strconv.ParseFloat(parts[3], 64); err != nil || a == 0 {
			return ""
		}
	}
	const digits = "0123456789ABCDEF"
	var out [6]byte
	for i := range 3 {
		f, err := strconv.ParseFloat(parts[i], 64)
		if err != nil {
			return ""
		}
		n := int(max(0, min(math.Round(f), 255)))
		out[2*i], out[2*i+1] = digits[n>>4], digits[n&15]
	}
	return string(out[:])
}

// font is the typeface of a computed font-family, "" for the reader's own.
func font(v string) (name string, mono bool) {
	first, _, _ := strings.Cut(v, ",")
	if strings.HasPrefix(first, `"`) {
		if end := strings.IndexByte(v[1:], '"'); end >= 0 {
			first = v[:end+2]
		}
	}
	first = strings.Trim(strings.TrimSpace(first), `"'`)
	switch strings.ToLower(first) {
	case "serif", "cursive", "fantasy", "system-ui", "ui-serif", "math", "emoji":
		return "", false
	case "sans-serif", "ui-sans-serif":
		return "Arial", false
	case "monospace", "ui-monospace":
		return "Courier New", true
	}
	mono = strings.Contains(strings.ToLower(v), "monospace")
	if len(first) > 100 {
		first = ""
	}
	return first, mono
}

// format is the formatting of text directly in an element of this style.
func (r *reader) format(s *onehtml.ComputedStyle, ctx context) flow.Format {
	f := flow.Format{Underline: ctx.underline, Strike: ctx.strike, Vert: ctx.vert, Fill: ctx.inlineFill, Lang: ctx.lang}
	if w, err := strconv.Atoi(s.Get("font-weight")); err == nil {
		f.Bold = w >= 600
	}
	switch v := s.Get("font-style"); {
	case v == "italic", strings.HasPrefix(v, "oblique"):
		f.Italic = true
	}
	if c := color(s.Get("color")); c != "000000" {
		f.Color = c
	}
	if size, ok := px(s.Get("font-size")); ok && size > 0 {
		f.Size = max(2, min(int(math.Round(size*1.5)), 3276))
	}
	f.Font, f.Mono = font(s.Get("font-family"))
	f.SmallCaps = strings.Contains(s.Get("font-variant-caps"), "small-caps")
	f.Caps = s.Get("text-transform") == "uppercase"
	return f
}

func isRTL(s string) bool {
	for _, c := range s {
		if unicode.Is(unicode.Hebrew, c) || unicode.Is(unicode.Arabic, c) || unicode.Is(unicode.Syriac, c) || unicode.Is(unicode.Thaana, c) {
			return true
		}
	}
	return false
}

// paragraph returns the open paragraph, opening one in ctx.
func (r *reader) paragraph(ctx context) *flow.Block {
	if r.cur != nil {
		return r.cur
	}
	owner := ctx.block
	s := r.styles.ComputedStyle(owner)
	b := &flow.Block{Kind: flow.Paragraph, Heading: ctx.heading, Quote: ctx.quote, Code: ctx.code}
	p := &b.Props
	p.IndentLeft, p.IndentRight = ctx.left, ctx.right
	p.RTL = s.Get("direction") == "rtl"
	switch s.Get("text-align") {
	case "left", "-webkit-left":
		p.Align = "left"
	case "right", "-webkit-right":
		p.Align = "right"
	case "center", "-webkit-center":
		p.Align = "center"
	case "justify":
		p.Align = "justify"
	case "end":
		p.Align = "right"
		if p.RTL {
			p.Align = "left"
		}
	}
	p.FirstLine = twips(s.Get("text-indent"))
	if lh, ok := px(s.Get("line-height")); ok {
		if size, ok := px(s.Get("font-size")); ok && size > 0 {
			if v := int(math.Round(lh / size * 240)); v > 0 && v < 31680 {
				p.Line = v
			}
		}
	}
	p.Fill = ctx.fill
	p.BorderTop, p.BorderLeft, p.BorderBottom, p.BorderRight = ctx.borders[0], ctx.borders[1], ctx.borders[2], ctx.borders[3]
	p.SpaceBefore = max(0, min(r.pending, 31680)-r.after)
	p.PageBreakBefore = r.pageBreak
	r.pending, r.after, r.pageBreak = 0, 0, false
	switch {
	case ctx.heading > 0:
		b.Style = "heading " + strconv.Itoa(ctx.heading)
	case ctx.class != "":
		b.Style = ctx.class
	case ctx.quote > 0 && ctx.item == nil:
		b.Style = "Quote"
	}
	if it := ctx.item; it != nil && it.list.typ != "none" {
		b.List = &flow.Item{List: it.list.id, Level: it.list.level, Ordered: it.list.ordered, Number: it.number,
			Type: it.list.typ, Continued: it.started}
		if it.started {
			b.Style = "List Paragraph"
			p.IndentLeft = 720*(it.list.level+1) + ctx.left
		}
		it.started = true
	}
	if b.Style != "" && !r.styleKnown[b.Style] {
		r.styleKnown[b.Style] = true
		base := context{lang: r.out.Lang}
		f := r.format(s, base)
		f.Fill = ""
		r.out.Styles[b.Style] = f
	}
	for _, name := range r.anchors {
		b.Inlines = append(b.Inlines, &flow.Inline{Kind: flow.Anchor, Text: name})
	}
	r.anchors = nil
	r.cur, r.space = b, true
	r.curOwner, r.curMargin = owner, 0
	switch owner.Name() {
	case "body", "html", "td", "th":
	default:
		r.curMargin = twips(s.Get("margin-bottom"))
	}
	return b
}

// flush ends the open paragraph.
func (r *reader) flush() {
	b := r.cur
	if b == nil {
		return
	}
	r.cur, r.space = nil, true
	trim := func() {
		for i := len(b.Inlines) - 1; i >= 0 && !b.Code; i-- {
			in := b.Inlines[i]
			if in.Kind == flow.Anchor {
				continue
			}
			if in.Kind == flow.Text {
				in.Text = strings.TrimRight(in.Text, " ")
				if in.Text == "" {
					continue
				}
			}
			return
		}
	}
	trim()
	// A line break at the end of a block shows no further line.
	for i := len(b.Inlines) - 1; i >= 0; i-- {
		if in := b.Inlines[i]; in.Kind == flow.Break {
			b.Inlines = append(b.Inlines[:i], b.Inlines[i+1:]...)
			trim()
			break
		} else if in.Kind != flow.Anchor && !(in.Kind == flow.Text && in.Text == "") {
			break
		}
	}
	b.Props.SpaceAfter = max(0, min(r.curMargin, 31680))
	r.after = b.Props.SpaceAfter
	*r.dst = append(*r.dst, b)
}

// text adds the text of a node inside the element of style s.
func (r *reader) text(t string, s *onehtml.ComputedStyle, ctx context) {
	collapse, breaks := true, false
	switch s.Get("white-space-collapse") {
	case "preserve", "break-spaces":
		collapse = false
	case "preserve-breaks":
		breaks = true
	}
	if s.Get("visibility") != "visible" {
		return
	}
	if collapse {
		var b strings.Builder
		space := r.space || r.cur == nil
		for _, c := range t {
			switch {
			case c == '\n' && breaks:
				b.WriteByte('\n')
				space = true
			case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
				if !space {
					b.WriteByte(' ')
					space = true
				}
			default:
				b.WriteRune(c)
				space = false
			}
		}
		t = b.String()
		if t == "" {
			return
		}
		r.paragraph(ctx)
		r.space = space
	} else {
		if t == "" {
			return
		}
		t = strings.ReplaceAll(t, "\r", "")
		r.paragraph(ctx)
		r.space = false
	}
	f := r.format(s, ctx)
	f.RTL = s.Get("direction") == "rtl" && isRTL(t)
	r.cur.AddText(t, f, ctx.link)
}

var controls = map[string]bool{"input": true, "button": true, "select": true, "textarea": true, "option": true,
	"output": true, "meter": true, "progress": true, "datalist": true, "optgroup": true}

func blockDisplay(d string) bool {
	switch d {
	case "block", "list-item", "flex", "grid", "flow-root", "table", "table-caption", "table-row", "table-cell",
		"table-row-group", "table-header-group", "table-footer-group":
		return true
	}
	return false
}

// screen reports what an element is left out for, and whether the text in it
// is read all the same.
func (r *reader) screen(n onehtml.Node) (skip bool) {
	name := n.Name()
	for a := range n.Attrs() {
		if k := strings.ToLower(a.Name()); len(k) > 2 && strings.HasPrefix(k, "on") {
			r.drop(n, "event-handler", "an event handler is left out")
			break
		}
	}
	if ns := n.Namespace(); ns != onehtml.HTML {
		code := "svg"
		if name == "math" {
			code = "math"
		}
		r.drop(n, code, "inline SVG and MathML are left out")
		return true
	}
	switch name {
	case "script":
		r.drop(n, "script", "a script is left out")
		return true
	case "link":
		rel, _ := n.Get("rel")
		for _, f := range strings.Fields(rel) {
			if strings.EqualFold(f, "stylesheet") {
				r.drop(n, "linked-stylesheet", "a linked style sheet is not fetched")
			}
		}
		return true
	case "iframe", "frame", "frameset", "object", "embed", "applet":
		r.drop(n, "embedded-content", "embedded content is left out")
		return !r.o.KeepInert
	case "canvas", "audio", "video":
		r.drop(n, "media", "media is left out")
		return !r.o.KeepInert
	case "style", "template", "title", "meta", "base":
		return true
	case "form":
		r.drop(n, "form", "a form is left out; its text stays")
	}
	if controls[name] {
		// The controls inside a control are part of it.
		for p := n.Parent(); p.IsElement(); p = p.Parent() {
			if controls[p.Name()] {
				return false
			}
		}
		r.drop(n, "form-control", "a form control is left out")
		return !r.o.KeepInert
	}
	return false
}

// head reads what the head of the page says of the document.
func (r *reader) head(n onehtml.Node) {
	for c := range n.DescendantElements() {
		switch c.Name() {
		case "title":
			if r.out.Title == "" && c.Namespace() == onehtml.HTML {
				r.out.Title = strings.Join(strings.Fields(c.TextContent()), " ")
			}
		case "meta":
			name, _ := c.Get("name")
			content, _ := c.Get("content")
			switch strings.ToLower(name) {
			case "author":
				r.out.Author = content
			case "description":
				r.out.Description = content
			case "keywords":
				r.out.Keywords = content
			}
		}
		r.screen(c)
	}
}

func (r *reader) children(n onehtml.Node, ctx context) {
	var s *onehtml.ComputedStyle
	for c := range n.Children() {
		switch c.Kind() {
		case onehtml.TextNode:
			if s == nil {
				s = r.styles.ComputedStyle(n)
			}
			r.text(c.Data(), s, ctx)
		case onehtml.ElementNode:
			r.element(c, ctx)
		}
	}
}

// inertText adds the text a control or a fallback holds in an attribute.
func (r *reader) inertText(n onehtml.Node, ctx context) {
	if n.Name() != "input" {
		return
	}
	typ, _ := n.Get("type")
	switch strings.ToLower(typ) {
	case "hidden", "password", "file", "image", "checkbox", "radio":
		return
	}
	if v, ok := n.Get("value"); ok && v != "" {
		r.text(" "+v+" ", r.styles.ComputedStyle(n), ctx)
	}
}

// element reads one element. The recursion is as deep as the page is nested,
// which the parser bounds.
func (r *reader) element(n onehtml.Node, ctx context) {
	if r.o.Stop.Stopped() {
		return
	}
	name := n.Name()
	if name == "head" && n.Namespace() == onehtml.HTML {
		r.head(n)
		return
	}
	if r.screen(n) {
		return
	}
	s := r.styles.ComputedStyle(n)
	display := s.Get("display")
	if display == "none" {
		// Controls are not shown by their nature when inert text is kept.
		if !(r.o.KeepInert && (controls[name] || name == "noembed")) {
			r.drop(n, "hidden", "hidden content is left out")
			return
		}
	}
	if v, ok := n.Get("lang"); ok && v != r.out.Lang {
		ctx.lang = v
	}
	if id, ok := n.Get("id"); ok {
		if mark, ok := r.targets[id]; ok {
			r.anchor(mark)
		}
	}
	if v, ok := n.Get("name"); ok && name == "a" {
		if mark, ok := r.targets[v]; ok {
			r.anchor(mark)
		}
	}
	for _, d := range strings.Fields(s.Get("text-decoration-line")) {
		switch d {
		case "underline":
			ctx.underline = true
		case "line-through":
			ctx.strike = true
		}
	}
	switch s.Get("vertical-align") {
	case "super":
		ctx.vert = 1
	case "sub":
		ctx.vert = -1
	}
	switch name {
	case "br":
		r.paragraph(ctx).Inlines = append(r.paragraph(ctx).Inlines, &flow.Inline{Kind: flow.Break, Format: r.format(s, ctx), Link: ctx.link})
		r.space = true
		return
	case "img":
		r.image(n, s, ctx)
		return
	case "a":
		if href, ok := n.Get("href"); ok {
			ctx.link = r.link(n, href)
		}
	}
	if controls[name] {
		r.inertText(n, ctx)
		if name == "option" {
			r.text(" ", s, ctx)
		}
	}

	if !blockDisplay(display) {
		if c := color(s.Get("background-color")); c != "" {
			ctx.inlineFill = c
		}
		r.children(n, ctx)
		return
	}

	// A block element.
	r.flush()
	if breaks(s.Get("break-before"), s.Get("page-break-before")) {
		r.pageBreak = true
	}
	root := name == "html" || name == "body"
	if !root {
		ctx.block = n
		r.pending = max(r.pending, twips(s.Get("margin-top")))
		switch name {
		case "ul", "ol", "menu", "li", "table", "td", "th", "tbody", "thead", "tfoot", "tr", "dir":
		default:
			ctx.left += twips(s.Get("margin-left")) + twips(s.Get("padding-left"))
			ctx.right += twips(s.Get("margin-right")) + twips(s.Get("padding-right"))
			ctx.left, ctx.right = max(-31680, min(ctx.left, 31680)), max(-31680, min(ctx.right, 31680))
			if c := color(s.Get("background-color")); c != "" {
				ctx.fill = c
			}
			if name != "hr" {
				for i, side := range []string{"top", "left", "bottom", "right"} {
					if b := edge(s, side); b.Width > 0 {
						ctx.borders[i] = b
					}
				}
			}
		}
	} else {
		ctx.block = n
	}
	ctx.inlineFill = ""
	switch name {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		ctx.heading = int(name[1] - '0')
	case "blockquote":
		ctx.quote++
	case "pre":
		ctx.code = true
	}
	if class, ok := n.Get("class"); ok && !root && name != "ul" && name != "ol" && name != "table" && name != "tr" && name != "section" && name != "div" {
		if f := strings.Fields(class); len(f) > 0 {
			c := strings.TrimPrefix(f[0], "s-")
			if c != "" && len(c) <= 100 && !strings.EqualFold(c, "normal") && !strings.HasPrefix(strings.ToLower(c), "heading ") {
				ctx.class = c
			}
		}
	}

	switch name {
	case "hr":
		*r.dst = append(*r.dst, &flow.Block{Kind: flow.Rule})
		r.after = 0
		return
	case "table":
		r.table(n, s, ctx)
	case "ul", "ol", "menu", "dir":
		r.listElement(n, s, ctx)
	case "li":
		r.listItem(n, ctx)
	default:
		if display == "table" {
			r.table(n, s, ctx)
		} else {
			r.children(n, ctx)
		}
	}
	r.flush()
	if !root {
		r.pending = max(r.pending, twips(s.Get("margin-bottom")))
	}
	if breaks(s.Get("break-after"), s.Get("page-break-after")) {
		r.pageBreak = true
	}
}

func breaks(a, b string) bool {
	switch a {
	case "page", "left", "right", "always", "recto", "verso":
		return true
	}
	switch b {
	case "left", "right", "always":
		return true
	}
	return false
}

// edge is the border of one side.
func edge(s *onehtml.ComputedStyle, side string) flow.Border {
	switch s.Get("border-" + side + "-style") {
	case "", "none", "hidden":
		return flow.Border{}
	}
	w, ok := px(s.Get("border-" + side + "-width"))
	if !ok || w <= 0 {
		return flow.Border{}
	}
	return flow.Border{Width: max(2, min(int(math.Round(w*6)), 96)), Color: color(s.Get("border-" + side + "-color"))}
}

func (r *reader) anchor(mark string) {
	if r.cur != nil {
		r.cur.Inlines = append(r.cur.Inlines, &flow.Inline{Kind: flow.Anchor, Text: mark})
	} else if len(r.anchors) < 100 {
		r.anchors = append(r.anchors, mark)
	}
}

func (r *reader) link(n onehtml.Node, href string) *flow.Link {
	title, _ := n.Get("title")
	if t := trimURL(href); strings.HasPrefix(t, "#") {
		if len(t) == 1 {
			return nil
		}
		return &flow.Link{Anchor: r.bookmark(fragment(t[1:])), Title: title}
	}
	u, ok := Link(href, r.o.KeepInert, r.o.LocalLinks)
	if !ok {
		if trimURL(href) != "" {
			r.drop(n, "unsafe-link", "a link with a target that may not be followed is left out; its text stays")
		}
		return nil
	}
	return &flow.Link{URL: u, Title: title}
}

// dimension reads a width or height attribute in pixels.
func dimension(n onehtml.Node, s *onehtml.ComputedStyle, name string) int {
	if v, ok := px(s.Get(name)); ok && v > 0 {
		return int(math.Round(v))
	}
	v, _ := n.Get(name)
	v = strings.TrimSuffix(strings.TrimSpace(v), "px")
	if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 && f < 100_000 {
		return int(math.Round(f))
	}
	return 0
}

// data reads a data: address (RFC 2397).
func data(address string) ([]byte, bool) {
	head, body, ok := strings.Cut(address[len("data:"):], ",")
	if !ok {
		return nil, false
	}
	if i := strings.LastIndexByte(head, ';'); i >= 0 && strings.EqualFold(strings.TrimSpace(head[i+1:]), "base64") {
		if d, err := url.PathUnescape(body); err == nil {
			body = d
		}
		body = strings.Map(func(c rune) rune {
			if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' {
				return -1
			}
			return c
		}, body)
		out, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(body, "="))
		return out, err == nil
	}
	d, err := url.PathUnescape(body)
	return []byte(d), err == nil
}

// Picture makes the picture at an address: from a data: address, or from what
// resolve gives. Without a picture it returns the loss code that says why.
func Picture(address string, resolve func(string) ([]byte, bool)) (*flow.Image, string) {
	var bytes_ []byte
	trimmed := strings.TrimSpace(address)
	if len(trimmed) >= 5 && strings.EqualFold(trimmed[:5], "data:") {
		b, ok := data(trimmed)
		if !ok {
			return nil, "image-unreadable"
		}
		bytes_ = b
	} else {
		ok := false
		if resolve != nil && address != "" {
			bytes_, ok = resolve(address)
		}
		if !ok {
			return nil, "external-image"
		}
	}
	img := &flow.Image{}
	docflow.Fill(img, bytes.Clone(bytes_))
	if img.ContentType == "" {
		return nil, "image-format"
	}
	return img, ""
}

func (r *reader) image(n onehtml.Node, s *onehtml.ComputedStyle, ctx context) {
	src, _ := n.Get("src")
	alt, _ := n.Get("alt")
	var img *flow.Image
	why := ""
	if src != "" {
		img, why = Picture(src, r.o.Resolve)
		if img != nil {
			if r.pictures += int64(len(img.Data)); r.pictures > r.o.Limits.MaxPartSize {
				img, why = nil, "image-unreadable"
			}
		}
	}
	if img == nil {
		if why != "" {
			r.drop(n, why, "a picture is left out; its description stays")
		}
		if alt != "" {
			r.text(alt, s, ctx)
		}
		return
	}
	img.Alt = alt
	w, h := dimension(n, s, "width"), dimension(n, s, "height")
	switch {
	case w > 0 && h > 0:
		img.Width, img.Height = w, h
	case w > 0 && img.Width > 0:
		img.Height = max(1, int(int64(img.Height)*int64(w)/int64(img.Width)))
		img.Width = w
	case h > 0 && img.Height > 0:
		img.Width = max(1, int(int64(img.Width)*int64(h)/int64(img.Height)))
		img.Height = h
	}
	b := r.paragraph(ctx)
	b.Inlines = append(b.Inlines, &flow.Inline{Kind: flow.Picture, Image: img, Link: ctx.link, Format: r.format(s, ctx)})
	r.space = false
}

func listType(v string) string {
	switch v {
	case "lower-alpha", "lower-latin", "lower-greek":
		return "a"
	case "upper-alpha", "upper-latin":
		return "A"
	case "lower-roman":
		return "i"
	case "upper-roman":
		return "I"
	case "disc", "circle", "square", "none":
		return v
	}
	return "1"
}

func (r *reader) listElement(n onehtml.Node, s *onehtml.ComputedStyle, ctx context) {
	r.lists++
	typ := listType(s.Get("list-style-type"))
	l := &list{id: r.lists, typ: typ, next: 1, level: min(ctx.depth, 8)}
	l.ordered = typ != "disc" && typ != "circle" && typ != "square" && typ != "none"
	if v, ok := n.Get("start"); ok {
		if i, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && i >= 0 && i < 1<<20 {
			l.next = i
		}
	}
	ctx.list, ctx.item = l, nil
	ctx.depth++
	r.children(n, ctx)
}

func (r *reader) listItem(n onehtml.Node, ctx context) {
	l := ctx.list
	if l == nil {
		r.lists++
		l = &list{id: r.lists, typ: "disc", next: 1}
	}
	s := r.styles.ComputedStyle(n)
	if typ := listType(s.Get("list-style-type")); typ != l.typ {
		// An item of another kind starts a list of its own.
		r.lists++
		ordered := typ != "disc" && typ != "circle" && typ != "square" && typ != "none"
		l = &list{id: r.lists, typ: typ, ordered: ordered, next: l.next, level: l.level}
	}
	if v, ok := n.Get("value"); ok && l.ordered {
		if i, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && i >= 0 && i < 1<<20 && i != l.next {
			r.lists++
			next := *l
			next.id, next.next = r.lists, i
			l = &next
			if ctx.list != nil {
				*ctx.list = next
				l = ctx.list
			}
		}
	}
	ctx.item = &item{list: l, number: l.next}
	l.next++
	r.children(n, ctx)
}

// percent reads a percentage in hundredths.
func percent(v string) int {
	s, ok := strings.CutSuffix(v, "%")
	if !ok {
		return 0
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f <= 0 || f > 1000 {
		return 0
	}
	return int(math.Round(f * 100))
}

type row struct {
	node   onehtml.Node
	header bool
	left   int // rows of its group after it
}

func (r *reader) table(n onehtml.Node, s *onehtml.ComputedStyle, ctx context) {
	var head, body, foot []row
	var cols []int
	var captions []onehtml.Node
	group := func(list *[]row, nodes []onehtml.Node, header bool) {
		for i, tr := range nodes {
			*list = append(*list, row{tr, header, len(nodes) - 1 - i})
		}
	}
	var loose []onehtml.Node
	col := func(c onehtml.Node) {
		span := spanOf(c, "span")
		w := twips(r.styles.ComputedStyle(c).Get("width"))
		for range span {
			if len(cols) < maxSpan {
				cols = append(cols, w)
			}
		}
	}
	for c := range n.Children() {
		if !c.IsElement() {
			continue
		}
		if r.styles.ComputedStyle(c).Get("display") == "none" && c.Name() != "col" && c.Name() != "colgroup" {
			r.drop(c, "hidden", "hidden content is left out")
			continue
		}
		switch c.Name() {
		case "caption":
			captions = append(captions, c)
		case "col":
			col(c)
		case "colgroup":
			any_ := false
			for cc := range c.Children() {
				if cc.Is("col") {
					col(cc)
					any_ = true
				}
			}
			if !any_ {
				col(c)
			}
		case "tr":
			loose = append(loose, c)
		case "thead", "tbody", "tfoot":
			group(&body, loose, false)
			loose = nil
			var rows []onehtml.Node
			for tr := range c.Children() {
				if !tr.Is("tr") {
					continue
				}
				if r.styles.ComputedStyle(tr).Get("display") == "none" {
					r.drop(tr, "hidden", "hidden content is left out")
					continue
				}
				rows = append(rows, tr)
			}
			switch c.Name() {
			case "thead":
				group(&head, rows, true)
			case "tfoot":
				group(&foot, rows, false)
			default:
				group(&body, rows, false)
			}
		}
	}
	group(&body, loose, false)
	for _, c := range captions {
		r.element(c, ctx)
	}
	rows := append(append(head, body...), foot...)

	t := &flow.Grid{Border: edge(s, "top"), Width: 0}
	if w := s.Get("width"); percent(w) > 0 {
		t.Percent = percent(w)
	} else {
		t.Width = max(0, min(twips(w), 31680))
	}
	align, _ := n.Get("align")
	switch {
	case strings.EqualFold(align, "center"), s.Get("margin-left") == "auto" && s.Get("margin-right") == "auto":
		t.Align = "center"
	case strings.EqualFold(align, "right"), s.Get("margin-left") == "auto":
		t.Align = "right"
	}
	occupied := map[[2]int]bool{}
	columns := len(cols)
	if len(rows) > 0 {
		columns = min(columns, max(0, maxGrid-r.grid)/len(rows))
	}
	reached := 0 // rows that cells or their spans reach
	widths := map[int]int{}
	leading := true
	outer, outerAfter := r.dst, 0
	for ri, tr := range rows {
		out := &flow.Row{}
		column := 0
		allHeaders, count := true, 0
		rowStyle := r.styles.ComputedStyle(tr.node)
		r.screen(tr.node)
		for cell := range tr.node.Children() {
			if !cell.Is("td") && !cell.Is("th") {
				continue
			}
			for occupied[[2]int{ri, column}] {
				column++
			}
			cs := r.styles.ComputedStyle(cell)
			if cs.Get("display") == "none" {
				r.drop(cell, "hidden", "hidden content is left out")
				continue
			}
			colspan, rowspan := spanOf(cell, "colspan"), spanOf(cell, "rowspan")
			if v, ok := cell.Get("rowspan"); ok && strings.TrimSpace(v) == "0" {
				rowspan = tr.left + 1
			}
			rowspan = min(rowspan, tr.left+1)
			left := max(0, maxGrid-r.grid)
			if colspan > 1 {
				// Pages write a huge colspan to mean the whole width. In a long
				// table it ends early, or it alone would fill the grid.
				colspan = max(1, min(colspan, left/2/len(rows)-column))
			}
			if column >= maxSpan || r.cells+colspan*rowspan > maxCells ||
				max(columns, column+colspan)*(ri+rowspan) > left {
				r.drop(cell, "table-size", "the further cells of a very large table are left out")
				break
			}
			r.cells += colspan * rowspan
			for i := range rowspan {
				for j := range colspan {
					occupied[[2]int{ri + i, column + j}] = true
				}
			}
			c := &flow.Cell{Column: column, ColSpan: colspan, RowSpan: rowspan, Header: cell.Is("th")}
			allHeaders = allHeaders && c.Header
			count++
			for _, style := range []*onehtml.ComputedStyle{cs, rowStyle, r.styles.ComputedStyle(tr.node.Parent())} {
				if c.Fill == "" {
					c.Fill = color(style.Get("background-color"))
				}
			}
			written, _ := cell.Get("style")
			attribute, _ := cell.Get("valign")
			switch v := cs.Get("vertical-align"); v {
			case "top", "bottom":
				c.VAlign = v
			case "middle":
				if strings.Contains(strings.ToLower(written+attribute), "middle") {
					c.VAlign = "center"
				}
			}
			for _, side := range []string{"top", "left", "bottom", "right"} {
				if c.Border = edge(cs, side); c.Border.Width > 0 {
					break
				}
			}
			if colspan == 1 && widths[column] == 0 {
				widths[column] = max(0, min(twips(cs.Get("width")), 31680))
			}
			inner := context{block: cell, lang: ctx.lang, link: ctx.link, depth: 0}
			if v, ok := cell.Get("lang"); ok {
				inner.lang = v
			}
			if id, ok := cell.Get("id"); ok {
				if mark, ok := r.targets[id]; ok {
					r.anchors = append(r.anchors, mark)
				}
			}
			r.screen(cell)
			r.flush()
			pending, after := r.pending, r.after
			r.pending, r.after, outerAfter = 0, 0, after
			r.dst = &c.Blocks
			r.children(cell, inner)
			r.flush()
			r.dst = outer
			r.pending, r.after = pending, outerAfter
			out.Cells = append(out.Cells, c)
			column += colspan
			columns = max(columns, column)
			reached = max(reached, ri+rowspan)
		}
		leading = leading && allHeaders && count > 0
		out.Header = tr.header || leading
		t.Rows = append(t.Rows, out)
	}
	if columns == 0 || len(t.Rows) == 0 {
		return
	}
	// Rows that no cell reaches are left out where the grid has no room for them.
	if fit := max(reached, max(0, maxGrid-r.grid)/columns); fit < len(t.Rows) {
		r.drop(n, "table-size", "the further cells of a very large table are left out")
		t.Rows = t.Rows[:fit]
	}
	r.grid += columns * len(t.Rows)
	t.Widths = make([]int, min(columns, maxSpan))
	for i := range t.Widths {
		if i < len(cols) && cols[i] > 0 {
			t.Widths[i] = min(cols[i], 31680)
		} else {
			t.Widths[i] = widths[i]
		}
	}
	*r.dst = append(*r.dst, &flow.Block{Kind: flow.Table, Table: t})
	r.after = 0
}

func spanOf(n onehtml.Node, name string) int {
	v, _ := n.Get(name)
	v = strings.TrimSpace(v)
	end := 0
	for end < len(v) && v[end] >= '0' && v[end] <= '9' {
		end++
	}
	i, err := strconv.Atoi(v[:end])
	if err != nil && end > 0 {
		return maxSpan
	}
	return max(1, min(i, maxSpan))
}
