package presentation

import "io"

// WriteZipTo is [Presentation.WriteTo] as a zip package, whatever form the
// presentation was read from.
func (p *Presentation) WriteZipTo(w io.Writer) (int64, error) {
	p.flush()
	return p.pkg.WriteZipTo(w)
}

// WriteFlatTo is [Presentation.WriteTo] as a Flat OPC file, one XML document
// that holds every part.
func (p *Presentation) WriteFlatTo(w io.Writer) (int64, error) {
	p.flush()
	return p.pkg.WriteFlatTo(w)
}
