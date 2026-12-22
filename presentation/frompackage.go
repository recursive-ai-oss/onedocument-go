package presentation

import (
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/opc"
)

// FromPackage returns the presentation a package holds, which it reads and
// edits in place: a converter builds the parts and opens them with it. The
// package stays the caller's to close. Of the options [WithSlideSize] has no
// effect. A package without a presentation part is an error matching
// [diag.ErrFormat].
func FromPackage(pkg *opc.Package, opts ...Option) (*Presentation, error) {
	c := newConfig(opts)
	p, err := load(pkg, c)
	if err != nil {
		return nil, err
	}
	for _, x := range c.defects {
		p.log.Add(x)
	}
	return p, nil
}

// WithDefects gives [FromPackage] what was repaired or dropped while the
// package was put together, for [Presentation.Defects] to report with the
// rest. Other constructors ignore it.
func WithDefects(defects []diag.Defect) Option {
	return option(func(c *config) { c.defects = append(c.defects, defects...) })
}
