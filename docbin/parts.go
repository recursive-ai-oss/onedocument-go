package docbin

import "recursiveai.org/go/onedocument/diag"

import (
	"slices"
	"unicode/utf16"
)

// StoryKind is a part of the text of a file ([MS-DOC] 2.3).
type StoryKind uint8

// The parts of the text in the order they stand in the file.
const (
	StoryMain StoryKind = iota
	StoryFootnotes
	StoryHeaders
	StoryMacros
	StoryComments
	StoryEndnotes
	StoryTextBoxes
	StoryHeaderTextBoxes
)

// String returns the name of the part.
func (k StoryKind) String() string {
	names := []string{"main", "footnotes", "headers", "macros", "comments", "endnotes", "textBoxes", "headerTextBoxes"}
	if int(k) < len(names) {
		return names[k]
	}
	return "unknown"
}

// Story says where one part of the text is, in character positions.
type Story struct {
	Kind          StoryKind
	Start, Length int
}

// End returns the position past the part.
func (s Story) End() int { return s.Start + s.Length }

// Stories returns the parts of the text that the file has, empty ones left out.
func (f *File) Stories() []Story {
	return slices.DeleteFunc(slices.Clone(f.stories), func(s Story) bool { return s.Length == 0 })
}

func (f *File) storyOf(k StoryKind) Story { return f.stories[k] }

func (f *File) readStories() {
	at := 0
	for i, n := range f.info.lengths {
		if n > len(f.text)-at {
			f.defect("doc.story-length", diag.Repaired, "WordDocument", 0, "a part of the document is said to be longer than the text")
			n = len(f.text) - at
		}
		f.stories = append(f.stories, Story{Kind: StoryKind(i), Start: at, Length: n})
		at += n
	}
}

// storyEnd reports whether a part of the text ends at the position.
func (f *File) storyEnd(cp int) bool {
	return slices.ContainsFunc(f.stories, func(s Story) bool { return s.Length > 0 && s.End() == cp })
}

// plc splits a PLC ([MS-DOC] 2.2.2) with entries of size bytes into its
// positions, one more than there are entries, and its entries.
func plc(b []byte, size int) (cps []int, data [][]byte) {
	n := (len(b) - 4) / (4 + size)
	if len(b) < 4 {
		return nil, nil
	}
	cps = make([]int, n+1)
	for i := range cps {
		cps[i] = int(int32(le.Uint32(b[4*i:])))
	}
	data = make([][]byte, n)
	for i := range data {
		data[i] = b[4*(n+1)+size*i:][:size]
	}
	return cps, data
}

// sttb reads a string table ([MS-DOC] 2.2.4) whose count takes two bytes.
func sttb(b []byte) (strings []string, extra [][]byte) {
	if len(b) < 4 {
		return nil, nil
	}
	wide := le.Uint16(b) == 0xFFFF
	if wide {
		b = b[2:]
	}
	if len(b) < 4 {
		return nil, nil
	}
	n, size := int(le.Uint16(b)), int(le.Uint16(b[2:]))
	b = b[4:]
	for range n {
		var cch, width int
		switch {
		case wide && len(b) >= 2:
			cch, width = int(le.Uint16(b)), 2
		case !wide && len(b) >= 1:
			cch, width = int(b[0]), 1
		default:
			return strings, extra
		}
		b = b[width:]
		if cch*width+size > len(b) {
			return strings, extra
		}
		var s string
		if wide {
			s = utf16String(b[:2*cch])
		} else {
			s = string(b[:cch])
		}
		b = b[cch*width:]
		strings = append(strings, s)
		extra = append(extra, b[:size])
		b = b[size:]
	}
	return strings, extra
}

// utf16String decodes UTF-16 up to a terminating zero.
func utf16String(b []byte) string {
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		c := le.Uint16(b[i:])
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return string(utf16.Decode(u))
}

