package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

type typeClass int

const (
	unknownType typeClass = iota // declared by no pinned schema
	complexType
	simpleType
)

type attribute struct {
	space, local string
	typ          name
	required     bool
	def          string
	hasDef       bool
	// inline is the anonymous simple type of the declaration, if it has one.
	inline     markup.Node
	inlineFrom def
}

type element struct {
	space, local string
	class        typeClass
	typ          name
	rank         int
	choice, alt  int
	many         bool
}

type ctype struct {
	name    name // schema name; "Parent.elem" for an anonymous type
	view    string
	attrs   []*attribute
	elems   []*element
	text    name // simple type of the character content
	anyElem bool
	anyAttr bool
	source  string // the schema file that first declares it
	used    string // the first element of this type, as "prefix:local"
}

type root struct {
	name  name
	class typeClass
	typ   name
}

type model struct {
	lib   *library
	types map[name]*ctype
	order []name
	roots []root
	// used records the groups and attribute groups some type includes.
	used map[string]map[name]bool
}

// builder flattens one definition of a complex type.
type builder struct {
	m       *model
	t       *ctype
	owner   name
	choices int
	stack   map[string]bool // groups being expanded
	// listed is set inside a group of properties, whose members are inserted in
	// the order the schema lists them although it lets them stand in any.
	listed bool
}

func buildModel(l *library) (*model, error) {
	m := &model{lib: l, types: map[name]*ctype{}, used: map[string]map[name]bool{"group": {}, "attributeGroup": {}}}
	for _, key := range l.order["complexType"] {
		for _, d := range l.defs["complexType"][key] {
			if err := m.define(key, d, d.node); err != nil {
				return nil, fmt.Errorf("%s %s: %w", d.schema.file, key.Local, err)
			}
		}
	}
	for _, key := range l.order["element"] {
		for i, d := range l.defs["element"][key] {
			class, typ, err := m.elementType(d, d.node, key)
			if err != nil {
				return nil, err
			}
			if i == 0 {
				m.roots = append(m.roots, root{key, class, typ})
			}
		}
	}
	// Components no type includes get types of their own, so that everything
	// declared has a view.
	for _, key := range l.order["group"] {
		if m.used["group"][key] {
			continue
		}
		for _, d := range l.defs["group"][key] {
			b := m.builder(key)
			if _, err := b.particle(d.node, d, pos{}); err != nil {
				return nil, err
			}
			m.merge(key, b.t, d)
		}
	}
	for _, key := range l.order["attributeGroup"] {
		if m.used["attributeGroup"][key] {
			continue
		}
		for _, d := range l.defs["attributeGroup"][key] {
			b := m.builder(key)
			if err := b.attributes(d.node, d); err != nil {
				return nil, err
			}
			m.merge(key, b.t, d)
		}
	}
	m.globalAttributes()
	m.uses()
	return m, nil
}

func (m *model) builder(owner name) *builder {
	return &builder{m: m, t: &ctype{name: owner}, owner: owner, stack: map[string]bool{}}
}

// globalAttributes gives each namespace with a global attribute that no type
// refers to a type holding all its global attributes.
func (m *model) globalAttributes() {
	referenced := map[name]bool{}
	for _, t := range m.types {
		for _, a := range t.attrs {
			referenced[name{Space: a.space, Local: a.local}] = true
		}
	}
	var spaces []string
	for _, key := range m.lib.order["attribute"] {
		if !referenced[key] && !slices.Contains(spaces, key.Space) {
			spaces = append(spaces, key.Space)
		}
	}
	for _, space := range spaces {
		owner := name{Space: space, Local: "Attributes"}
		b := m.builder(owner)
		var first def
		for _, key := range m.lib.order["attribute"] {
			if key.Space != space {
				continue
			}
			for _, d := range m.lib.defs["attribute"][key] {
				b.attribute(d.node, d, true)
				if first.schema == nil {
					first = d
				}
			}
		}
		m.merge(owner, b.t, first)
	}
}

// define builds the complex type at node and merges it into the model.
func (m *model) define(key name, d def, node markup.Node) error {
	b := m.builder(key)
	if _, err := b.complexBody(node, d, pos{}); err != nil {
		return err
	}
	m.merge(key, b.t, d)
	return nil
}

