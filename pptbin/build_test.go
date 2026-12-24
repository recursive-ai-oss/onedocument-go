package pptbin_test

import (
	"bytes"
	"encoding/binary"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/internal/cfbio"
)

// The files of these tests are built record by record from [MS-PPT] and
// [MS-ODRAW].

var le = binary.LittleEndian

func join(b ...[]byte) []byte { return bytes.Join(b, nil) }

func words(v ...uint32) []byte {
	var out []byte
	for _, x := range v {
		out = le.AppendUint32(out, x)
	}
	return out
}

func shorts(v ...uint16) []byte {
	var out []byte
	for _, x := range v {
		out = le.AppendUint16(out, x)
	}
	return out
}

func wide(s string) []byte { return shorts(utf16.Encode([]rune(s))...) }

func rec(typ, instance, version int, data ...[]byte) []byte {
	body := join(data...)
	return join(shorts(uint16(version|instance<<4), uint16(typ)), words(uint32(len(body))), body)
}

func atom(typ int, data ...[]byte) []byte      { return rec(typ, 0, 0, data...) }
func container(typ int, data ...[]byte) []byte { return rec(typ, 0, 0xF, data...) }

// property is an entry of an OfficeArtFOPT; data makes it complex.
type property struct {
	id    uint16
	value uint32
	data  []byte
}

type shape struct {
	kind, id, flags int
	anchor          [4]int // left, top, right, bottom
	props           []property
	client          []byte // the records of OfficeArtClientData
	text            []byte // the records of OfficeArtClientTextbox
}

func (s shape) bytes() []byte {
	var fixed, complexData []byte
	for _, p := range s.props {
		id, value := p.id, p.value
		if p.data != nil {
			id, value = id|0x8000, uint32(len(p.data))
			complexData = append(complexData, p.data...)
		}
		fixed = join(fixed, shorts(id), words(value))
	}
	a := s.anchor
	out := [][]byte{rec(0xF00A, s.kind, 2, words(uint32(s.id), uint32(s.flags))), rec(0xF00B, len(s.props), 3, fixed, complexData),
		atom(0xF010, shorts(uint16(a[1]), uint16(a[0]), uint16(a[2]), uint16(a[3])))}
	if s.client != nil {
		out = append(out, container(0xF011, s.client))
	}
	if s.text != nil {
		out = append(out, container(0xF00D, s.text))
	}
	return container(0xF004, out...)
}

// drawing is the drawing container of a page.
func drawing(shapes ...[]byte) []byte {
	patriarch := container(0xF004, rec(0xF00A, 0, 2, words(1, 5)))
	return container(0x040C, container(0xF002, container(0xF003, patriarch, join(shapes...))))
}

// textRecords is a body of text of one paragraph run and one character run.
func textRecords(kind uint32, text string, cf []byte) []byte {
	n := uint32(len(utf16.Encode([]rune(text))) + 1)
	if cf == nil {
		cf = words(0)
	}
	return join(atom(0x0F9F, words(kind)), atom(0x0FA0, wide(text)), atom(0x0FA1, words(n), shorts(0), words(0), words(n), cf))
}

func textBox(id int, text string) []byte {
	return shape{kind: 202, id: id, anchor: [4]int{576, 576, 2880, 1152}, text: textRecords(4, text, nil)}.bytes()
}

type deck struct {
	slides  [][]byte // the drawing of each slide
	extra   []byte   // further records of the document container
	persist [][]byte // further persist objects, identifiers from 100
	outline []byte   // text records of the first slide in the slide list
	sharing int      // further entries of the slide list that name the first slide's data
}

// streams writes one user edit: the objects, the persist directory and the
// edit.
func (d deck) streams() (document, user []byte) {
	const masterID = 0x80000000
	master := container(0x03F8,
		atom(0x03EF, words(1), make([]byte, 8), words(0, 0), shorts(0, 0)),
		rec(0x07F0, 1, 0, words(0xFFFFFF, 0, 0x808080, 0, 0xE3E0BB, 0x993333, 0x999900, 0x00CC99)),
		drawing())
	persist := map[uint32][]byte{2: master}
	var masters, slides []byte
	masters = atom(0x03F3, words(2, 0, 0, masterID, 0))
	for i, s := range d.slides {
		id := uint32(3 + i)
		persist[id] = container(0x03EE, atom(0x03EF, words(16), make([]byte, 8), words(masterID, 0), shorts(7, 0)), s)
		slides = join(slides, atom(0x03F3, words(id, 4, 0, uint32(256+i), 0)))
		if i == 0 {
			slides = join(slides, d.outline)
		}
	}
	for i := range d.sharing {
		persist[uint32(150+i)] = nil
		slides = join(slides, atom(0x03F3, words(uint32(150+i), 4, 0, uint32(500+i), 0)))
	}
	for i, p := range d.persist {
		persist[uint32(100+i)] = p
	}
	persist[1] = container(0x03E8,
		atom(0x03E9, words(5760, 4320, 4320, 5760, 1, 2, 0, 0), shorts(1, 0), make([]byte, 4)),
		container(0x03F2, container(0x07D5, atom(0x0FB7, wide("Arial"), make([]byte, 64-10+4)))),
		rec(0x0FF0, 1, 0xF, masters),
		rec(0x0FF0, 0, 0xF, slides),
		d.extra)

	var ids []uint32
	for id := uint32(0); id < 200; id++ {
		if _, ok := persist[id]; ok {
			ids = append(ids, id)
		}
	}
	var directory []byte
	var first uint32
	for _, id := range ids {
		at := uint32(len(document))
		if id == 3 {
			first = at
		} else if persist[id] == nil {
			at = first
		}
		directory = join(directory, words(id|1<<20, at))
		document = append(document, persist[id]...)
	}
	at := uint32(len(document))
	document = append(document, atom(0x1772, directory)...)
	edit := uint32(len(document))
	document = append(document, atom(0x0FF5, words(0, 0x03000000, 0, at, 1, 199), shorts(1, 0))...)
	user = atom(0x0FF6, words(0x14, 0xE391C05F, edit), shorts(0, 0x03F4), []byte{3, 0, 0, 0})
	return document, user
}

func compound(streams ...[]byte) []byte {
	var b bytes.Buffer
	items := []cfbio.Item{cfbio.Bytes("PowerPoint Document", streams[0])}
	if len(streams) > 1 {
		items = append(items, cfbio.Bytes("Current User", streams[1]))
	}
	if err := cfbio.Write(&b, items); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func (d deck) bytes() []byte { return compound(d.streams()) }