// Font is an entry of the font table ([MS-DOC] 2.9.82).
type Font struct {
	Name, AlternateName string
	// Charset is the Windows character set.
	Charset int
	// Family and Pitch are the ff and prq values of a Windows font.
	Family, Pitch int
	Weight        int
	TrueType      bool
	Panose        [10]byte

	signature []byte
}

// Fonts returns the font table, which runs name by index.
func (f *File) Fonts() []Font { return slices.Clone(f.fonts) }

func (f *File) readFonts() {
	b := f.region(pairFonts, "the font table")
	if len(b) < 4 {
		return
	}
	n := int(le.Uint16(b))
	b = b[4:]
	for range n {
		if len(b) < 1 || int(b[0]) >= len(b) {
			f.defect("doc.fonts", diag.Dropped, "table", 0, "the font table is truncated")
			return
		}
		e := b[1 : 1+int(b[0])]
		b = b[1+len(e):]
		var font Font
		if len(e) >= 39 {
			font = Font{Pitch: int(e[0] & 3), TrueType: e[0]&4 != 0, Family: int(e[0]>>4) & 7, Weight: int(int16(le.Uint16(e[1:]))),
				Charset: int(e[3]), signature: e[15:39]}
			copy(font.Panose[:], e[5:15])
			names := e[39:]
			font.Name = utf16String(names)
			if alt := 2 * int(e[4]); alt > 0 && alt < len(names) {
				font.AlternateName = utf16String(names[alt:])
			}
		}
		f.fonts = append(f.fonts, font)
	}
}

// StyleKind is what a style formats ([MS-DOC] 2.9.260).
type StyleKind uint8

// The kinds of style.
const (
	ParagraphStyle StyleKind = iota + 1
	CharacterStyle
	TableStyle
	NumberingStyle
)

// NoStyle is the index of no style.
const NoStyle = 0x0FFF

// Style is an entry of the stylesheet. The zero Kind marks an empty slot.
type Style struct {
	// Index is how paragraphs and runs name the style.
	Index int
	// BuiltIn is the identifier of a built-in style, 0x0FFE for others.
	BuiltIn int
	Name    string
	Aliases string
	Kind    StyleKind
	// BasedOn, Next and Link are indexes of styles, or NoStyle.
	BasedOn, Next, Link int
	// The modifiers the style applies, by what they format.
	Paragraph, Character, Table []Sprm
}

// Styles returns the stylesheet, empty slots left out.
func (f *File) Styles() []Style {
	return slices.DeleteFunc(slices.Clone(f.styles), func(s Style) bool { return s.Kind == 0 })
}

// style returns the style with the index.
func (f *File) style(i int) (*Style, bool) {
	if i < 0 || i >= len(f.styles) || f.styles[i].Kind == 0 {
		return nil, false
	}
	return &f.styles[i], true
}

// readStyles reads the STSH ([MS-DOC] 2.9.271).
func (f *File) readStyles() {
	f.defFonts = [4]int{-1, -1, -1, -1}
	b := f.region(pairStshf, "the stylesheet")
	if len(b) < 2 {
		return
	}
	n := int(le.Uint16(b))
	if n < 6 || 2+n > len(b) {
		f.defect("doc.stylesheet", diag.Dropped, "table", 0, "the stylesheet is truncated")
		return
	}
	info := b[2 : 2+n]
	count, base := int(le.Uint16(info)), int(le.Uint16(info[2:]))
	for i, at := range []int{12, 14, 16, 18} {
		if at+2 <= len(info) {
			f.defFonts[i] = int(int16(le.Uint16(info[at:])))
		}
	}
	if count >= NoStyle || base < 10 {
		f.defect("doc.stylesheet", diag.Dropped, "table", 2, "the stylesheet's header is damaged")
		return
	}
	at := 2 + n
	for i := range count {
		if at+2 > len(b) {
			f.defect("doc.stylesheet", diag.Dropped, "table", at, "the stylesheet is truncated")
			return
		}
		size := int(le.Uint16(b[at:]))
		at += 2
		if size > len(b)-at {
			f.defect("doc.stylesheet", diag.Dropped, "table", at, "the stylesheet is truncated")
			return
		}
		f.styles = append(f.styles, parseStyle(i, b[at:at+size], base))
		at += size + size%2
	}
	// No style may be based on itself through others.
	state := make([]uint8, len(f.styles))
	for i := range f.styles {
		var path []int
		for j := i; j >= 0 && j < len(f.styles) && state[j] != 2; j = f.styles[j].BasedOn {
			if state[j] == 1 {
				last := path[len(path)-1]
				f.styles[last].BasedOn = NoStyle
				f.defect("doc.style-cycle", diag.Repaired, "table", 0, "a style is based on itself")
				break
			}
			state[j] = 1
			path = append(path, j)
		}
		for _, j := range path {
			state[j] = 2
		}
	}
}

