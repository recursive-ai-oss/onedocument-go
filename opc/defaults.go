package opc

import "slices"

// RemoveDefaultContentType takes out the content type declared for every part
// with a file extension, when no part gets its type that way, and reports
// whether it did. A declaration a part relies on stays.
func (p *Package) RemoveDefaultContentType(ext string) bool {
	k := key(ext)
	i, ok := p.types.index[typeKey{false, k}]
	if !ok {
		return false
	}
	for _, part := range p.parts {
		if _, own := p.types.index[typeKey{true, key(part.name)}]; !own && key(extension(part.name)) == k {
			return false
		}
	}
	list := slices.Delete(p.types.list, i, i+1)
	p.types.list, p.types.index = nil, nil
	for _, e := range list {
		p.types.add(e)
	}
	p.types.changed, p.changed = true, true
	return true
}
