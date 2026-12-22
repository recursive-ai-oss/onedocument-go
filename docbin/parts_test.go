package docbin_test

import (
	"bytes"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/docprops"
)

func positions(cps ...int) []byte {
	var b []byte
	for _, cp := range cps {
		b = le.AppendUint32(b, uint32(cp))
	}
	return b
}

// inlinePicture is a PICF with its shape and a PNG, 1440 by 720 twips
// ([MS-DOC] 2.9.192).
func inlinePicture(png []byte) []byte {
	record := func(versionInstance, kind uint16, data []byte) []byte {
		b := le.AppendUint16(le.AppendUint16(nil, versionInstance), kind)
		return append(le.AppendUint32(b, uint32(len(data))), data...)
	}
	blip := record(0x6E0<<4, 0xF01E, append(make([]byte, 17), png...))
	shape := record(0xF, 0xF004, record(75<<4|2, 0xF00A, make([]byte, 8)))
	b := make([]byte, 68)
	le.PutUint16(b[4:], 68)
	le.PutUint16(b[6:], 0x64)
	for at, v := range map[int]uint16{28: 1440, 30: 720, 32: 1000, 34: 1000} {
		le.PutUint16(b[at:], v)
	}
	b = append(append(b, shape...), blip...)
	le.PutUint32(b, uint32(len(b)))
	return b
}

// titleSet is a property set stream with a title ([MS-OLEPS] 2.21).
func titleSet(title string) []byte {
	b := []byte{0xFE, 0xFF, 0, 0}
	b = append(b, make([]byte, 20)...)
	b = le.AppendUint32(b, 1)
	b = append(b, 0xE0, 0x85, 0x9F, 0xF2, 0xF9, 0x4F, 0x68, 0x10, 0xAB, 0x91, 0x08, 0x00, 0x2B, 0x27, 0xB3, 0xD9)
	b = le.AppendUint32(b, 48)
	// One property, the title, as a VT_LPSTR after the pair that finds it.
	for _, v := range []uint32{uint32(16 + 8 + len(title) + 1), 1, 2, 16, 0x1E, uint32(len(title) + 1)} {
		b = le.AppendUint32(b, v)
	}
	return append(append(b, title...), 0)
}

func TestParts(t *testing.T) {
	spec := sprm(0x0855, 1)
	png := []byte("\x89PNG\r\n\x1a\nnot really")
	// The main text, then a footnote, then the six separator stories and
	// the section's odd page header.
	main := []para{{runs: []textRun{{text: "Noted"}, {"\x02", spec}, {"\x01", join(spec, sprm(0x6A03, 0, 0, 0, 0))}}, mark: '\r'}}
	note := para{runs: []textRun{{"\x02", spec}, {text: "The note."}}, mark: '\r'}
	f := file{
		paras: append(main, note, text(""), text("Running head"), text(""), text("")),
		data:  inlinePicture(png),
		// 8 characters of main text, 11 and 1 of footnotes, 14 and 1 of
		// headers, and the mark that ends the whole.
		lengths: [7]int{12, 15},
		tables: map[int][]byte{
			2:  append(positions(5, 8), 1, 0),
			3:  positions(0, 11, 12),
			11: positions(0, 0, 0, 0, 0, 0, 0, 0, 14, 14, 14, 14, 14, 15),
		},
	}
	streams := f.streams()
	streams["\x05SummaryInformation"] = titleSet("Minutes")
	d, loss := saved(t, compound(streams))
	if !loss.Lossless() || len(d.Defects()) != 0 {
		t.Errorf("loss %v, defects %v", loss.Losses(), d.Defects())
	}
	xml := documentXML(t, d)
	for _, want := range []string{`<w:footnoteReference w:id="1"/>`, `<wp:extent cx="914400" cy="457200"/>`, `<w:headerReference w:type="default"`} {
		if !strings.Contains(xml, want) {
			t.Errorf("missing %s in %s", want, xml)
		}
	}
	if notes := d.Footnotes(); len(notes) != 1 || notes[0].Text() != "The note." {
		t.Errorf("footnotes %v", notes)
	}
	for part := range d.Package().Parts() {
		data, err := part.Data()
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case strings.HasPrefix(part.Name(), "/word/media/") && !bytes.Equal(data, png):
			t.Errorf("picture %q", data)
		case strings.HasPrefix(part.Name(), "/word/header") && !strings.Contains(string(data), "Running head"):
			t.Errorf("header %s", data)
		}
	}
	properties, err := d.Properties()
	if err != nil {
		t.Fatal(err)
	}
	if title, _ := properties.Get(docprops.Title); title != "Minutes" {
		t.Errorf("title %q", title)
	}
}