// merge folds one definition of a type into what other definitions, of the
// other variant or of another document, have given.
func (m *model) merge(key name, t *ctype, d def) {
	have := m.types[key]
	if have == nil {
		t.source = d.schema.file
		m.types[key] = t
		m.order = append(m.order, key)
		return
	}
	for _, a := range t.attrs {
		if !slices.ContainsFunc(have.attrs, func(b *attribute) bool { return a.space == b.space && a.local == b.local }) {
			have.attrs = append(have.attrs, a)
		}
	}
	rank, at := 0, 0
	for _, e := range t.elems {
		i := slices.IndexFunc(have.elems, func(b *element) bool { return e.space == b.space && e.local == b.local })
		if i >= 0 {
			h := have.elems[i]
			rank, at = h.rank, i+1
			h.many = h.many || e.many
			if h.class == unknownType {
				h.class, h.typ = e.class, e.typ
			}
			continue
		}
		// An element only this definition has goes after its predecessor.
		e.rank, e.choice, e.alt = rank, 0, 0
		have.elems = slices.Insert(have.elems, at, e)
		at++
	}
	if have.text.Local == "" {
		have.text = t.text
	}
	have.anyElem = have.anyElem || t.anyElem
	have.anyAttr = have.anyAttr || t.anyAttr
}

// pos is where a particle stands in a content model.
type pos struct {
	rank        int
	choice, alt int
	mixed       bool // within a repeated or unordered group: one rank for all
	many        bool // within a repeated group
}

// listedProperties are the types that are themselves such a group of properties.
var listedProperties = map[name]bool{
	{Space: nsSML, Local: "CT_Font"}: true, {Space: nsSML, Local: "CT_RPrElt"}: true,
}

// complexBody reads the content of a complexType, complexContent extension or
// similar, returning the first rank not taken.
func (b *builder) complexBody(n markup.Node, d def, at pos) (int, error) {
	rank := at.rank
	for c := range n.Elements() {
		var err error
		switch c.LocalName() {
		case "sequence", "choice", "all", "group":
			at.rank = rank
			rank, err = b.particle(c, d, at)
		case "attribute":
			b.attribute(c, d, false)
		case "attributeGroup":
			err = b.attributeGroup(c, d)
		case "anyAttribute":
			b.t.anyAttr = true
		case "simpleContent", "complexContent":
			if c.LocalName() == "simpleContent" {
				rank, err = b.derived(c, d, at, true)
			} else {
				at.rank = rank
				rank, err = b.derived(c, d, at, false)
			}
		case "annotation":
		default:
			err = fmt.Errorf("unexpected %s in a complex type", c.LocalName())
		}
		if err != nil {
			return 0, err
		}
	}
	return rank, nil
}

func (b *builder) derived(n markup.Node, d def, at pos, simple bool) (int, error) {
	for c := range n.Elements() {
		how := c.LocalName()
		if how != "extension" && how != "restriction" {
			continue
		}
		base := qname(c, d.schema, attr(c, "base"))
		if bd, ok := b.m.lib.find("complexType", base, d.schema); ok {
			// A restriction restates its content; an extension adds to it.
			if how == "extension" {
				rank, err := b.complexBody(bd.node, bd, at)
				if err != nil {
					return 0, err
				}
				at.rank = rank
			}
		} else if simple {
			b.t.text = base
		}
		return b.complexBody(c, d, at)
	}
	return 0, fmt.Errorf("content that is neither extension nor restriction")
}

func occurs(n markup.Node) (many bool) {
	v := attr(n, "maxOccurs")
	return v != "" && v != "0" && v != "1"
}

