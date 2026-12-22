package template

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
)

// block is a for or an if with its tags.
type block struct {
	loop     bool
	variable string
	// tags are the opening tag, the elif and else tags, and the closing tag.
	tags []tagPlace
	// Set by place.
	inline   bool
	from, to int // the positions the block covers
	section  bool
}

type tagPlace struct {
	unit *node
	at   int // token index
	name string
}

func (p tagPlace) pos() int      { return p.unit.lo + p.at }
func (p tagPlace) token() *token { return &p.unit.tokens[p.at] }

var scopeNames = []string{"inline", "paragraph", "row", "table-row", "table", "section", "column", "cell", "sheet", "slide", "shape", "list-item"}

// parser reads the tags of one story.
type parser struct {
	c       *compiler
	bind    binder // nil for plain text
	lex     lexer
	defects *[]diag.Defect
	limit   error // a limit exceeded, which ends parsing
	open    []*block
	all     []*block // in the order of their opening tags
	subs    []*node  // stories found inside objects
}

func (p *parser) report(n *node, code string, sev diag.Severity, off int, msg string) {
	loc := n.loc
	loc.Offset, loc.HasOffset = int64(off), true
	if len(*p.defects) < p.c.cfg.lim.File.MaxDefects {
		*p.defects = append(*p.defects, diag.Defect{Code: code, Severity: sev, Message: msg, Location: loc})
	}
}

func (p *parser) fatal(n *node, code string, off int, msg string) {
	p.report(n, code, diag.Fatal, off, msg)
}

// parseStories parses trees, each followed by the stories inside its objects.
func parseStories(c *compiler, b binder, roots []*node, defects *[]diag.Defect) error {
	for _, root := range roots {
		if root.hi != 0 {
			continue // two references to one note
		}
		p := &parser{c: c, bind: b, lex: lexer{d: c.cfg.delimiters}, defects: defects}
		p.number(root, 0)
		p.finish()
		if p.limit != nil {
			return p.limit
		}
		p.place()
		markRows(root)
		if err := parseStories(c, b, p.subs, defects); err != nil {
			return err
		}
	}
	return nil
}

// number lexes and parses the units below n in order and gives every node the
// positions it covers.
func (p *parser) number(n *node, pos int) int {
	n.lo = pos
	if !n.unit {
		for _, k := range n.kids {
			pos = p.number(k, pos)
		}
		n.hi = max(pos, n.lo+1)
		return n.hi
	}
	n.tokens = p.lex.lex(n, func(code string, off int, msg string) { p.fatal(n, code, off, msg) })
	// One position more than the tokens, so that an empty unit has one.
	n.hi = n.lo + len(n.tokens) + 1
	for i := range n.tokens {
		t := &n.tokens[i]
		switch t.kind {
		case tokOutput:
			p.output(n, t)
		case tokTag:
			n.blockTag = true
			p.tag(n, i)
		case tokComment:
			n.blockTag = true
		case tokObject:
			p.subs = append(p.subs, n.segments[t.seg].subs...)
		}
	}
	return n.hi
}

// expression compiles the expression of a tag. off is that of the tag.
func (p *parser) expression(n *node, t *token, src string, link bool) *expr {
	if src == "" {
		p.fatal(n, codeEmptyExpression, t.off, "the tag needs an expression")
		return nil
	}
	src = straighten(src)
	e, err := p.c.compile(src, link)
	if err != nil {
		if errors.Is(err, diag.ErrLimit) {
			p.limit = err
			return nil
		}
		off := t.off + t.src
		var se *calc.SyntaxError
		if errors.As(err, &se) {
			off += utf8.RuneCountInString(src[:min(max(se.Offset, 0), len(src))])
		}
		p.fatal(n, codeSyntax, off, "not a formula: "+err.Error())
		return nil
	}
	for _, f := range e.unknown {
		p.report(n, codeUnknownFunction, diag.Dropped, t.off, "there is no function "+f)
	}
	return e
}

// straighten replaces the curly quotes that word processors type by straight
// ones, one character for one, so that offsets hold. Inside a string that a
// straight quote opened they are part of the text.
func straighten(s string) string {
	var in, opened rune
	return strings.Map(func(r rune) rune {
		q, ok := isQuote(r)
		switch {
		case !ok:
			return r
		case in == 0:
			in, opened = q, r
			return q
		case q != in || opened == q && r != q:
			return r
		}
		in = 0
		return q
	}, s)
}

