package odf

import "recursiveai.org/go/onedocument/officecrypt"

// Protection returns what later saves of the package encrypt with: the password
// given to [Package.SetPassword], or the one an encrypted document was opened
// with. It is nil for a package that is not encrypted, or whose password is not
// known.
func (p *Package) Protection() *officecrypt.Protection {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.seal != "":
		return officecrypt.NewProtection(p.seal, p.random...)
	case p.encrypted && p.password != "":
		return officecrypt.NewProtection(p.password)
	}
	return nil
}
