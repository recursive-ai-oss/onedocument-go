package opc

import (
	"iter"
	"slices"
)

// RelationshipsParts iterates over the names of the relationships parts in the
// order they are stored. It lists what was read and added, not changes made
// through [Relationships] since: those are written with the package.
func (p *Package) RelationshipsParts() iter.Seq[string] {
	return func(yield func(string) bool) {
		for _, it := range slices.Clone(p.items) {
			if it.kind == relsItem && !yield(it.name) {
				return
			}
		}
	}
}

// Content returns a part or a relationships part as a signature over it sees
// it: its stored name, content type and stored content. ok is false if there
// is none of that name. Relationships changed through [Relationships] are not
// reflected until the package is written and read again. data must not be
// modified.
func (p *Package) Content(name string) (stored, contentType string, data []byte, ok bool, err error) {
	if q := p.Part(name); q != nil {
		data, err = q.Data()
		return q.Name(), q.ContentType(), data, true, err
	}
	owner, isRels := relationshipsOwner(normalize(name))
	if !isRels {
		return "", "", nil, false, nil
	}
	it := p.rels[key(owner)]
	if it == nil {
		return "", "", nil, false, nil
	}
	data = it.data
	if data == nil && it.entry != nil {
		data, err = it.entry.ReadAll()
	}
	return it.name, p.types.lookup(it.name), data, true, err
}