// particle reads one particle and returns the first rank not taken.
func (b *builder) particle(n markup.Node, d def, at pos) (int, error) {
	kind := n.LocalName()
	many := occurs(n)
	switch kind {
	case "element":
		if err := b.element(n, d, at, many); err != nil {
			return 0, err
		}
	case "any":
		b.t.anyElem = true
	case "sequence", "choice", "all":
		inner := at
		inner.many = at.many || many
		inner.mixed = at.mixed || many || kind == "all"
		if kind == "choice" && (b.listed || listedProperties[b.owner]) {
			// Ranked like a sequence; each may still occur, and more than once.
			kind, inner.mixed, inner.many = "sequence", false, true
		}
		alternatives := 0
		for c := range n.Elements() {
			if c.LocalName() != "annotation" {
				alternatives++
			}
		}
		once := kind == "choice" && !inner.mixed && at.choice == 0 && alternatives > 1 && alternatives < 256
		if once {
			b.choices++
			inner.choice = b.choices
		}
		next, end, alt := at.rank, at.rank, 0
		for c := range n.Elements() {
			if c.LocalName() == "annotation" {
				continue
			}
			sub := inner
			if once {
				sub.alt = alt
				alt++
			}
			if kind == "sequence" {
				sub.rank = next
			}
			r, err := b.particle(c, d, sub)
			if err != nil {
				return 0, err
			}
			next, end = r, max(end, r)
		}
		if inner.mixed {
			return at.rank + 1, nil
		}
		return max(end, at.rank), nil
	case "group":
		ref := qname(n, d.schema, attr(n, "ref"))
		if attr(n, "ref") == "" { // the definition of an unused group
			for c := range n.Elements() {
				if c.LocalName() != "annotation" {
					return b.particle(c, d, at)
				}
			}
			return at.rank, nil
		}
		g, ok := b.m.lib.find("group", ref, d.schema)
		if !ok {
			return 0, fmt.Errorf("no group %s %s", ref.Space, ref.Local)
		}
		b.m.used["group"][ref] = true
		key := g.schema.file + ref.Local
		if b.stack[key] {
			return at.rank, nil
		}
		b.stack[key] = true
		defer delete(b.stack, key)
		inner := at
		inner.many = at.many || many
		inner.mixed = at.mixed || many
		if ref == (name{Space: nsWML, Local: "EG_RPrBase"}) {
			b.listed, inner.mixed = true, false
			defer func() { b.listed = false }()
		}
		next := at.rank
		for c := range g.node.Elements() {
			if c.LocalName() == "annotation" {
				continue
			}
			r, err := b.particle(c, g, inner)
			if err != nil {
				return 0, err
			}
			next = r
		}
		if inner.mixed {
			return at.rank + 1, nil
		}
		return next, nil
	case "annotation":
		return at.rank, nil
	default:
		return 0, fmt.Errorf("unexpected particle %s", kind)
	}
	if at.mixed {
		return at.rank, nil
	}
	return at.rank + 1, nil
}

func (b *builder) element(n markup.Node, d def, at pos, many bool) error {
	e := &element{rank: at.rank, choice: at.choice, alt: at.alt, many: many || at.many}
	if ref := attr(n, "ref"); ref != "" {
		key := qname(n, d.schema, ref)
		e.space, e.local = key.Space, key.Local
		if g, ok := b.m.lib.find("element", key, d.schema); ok {
			class, typ, err := b.m.elementType(g, g.node, key)
			if err != nil {
				return err
			}
			e.class, e.typ = class, typ
		}
	} else {
		e.local = attr(n, "name")
		if d.schema.qualifiedElements && attr(n, "form") != "unqualified" || attr(n, "form") == "qualified" {
			e.space = d.schema.target
		}
		class, typ, err := b.m.elementType(d, n, name{Space: b.owner.Space, Local: b.owner.Local + "." + e.local})
		if err != nil {
			return err
		}
		e.class, e.typ = class, typ
	}
	for _, h := range b.t.elems {
		if h.space != e.space || h.local != e.local {
			continue
		}
		// The same name twice: either alternatives of one choice, or an element
		// that can occur again.
		if h.choice != 0 && h.choice == e.choice && h.alt != e.alt {
			h.choice, h.alt = 0, 0
		} else {
			h.many = true
		}
		h.many = h.many || e.many
		return nil
	}
	b.t.elems = append(b.t.elems, e)
	return nil
}