func parseStyle(index int, b []byte, base int) Style {
	s := Style{Index: index, BasedOn: NoStyle, Next: NoStyle, Link: NoStyle}
	if len(b) < base+2 {
		return s
	}
	s.BuiltIn = int(le.Uint16(b) & 0x0FFF)
	kind := le.Uint16(b[2:])
	s.BasedOn = int(kind >> 4)
	v := le.Uint16(b[4:])
	upx := int(v & 0xF)
	s.Next = int(v >> 4)
	if base >= 18 {
		if link := int(le.Uint16(b[10:]) & 0x0FFF); link != 0 {
			s.Link = link
		}
	}
	name := b[base:]
	cch := int(le.Uint16(name))
	if 2+2*cch > len(name) {
		return s
	}
	s.Name, s.Aliases = utf16String(name[2:2+2*cch]), ""
	for i, c := range s.Name {
		if c == ',' {
			s.Name, s.Aliases = s.Name[:i], s.Name[i+1:]
			break
		}
	}
	at := base + 2 + 2*cch + 2
	var lists [][]byte
	for range min(upx, 3) {
		at += at % 2
		if at+2 > len(b) {
			break
		}
		n := int(le.Uint16(b[at:]))
		at += 2
		n = min(n, len(b)-at)
		lists = append(lists, b[at:at+n])
		at += n
	}
	s.Kind = StyleKind(kind & 0xF)
	sprms := func(i int, istd bool) []Sprm {
		if i >= len(lists) || istd && len(lists[i]) < 2 {
			return nil
		}
		l := lists[i]
		if istd {
			l = l[2:]
		}
		out, _ := parseSprms(l)
		return out
	}
	switch s.Kind {
	case ParagraphStyle:
		s.Paragraph, s.Character = sprms(0, true), sprms(1, false)
	case CharacterStyle:
		s.Character = sprms(0, false)
	case TableStyle:
		s.Table, s.Paragraph, s.Character = sprms(0, false), sprms(1, true), sprms(2, false)
	case NumberingStyle:
		s.Paragraph = sprms(0, true)
	default:
		s.Kind = 0
	}
	return s
}

// Level is one level of a list ([MS-DOC] 2.9.149).
type Level struct {
	Start int
	// NumberFormat is the nfc of [MS-OSHARED] 2.2.1.3.
	NumberFormat int
	// Text is the label; the characters U+0000 to U+0008 stand for the number
	// of that level.
	Text string
	// Follow says what comes after the label: 0 a tab, 1 a space, 2 nothing.
	Follow int
	// Alignment is 0 left, 1 centred, 2 right.
	Alignment int
	// Legal shows the numbers of all levels as decimals.
	Legal bool
	// RestartAfter is the level after which numbering starts again, or -1 for
	// any higher level.
	RestartAfter         int
	Paragraph, Character []Sprm
}