func (p *parser) output(n *node, t *token) {
	t.expr = p.expression(n, t, t.text, true)
}

func (p *parser) tag(n *node, i int) {
	t := &n.tokens[i]
	name, rest := t.text, ""
	if j := strings.IndexFunc(t.text, unicode.IsSpace); j >= 0 {
		name, rest = t.text[:j], strings.TrimSpace(t.text[j:])
	}
	// Characters between the tag's start and rest.
	t.src += utf8.RuneCountInString(t.text) - utf8.RuneCountInString(rest)
	t.name = name
	place := tagPlace{n, i, name}
	var top *block
	if len(p.open) > 0 {
		top = p.open[len(p.open)-1]
	}
	switch name {
	case "for", "if":
		b := &block{loop: name == "for", tags: []tagPlace{place}}
		t.block = b
		p.open = append(p.open, b)
		p.all = append(p.all, b)
		if len(p.open) > p.c.cfg.lim.MaxBlockDepth && p.limit == nil {
			p.limit = limitError("MaxBlockDepth", int64(p.c.cfg.lim.MaxBlockDepth))
		}
		src := p.options(n, t, rest, "scope")
		if !b.loop {
			t.expr = p.expression(n, t, src, false)
			return
		}
		words := strings.Fields(src)
		if len(words) < 3 || words[1] != "in" || len(plainPath(words[0])) != 1 {
			p.fatal(n, codeBadFor, t.off, "a loop is written: for item in expression")
			return
		}
		b.variable = words[0]
		after := strings.TrimSpace(src[len(words[0]):])[len("in"):]
		list := strings.TrimSpace(after)
		t.src += utf8.RuneCountInString(src) - utf8.RuneCountInString(list)
		t.expr = p.expression(n, t, list, false)
	case "elif", "elsif":
		if top == nil || top.loop || top.tags[len(top.tags)-1].name == "else" {
			p.fatal(n, codeUnexpectedTag, t.off, "elif without an open if")
			return
		}
		top.tags = append(top.tags, place)
		t.expr = p.expression(n, t, p.options(n, t, rest, "scope"), false)
	case "else":
		if top == nil || top.tags[len(top.tags)-1].name == "else" || rest != "" {
			p.fatal(n, codeUnexpectedTag, t.off, "else without an open block, or a second else")
			return
		}
		top.tags = append(top.tags, place)
	case "endfor", "endif":
		if top == nil || top.loop != (name == "endfor") {
			p.fatal(n, codeUnexpectedTag, t.off, name+" closes no block")
			return
		}
		top.tags = append(top.tags, place)
		p.open = p.open[:len(p.open)-1]
	case "include":
		r, size := utf8.DecodeRuneInString(rest)
		q, quoted := isQuote(r)
		last, lastSize := utf8.DecodeLastRuneInString(rest)
		if q2, ok := isQuote(last); !quoted || !ok || q2 != q || len(rest) <= size {
			p.fatal(n, codeSyntax, t.off, "include takes a quoted name")
			return
		}
		t.include = rest[size : len(rest)-lastSize]
	case "image", "html", "markdown":
		known := []string(nil)
		if name == "image" {
			known = []string{"width", "height", "fit", "alt"}
		}
		t.expr = p.expression(n, t, p.options(n, t, rest, known...), false)
		for name, v := range t.opts {
			_, ok := parseLength(v)
			if (name == "width" || name == "height") && !ok || name == "fit" && v != "contain" && v != "stretch" && (v != "cover" || !p.crops()) {
				p.fatal(n, codeBadOption, t.off, "not a value of "+name+": "+v)
			}
		}
	case "endraw":
		p.fatal(n, codeUnexpectedTag, t.off, "endraw without raw")
	default:
		p.fatal(n, codeUnknownTag, t.off, "there is no tag "+name)
	}
}

// crops reports whether a picture can be cut to fill its box.
func (p *parser) crops() bool {
	_, deck := p.bind.(*deckBinder)
	return deck
}

