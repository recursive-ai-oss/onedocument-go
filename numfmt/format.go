package numfmt

import (
	"math"
	"unicode/utf8"
)

// Options says how a value is shown. The zero value is the 1900 date system,
// US English and a General width of 11, which is what Excel does with
// English settings.
type Options struct {
	// DateSystem maps serial numbers to dates.
	DateSystem DateSystem
	// Locale supplies the decimal and thousands separators, and the names a
	// code without a locale tag uses. Nil means US English. It must not be
	// changed while a call is using it.
	Locale *Locale
	// GeneralWidth is the number of characters General may use, not counting
	// a minus sign. Zero or less means 11; a narrow column passes less.
	GeneralWidth int
	// MaxWidth, when positive, is the most characters a number may take, as
	// in a column of that width: a longer text shows as MaxWidth # characters
	// (at most 255) with the status [TooWide]. General narrows itself to fit first. Text
	// values are not limited.
	MaxWidth int
	// Hints, if not nil, is the buffer [Result.Hints] is built in, to avoid
	// an allocation when formatting repeatedly. Its contents are discarded.
	Hints []Hint
}

// Status says whether a value could be shown.
type Status uint8

const (
	// OK means the output is the value as Excel shows it.
	OK Status = iota
	// OutOfRange means a date or time format was given a negative number, or
	// one past 9999-12-31. Excel fills the cell with # and TEXT returns
	// #VALUE!.
	OutOfRange
	// NotRepresentable means no section applies to the number, the number is
	// not finite, a fraction's numerator is too large, or General has too
	// little width. Excel shows it as it shows [OutOfRange].
	NotRepresentable
	// TextTooLong means repeating a text with @ would exceed [MaxTextOutput].
	TextTooLong
	// TooWide means the number's text is longer than [Options.MaxWidth].
	TooWide
)

// HintKind is the kind of a layout [Hint].
type HintKind uint8

const (
	// Skip is the code _c: the output holds one space at Pos, which a layout
	// engine makes as wide as Char.
	Skip HintKind = iota + 1
	// Fill is the code *c: a layout engine repeats Char at Pos until the
	// text fills the cell. The output holds nothing for it.
	Fill
)

// Hint is layout information that plain text cannot carry.
type Hint struct {
	Kind HintKind
	Pos  int  // byte offset in the returned buffer
	Char rune // the character to measure or repeat
}

// Result is what formatting a value yields besides its text.
type Result struct {
	Status Status
	// Color is the colour the section asks for, or zero.
	Color Color
	// Hints lists the Skip and Fill codes of the output, in order.
	Hints []Hint
}

// MaxTextOutput bounds, in bytes, what a text section with several @ codes may
// produce. A text no longer than this is always shown by a single @.
const MaxTextOutput = 1 << 17

// unshowable is what stands for a value that cannot be shown.
const unshowable = "########"

var general = MustParse("General")

// FormatNumber returns v as f shows it. When the status is not [OK] the text
// is a run of # characters.
func (f *Format) FormatNumber(v float64, o Options) (string, Result) {
	var buf [64]byte
	out, res := f.AppendNumber(buf[:0], v, o)
	return string(out), res
}

// AppendNumber appends v as f shows it to dst. It does not allocate when dst
// has room and o.Hints can hold the format's hints.
func (f *Format) AppendNumber(dst []byte, v float64, o Options) ([]byte, Result) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return append(dst, unshowable...), Result{Status: NotRepresentable}
	}
	if v == 0 {
		v = 0 // drop the sign of a negative zero
	}
	if len(f.numeric) == 0 {
		f = general
	}
	s, sign, ok := f.choose(v)
	if !ok {
		return append(dst, unshowable...), Result{Status: NotRepresentable}
	}
	color := s.color
	if o.MaxWidth > 0 {
		// The minus sign takes a character that General's width leaves out.
		room := o.MaxWidth
		if v < 0 {
			room--
		}
		if o.GeneralWidth <= 0 {
			o.GeneralWidth = 11
		}
		o.GeneralWidth = max(1, min(o.GeneralWidth, room))
	}
	if len(s.toks) == 0 && s.system == 0 && (s.hasColor || s.op != cmpNone) {
		// Only a colour or a condition: the number shows as General.
		s = &general.sections[0]
	}
	w := writer{dst: dst, hints: o.Hints[:0], o: o}
	w.setup(s)
	status := w.value(s, math.Abs(v), v < 0, sign)
	if status == OK && w.numerals != nil && utf8.RuneCount(w.dst[len(dst):]) > 256 {
		// Excel keeps plain digits in very long results.
		w.dst, w.hints, w.numerals = dst, w.hints[:0], nil
		status = w.value(s, math.Abs(v), v < 0, sign)
	}
	if status != OK {
		if o.MaxWidth > 0 {
			if status == NotRepresentable && s.kind == kindGeneral {
				status = TooWide
			}
			return appendHashes(dst, o.MaxWidth), Result{Status: status, Color: color}
		}
		return append(dst, unshowable...), Result{Status: status, Color: color}
	}
	if o.MaxWidth > 0 && utf8.RuneCount(w.dst[len(dst):]) > o.MaxWidth {
		return appendHashes(w.dst[:len(dst)], o.MaxWidth), Result{Status: TooWide, Color: color}
	}
	return w.dst, Result{Color: color, Hints: w.result()}
}

// appendHashes appends the # characters that stand for a number wider than a
// column. No column is wider than 255 characters, so the run stops there.
func appendHashes(dst []byte, n int) []byte {
	for range min(n, 255) {
		dst = append(dst, '#')
	}
	return dst
}