// List is a list definition (LSTF, [MS-DOC] 2.9.147).
type List struct {
	ID int
	// Template identifies the gallery entry the list came from.
	Template int
	// Styles are the styles linked to the levels, or NoStyle.
	Styles [9]int
	// Simple lists have one level, others nine.
	Simple bool
	Levels []Level
}

// LevelOverride changes one level of a list for the paragraphs that use an
// override.
type LevelOverride struct {
	Level int
	// Start, when not nil, restarts the numbering.
	Start *int
	// Redefined, when not nil, replaces the level.
	Redefined *Level
}

// ListOverride is what paragraphs name a list by (LFO, [MS-DOC] 2.9.131): the
// first has number 1.
type ListOverride struct {
	ID     int // of the list
	Levels []LevelOverride
}

// Lists returns the list definitions.
func (f *File) Lists() []List { return slices.Clone(f.lists) }

// ListOverrides returns the list overrides.
func (f *File) ListOverrides() []ListOverride { return slices.Clone(f.overrides) }

// readLevel reads an LVL and returns the bytes it takes.
func readLevel(b []byte) (Level, int, bool) {
	if len(b) < 28 {
		return Level{}, 0, false
	}
	l := Level{Start: int(int32(le.Uint32(b))), NumberFormat: int(b[4]), Alignment: int(b[5] & 3), Legal: b[5]&4 != 0,
		Follow: int(b[15]), RestartAfter: -1}
	if b[5]&8 != 0 {
		l.RestartAfter = int(b[26])
	}
	chpx, papx := int(b[24]), int(b[25])
	at := 28
	if at+papx+chpx+2 > len(b) {
		return l, 0, false
	}
	l.Paragraph, _ = parseSprms(b[at : at+papx])
	at += papx
	l.Character, _ = parseSprms(b[at : at+chpx])
	at += chpx
	n := int(le.Uint16(b[at:]))
	at += 2
	if at+2*n > len(b) {
		return l, 0, false
	}
	u := make([]uint16, n)
	for i := range u {
		u[i] = le.Uint16(b[at+2*i:])
	}
	l.Text = string(utf16.Decode(u))
	return l, at + 2*n, true
}

func (f *File) readLists() {
	if p := f.info.Pair(pairListDefinitions); p.Length >= 2 {
		f.readListDefinitions(int(p.Offset), int(p.Length))
	}
	b := f.region(pairListOverrides, "the list overrides")
	if len(b) < 4 {
		return
	}
	n := int(le.Uint32(b))
	if n < 0 || n > (len(b)-4)/16 {
		f.defect("doc.lists", diag.Dropped, "table", 0, "the list overrides are truncated")
		n = (len(b) - 4) / 16
	}
	n = min(n, 0x07FE)
	data := b[4+16*n:]
	for i := range n {
		e := b[4+16*i:]
		f.overrides = append(f.overrides, ListOverride{ID: int(int32(le.Uint32(e)))})
	}
	for i := range n {
		levels := int(b[4+16*i+12])
		if levels > 9 || len(data) < 4 {
			f.defect("doc.lists", diag.Dropped, "table", 0, "the list overrides are damaged")
			return
		}
		data = data[4:]
		for range levels {
			if len(data) < 8 {
				f.defect("doc.lists", diag.Dropped, "table", 0, "the list overrides are truncated")
				return
			}
			start, flags := int(int32(le.Uint32(data))), le.Uint32(data[4:])
			data = data[8:]
			o := LevelOverride{Level: int(flags & 0xF)}
			if flags&0x10 != 0 {
				o.Start = &start
			}
			if flags&0x20 != 0 {
				l, size, ok := readLevel(data)
				if !ok {
					f.defect("doc.lists", diag.Dropped, "table", 0, "a list level is damaged")
					return
				}
				data = data[size:]
				if o.Start != nil {
					l.Start = start
					o.Start = nil
				}
				o.Redefined = &l
			}
			if o.Level < 9 {
				f.overrides[i].Levels = append(f.overrides[i].Levels, o)
			}
		}
	}
}

