package docbin_test

import (
	"slices"
	"strings"
	"testing"
)

func artRecord(versionInstance, kind uint16, data ...[]byte) []byte {
	b := le.AppendUint16(le.AppendUint16(nil, versionInstance), kind)
	all := slices.Concat(data...)
	return append(le.AppendUint32(b, uint32(len(all))), all...)
}

// artShape is a shape with its id and flags ([MS-ODRAW] 2.2.40); pib names a
// picture of the store, counted from 1.
func artShape(id, flags, pib uint32) []byte {
	fsp := artRecord(75<<4|2, 0xF00A, le.AppendUint32(le.AppendUint32(nil, id), flags))
	if pib == 0 {
		return artRecord(0xF, 0xF004, fsp)
	}
	return artRecord(0xF, 0xF004, fsp, artRecord(1<<4|3, 0xF00B, le.AppendUint32(le.AppendUint16(nil, 0x4104), pib)))
}

// shapeField is a document holding the field SHAPE whose result is the drawn
// object, shape 1025, and then the picture that stands for it in the line.
func shapeField(shape []byte) []byte {
	spec := sprm(0x0855, 1)
	png := []byte("\x89PNG\r\n\x1a\nnot really")
	f := file{
		paras: []para{{runs: []textRun{{text: "a "}, {"\x13", spec}, {text: " SHAPE "}, {"\x14", spec}, {"\x08", spec},
			{"\x01", join(spec, sprm(0x6A03, 0, 0, 0, 0))}, {"\x15", spec}}, mark: '\r'}},
		data: inlinePicture(png),
	}
	// The anchor of the character at 11, 1440 by 720 twips ([MS-DOC] 2.8.37).
	spa := positions(11, 12)
	for _, v := range []uint32{1025, 0, 0, 1440, 720, 0, 0} {
		spa = le.AppendUint32(spa, v)
	}
	spa = spa[:8+26]
	store := artRecord(0xF, 0xF001, artRecord(0x6E0<<4, 0xF01E, make([]byte, 17), png))
	drawing := slices.Concat(artRecord(0xF, 0xF000, store), []byte{0}, artRecord(0xF, 0xF002, shape))
	f.tables = map[int][]byte{40: spa, 50: drawing}
	return f.bytes()
}

func TestShapeFieldHoldsOneShape(t *testing.T) {
	for _, c := range []struct {
		name           string
		shape          []byte
		inline, anchor int
	}{
		// A picture is set in the line, where the field has it.
		{"picture", artShape(1025, 0, 1), 1, 0},
		// A shape that cannot be written leaves its picture.
		{"other", artShape(1025, 0, 0), 1, 0},
		// The shapes of a group are kept, not the one picture of it.
		{"group", artRecord(0xF, 0xF003, artShape(1025, 1, 0), artShape(1026, 2, 1), artShape(1027, 2, 1)), 0, 2},
	} {
		d, _ := saved(t, shapeField(c.shape))
		xml := documentXML(t, d)
		if strings.Count(xml, "<wp:inline") != c.inline || strings.Count(xml, "<wp:anchor") != c.anchor {
			t.Errorf("%s: %s", c.name, xml)
		}
		if c.inline == 1 && !strings.Contains(xml, `<wp:extent cx="914400" cy="457200"/>`) {
			t.Errorf("%s: size in %s", c.name, xml)
		}
	}
}

// The shapes of a group are placed where the group's space puts them, not each
// at the size of the whole group.
func TestGroupShapesKeepTheirPlace(t *testing.T) {
	bounds := func(kind uint16, version uint16, l, top, r, b uint32) []byte {
		var data []byte
		for _, v := range []uint32{l, top, r, b} {
			data = le.AppendUint32(data, v)
		}
		return artRecord(version, kind, data)
	}
	// A shape with a child anchor or a group's space: the records follow its own.
	with := func(shape []byte, record []byte) []byte { return artRecord(0xF, 0xF004, shape[8:], record) }
	group := artRecord(0xF, 0xF003,
		with(artShape(1025, 1, 0), bounds(0xF009, 1, 0, 0, 100, 100)),
		with(artShape(1026, 2, 1), bounds(0xF00F, 0, 0, 0, 50, 100)),
		with(artShape(1027, 2, 1), bounds(0xF00F, 0, 50, 0, 100, 50)))
	d, _ := saved(t, shapeField(group))
	xml := documentXML(t, d)
	// The group is 1440 by 720 twips.
	for _, want := range []string{`<wp:extent cx="457200" cy="457200"/>`, `<wp:extent cx="457200" cy="228600"/>`,
		`<wp:positionH relativeFrom="margin"><wp:posOffset>457200</wp:posOffset>`} {
		if !strings.Contains(xml, want) {
			t.Errorf("no %s in %s", want, xml)
		}
	}
}

// LibreOffice writes a text box set in the line as the box, followed by a SHAPE
// field that draws an empty box of the same size. One box is shown.
func TestTextBoxBeforeShapeFieldIsOneBox(t *testing.T) {
	spec := sprm(0x0855, 1)
	// A shape with the text of box n ([MS-ODRAW] 2.3.21.1, lTxid).
	boxShape := func(id, n uint32) []byte {
		return artRecord(0xF, 0xF004, artRecord(202<<4|2, 0xF00A, le.AppendUint32(le.AppendUint32(nil, id), 0)),
			artRecord(1<<4|3, 0xF00B, le.AppendUint32(le.AppendUint16(nil, 0x80), n<<16)))
	}
	f := file{paras: []para{
		{runs: []textRun{{text: "a "}, {"\x08", spec}, {"\x13", spec}, {text: " SHAPE "}, {"\x14", spec}, {"\x08", spec}, {"\x15", spec}}, mark: '\r'},
		text("inside"), text(""), text(""), text(""), text(""),
	}}
	f.lengths[5] = 11
	// Anchors at the two drawn objects, and the boxes' places in their story.
	spa := positions(2, 12, 15)
	for _, id := range []uint32{1025, 1026} {
		spot := []uint32{id, 0, 0, 1440, 720, 0, 0}
		var b []byte
		for _, v := range spot {
			b = le.AppendUint32(b, v)
		}
		spa = append(spa, b[:26]...)
	}
	boxes := append(positions(0, 8, 10, 11), make([]byte, 3*22)...)
	drawing := slices.Concat(artRecord(0xF, 0xF000), []byte{0}, artRecord(0xF, 0xF002, boxShape(1025, 1), boxShape(1026, 2)))
	f.tables = map[int][]byte{40: spa, 50: drawing, 56: boxes}
	d, _ := saved(t, f.bytes())
	if xml := documentXML(t, d); strings.Count(xml, "<v:rect") != 1 || !strings.Contains(xml, "inside") {
		t.Error(xml)
	}
}
