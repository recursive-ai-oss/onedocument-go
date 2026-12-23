package xlsb

import (
	"encoding/binary"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/opc"
)

// DDE and OLE links are external links of their own kinds (ECMA-376 Part 1,
// 18.14), with their items.
func TestDataLinks(t *testing.T) {
	text := func(b body, s string) body {
		b = binary.LittleEndian.AppendUint32(b, uint32(len(s)))
		for _, c := range s {
			b = binary.LittleEndian.AppendUint16(b, uint16(c))
		}
		return b
	}
	for kind, want := range map[byte]string{
		1: `<ddeLink ddeService="Excel" ddeTopic="Book1"><ddeItems><ddeItem name="R1C1" advise="1" ole="1"/></ddeItems></ddeLink>`,
		2: `<oleLink r:id="Excel" progId="Book1"><oleItems><oleItem name="R1C1" advise="1"/></oleItems></oleLink>`,
	} {
		begin := text(text(body{kind, 0}, "Excel"), "Book1")
		var part []byte
		for _, r := range []Record{{rtBeginSupBook, begin}, {rtSupNameStart, text(nil, "R1C1")},
			{rtSupNameBits, []byte{0x0A, 0, 0, 0, 0, 0, 0}}} {
			var err error
			if part, err = AppendRecord(part, r); err != nil {
				t.Fatal(err)
			}
		}
		p, err := opc.New().Add("/xl/externalLinks/externalLink1.bin", ms+"externalLink", part)
		if err != nil {
			t.Fatal(err)
		}
		im := &importer{loss: &diag.LossReport{}}
		out, err := im.externalLink(p, part)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(out), want) {
			t.Errorf("kind %d: %s", kind, out)
		}
	}
}