// elementType classifies the type of the element declaration n, building the
// type when it is anonymous; it is then known by anon.
func (m *model) elementType(d def, n markup.Node, anon name) (typeClass, name, error) {
	if t := attr(n, "type"); t != "" {
		key := qname(n, d.schema, t)
		switch {
		case m.lib.defs["complexType"][key] != nil:
			return complexType, key, nil
		case m.lib.defs["simpleType"][key] != nil, key.Space == nsXSD && key.Local != "anyType":
			return simpleType, key, nil
		}
		return unknownType, name{}, nil
	}
	for c := range n.Elements() {
		switch c.LocalName() {
		case "complexType":
			if err := m.define(anon, d, c); err != nil {
				return 0, name{}, err
			}
			return complexType, anon, nil
		case "simpleType":
			for r := range c.Elements() {
				if is(r, "restriction") {
					return simpleType, qname(r, d.schema, attr(r, "base")), nil
				}
			}
			return simpleType, name{Space: nsXSD, Local: "string"}, nil
		}
	}
	return unknownType, name{}, nil
}

func (b *builder) attributeGroup(n markup.Node, d def) error {
	ref := qname(n, d.schema, attr(n, "ref"))
	g, ok := b.m.lib.find("attributeGroup", ref, d.schema)
	if !ok {
		return fmt.Errorf("no attribute group %s", ref.Local)
	}
	b.m.used["attributeGroup"][ref] = true
	return b.attributes(g.node, g)
}

func (b *builder) attributes(n markup.Node, d def) error {
	for c := range n.Elements() {
		switch c.LocalName() {
		case "attribute":
			b.attribute(c, d, false)
		case "attributeGroup":
			if err := b.attributeGroup(c, d); err != nil {
				return err
			}
		case "anyAttribute":
			b.t.anyAttr = true
		}
	}
	return nil
}

func (b *builder) attribute(n markup.Node, d def, global bool) {
	if attr(n, "use") == "prohibited" {
		return
	}
	a := &attribute{required: attr(n, "use") == "required"}
	a.def, a.hasDef = n.Attr("", "default")
	decl, x := n, d.schema
	if ref := attr(n, "ref"); ref != "" {
		key := qname(n, d.schema, ref)
		a.space, a.local = key.Space, key.Local
		g, ok := b.m.lib.find("attribute", key, d.schema)
		if !ok {
			decl = markup.Node{} // xml:space and the like
		} else {
			decl, x = g.node, g.schema
			if !a.hasDef {
				a.def, a.hasDef = decl.Attr("", "default")
			}
		}
	} else {
		a.local = attr(n, "name")
		form := attr(n, "form")
		if global || form == "qualified" || form == "" && d.schema.qualifiedAttrs {
			a.space = d.schema.target
		}
	}
	a.typ = name{Space: nsXSD, Local: "string"}
	if !decl.IsZero() {
		if t := attr(decl, "type"); t != "" {
			a.typ = qname(decl, x, t)
		} else {
			for c := range decl.Elements() {
				if is(c, "simpleType") {
					a.inline, a.inlineFrom = c, def{c, x}
					for r := range c.Elements() {
						if is(r, "restriction") {
							a.typ = qname(r, x, attr(r, "base"))
						}
					}
				}
			}
		}
	}
	for _, h := range b.t.attrs {
		if h.space == a.space && h.local == a.local {
			return
		}
	}
	b.t.attrs = append(b.t.attrs, a)
}

// kind is how a value of a simple type appears in Go.
type kind struct {
	k    string // string, bool, int, uint, float, bytes, list, enum, measure, percent, numberOrPercent, numberOrToken
	enum name
	unit string
}

var measures = map[name]string{}

func init() {
	for unit, types := range map[string]map[string][]string{
		"Twips":       {nsShared: {"ST_TwipsMeasure"}, nsWML: {"ST_TwipsMeasure", "ST_SignedTwipsMeasure"}},
		"HalfPoints":  {nsWML: {"ST_HpsMeasure", "ST_SignedHpsMeasure"}},
		"CentiPoints": {nsDML: {"ST_TextPoint", "ST_TextPointUnqualified", "ST_TextNonNegativePoint", "ST_TextFontSize", "ST_TextSpacingPoint"}},
		"EMU": {nsDML: {"ST_Coordinate", "ST_CoordinateUnqualified", "ST_PositiveCoordinate", "ST_Coordinate32",
			"ST_Coordinate32Unqualified", "ST_PositiveCoordinate32", "ST_LineWidth", "ST_TextIndent", "ST_TextMargin"}},
		"Angle": {nsDML: {"ST_Angle", "ST_FixedAngle", "ST_PositiveFixedAngle"}},
	} {
		for space, locals := range types {
			for _, local := range locals {
				measures[name{Space: space, Local: local}] = unit
			}
		}
	}
}

