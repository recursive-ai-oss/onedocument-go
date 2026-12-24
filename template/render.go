package template

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
)

// scope is a chain of the names a loop defines.
type scope struct {
	parent *scope
	name   string
	v      value
}

// run is the state of one rendering.
type run struct {
	ctx  context.Context
	t    *Template
	data source
	root value
	log  *diag.Log
	err  error

	iterations, chars, depth int
	steps                    int // of all expressions so far
	size                     int64
	draws                    uint64
	active                   map[*block]bool
	includes                 map[string]*node
	passes                   []pass
}

func (r *run) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

// stopped reports whether the rendering cannot go on.
func (r *run) stopped() bool {
	if r.err == nil {
		r.err = r.data.err
	}
	if r.err == nil {
		r.err = r.ctx.Err()
	}
	return r.err != nil
}

// report records a defect at a place in a unit. In strict mode a repaired one,
// which is a problem with the data, ends the rendering.
func (r *run) report(n *node, off int, code string, sev diag.Severity, msg string) {
	loc := n.loc
	loc.Offset, loc.HasOffset = int64(off), true
	d := diag.Defect{Code: code, Severity: sev, Message: msg, Location: loc}
	if r.t.cfg.strict && sev == diag.Repaired && code != codeScopeUnusable {
		d.Severity = diag.Fatal
		r.fail(&diag.Error{Category: diag.ErrInvalid, Defect: d})
		return
	}
	r.log.Add(d)
}

func (r *run) lookup(env *scope, parts []string) (value, bool) {
	for ; env != nil; env = env.parent {
		if strings.EqualFold(env.name, parts[0]) {
			return r.data.path(env.v, parts[1:])
		}
	}
	switch r.root.kind {
	case vRecord, vList:
		return r.data.path(r.root, parts)
	}
	return value{}, false
}

func (r *run) grow(n int) {
	r.size += int64(n)
	if r.size > r.t.cfg.lim.MaxOutputSize {
		r.fail(limitError("MaxOutputSize", r.t.cfg.lim.MaxOutputSize))
	}
}

func (r *run) count(s string) {
	r.chars += utf8.RuneCountInString(s)
	if r.chars > r.t.cfg.lim.MaxOutputCharacters {
		r.fail(limitError("MaxOutputCharacters", int64(r.t.cfg.lim.MaxOutputCharacters)))
	}
}

// renderRange renders what stands in [from, to) below a container.
func (r *run) renderRange(n *node, from, to int, env *scope) []*out {
	var outs []*out
	cursor := from
	for _, b := range n.blocks[firstBlock(n.blocks, from):] {
		if b.from >= to {
			break
		}
		if b.from < cursor || b.to > to || r.active[b] {
			continue
		}
		outs = r.plain(outs, n, cursor, b.from, env)
		r.exec(b, env, func(s, e int, env *scope) {
			outs = append(outs, r.renderRange(n, s, e, env)...)
		}, func() {
			if len(outs) > 0 {
				outs[len(outs)-1].sectionBreak = true
			}
		})
		cursor = b.to
		if r.stopped() {
			return nil
		}
	}
	return r.plain(outs, n, cursor, to, env)
}

// firstBlock returns the index of the first block that starts at or after at.
func firstBlock(blocks []*block, at int) int {
	i, _ := slices.BinarySearchFunc(blocks, at, func(b *block, at int) int {
		if b.from < at {
			return -1
		}
		return 1
	})
	return i
}

// plain renders the kids of n in [from, to), where no block of n starts.
func (r *run) plain(outs []*out, n *node, from, to int, env *scope) []*out {
	if from >= to {
		return outs
	}
	i, _ := slices.BinarySearchFunc(n.kids, from, func(k *node, at int) int {
		if k.hi <= at {
			return -1
		}
		return 1
	})
	for _, k := range n.kids[i:] {
		if k.lo >= to || r.stopped() {
			break
		}
		s, e := max(from, k.lo), min(to, k.hi)
		if k.unit {
			if o := r.renderUnit(k, s, e, env); o != nil {
				outs = append(outs, o)
			}
			continue
		}
		// A row of nothing but block tags leaves nothing.
		tagRow := k.role == roleRow && k.blockTag
		kids := r.renderRange(k, s, e, env)
		if tagRow || k.role == roleRow && (s > k.lo || e < k.hi) && !anyUnit(kids) {
			continue
		}
		r.grow(k.size)
		outs = append(outs, &out{src: k, kids: kids, in: slices.Clone(r.passes)})
	}
	return outs
}

func anyUnit(outs []*out) bool {
	for _, o := range outs {
		if o.src.unit || anyUnit(o.kids) {
			return true
		}
	}
	return false
}

func (r *run) renderUnit(n *node, from, to int, env *scope) *out {
	o := &out{src: n}
	o.pieces = r.pieces(o.pieces, n, from, to, env)
	if n.blockTag && !n.keep && !n.hasContent(from, to) {
		return nil
	}
	r.grow(n.size)
	return o
}