// options splits name=value options off the end of a tag, from the first
// name the tag knows, and returns what stands before them.
func (p *parser) options(n *node, t *token, rest string, known ...string) string {
	start := -1
	var quote rune
	for i, r := range rest {
		if q, ok := isQuote(r); ok {
			switch quote {
			case 0:
				quote = q
			case q:
				quote = 0
			}
		}
		if quote != 0 || !unicode.IsSpace(r) {
			continue
		}
		after := strings.TrimLeftFunc(rest[i:], unicode.IsSpace)
		if name, value, ok := strings.Cut(after, "="); ok && slices.Contains(known, strings.TrimRightFunc(name, unicode.IsSpace)) &&
			!strings.HasPrefix(value, "=") {
			start = i
			break
		}
	}
	if start < 0 {
		return rest
	}
	opts := map[string]string{}
	for s := strings.TrimSpace(rest[start:]); s != ""; {
		name, after, ok := strings.Cut(s, "=")
		name = strings.TrimSpace(name)
		if !ok || !slices.Contains(known, name) {
			p.fatal(n, codeBadOption, t.off, "not an option of this tag: "+name)
			break
		}
		after = strings.TrimLeftFunc(after, unicode.IsSpace)
		var value string
		r, size := utf8.DecodeRuneInString(after)
		if q, quoted := isQuote(r); quoted {
			end := -1
			for i, r := range after[size:] {
				if q2, ok := isQuote(r); ok && q2 == q {
					end = size + i
					break
				}
			}
			if end < 0 {
				p.fatal(n, codeBadOption, t.off, "the value of "+name+" is not closed")
				break
			}
			_, n := utf8.DecodeRuneInString(after[end:])
			value, s = after[size:end], strings.TrimSpace(after[end+n:])
		} else {
			end := strings.IndexFunc(after, unicode.IsSpace)
			if end < 0 {
				end = len(after)
			}
			value, s = after[:end], strings.TrimSpace(after[end:])
			if value == "" {
				p.fatal(n, codeBadOption, t.off, name+" has no value")
				break
			}
		}
		opts[name] = value
	}
	if s, ok := opts["scope"]; ok && !slices.Contains(scopeNames, s) {
		p.fatal(n, codeUnknownScope, t.off, "there is no scope "+s)
		delete(opts, "scope")
	}
	t.opts = opts
	return strings.TrimSpace(rest[:start])
}

func (p *parser) finish() {
	if p.lex.raw {
		p.fatal(p.lex.rawNd, codeUnclosedBlock, p.lex.rawAt, "raw is not closed")
	}
	for _, b := range p.open {
		at := b.tags[0]
		p.fatal(at.unit, codeUnclosedBlock, at.token().off, at.name+" is not closed")
	}
}

// place decides what each closed block covers and anchors it to its node.
func (p *parser) place() {
	var placed []*block
	anchors := map[*block]*node{}
	for _, b := range p.all {
		first, last := b.tags[0], b.tags[len(b.tags)-1]
		if last.name != "endfor" && last.name != "endif" {
			continue
		}
		hint := first.token().opts["scope"]
		s := span{inline: first.unit == last.unit}
		if p.bind != nil {
			var ok bool
			s, ok = p.bind.span(hint, first.unit, last.unit)
			if ref, is := p.bind.(scopeRefuser); is && !ok {
				code, msg, confine := ref.refuse(hint, first.unit, last.unit)
				p.report(first.unit, code, diag.Dropped, first.token().off, msg)
				if confine && len(b.tags) == 2 {
					dropUpTo(first.unit, last)
					b.inline, b.from, b.to = true, first.pos(), first.unit.hi-1
					anchors[b] = first.unit
					placed = append(placed, b)
					continue
				}
				s, _ = p.bind.span("", first.unit, last.unit)
			} else if !ok {
				p.report(first.unit, codeScopeUnusable, diag.Repaired, first.token().off,
					"the scope "+hint+" is not possible here: the paragraphs between the tags repeat")
				if first.unit == last.unit {
					s, _ = p.bind.span("paragraph", first.unit, last.unit)
				} else {
					s, _ = p.bind.span("", first.unit, last.unit)
				}
			}
		} else if !s.inline {
			parent := commonParent(first.unit, last.unit)
			s = span{parent: parent, first: childOf(parent, first.unit).index, last: childOf(parent, last.unit).index}
		}
		var anchor *node
		if s.inline {
			b.inline, anchor = true, first.unit
			b.from, b.to = first.pos(), last.pos()+1
		} else {
			anchor = s.parent
			a, z := s.parent.kids[s.first], s.parent.kids[s.last]
			b.from, b.to, b.section = a.lo, z.hi, s.section
			if !s.whole && a.unit {
				b.from = first.pos()
			}
			if !s.whole && z.unit {
				b.to = last.pos() + 1
			}
		}
		anchors[b] = anchor
		placed = append(placed, b)
	}
	// Outer blocks come before the ones inside them.
	slices.SortStableFunc(placed, func(a, b *block) int {
		return cmp.Or(cmp.Compare(a.from, b.from), cmp.Compare(b.to, a.to))
	})
	var around []*block
	for _, b := range placed {
		for len(around) > 0 && around[len(around)-1].to <= b.from {
			around = around[:len(around)-1]
		}
		if len(around) > 0 && !around[len(around)-1].takes(b) {
			at := b.tags[0]
			p.fatal(at.unit, codeScopeInvalid, at.token().off, "the block's range overlaps another's")
			continue
		}
		around = append(around, b)
		anchors[b].blocks = append(anchors[b].blocks, b)
	}
}

