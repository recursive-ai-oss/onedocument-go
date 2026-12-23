package docbin

import (
	"slices"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/codepage"
)

// Piece is a run of characters stored together ([MS-DOC] 2.8.35).
type Piece struct {
	// Start and End are character positions.
	Start, End int
	// Offset is where the first character is in the WordDocument stream.
	Offset int
	// Compressed pieces have one byte for each character, others UTF-16.
	Compressed bool

	prm uint16
}

func (p Piece) width() int {
	if p.Compressed {
		return 1
	}
	return 2
}

// Pieces returns the piece table in the order of the text.
func (f *File) Pieces() []Piece { return slices.Clone(f.pieces) }

// compressed maps the bytes of a compressed piece that do not stand for the
// code point of the same number ([MS-DOC] 2.9.73).
var compressed = map[byte]uint16{
	0x82: 0x201A, 0x83: 0x0192, 0x84: 0x201E, 0x85: 0x2026, 0x86: 0x2020, 0x87: 0x2021, 0x88: 0x02C6,
	0x89: 0x2030, 0x8A: 0x0160, 0x8B: 0x2039, 0x8C: 0x0152, 0x91: 0x2018, 0x92: 0x2019, 0x93: 0x201C,
	0x94: 0x201D, 0x95: 0x2022, 0x96: 0x2013, 0x97: 0x2014, 0x98: 0x02DC, 0x99: 0x2122, 0x9A: 0x0161,
	0x9B: 0x203A, 0x9C: 0x0153, 0x9F: 0x0178,
}

// readPieces reads the Clx ([MS-DOC] 2.9.38) and with it the text.
func (f *File) readPieces() error {
	p := f.info.Pair(pairClx)
	if p.Length == 0 {
		return formatError("doc.no-piece-table", "table", int(p.Offset), "the file has no piece table")
	}
	clx := f.region(pairClx, "the piece table")
	bad := func(msg string) error { return formatError("doc.piece-table", "table", int(p.Offset), msg) }
	for len(clx) > 0 {
		switch clx[0] {
		case 1: // Prc
			if len(clx) < 3 {
				return bad("the piece table is truncated")
			}
			n := int(le.Uint16(clx[1:]))
			if n > len(clx)-3 {
				return bad("a property list of the piece table is truncated")
			}
			f.prcs = append(f.prcs, clx[3:3+n])
			clx = clx[3+n:]
		case 2: // Pcdt
			if len(clx) < 5 {
				return bad("the piece table is truncated")
			}
			plc := clx[5:]
			if n := le.Uint32(clx[1:]); uint64(n) < uint64(len(plc)) {
				plc = plc[:n]
			}
			return f.readPlcPcd(plc, bad)
		default:
			return bad("the piece table has an entry of an unknown kind")
		}
	}
	return bad("the piece table lists no pieces")
}

func (f *File) readPlcPcd(plc []byte, bad func(string) error) error {
	n := (len(plc) - 4) / 12
	if n <= 0 || len(plc) < 4 {
		return bad("the piece table lists no pieces")
	}
	if le.Uint32(plc) != 0 {
		return bad("the piece table does not start at the first character")
	}
	// Each character takes at least a byte of the stream, so a longer text
	// reads some bytes over and over.
	limit := uint32(len(f.word))
	pieces := make([]Piece, n)
	for i := range pieces {
		start, end := le.Uint32(plc[4*i:]), le.Uint32(plc[4*i+4:])
		if end < start || end > limit {
			return bad("the character positions of the piece table are out of order or too large")
		}
		pcd := plc[4*(n+1)+8*i:]
		fc := le.Uint32(pcd[2:])
		piece := Piece{Start: int(start), End: int(end), prm: le.Uint16(pcd[6:]), Compressed: fc&0x40000000 != 0}
		piece.Offset = int(fc & 0x3FFFFFFF)
		if piece.Compressed {
			piece.Offset /= 2
		}
		pieces[i] = piece
	}
	f.pieces = pieces
	f.text = make([]uint16, pieces[n-1].End)
	for _, piece := range pieces {
		out := f.text[piece.Start:piece.End]
		have := max(len(f.word)-piece.Offset, 0) / piece.width()
		if have < len(out) {
			f.defect("doc.piece-outside-stream", diag.Dropped, "WordDocument", piece.Offset, "text of a piece lies outside the stream")
			out = out[:have]
		}
		for i := range out {
			if !piece.Compressed {
				out[i] = le.Uint16(f.word[piece.Offset+2*i:])
				continue
			}
			c := f.word[piece.Offset+i]
			if u, ok := compressed[c]; ok {
				out[i] = u
			} else {
				out[i] = uint16(c)
			}
		}
	}
	return nil
}

// piece returns the index of the piece that holds the character.
func (f *File) piece(cp int) int {
	i, _ := slices.BinarySearchFunc(f.pieces, cp, func(p Piece, cp int) int {
		if p.End <= cp {
			return -1
		}
		return 1
	})
	return min(i, len(f.pieces)-1)
}

// offset returns where a character is in the WordDocument stream.
func (f *File) offset(cp int) int {
	p := f.pieces[f.piece(cp)]
	return p.Offset + (cp-p.Start)*p.width()
}

// Len returns the number of characters (UTF-16 code units) of all the text.
func (f *File) Len() int { return len(f.text) }