// facts are what a simple type is made of, along its restrictions and unions.
type facts struct {
	percent, percentString, universal bool
}

func (m *model) facts(t name, depth int, f *facts) {
	for _, d := range m.lib.defs["simpleType"][t] {
		for c := range d.node.Elements() {
			for p := range c.Elements() {
				if is(p, "pattern") && strings.HasSuffix(attr(p, "value"), "%") {
					f.percent = true
				}
			}
		}
	}
	if t.Space == nsShared && strings.HasSuffix(t.Local, "Percentage") {
		f.percent, f.percentString = true, true
	}
	if t.Space == nsDML && t.Local == "ST_PercentageDecimal" {
		f.percent = true
	}
	if t.Space == nsShared && strings.HasSuffix(t.Local, "UniversalMeasure") {
		f.universal = true
	}
	if depth > 16 {
		return
	}
	for _, d := range m.lib.defs["simpleType"][t] {
		for _, b := range bases(d) {
			m.facts(b, depth+1, f)
		}
	}
}

// bases returns the types a simple type definition is derived from.
func bases(d def) []name {
	var out []name
	var walk func(markup.Node)
	walk = func(n markup.Node) {
		for c := range n.Elements() {
			switch c.LocalName() {
			case "restriction":
				if b := attr(c, "base"); b != "" {
					out = append(out, qname(c, d.schema, b))
				}
			case "union":
				for _, q := range strings.Fields(attr(c, "memberTypes")) {
					out = append(out, qname(c, d.schema, q))
				}
				walk(c)
			case "simpleType":
				walk(c)
			}
		}
	}
	walk(d.node)
	return out
}

// enumValues returns the values of an enumeration in every variant, those of
// the first definition first.
func (m *model) enumValues(t name) []string {
	var out []string
	for _, d := range m.lib.defs["simpleType"][t] {
		for c := range d.node.Elements() {
			for e := range c.Elements() {
				if is(e, "enumeration") {
					if v := attr(e, "value"); !slices.Contains(out, v) {
						out = append(out, v)
					}
				}
			}
		}
	}
	return out
}

// shared redirects a simple type that a schema names in a main vocabulary's
// namespace and only the shared types declare, as the Word extensions do with
// ST_OnOff.
func (m *model) shared(t name) name {
	if t.Space != nsXSD && m.lib.defs["simpleType"][t] == nil {
		if s := (name{Space: nsShared, Local: t.Local}); m.lib.defs["simpleType"][s] != nil {
			return s
		}
	}
	return t
}