// dropUpTo makes the units after first write nothing of what stands before
// the closing tag.
func dropUpTo(first *node, end tagPlace) {
	root := first
	for root.parent != nil {
		root = root.parent
	}
	after, done := false, false
	var walk func(*node)
	walk = func(n *node) {
		for _, k := range n.kids {
			if !done {
				walk(k)
			}
		}
		if !n.unit || done {
			return
		}
		if !after {
			after = n == first
			return
		}
		limit := len(n.tokens)
		if n == end.unit {
			limit, done = end.at+1, true
		}
		for i := range limit {
			n.tokens[i].kind = tokComment
		}
	}
	walk(root)
}

// takes reports whether b, which starts inside the range of o, can stand
// there: inside a branch of o, or as a neighbour of its tags that is repeated
// along with them.
func (o *block) takes(b *block) bool {
	open, end := o.tags[0].pos(), o.tags[len(o.tags)-1].pos()
	first, last := b.tags[0].pos(), b.tags[len(b.tags)-1].pos()
	switch {
	case open < first && last < end:
		for i := range len(o.tags) - 1 {
			if s, e := o.branch(i); s <= b.from && b.to <= e {
				return true
			}
		}
		return false
	case first < open && end < last:
		return false
	}
	return b.to <= o.to && (b.from > o.from || b.to < o.to)
}

// branch returns the positions of the i-th branch.
func (b *block) branch(i int) (from, to int) {
	from, to = b.from, b.to
	if i > 0 {
		from = b.tags[i].pos() + 1
	}
	if i < len(b.tags)-2 {
		to = b.tags[i+1].pos()
	}
	return from, to
}

// parseText makes a tree of one unit for each line.
func parseText(s string) *node {
	root := &node{}
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSuffix(line, "\r")
		root.add(&node{unit: true, segments: []segment{{text: line}}, size: len(line) + 1})
	}
	return root
}

// hasContent reports whether the tokens of a unit in [from, to) write
// anything, as opposed to holding only block tags and white space.
func (n *node) hasContent(from, to int) bool {
	for i := max(from-n.lo, 0); i < min(to-n.lo, len(n.tokens)); i++ {
		switch t := &n.tokens[i]; t.kind {
		case tokText:
			if strings.TrimSpace(t.text) != "" {
				return true
			}
		case tokObject:
			if n.segments[t.seg].keeps {
				return true
			}
		case tokOutput, tokBad:
			return true
		case tokTag:
			switch t.name {
			case "include", "image", "html", "markdown":
				return true
			}
		}
	}
	return false
}

// markRows finds the table rows that hold only block tags, which are never
// written.
func markRows(n *node) (tags, content bool) {
	if n.unit {
		return n.blockTag, n.keep || n.hasContent(n.lo, n.hi)
	}
	for _, k := range n.kids {
		t, c := markRows(k)
		tags, content = tags || t, content || c
	}
	if n.role == roleRow {
		n.blockTag = tags && !content
	}
	return tags, content
}
