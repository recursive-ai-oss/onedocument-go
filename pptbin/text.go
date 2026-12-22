package pptbin

import "recursiveai.org/go/onedocument/internal/officeart"

// textBlock is one body of text: the records that follow a TextHeaderAtom in
// a slide list or in the text box of a shape (2.9.76).
type textBlock struct {
	kind   int // TextTypeEnum (2.13.33)
	text   []uint16
	style  []byte // StyleTextPropAtom
	levels []byte // MasterTextPropAtom
	meta   []metaChar
	spec   []byte // TextSpecialInfoAtom
	links  []textLink
	ruler  []byte
	style9 []byte // StyleTextProp9Atom
}

// metaChar is a character that stands for something computed (2.9.47 to
// 2.9.52).
type metaChar struct {
	position int
	kind     int // the record type
	format   int
}

// textLink is an action on a range of text.
type textLink struct {
	start, end int
	over       bool
	action     action
}

// The text types of 2.13.33.
const (
	txTitle = iota
	txBody
	txNotes
	_
	txOther
	txCenterBody
	txCenterTitle
	txHalfBody
	txQuarterBody
)

// textBlocks reads the text records of a list, one block for each header. A
// list that starts with no header gets a block of other text.
func textBlocks(records []record) []*textBlock {
	var out []*textBlock
	var block *textBlock
	var pending *action
	current := func() *textBlock {
		if block == nil {
			block = &textBlock{kind: txOther}
			out = append(out, block)
		}
		return block
	}
	for _, r := range records {
		switch r.Type {
		case rtTextHeader:
			block, pending = &textBlock{kind: txOther}, nil
			if len(r.Data) >= 4 {
				block.kind = int(min(le.Uint32(r.Data), txQuarterBody))
			}
			out = append(out, block)
		case rtTextChars:
			current().text = utf16s(r.Data)
		case rtTextBytes:
			// Each byte is the low byte of a character (2.9.43).
			u := make([]uint16, len(r.Data))
			for i, b := range r.Data {
				u[i] = uint16(b)
			}
			current().text = u
		case rtStyleText:
			current().style = r.Data
		case rtMasterTextProp:
			current().levels = r.Data
		case rtSpecialInfo:
			current().spec = r.Data
		case rtTextRuler:
			current().ruler = r.Data
		case rtSlideNumberMC, rtGenericDateMC, rtHeaderMC, rtFooterMC, rtDateMC, rtRtfDateMC:
			if len(r.Data) >= 4 {
				m := metaChar{position: int(int32(le.Uint32(r.Data))), kind: r.Type}
				if r.Type == rtDateMC && len(r.Data) >= 5 {
					m.format = int(r.Data[4])
				}
				b := current()
				b.meta = append(b.meta, m)
			}
		case rtInteractive:
			a := readAction(r.Data)
			a.over = r.Instance == 1
			pending = &a
		case rtTextInteractive:
			if pending != nil && len(r.Data) >= 8 {
				b := current()
				b.links = append(b.links, textLink{start: int(int32(le.Uint32(r.Data))), end: int(int32(le.Uint32(r.Data[4:]))),
					over: pending.over, action: *pending})
				pending = nil
			}
		}
	}
	return out
}

func childRecords(b []byte) []record {
	var out []record
	for r := range officeart.Records(b) {
		out = append(out, r)
	}
	return out
}

// paragraphProps is the direct formatting of a paragraph.
type paragraphProps struct {
	length, level int
	pf            pfProps
}

type runProps struct {
	length int
	cf     cfProps
}

// styleRuns reads a StyleTextPropAtom (2.9.44) for text of n characters. The
// counts include the paragraph mark at the end of the text. ok is false when
// the atom ends early or counts past the text.
func styleRuns(b []byte, n int) (paragraphs []paragraphProps, runs []runProps, ok bool) {
	if b == nil {
		return nil, nil, true
	}
	c, total, ok := &cursor{b: b}, n+1, true
	for at := 0; at < total; {
		count := int(c.u32())
		level := int(c.u16())
		pf := c.pf()
		if c.short || count <= 0 {
			return paragraphs, nil, false
		}
		if count > total-at {
			count, ok = total-at, false
		}
		paragraphs = append(paragraphs, paragraphProps{length: count, level: min(level, 4), pf: pf})
		at += count
	}
	for at := 0; at < total; {
		count := int(c.u32())
		cf := c.cf()
		if c.short || count <= 0 {
			return paragraphs, runs, false
		}
		if count > total-at {
			count, ok = total-at, false
		}
		runs = append(runs, runProps{length: count, cf: cf})
		at += count
	}
	return paragraphs, runs, ok
}

// autoNumber is the automatic numbering of a paragraph (2.9.26).
type autoNumber struct {
	on            bool
	scheme, start int
}

// autoNumbers reads a StyleTextProp9Atom (2.9.67) and gives each run of the
// text its numbering. Its items apply to the successive groups of runs that
// share one index.
func autoNumbers(b []byte, runs []runProps) []autoNumber {
	if len(b) == 0 || len(runs) == 0 {
		return nil
	}
	out := make([]autoNumber, len(runs))
	c := &cursor{b: b}
	at := 0
	for i := 0; at < len(runs) && len(c.b) > 0; i++ {
		var n autoNumber
		m := c.u32()
		if m&pfBulletBlip != 0 {
			c.u16()
		}
		has := false
		if m&pfHasScheme != 0 {
			has = c.u16() != 0
		}
		if m&pfBulletScheme != 0 {
			n.scheme, n.start = int(c.u16()), int(int16(c.u16()))
		} else {
			n.scheme, n.start = 3, 1
		}
		n.on = has
		if cm := c.u32(); cm&cfPP10 != 0 {
			c.u32()
		}
		c.si()
		if c.short {
			break
		}
		group := runs[at].cf.pp9()
		if i%16 != group {
			continue
		}
		for at < len(runs) && runs[at].cf.pp9() == group {
			out[at] = n
			at++
		}
	}
	return out
}

// langRuns reads a TextSpecialInfoAtom (2.9.54) for text of n characters.
func langRuns(b []byte, n int) (lengths []int, langs []lang) {
	c := &cursor{b: b}
	for at := 0; at < n+1 && len(c.b) > 0; {
		count := int(min(c.u32(), uint32(n+1-at)))
		l := c.si()
		if c.short || count <= 0 {
			break
		}
		lengths, langs = append(lengths, count), append(langs, l)
		at += count
	}
	return lengths, langs
}

// masterLevels reads a MasterTextPropAtom (2.9.79): the levels of text that
// has no other formatting.
func masterLevels(b []byte, n int) []paragraphProps {
	c := &cursor{b: b}
	var out []paragraphProps
	for at := 0; at < n+1 && len(c.b) > 0; {
		count := int(min(c.u32(), uint32(n+1-at)))
		level := int(c.u16())
		if c.short || count <= 0 {
			break
		}
		out = append(out, paragraphProps{length: count, level: min(level, 4)})
		at += count
	}
	return out
}
