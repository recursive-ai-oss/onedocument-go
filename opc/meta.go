package opc

import (
	"bytes"
	"errors"
	"io"
	"iter"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
)

const (
	typesNamespace = "http://schemas.openxmlformats.org/package/2006/content-types"
	relsNamespace  = "http://schemas.openxmlformats.org/package/2006/relationships"

	xmlDeclaration = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\r\n"
)

// records calls visit for each child of the root element of a packaging part,
// reading front to back so that what precedes damage is kept.
func (p *Package) records(data []byte, part, namespace, root string, visit func(r *markup.Reader)) error {
	r := markup.NewReader(bytes.NewReader(data), markup.WithPart(part), markup.WithLimits(p.lim))
	for {
		ev, err := r.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if ev != markup.StartElement {
			continue
		}
		if r.Depth() == 1 && !r.Is(namespace, root) {
			return diag.NewError(diag.ErrFormat, "xml.syntax", diag.At(part, r.Offset()), "the root element is not "+root)
		}
		if r.Depth() == 2 && r.Space() == namespace {
			visit(r)
		}
	}
}

// damaged judges an error met while reading a packaging part: limits are
// passed on, and anything else becomes a defect unless nothing was read.
func (p *Package) damaged(err error, part, code string, read int) error {
	if errors.Is(err, diag.ErrLimit) {
		return err
	}
	var de *diag.Error
	if errors.As(err, &de) && de.Defect.Code == "xml.dtd-refused" {
		code = "packaging.dtd-refused"
	}
	if read == 0 && part == contentTypesName {
		e := diag.NewError(diag.ErrFormat, code, diag.Location{Part: part}, "the content types cannot be read")
		e.Err = err
		return e
	}
	p.defect(code, diag.Dropped, part, "the part is damaged; what precedes the damage is used")
	return nil
}

type typeEntry struct {
	override bool
	key      string // folded extension or part name
	name     string // as written
	value    string
}

type contentTypes struct {
	list    []typeEntry
	index   map[typeKey]int
	changed bool
}

type typeKey struct {
	override bool
	key      string
}

func (c *contentTypes) add(e typeEntry) bool {
	if e.name == "" {
		e.name = e.key
	}
	k := typeKey{e.override, e.key}
	if _, dup := c.index[k]; dup {
		return false
	}
	if c.index == nil {
		c.index = map[typeKey]int{}
	}
	c.index[k] = len(c.list)
	c.list = append(c.list, e)
	return true
}

func extension(name string) string {
	base := name[strings.LastIndexByte(name, '/')+1:]
	if i := strings.LastIndexByte(base, '.'); i >= 0 {
		return base[i+1:]
	}
	return ""
}

func (c *contentTypes) lookup(name string) string {
	if i, ok := c.index[typeKey{true, key(name)}]; ok {
		return c.list[i].value
	}
	if i, ok := c.index[typeKey{false, key(extension(name))}]; ok {
		return c.list[i].value
	}
	return ""
}

// set makes the map give the part this type, changing as little as it can.
func (c *contentTypes) set(name, value string) {
	if c.lookup(name) == value {
		return
	}
	c.changed = true
	if i, ok := c.index[typeKey{true, key(name)}]; ok {
		c.list[i].value = value
		return
	}
	c.add(typeEntry{override: true, key: key(name), name: name, value: value})
}

func (c *contentTypes) remove(name string) {
	i, ok := c.index[typeKey{true, key(name)}]
	if !ok {
		return
	}
	c.changed = true
	list := slices.Delete(c.list, i, i+1)
	c.list, c.index = nil, nil
	for _, e := range list {
		c.add(e)
	}
}

func (c *contentTypes) marshal() []byte {
	var b bytes.Buffer
	b.WriteString(xmlDeclaration + `<Types xmlns="` + typesNamespace + `">`)
	for _, e := range c.list {
		tag, attr := "Default", "Extension"
		if e.override {
			tag, attr = "Override", "PartName"
		}
		b.WriteString("<" + tag + " " + attr + `="` + markup.Escape(e.name) + `" ContentType="` + markup.Escape(e.value) + `"/>`)
	}
	b.WriteString("</Types>")
	return b.Bytes()
}

