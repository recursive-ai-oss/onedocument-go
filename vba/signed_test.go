package vba

import (
	"bytes"
	"testing"
)

// The bytes each form digests, written out from [MS-OVBA] 2.4.2 for a project
// of one module.
func TestWriteSignedContent(t *testing.T) {
	p := NewProject("P")
	p.AddModule("M", Standard, "Attribute VB_Name = \"M\"\r\nAttribute VB_Exposed = True\r\nAttribute VB_Ext = 1\r\nSub A()\r\nEnd Sub\r\n")
	f, err := p.Compound()
	if err != nil {
		t.Fatal(err)
	}
	written := func(kind SignatureKind) []byte {
		var b bytes.Buffer
		if err := WriteSignedContent(&b, f, "", kind); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	// The name, then the source without its attribute lines and line ends.
	if got, want := string(written(LegacySignature)), "PSub A()End Sub"; got != want {
		t.Errorf("legacy: %q, want %q", got, want)
	}
	// No designer, so nothing is added.
	if !bytes.Equal(written(AgileSignature), written(LegacySignature)) {
		t.Error("agile differs from legacy without a form")
	}
	v3 := written(V3Signature)
	// The default attribute and VB_Name are passed over, another is kept, each
	// line ends in LF, the last empty one included, and the name follows, in
	// UTF-16 as the record holds it.
	if want := "Attribute VB_Ext = 1\nSub A()\nEnd Sub\n\nM\x00\n"; !bytes.Contains(v3, []byte(want)) {
		t.Errorf("v3 lacks %q: %q", want, v3)
	}
	// PROJECTSYSKIND gives its identifier and size, not its value.
	if !bytes.HasPrefix(v3, []byte{1, 0, 4, 0, 0, 0, 2, 0, 4, 0, 0, 0}) {
		t.Errorf("v3 begins %x", v3[:12])
	}
	// The PROJECT stream: names and values without quotes, but not the
	// identifier or the protection.
	if !bytes.Contains(v3, []byte("ModuleMNameP")) || bytes.Contains(v3, []byte("CMG")) || bytes.Contains(v3, []byte("ID{")) {
		t.Errorf("v3 properties: %q", v3)
	}
}