// pieceSize is what one piece of a paragraph counts for against MaxOutputSize.
const pieceSize = 64

// pieces renders the tokens of a unit in [from, to).
func (r *run) pieces(list []piece, n *node, from, to int, env *scope) []piece {
	for at := from; at < to && !r.stopped(); {
		jumped := false
		for _, b := range n.blocks[firstBlock(n.blocks, at):] {
			if b.from != at {
				break
			}
			if b.to <= to && !r.active[b] {
				r.exec(b, env, func(s, e int, env *scope) {
					list = r.pieces(list, n, s, e, env)
				}, nil)
				at, jumped = b.to, true
				break
			}
		}
		if jumped {
			continue
		}
		if i := at - n.lo; i < len(n.tokens) {
			list = r.token(list, n, &n.tokens[i], env)
		}
		at++
	}
	return list
}

func (r *run) token(list []piece, n *node, t *token, env *scope) []piece {
	switch t.kind {
	case tokText:
		if t.text != "" {
			r.count(t.text)
			// A loop inside a paragraph repeats its text without repeating
			// markup that would be counted.
			r.grow(pieceSize)
			list = append(list, piece{kind: pieceText, seg: t.seg, text: t.text})
		}
	case tokObject:
		p := piece{kind: pieceObject, seg: t.seg}
		for _, sub := range n.segments[t.seg].subs {
			p.subs = append(p.subs, r.renderRange(sub, sub.lo, sub.hi, env))
		}
		r.grow(n.segments[t.seg].size)
		list = append(list, p)
	case tokOutput:
		list = r.output(list, n, t, env)
	case tokTag:
		switch t.name {
		case "include":
			list = r.include(list, n, t, env)
		case "image", "html", "markdown":
			if t.expr == nil {
				break
			}
			o := r.value(n, t, t.expr, env)
			kind := pieceImage
			if t.name == "html" {
				kind = pieceHTML
			} else if t.name == "markdown" {
				kind = pieceMarkdown
			}
			r.grow(1 << 10) // the markup around a picture
			list = append(list, piece{kind: kind, seg: t.seg, value: o.v, opts: t.opts})
		}
	}
	return list
}

// value evaluates an expression and reports what is wrong with the data.
func (r *run) value(n *node, t *token, e *expr, env *scope) outcome {
	o := r.eval(e, env)
	for _, p := range o.missing {
		r.report(n, t.off, codeMissingData, diag.Repaired, "the data has no "+p)
	}
	if len(e.unknown) > 0 {
		r.report(n, t.off, codeUnknownFunction, diag.Dropped, "there is no function "+e.unknown[0])
	} else if o.formula && len(o.missing) == 0 {
		if code, bad := errorIn(o.result); bad {
			r.report(n, t.off, codeExpressionError, diag.Repaired, "the expression gives "+code.String())
		}
	}
	return o
}

var linkSchemes = []string{"http:", "https:", "mailto:", "tel:", "#"}

// linkAllowed reports whether a template may make a link to url.
func linkAllowed(url string) bool {
	for _, s := range linkSchemes {
		if len(url) > len(s) && strings.EqualFold(url[:len(s)], s) {
			return true
		}
	}
	return false
}

func (r *run) output(list []piece, n *node, t *token, env *scope) []piece {
	e := t.expr
	if e == nil {
		return list
	}
	if e.link != nil {
		url := r.value(n, t, e.link[0], env).v.printed(0)
		label := url
		if len(e.link) > 1 {
			label = r.value(n, t, e.link[1], env).v.printed(0)
		}
		if label == "" {
			return list
		}
		r.count(label)
		r.grow(pieceSize)
		p := piece{kind: pieceText, seg: t.seg, text: label}
		if linkAllowed(url) {
			p.kind, p.url = pieceLink, url
		}
		return append(list, p)
	}
	o := r.value(n, t, e, env)
	v := o.v
	s := v.printed(0)
	if s == "" {
		return list
	}
	r.count(s)
	r.grow(pieceSize)
	// The value goes too, for a format that can hold it as it is.
	return append(list, piece{kind: pieceText, seg: t.seg, text: s, value: v, failed: o.formula && o.result.IsError()})
}