func (p *Package) readContentTypes(data []byte) error {
	read, tooMany := 0, false
	err := p.records(data, contentTypesName, typesNamespace, "Types", func(r *markup.Reader) {
		e := typeEntry{override: r.Is(typesNamespace, "Override")}
		if !e.override && !r.Is(typesNamespace, "Default") {
			return
		}
		attr := "Extension"
		if e.override {
			attr = "PartName"
		}
		name, ok1 := r.Attr("", attr)
		e.name = string(name)
		value, ok2 := r.Attr("", "ContentType")
		e.value = string(value)
		e.key = key(e.name)
		if e.override {
			e.key = key(normalize(e.name))
			p.checkEscapes(e.name, normalize(e.name))
		}
		switch {
		case len(p.types.list) > 2*p.lim.MaxParts:
			tooMany = true
		case !ok1 || !ok2 || e.name == "" || e.override && !ValidName(normalize(e.name)):
			p.defect("packaging.bad-content-type-entry", diag.Dropped, contentTypesName, "an entry is incomplete or names no part")
		case !p.types.add(e):
			p.defect("packaging.duplicate-content-type", diag.Dropped, contentTypesName, "a second entry for "+e.name+" is ignored")
		default:
			read++
		}
	})
	if tooMany {
		return limits.Exceeded("MaxParts", int64(p.lim.MaxParts), diag.Location{Part: contentTypesName})
	}
	if err != nil {
		return p.damaged(err, contentTypesName, "packaging.bad-content-types", read)
	}
	return nil
}

// Relationship connects a package or a part to a target.
type Relationship struct {
	ID   string
	Type string
	// Target is as written: a reference relative to the source, or for an
	// external relationship any URI. Targets are never fetched.
	Target   string
	External bool
}

// Relationships are the relationships of a package or of one part, in order.
type Relationships struct {
	pkg   *Package
	owner string // part name, "" for the package
	list  []Relationship
	ids   map[string]int
	// gone marks the entries of list that have been removed. They are cleared
	// out once they are half of it, so that removing many stays linear.
	gone    map[int]bool
	changed bool
	lossy   bool // reading left something of the stored part out
}

func (r *Relationships) add(rel Relationship) bool {
	if _, dup := r.ids[rel.ID]; dup {
		return false
	}
	r.ids[rel.ID] = len(r.list)
	r.list = append(r.list, rel)
	return true
}

// Relationships returns the relationships of the package.
func (p *Package) Relationships() *Relationships {
	r, err := p.relationships("")
	if err != nil { // cannot happen: Open has read them
		return &Relationships{pkg: p, ids: map[string]int{}}
	}
	return r
}

// Relationships returns the relationships of the part, reading them on first
// use. It fails when they exceed a limit or cannot be read; damaged markup is a
// defect.
func (q *Part) Relationships() (*Relationships, error) {
	if q.pkg == nil {
		return nil, diag.NewError(diag.ErrInvalid, "packaging.invalid-part", diag.Location{Part: q.name}, "the part was removed")
	}
	return q.pkg.relationships(q.name)
}

func (p *Package) relationships(owner string) (*Relationships, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	k := key(owner)
	if r := p.loaded[k]; r != nil {
		return r, nil
	}
	r := &Relationships{pkg: p, owner: owner, ids: map[string]int{}}
	if it := p.rels[k]; it != nil {
		data := it.data
		if data == nil && it.entry != nil {
			var err error
			if data, err = it.entry.ReadAll(); err != nil {
				return nil, err
			}
		}
		if err := r.read(data, it.name); err != nil {
			return nil, err
		}
	}
	p.loaded[k] = r
	return r, nil
}

func (r *Relationships) read(data []byte, part string) error {
	p := r.pkg
	err := p.records(data, part, relsNamespace, "Relationships", func(x *markup.Reader) {
		if !x.Is(relsNamespace, "Relationship") {
			return
		}
		id, ok1 := x.Attr("", "Id")
		rel := Relationship{ID: string(id)}
		typ, ok2 := x.Attr("", "Type")
		rel.Type = string(typ)
		target, ok3 := x.Attr("", "Target")
		rel.Target = string(target)
		if !ok1 || !ok2 || !ok3 || rel.ID == "" {
			r.lossy = true
			p.defect("packaging.bad-relationship", diag.Dropped, part, "a relationship lacks Id, Type or Target")
			return
		}
		switch mode, ok := x.Attr("", "TargetMode"); {
		case !ok || string(mode) == "Internal":
		case string(mode) == "External":
			rel.External = true
		default:
			p.defect("packaging.bad-relationship-target-mode", diag.Repaired, part, "an unknown TargetMode is read as Internal")
		}
		if !r.add(rel) {
			r.lossy = true
			p.defect("packaging.duplicate-relationship-id", diag.Dropped, part, "a second relationship "+rel.ID+" is ignored")
			return
		}
		if !rel.External {
			if name, ok := resolve(r.owner, rel.Target); !ok {
				p.defect("packaging.bad-relationship-target", diag.Repaired, part, "the target of "+rel.ID+" is not a part name")
			} else if p.parts[key(name)] == nil {
				p.defect("packaging.dangling-relationship", diag.Repaired, part, "the target of "+rel.ID+" is not in the package")
			}
		}
	})
	if err != nil {
		r.lossy = true
		return p.damaged(err, part, "packaging.bad-relationships-part", len(r.list))
	}
	return nil
}

