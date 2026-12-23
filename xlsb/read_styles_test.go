package xlsb

import (
	"strings"
	"testing"
)

// A differential format may name a built-in number format by identifier alone,
// but the XML form needs the code too.
func TestDifferentialBuiltInNumberFormat(t *testing.T) {
	// Flags, a count of one, and property 0x29 (the identifier) holding 2.
	record := []byte{0, 0, 0, 0, 1, 0, 0x29, 0, 6, 0, 2, 0}
	var w xmlWriter
	dxfXML(&w, &fields{b: record})
	if want := `<numFmt numFmtId="2" formatCode="0.00"/>`; !strings.Contains(string(w.b), want) {
		t.Errorf("dxf = %s, want %s", w.b, want)
	}
}