// exec runs a block: body renders a branch, and between is called between two
// iterations of a loop that need a section break.
func (r *run) exec(b *block, env *scope, body func(from, to int, env *scope), between func()) {
	r.depth++
	r.active[b] = true
	defer func() {
		r.depth--
		delete(r.active, b)
	}()
	if r.depth > r.t.cfg.lim.MaxBlockDepth {
		r.fail(limitError("MaxBlockDepth", int64(r.t.cfg.lim.MaxBlockDepth)))
		return
	}
	at := b.tags[0]
	t := at.token()
	if !b.loop {
		for i, tag := range b.tags[:len(b.tags)-1] {
			taken := tag.name == "else"
			if !taken {
				tt := tag.token()
				if tt.expr == nil {
					continue
				}
				taken = r.condition(tag.unit, tt, env)
			}
			if r.stopped() {
				return
			}
			if taken {
				s, e := b.branch(i)
				body(s, e, env)
				return
			}
		}
		return
	}
	if t.expr == nil {
		return
	}
	items := r.items(at.unit, t, env)
	if r.stopped() {
		return
	}
	if len(items) == 0 {
		if len(b.tags) > 2 {
			s, e := b.branch(1)
			body(s, e, env)
		}
		return
	}
	s, e := b.branch(0)
	var parent value
	for p := env; p != nil; p = p.parent {
		if p.name == "loop" {
			parent = p.v
			break
		}
	}
	for i, item := range items {
		r.iterations++
		if r.iterations > r.t.cfg.lim.MaxIterations {
			r.fail(limitError("MaxIterations", int64(r.t.cfg.lim.MaxIterations)))
			return
		}
		if r.stopped() {
			return
		}
		if i > 0 && b.section && between != nil {
			between()
		}
		n := len(items)
		loop := value{kind: vRecord, rec: &record{get: func(name string) (any, bool) {
			switch strings.ToLower(name) {
			case "index":
				return i + 1, true
			case "index0":
				return i, true
			case "revindex":
				return n - i, true
			case "revindex0":
				return n - i - 1, true
			case "first":
				return i == 0, true
			case "last":
				return i == n-1, true
			case "length":
				return n, true
			case "parent":
				return parent, true
			}
			return nil, false
		}}}
		inner := &scope{&scope{env, "loop", loop}, b.variable, item}
		r.passes = append(r.passes, pass{b, i})
		body(s, e, inner)
		r.passes = r.passes[:len(r.passes)-1]
	}
}

func (r *run) condition(n *node, t *token, env *scope) bool {
	o := r.value(n, t, t.expr, env)
	if o.formula {
		switch {
		case o.v.kind == vList:
			return slices.ContainsFunc(o.v.list, value.truthy)
		case o.result.IsError():
			return false
		}
	}
	return o.v.truthy()
}

// items is what a loop goes over.
func (r *run) items(n *node, t *token, env *scope) []value {
	o := r.value(n, t, t.expr, env)
	if o.formula && o.result.IsError() || len(o.missing) > 0 {
		return nil
	}
	switch o.v.kind {
	case vList:
		return o.v.list
	case vNull:
		return nil
	}
	r.report(n, t.off, codeNotACollection, diag.Repaired, "the loop's source is a single value")
	return []value{o.v}
}

// include renders another template where the tag stands.
func (r *run) include(list []piece, n *node, t *token, env *scope) []piece {
	if r.t.cfg.includes == nil {
		r.report(n, t.off, codeIncludeDenied, diag.Repaired, "includes are not enabled")
		return list
	}
	root := r.includes[t.include]
	if root == nil {
		text, ok := r.t.cfg.includes.Include(t.include)
		if !ok {
			r.report(n, t.off, codeIncludeNotFound, diag.Repaired, "there is no template "+t.include)
			return list
		}
		if len(text) > r.t.cfg.lim.MaxOutputCharacters {
			r.fail(limitError("MaxOutputCharacters", int64(r.t.cfg.lim.MaxOutputCharacters)))
			return list
		}
		root = parseText(text)
		for _, u := range root.kids {
			u.loc = diag.Location{Part: t.include}
		}
		var defects []diag.Defect
		if err := parseStories(r.t.compiler(), nil, []*node{root}, &defects); err != nil {
			r.fail(err)
			return list
		}
		if slices.ContainsFunc(defects, func(d diag.Defect) bool { return d.Severity == diag.Fatal }) {
			r.fail(&ParseError{defects})
			return list
		}
		r.includes[t.include] = root
	}
	r.depth++
	defer func() { r.depth-- }()
	if r.depth > r.t.cfg.lim.MaxBlockDepth {
		r.fail(limitError("MaxBlockDepth", int64(r.t.cfg.lim.MaxBlockDepth)))
		return list
	}
	// The blocks of an included template run again when it includes itself.
	saved := r.active
	r.active = map[*block]bool{}
	lines := r.renderRange(root, root.lo, root.hi, env)
	r.active = saved
	if len(lines) > 1 && !onlyInclude(n) {
		r.fail(diag.NewError(diag.ErrInvalid, codeIncludeNotInline, n.loc,
			"a template of several paragraphs is included inside a paragraph"))
		return list
	}
	for i, line := range lines {
		if i > 0 {
			list = append(list, piece{kind: pieceBreak, seg: t.seg})
		}
		for _, p := range line.pieces {
			p.seg = t.seg
			if p.kind != pieceObject {
				list = append(list, p)
			}
		}
	}
	return list
}

// onlyInclude reports whether a unit holds nothing but one include tag.
func onlyInclude(n *node) bool {
	includes := 0
	for _, t := range n.tokens {
		switch {
		case t.kind == tokTag && t.name == "include":
			includes++
		case t.kind == tokText && strings.TrimSpace(t.text) == "", t.kind == tokObject:
		default:
			return false
		}
	}
	return includes == 1
}
