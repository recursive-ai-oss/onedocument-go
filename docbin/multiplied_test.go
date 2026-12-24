package docbin_test

import (
	"errors"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docbin"
)

// TestLongPropertiesAppliedOften names one long list of the Data stream from
// many paragraphs: each is small, and together they are not.
func TestLongPropertiesAppliedOften(t *testing.T) {
	var list []byte
	for range 100 {
		list = append(list, sprm(0xC60D, append([]byte{200}, make([]byte, 200)...)...)...)
	}
	f := file{data: join(le.AppendUint16(nil, uint16(len(list))), list)}
	for range 1800 {
		f.paras = append(f.paras, para{papx: sprm(0x6646, 0, 0, 0, 0), mark: '\r'})
	}
	_, _, err := docbin.ReadBytes(f.bytes())
	if !errors.Is(err, diag.ErrLimit) {
		t.Errorf("%v", err)
	}
}

// TestSectionsSharingProperties names one list of section properties from two
// sections: it is read once.
func TestSectionsSharingProperties(t *testing.T) {
	// The list is stored as the text of the first paragraph, which starts at
	// offset 1536: its length, then one modifier.
	f := file{paras: []para{text("\u0003\u3009\u0001"), text("two")}}
	sections := positions(0, 4, 8)
	for range 2 {
		sed := make([]byte, 12)
		le.PutUint32(sed[2:], 1536)
		sections = append(sections, sed...)
	}
	f.tables = map[int][]byte{6: sections}
	d, err := docbin.OpenBytes(f.bytes())
	if err != nil {
		t.Fatal(err)
	}
	s := d.Sections()
	if len(s) != 2 || len(s[0].Modifiers) != 1 || len(s[1].Modifiers) != 1 || &s[0].Modifiers[0] != &s[1].Modifiers[0] {
		t.Errorf("%+v", s)
	}
}
