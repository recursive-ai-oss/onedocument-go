package docbin

import "recursiveai.org/go/onedocument/diag"

import "encoding/binary"

var le = binary.LittleEndian

// Indexes into the offset and length pairs of the file information block
// ([MS-DOC] 2.5.6 to 2.5.8).
const (
	pairStshf           = 1
	pairFootnoteRef     = 2
	pairFootnoteText    = 3
	pairCommentRef      = 4
	pairCommentText     = 5
	pairSections        = 6
	pairHeaders         = 11
	pairCharPages       = 12
	pairParaPages       = 13
	pairFonts           = 15
	pairBookmarkNames   = 21
	pairBookmarkStarts  = 22
	pairBookmarkEnds    = 23
	pairDop             = 31
	pairClx             = 33
	pairCommentAuthors  = 36
	pairCommentMarks    = 37
	pairShapesMain      = 40
	pairShapesHeader    = 41
	pairCommentStarts   = 42
	pairCommentEnds     = 43
	pairEndnoteRef      = 46
	pairEndnoteText     = 47
	pairDrawings        = 50
	pairRevisionAuthors = 51
	pairTextBoxText     = 56
	pairHeaderBoxText   = 58
	pairListDefinitions = 73
	pairListOverrides   = 74
	pairCommentExtra    = 112
)

// Pair locates a structure: an offset, in most cases into the table stream, and
// a length in bytes.
type Pair struct {
	Offset, Length uint32
}

// FIB is the file information block ([MS-DOC] 2.5).
type FIB struct {
	// Identifier is 0xA5EC, or 0xA5DC in files of Word 6 and 95.
	Identifier uint16
	// Version is nFib of the base block, 193 for Word 97 and 101 or 104 for
	// Word 6 and 95. NewVersion is nFibNew, which later versions of Word add,
	// and 0 without it.
	Version, NewVersion int
	// Language is the language identifier of the application that wrote the
	// file.
	Language uint16
	// Template, Glossary, FastSaved, Encrypted and Obfuscated are flags of the
	// base block. Table1 says that the table stream is "1Table".
	Template, Glossary, FastSaved, HasPictures, Encrypted, Obfuscated, Table1 bool
	// CharSet is the character set of a Word 6 or 95 file.
	CharSet uint16

	lengths [8]int
	pairs   []Pair
}

// Legacy reports whether the file is from Word 6 or 95, whose structures
// [MS-DOC] does not describe.
func (b FIB) Legacy() bool { return b.Identifier == 0xA5DC }

// Pair returns the i-th offset and length pair, counted from fcStshfOrig. A
// pair the file does not have is zero.
func (b FIB) Pair(i int) Pair {
	if i < 0 || i >= len(b.pairs) {
		return Pair{}
	}
	return b.pairs[i]
}

// Pairs returns the number of pairs the file has.
func (b FIB) Pairs() int { return len(b.pairs) }

func (f *File) readFIB() error {
	w := f.word
	short := func() error {
		return formatError("doc.fib-truncated", "WordDocument", len(w), "the file information block is truncated")
	}
	if len(w) < 34 {
		return short()
	}
	b := &f.info
	b.Identifier = le.Uint16(w)
	b.Version = int(le.Uint16(w[2:]))
	b.Language = le.Uint16(w[6:])
	flags := le.Uint16(w[10:])
	b.Template = flags&0x0001 != 0
	b.Glossary = flags&0x0002 != 0
	b.FastSaved = flags&0x0004 != 0
	b.HasPictures = flags&0x0008 != 0
	b.Encrypted = flags&0x0100 != 0
	b.Table1 = flags&0x0200 != 0
	b.Obfuscated = flags&0x8000 != 0
	switch {
	case b.Identifier == 0xA5DC, b.Identifier == 0xA5EC && b.Version < 193 && b.Version >= 101:
		b.Identifier = 0xA5DC
		return f.readLegacyFIB()
	case b.Identifier != 0xA5EC:
		return formatError("doc.identifier", "WordDocument", 0, "this is not a Word binary file")
	}
	// What follows the base block is encrypted until the file is decrypted.
	if b.Encrypted && !f.encrypted {
		return nil
	}
	// FibBase, csw and FibRgW97, cslw and FibRgLw97, cbRgFcLcb and the pairs.
	at := 32
	csw := int(le.Uint16(w[at:]))
	at += 2 + 2*csw
	if at+2 > len(w) {
		return short()
	}
	cslw := int(le.Uint16(w[at:]))
	at += 2
	if cslw < 11 || at+4*cslw+2 > len(w) {
		return short()
	}
	for i := range b.lengths {
		// ccpText is the fourth value; the story lengths follow it.
		v := int(int32(le.Uint32(w[at+4*(3+i):])))
		if v < 0 {
			f.defect("doc.story-length", diag.Repaired, "WordDocument", at+4*(3+i), "a part of the document has a negative length")
			v = 0
		}
		b.lengths[i] = v
	}
	at += 4 * cslw
	n := int(le.Uint16(w[at:]))
	at += 2
	fit := (len(w) - at) / 8
	if n > fit {
		f.defect("doc.fib-pairs", diag.Repaired, "WordDocument", at-2, "the file information block counts more entries than it has")
		n = fit
	}
	n = min(n, 0x200)
	if n <= pairClx {
		return short()
	}
	b.pairs = make([]Pair, n)
	for i := range b.pairs {
		b.pairs[i] = Pair{le.Uint32(w[at+8*i:]), le.Uint32(w[at+8*i+4:])}
	}
	at += 8 * n
	if at+4 <= len(w) && le.Uint16(w[at:]) > 0 && le.Uint16(w[at:]) < 16 {
		b.NewVersion = int(le.Uint16(w[at+2:]))
	}
	return nil
}
