package odf_test

import (
	"io"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/odf"
)

func FuzzOpen(f *testing.F) {
	f.Add(sample(f, ""))
	f.Add(sample(f, `<manifest:file-entry manifest:media-type="a"/>`))
	f.Add([]byte(`<office:document xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"><office:body><office:text/></office:body></office:document>`))
	// Small bounds keep each input quick.
	lim := odf.WithLimits(diag.Limits{MaxPartSize: 1 << 20, MaxTotalSize: 4 << 20, MaxParts: 100, MaxSpinCount: 100, MaxKDFWork: 64})
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := odf.OpenBytes(b, lim, odf.WithPassword("pw"))
		if err != nil {
			return
		}
		p.Metadata()
		p.Manifest()
		if set, err := p.Styles(); err == nil {
			for s := range set.All() {
				set.Chain(s)
			}
		}
		for file := range p.Files() {
			p.Read(file.Name)
		}
		p.WriteTo(io.Discard)
		p.WriteFlatTo(io.Discard)
	})
}
