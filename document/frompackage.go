package document

import (
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/opc"
)

// FromPackage returns the document of a package that is already open, such as
// one a converter from another format has put together. The package is the
// document's from then on. A package that is not a word-processing document
// fails with an error matching [diag.ErrFormat]. Of the options, the limits
// apply to the parsing of parts; the package keeps its own.
func FromPackage(pkg *opc.Package, opts ...Option) (*Document, error) {
	c := newConfig(opts)
	d, err := fromPackage(pkg, c)
	if err != nil {
		return nil, err
	}
	for _, x := range c.defects {
		d.log.Add(x)
	}
	return d, nil
}

// WithDefects gives [FromPackage] what was repaired or dropped while the
// package was put together, for [Document.Defects] to report with the rest.
// Other constructors ignore it.
func WithDefects(defects []diag.Defect) Option {
	return option(func(c *config) { c.defects = append(c.defects, defects...) })
}
