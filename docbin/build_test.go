package docbin_test

import (
	"bytes"
	"encoding/binary"
	"maps"
	"slices"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/internal/cfbio"
)

// The files of these tests are built record by record from [MS-DOC].

var le = binary.LittleEndian

type textRun struct {
	text string
	chpx []byte
}

type para struct {
	runs []textRun
	papx []byte // modifiers, after the style index
	mark rune
}

func text(s string) para { return para{runs: []textRun{{text: s}}, mark: '\r'} }

// sprm is a modifier with the bytes of its operand.
func sprm(code uint16, operand ...byte) []byte {
	return append(le.AppendUint16(nil, code), operand...)
}

func join(b ...[]byte) []byte { return bytes.Join(b, nil) }

type file struct {
	paras []para
	data  []byte
	// lengths of the parts of the text after the main one: footnotes,
	// headers, macros, comments, endnotes, text boxes, header text boxes.
	lengths [7]int
	// tables holds further structures of the table stream by the index of
	// their pair.
	tables map[int][]byte
}

func (f file) streams() map[string][]byte {
	const textAt = 1536
	word := make([]byte, textAt)
	type fkpRun struct {
		from, to int
		grpprl   []byte
	}
	var chars, paras []fkpRun
	cp := 0
	for _, p := range f.paras {
		start := len(word)
		for _, r := range append(p.runs, textRun{text: string(p.mark)}) {
			from := len(word)
			for _, u := range utf16.Encode([]rune(r.text)) {
				word = le.AppendUint16(word, u)
				cp++
			}
			chars = append(chars, fkpRun{from, len(word), r.chpx})
		}
		paras = append(paras, fkpRun{start, len(word), p.papx})
	}
	// The formatted disk pages, a few runs to each.
	pages := func(runs []fkpRun, para bool) []byte {
		var fcs, pns []byte
		for i := 0; i < len(runs); i += 6 {
			group := runs[i:min(i+6, len(runs))]
			for len(word)%512 != 0 {
				word = append(word, 0)
			}
			page := make([]byte, 512)
			top, entry := 510, 1
			if para {
				entry = 13
			}
			for j, r := range group {
				le.PutUint32(page[4*j:], uint32(r.from))
				le.PutUint32(page[4*j+4:], uint32(r.to))
				var body []byte
				if para {
					body = append([]byte{0, 0}, r.grpprl...)
					if len(body)%2 != 0 {
						body = append(body, 0)
					}
					body = append([]byte{0, byte(len(body) / 2)}, body...)
				} else {
					body = append([]byte{byte(len(r.grpprl))}, r.grpprl...)
				}
				top = (top - len(body)) &^ 1
				copy(page[top:], body)
				page[4*(len(group)+1)+entry*j] = byte(top / 2)
			}
			page[511] = byte(len(group))
			fcs = le.AppendUint32(fcs, uint32(group[0].from))
			pns = le.AppendUint32(pns, uint32(len(word)/512))
			word = append(word, page...)
		}
		return append(le.AppendUint32(fcs, uint32(runs[len(runs)-1].to)), pns...)
	}
	tables := map[int][]byte{12: pages(chars, false), 13: pages(paras, true)}
	for i, b := range f.tables {
		tables[i] = b
	}
	plc := le.AppendUint32(le.AppendUint32(nil, 0), uint32(cp))
	plc = le.AppendUint32(append(plc, 0, 0), textAt)
	plc = append(plc, 0, 0)
	tables[33] = append(le.AppendUint32([]byte{2}, uint32(len(plc))), plc...)

	var table []byte
	le.PutUint16(word, 0xA5EC)
	le.PutUint16(word[2:], 193)
	le.PutUint16(word[10:], 0x0200)
	le.PutUint16(word[32:], 14)
	le.PutUint16(word[62:], 22)
	main := cp
	for i, n := range f.lengths {
		le.PutUint32(word[64+4*(4+i):], uint32(n))
		main -= n
	}
	le.PutUint32(word[64+4*3:], uint32(main))
	le.PutUint16(word[152:], 93)
	for i := range 93 {
		if b, ok := tables[i]; ok {
			le.PutUint32(word[154+8*i:], uint32(len(table)))
			le.PutUint32(word[154+8*i+4:], uint32(len(b)))
			table = append(table, b...)
		}
	}
	return map[string][]byte{"WordDocument": word, "1Table": table, "Data": f.data}
}

func compound(streams map[string][]byte) []byte {
	var items []cfbio.Item
	for _, name := range slices.Sorted(maps.Keys(streams)) {
		items = append(items, cfbio.Bytes(name, streams[name]))
	}
	var out bytes.Buffer
	if err := cfbio.Write(&out, items); err != nil {
		panic(err)
	}
	return out.Bytes()
}

func (f file) bytes() []byte { return compound(f.streams()) }

// sample has formatting, a field and a table.
func sample() file {
	bold := sprm(0x0835, 1)
	spec := sprm(0x0855, 1)
	inTable := sprm(0x2416, 1)
	// Two cells of 2000 twips.
	tdef := []byte{2}
	for _, edge := range []uint16{0, 2000, 4000} {
		tdef = le.AppendUint16(tdef, edge)
	}
	tdef = append(tdef, make([]byte, 40)...)
	tdef = append(le.AppendUint16(nil, uint16(len(tdef)+1)), tdef...)
	cell := func(s string) para { return para{runs: []textRun{{text: s}}, papx: inTable, mark: 7} }
	return file{paras: []para{
		{runs: []textRun{{text: "Hello "}, {text: "bold", chpx: bold}, {text: " world."}}, mark: '\r'},
		{runs: []textRun{{text: "Page "}, {"\x13", spec}, {text: " PAGE "}, {"\x14", spec}, {text: "3"}, {"\x15", spec}}, mark: '\r'},
		cell("left"), cell("right"),
		{papx: join(inTable, sprm(0x2417, 1), sprm(0xD608, tdef...)), mark: 7},
		text("After."),
	}}
}