// FormatText returns the text value s as f shows it. A format without a text
// section shows text unchanged.
func (f *Format) FormatText(s string, o Options) (string, Result) {
	if f.text == nil {
		return s, Result{}
	}
	var buf [64]byte
	out, res := f.AppendText(buf[:0], s, o)
	return string(out), res
}

// AppendText appends the text value s as f shows it to dst.
func (f *Format) AppendText(dst []byte, s string, o Options) ([]byte, Result) {
	sec := f.text
	if sec == nil {
		return append(dst, s...), Result{}
	}
	size, repeats := 0, 0
	for _, t := range sec.toks {
		if t.kind == tokAt {
			repeats++
		} else {
			size += len(t.s)
		}
	}
	if repeats > 1 && len(s) > (MaxTextOutput-size)/repeats {
		return append(dst, unshowable...), Result{Status: TextTooLong, Color: sec.color}
	}
	w := writer{dst: dst, hints: o.Hints[:0], o: o}
	for i := range sec.toks {
		if t := &sec.toks[i]; t.kind == tokAt {
			w.dst = append(w.dst, s...)
		} else {
			w.common(t)
		}
	}
	return w.dst, Result{Color: sec.color, Hints: w.result()}
}

func (op compare) holds(v, bound float64) bool {
	switch op {
	case cmpLT:
		return v < bound
	case cmpLE:
		return v <= bound
	case cmpEQ:
		return v == bound
	case cmpNE:
		return v != bound
	case cmpGE:
		return v >= bound
	case cmpGT:
		return v > bound
	}
	return true
}

// choose picks the section for a number and says whether a negative number
// keeps its minus sign there.
func (f *Format) choose(v float64) (s *section, sign, ok bool) {
	n := len(f.numeric)
	neg := v < 0
	if !f.cond {
		switch {
		case n == 1:
			return f.numeric[0], neg, true
		case neg:
			return f.numeric[1], false, true
		case v == 0 && n == 3:
			return f.numeric[2], false, true
		}
		return f.numeric[0], false, true
	}
	for i, s := range f.numeric {
		if s.op != cmpNone {
			if !s.op.holds(v, s.bound) {
				continue
			}
			// A condition only negative numbers can meet makes the section
			// a negative one, written without the automatic sign.
			onlyNegative := s.op == cmpLT && s.bound <= 0 || (s.op == cmpLE || s.op == cmpEQ) && s.bound < 0
			return s, neg && !onlyNegative, true
		}
		if i == n-1 && n > 1 {
			first := f.numeric[0].op
			return s, neg && first != cmpLT && first != cmpLE && first != cmpNE, true
		}
		switch {
		case i == 0 && (v > 0 || v == 0 && n < 3):
			return s, false, true
		case i == 1 && neg:
			return s, false, true
		}
	}
	if n == 1 {
		// A lone condition that fails leaves the number as General.
		return &general.sections[0], neg, true
	}
	return nil, false, false
}

// writer builds the output of one section.
type writer struct {
	dst   []byte
	hints []Hint
	o     Options

	loc      *Locale   // names and calendar words
	sep      *Locale   // separators
	numerals *[10]rune // replacement digits, or nil
	places   *numerals // how [DBNum1] to [DBNum3] write numbers, or nil
}

func (w *writer) result() []Hint {
	if len(w.hints) == 0 {
		return nil
	}
	return w.hints
}

func (w *writer) setup(s *section) {
	w.sep = w.o.Locale
	if w.sep == nil {
		w.sep = &enUS
	}
	w.loc = w.sep
	if s.tag.present {
		if w.loc = s.tag.locale; w.loc == nil {
			w.loc = &enUS
		}
	}
	if s.dbnum != 0 {
		lcid := s.tag.lcid
		if !s.tag.present {
			lcid = w.sep.LCID
		}
		if w.places = dbNumerals(s.dbnum, lcid); w.places != nil {
			w.numerals = w.places.digits
		}
	} else if s.tag.numerals > 1 {
		w.numerals = nativeNumerals(s.tag.numerals)
	}
}

// digit appends the decimal digit d, 0 to 9.
func (w *writer) digit(d byte) {
	if w.numerals == nil {
		w.dst = append(w.dst, '0'+d)
		return
	}
	w.dst = utf8.AppendRune(w.dst, w.numerals[d])
}

// common writes a token that means the same in every kind of section.
func (w *writer) common(t *token) {
	switch t.kind {
	case tokLit:
		w.dst = append(w.dst, t.s...)
	case tokSkip:
		w.hints = append(w.hints, Hint{Kind: Skip, Pos: len(w.dst), Char: t.r})
		w.dst = append(w.dst, ' ')
	case tokFill:
		w.hints = append(w.hints, Hint{Kind: Fill, Pos: len(w.dst), Char: t.r})
	}
}

// value writes the number abs, negative if neg, through section s. sign says
// whether a negative number gets a minus sign in this section.
func (w *writer) value(s *section, abs float64, neg, sign bool) Status {
	switch s.kind {
	case kindDate:
		return w.date(s, abs, neg, sign)
	case kindGeneral:
		if sign && abs != 0 {
			w.dst = append(w.dst, '-')
		}
		for i := range s.toks {
			if t := &s.toks[i]; t.kind == tokGeneral {
				if !w.general(abs) {
					return NotRepresentable
				}
			} else {
				w.common(t)
			}
		}
		return OK
	}
	if s.fraction {
		return w.fraction(s, abs, sign)
	}
	w.number(s, abs, sign)
	return OK
}
