package odt_test

import (
	"io"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/odf/odt"
)

func FuzzRead(f *testing.F) {
	f.Add(flat("", `<text:p>x<text:s text:c="3"/></text:p>`))
	f.Add(flat("", `<text:list><text:list-item><text:h text:outline-level="2">h</text:h></text:list-item></text:list>`))
	f.Add(flat("", `<table:table><table:table-row><table:table-cell table:number-columns-spanned="2"><text:p>c</text:p></table:table-cell></table:table-row></table:table>`))
	// Small bounds keep each input quick.
	lim := odt.WithLimits(diag.Limits{MaxPartSize: 1 << 20, MaxTotalSize: 4 << 20, MaxParts: 100, MaxCells: 1000})
	f.Fuzz(func(t *testing.T, b []byte) {
		d, _, err := odt.ReadBytes(b, lim)
		if err == nil {
			odt.Write(io.Discard, d)
		}
	})
}