// readListDefinitions reads the PlfLst and the levels that follow it.
func (f *File) readListDefinitions(at, size int) {
	if at < 0 || at+2 > len(f.table) {
		f.defect("doc.lists", diag.Dropped, "table", at, "the list definitions lie outside the stream")
		return
	}
	n := int(int16(le.Uint16(f.table[at:])))
	if n < 0 || n > (size-2)/28 || at+2+28*n > len(f.table) {
		f.defect("doc.lists", diag.Repaired, "table", at, "the count of list definitions is wrong")
		n = max(min((size-2)/28, (len(f.table)-at-2)/28), 0)
	}
	n = min(n, 0x1000)
	for i := range n {
		e := f.table[at+2+28*i:]
		l := List{ID: int(int32(le.Uint32(e))), Template: int(int32(le.Uint32(e[4:]))), Simple: e[26]&1 != 0}
		for j := range l.Styles {
			l.Styles[j] = int(le.Uint16(e[8+2*j:]) & 0x0FFF)
		}
		f.lists = append(f.lists, l)
	}
	levels := f.table[min(at+size, len(f.table)):]
	for i := range f.lists {
		count := 9
		if f.lists[i].Simple {
			count = 1
		}
		for range count {
			l, used, ok := readLevel(levels)
			if !ok {
				f.defect("doc.lists", diag.Dropped, "table", at, "a list level is damaged")
				return
			}
			levels = levels[used:]
			f.lists[i].Levels = append(f.lists[i].Levels, l)
		}
	}
}

// Section is a section of the main text ([MS-DOC] 2.8.26) and its modifiers.
type Section struct {
	Start, End int
	Modifiers  []Sprm
}

// Sections returns the sections.
func (f *File) Sections() []Section { return slices.Clone(f.sections) }

// sectionMarks are the positions past the marks that end sections.
func (f *File) sectionMarks() map[int]bool {
	cps, _ := plc(f.region(pairSections, "the section table"), 12)
	m := map[int]bool{}
	for _, cp := range cps {
		m[cp] = true
	}
	return m
}

func (f *File) sectionEnds() map[int]bool {
	m := map[int]bool{}
	for i, s := range f.sections {
		if i+1 < len(f.sections) {
			m[s.End] = true
		}
	}
	return m
}

func (f *File) readSections() {
	main := f.storyOf(StoryMain)
	b := f.region(pairSections, "the section table")
	cps, data := plc(b, 12)
	last := 0
	// Sections may name one list, which is then read once.
	read := map[int32][]Sprm{}
	for i, sed := range data {
		s := Section{Start: last, End: cps[i+1]}
		if s.End <= s.Start || s.End > len(f.text) {
			f.defect("doc.sections", diag.Repaired, "table", 0, "the section table is out of order")
			continue
		}
		if at := int32(le.Uint32(sed[2:])); at != -1 {
			// Sepx (2.9.246).
			ok := at >= 0 && int(at) <= len(f.word)-2
			var n int
			if ok {
				n = int(le.Uint16(f.word[at:]))
				ok = n <= len(f.word)-int(at)-2
			}
			if list, seen := read[at]; seen {
				s.Modifiers = list
			} else if ok {
				if s.Modifiers, ok = parseSprms(f.word[int(at)+2 : int(at)+2+n]); ok {
					read[at] = slices.Clip(s.Modifiers)
				}
			}
			if !ok {
				f.defect("doc.section-properties", diag.Dropped, "WordDocument", int(at), "the properties of a section cannot be read")
			}
		}
		last = s.End
		f.sections = append(f.sections, s)
		if s.End >= main.End() {
			break
		}
	}
	if len(f.sections) == 0 {
		f.sections = []Section{{End: main.End()}}
	}
	f.sections[len(f.sections)-1].End = main.End()
}