// Len returns the number of relationships.
func (r *Relationships) Len() int { return len(r.list) - len(r.gone) }

// All iterates over the relationships in order. They must not be changed during
// the iteration.
func (r *Relationships) All() iter.Seq[Relationship] {
	if len(r.gone) == 0 {
		return slices.Values(r.list)
	}
	list, gone := r.list, r.gone
	return func(yield func(Relationship) bool) {
		for i, rel := range list {
			if !gone[i] && !yield(rel) {
				return
			}
		}
	}
}

// ByID returns the relationship with the given id.
func (r *Relationships) ByID(id string) (Relationship, bool) {
	i, ok := r.ids[id]
	if !ok {
		return Relationship{}, false
	}
	return r.list[i], true
}

// ByType iterates over the relationships of a type. The Strict and Transitional
// spellings of a type match each other.
func (r *Relationships) ByType(typ string) iter.Seq[Relationship] {
	return func(yield func(Relationship) bool) {
		want := markup.Canonical(typ)
		for rel := range r.All() {
			if markup.Canonical(rel.Type) == want && !yield(rel) {
				return
			}
		}
	}
}

// First returns the first relationship of a type.
func (r *Relationships) First(typ string) (Relationship, bool) {
	for rel := range r.ByType(typ) {
		return rel, true
	}
	return Relationship{}, false
}

// Resolve returns the part name an internal relationship points to.
func (r *Relationships) Resolve(rel Relationship) (name string, ok bool) {
	if rel.External {
		return "", false
	}
	return resolve(r.owner, rel.Target)
}

// Part returns the part a relationship points to, or nil.
func (r *Relationships) Part(rel Relationship) *Part {
	name, ok := r.Resolve(rel)
	if !ok {
		return nil
	}
	return r.pkg.parts[key(name)]
}

// Set adds a relationship, or replaces the one with the same id. An empty id is
// given the first unused one of the form "rIdN". It returns what was stored.
func (r *Relationships) Set(rel Relationship) Relationship {
	if rel.ID == "" {
		for n := r.Len() + 1; ; n++ {
			// Ids are unique, so one of the first len+1 is free.
			rel.ID = "rId" + strconv.Itoa(n)
			if _, used := r.ids[rel.ID]; !used {
				break
			}
		}
	}
	if i, ok := r.ids[rel.ID]; ok {
		r.changed = r.changed || r.list[i] != rel
		r.list[i] = rel
	} else {
		r.add(rel)
		r.changed = true
	}
	return rel
}

// Add appends a relationship from the source to a part, with a new id.
func (r *Relationships) Add(typ string, target *Part) Relationship {
	return r.Set(Relationship{Type: typ, Target: relativeTarget(r.owner, target.name)})
}

// AddExternal appends a relationship to something outside the package, with a
// new id.
func (r *Relationships) AddExternal(typ, uri string) Relationship {
	return r.Set(Relationship{Type: typ, Target: uri, External: true})
}

// Remove deletes the relationship with the given id and reports whether it
// existed.
func (r *Relationships) Remove(id string) bool {
	i, ok := r.ids[id]
	if !ok {
		return false
	}
	delete(r.ids, id)
	if r.gone == nil {
		r.gone = map[int]bool{}
	}
	r.gone[i] = true
	if 2*len(r.gone) >= len(r.list) {
		live := slices.Collect(r.All())
		r.list, r.ids, r.gone = nil, map[string]int{}, nil
		for _, rel := range live {
			r.add(rel)
		}
	}
	r.changed = true
	return true
}

func (r *Relationships) marshal() []byte {
	var b bytes.Buffer
	b.WriteString(xmlDeclaration + `<Relationships xmlns="` + relsNamespace + `">`)
	for rel := range r.All() {
		b.WriteString(`<Relationship Id="` + markup.Escape(rel.ID) + `" Type="` + markup.Escape(rel.Type) +
			`" Target="` + markup.Escape(rel.Target) + `"`)
		if rel.External {
			b.WriteString(` TargetMode="External"`)
		}
		b.WriteString("/>")
	}
	b.WriteString("</Relationships>")
	return b.Bytes()
}