func (m *model) kind(t name, depth int) kind {
	t = m.shared(t)
	if t.Space == nsXSD {
		switch t.Local {
		case "boolean":
			return kind{k: "bool"}
		case "byte", "short", "int", "long", "integer", "negativeInteger", "nonPositiveInteger":
			return kind{k: "int"}
		case "unsignedByte", "unsignedShort", "unsignedInt", "unsignedLong", "nonNegativeInteger", "positiveInteger":
			return kind{k: "uint"}
		case "float", "double", "decimal":
			return kind{k: "float"}
		case "base64Binary":
			return kind{k: "bytes"}
		}
		return kind{k: "string"}
	}
	if t.Space == nsShared && t.Local == "ST_OnOff" {
		return kind{k: "bool"}
	}
	if u := measures[t]; u != "" {
		return kind{k: "measure", unit: u}
	}
	defs := m.lib.defs["simpleType"][t]
	if len(defs) == 0 || depth > 16 {
		return kind{k: "string"}
	}
	// A union with words is judged before its percentages are.
	if d := defs[0]; unionOf(d) {
		if k := m.unionKind(m.ruleOf(t, false, 0), bases(d), depth); k.k == "numberOrToken" {
			return k
		}
	}
	var f facts
	m.facts(t, 0, &f)
	if f.percent {
		switch {
		case f.universal:
			return kind{k: "string"}
		case t.Space != nsShared && slices.Equal(bases(defs[0]), []name{{Space: nsXSD, Local: "string"}}):
			// A pattern of its own, as a:ST_TextBulletSizePercent, stays text.
			return kind{k: "string"}
		case t.Space == nsWML || namespaces[t.Space].pkg == "chartml":
			return kind{k: "numberOrPercent"}
		}
		return kind{k: "percent"}
	}
	if values := m.enumValues(t); len(values) > 0 {
		if booleanWords(values) && (strings.Contains(t.Local, "TrueFalse") || strings.Contains(t.Local, "OnOff")) {
			return kind{k: "bool"}
		}
		if b := bases(defs[0]); len(b) == 1 && numbers(values) {
			if k := m.kind(b[0], depth+1); k.k == "int" || k.k == "uint" {
				return k
			}
		}
		return kind{k: "enum", enum: t}
	}
	for c := range defs[0].node.Elements() {
		switch c.LocalName() {
		case "list":
			return kind{k: "list"}
		case "union":
			return m.unionKind(m.ruleOf(t, false, 0), bases(defs[0]), depth)
		}
	}
	if b := bases(defs[0]); len(b) > 0 {
		return m.kind(b[0], depth+1)
	}
	return kind{k: "string"}
}

// uses records, for each type, an element declared with it, preferring one of
// the type's own namespace.
func (m *model) uses() {
	users := map[name][]name{}
	note := func(typ, element name) {
		if m.types[typ] != nil && !slices.Contains(users[typ], element) {
			users[typ] = append(users[typ], element)
		}
	}
	for _, r := range m.roots {
		note(r.typ, r.name)
	}
	for _, key := range m.order {
		for _, e := range m.types[key].elems {
			if e.class == complexType {
				note(e.typ, name{Space: e.space, Local: e.local})
			}
		}
	}
	for typ, list := range users {
		i := max(0, slices.IndexFunc(list, func(e name) bool { return e.Space == typ.Space }))
		m.types[typ].used = qualified(list[i].Space, list[i].Local)
		if len(list) > 1 {
			m.types[typ].used += " among others"
		}
	}
}

// unionKind chooses the Go form of a union: the form its members share, a number or a word
// where they are numbers and words, and a string otherwise.
func (m *model) unionKind(r *rule, members []name, depth int) kind {
	var number, word, boolean bool
	var free bool
	var visit func(*rule)
	visit = func(r *rule) {
		switch {
		case r.union != nil:
			for _, u := range r.union {
				visit(u)
			}
		case r.free():
			free = true
		case r.prim == "Boolean" || r.values != nil && r.prim == "" && booleanWords(append([]string{"t", "f"}, r.values...)):
			boolean = true
		case r.prim == "Integer" || r.prim == "Number":
			number = true
		case r.values != nil:
			word = true
		}
	}
	visit(r)
	switch {
	case free:
		return kind{k: "string"}
	case number && (word || boolean):
		return kind{k: "numberOrToken"}
	case boolean && !word:
		return kind{k: "bool"}
	}
	var out kind
	for i, b := range members {
		k := m.kind(b, depth+1)
		if i == 0 {
			out = k
		} else if out != k {
			return kind{k: "string"}
		}
	}
	if out.k == "enum" || out.k == "" {
		return kind{k: "string"}
	}
	return out
}

// booleanWords reports whether an enumeration spells true and false only.
func booleanWords(values []string) bool {
	var yes, no bool
	for _, v := range values {
		switch v {
		case "t", "true", "True", "on":
			yes = true
		case "f", "false", "False", "off":
			no = true
		case "", "0", "1":
		default:
			return false
		}
	}
	return yes && no
}

func numbers(values []string) bool {
	for _, v := range values {
		if _, err := strconv.Atoi(v); err != nil {
			return false
		}
	}
	return true
}

func unionOf(d def) bool {
	for c := range d.node.Elements() {
		if c.LocalName() == "union" {
			return true
		}
	}
	return false
}
