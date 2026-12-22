package opc

import "recursiveai.org/go/onedocument/diag"

// Prune removes every part that no chain of relationships from the package
// reaches, with its relationships, and returns their names in the order they
// were stored. Items that are not parts are kept.
//
// It removes nothing and fails when a relationships part on the way cannot be
// read in full, because a part named only by what was lost would seem to be
// unused.
func (p *Package) Prune() (removed []string, err error) {
	reached := map[string]bool{}
	for queue := []string{""}; len(queue) > 0; {
		owner := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		rels, err := p.relationships(owner)
		if err != nil {
			return nil, err
		}
		if rels.lossy {
			return nil, diag.NewError(diag.ErrFormat, "packaging.bad-relationships-part", diag.Location{Part: relationshipsName(owner)},
				"parts cannot be pruned: not every relationship could be read")
		}
		for _, rel := range rels.list {
			if part := rels.Part(rel); part != nil && !reached[key(part.name)] {
				reached[key(part.name)] = true
				queue = append(queue, part.name)
			}
		}
	}
	for part := range p.Parts() {
		if !reached[key(part.name)] {
			removed = append(removed, part.name)
		}
	}
	for _, name := range removed {
		p.Remove(name)
	}
	return removed, nil
}