// Text returns the characters from one character position to another as they
// are stored, control characters included. Positions outside the text are
// brought into it.
func (f *File) Text(from, to int) string {
	from = min(max(from, 0), len(f.text))
	to = min(max(to, from), len(f.text))
	return string(utf16.Decode(f.text[from:to]))
}

// readLegacy reads the text of a Word 6 or 95 file: one run of 8-bit text, or
// for a fast saved file the pieces of a Clx.
func (f *File) readLegacy() error {
	f.codePage = legacyCodePage(f.info.CharSet, f.info.Language)
	// A character set of 0x0100 is the Macintosh one, which is not decoded.
	if f.info.CharSet == 0x0100 || !codepage.Known(f.codePage) {
		f.defect("doc.code-page", diag.Repaired, "WordDocument", 0, "the character set of the text is not supported; it is read as Windows-1252")
		f.codePage = 1252
	}
	w := f.word
	type span struct{ at, n int }
	var spans []span
	if clx := f.info.Pair(pairClx); f.info.FastSaved && clx.Length > 0 {
		b := f.region(pairClx, "the piece table")
		for len(b) >= 3 && b[0] == 1 {
			b = b[min(3+int(le.Uint16(b[1:])), len(b)):]
		}
		if len(b) < 5 || b[0] != 2 {
			return formatError("doc.piece-table", "WordDocument", int(clx.Offset), "the piece table is damaged")
		}
		plc := b[5:]
		if n := le.Uint32(b[1:]); uint64(n) < uint64(len(plc)) {
			plc = plc[:n]
		}
		n, last := (len(plc)-4)/12, uint32(0)
		if len(plc) < 4 {
			n = 0
		}
		for i := range max(n, 0) {
			start, end := le.Uint32(plc[4*i:]), le.Uint32(plc[4*i+4:])
			if start != last || end < start || end > uint32(len(w)) {
				return formatError("doc.piece-table", "WordDocument", int(clx.Offset), "the piece table is damaged")
			}
			last = end
			spans = append(spans, span{int(le.Uint32(plc[4*(n+1)+8*i+2:])), int(end - start)})
		}
	} else {
		from, to := int(le.Uint32(w[0x18:])), int(le.Uint32(w[0x1C:]))
		if from < 0 || from > len(w) || to < from {
			return formatError("doc.text", "WordDocument", 0x18, "the text lies outside the stream")
		}
		if to > len(w) {
			f.defect("doc.truncated", diag.Dropped, "WordDocument", from, "the text runs past the end of the stream")
			to = len(w)
		}
		spans = []span{{from, to - from}}
	}
	for _, s := range spans {
		at := min(max(s.at, 0), len(w))
		if s.n > len(w)-at {
			f.defect("doc.piece-outside-stream", diag.Dropped, "WordDocument", at, "text of a piece lies outside the stream")
			s.n = len(w) - at
		}
		if len(f.text)+s.n > len(w) {
			return formatError("doc.piece-table", "WordDocument", at, "the pieces hold more text than the stream")
		}
		start := len(f.text)
		for _, c := range w[at : at+s.n] {
			f.text = append(f.text, uint16(codepage.Rune(f.codePage, c)))
		}
		f.pieces = append(f.pieces, Piece{Start: start, End: len(f.text), Offset: at, Compressed: true})
	}
	if len(f.pieces) == 0 {
		f.pieces = []Piece{{Compressed: true}}
	}
	f.readStories()
	f.legacyParagraphs()
	f.sections = []Section{{Start: 0, End: f.storyOf(StoryMain).End()}}
	return nil
}

// readLegacyFIB reads the one block of header of Word 6 and 95.
func (f *File) readLegacyFIB() error {
	w, b := f.word, &f.info
	if len(w) < 0x54 {
		return formatError("doc.fib-truncated", "WordDocument", len(w), "the file information block is truncated")
	}
	b.CharSet = le.Uint16(w[0x14:])
	for i := range b.lengths {
		b.lengths[i] = max(int(int32(le.Uint32(w[0x34+4*i:]))), 0)
	}
	// The pairs start at 0x58 in the order of FibRgFcLcb97.
	for at := 0x58; at+8 <= min(len(w), 0x58+8*(pairClx+1)); at += 8 {
		b.pairs = append(b.pairs, Pair{le.Uint32(w[at:]), le.Uint32(w[at+4:])})
	}
	return nil
}

// legacyCodePage is the code page of the 8-bit text of Word 6 and 95.
func legacyCodePage(charSet, language uint16) int {
	switch language & 0x3FF {
	case 0x19, 0x22, 0x23, 0x02, 0x2F: // Russian, Ukrainian, Belarusian, Bulgarian, Macedonian
		return 1251
	case 0x05, 0x0E, 0x15, 0x18, 0x1B, 0x1C, 0x24, 0x1A: // Czech, Hungarian, Polish and neighbours
		return 1250
	case 0x08:
		return 1253
	case 0x1F:
		return 1254
	case 0x0D:
		return 1255
	case 0x01, 0x29:
		return 1256
	case 0x25, 0x26, 0x27:
		return 1257
	case 0x2A:
		return 1258
	case 0x1E:
		return 874
	case 0x04, 0x11, 0x12: // Chinese, Japanese, Korean
		if charSet != 0 {
			return 0
		}
	}
	return 1252
}
