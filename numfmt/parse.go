package numfmt

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
)

// MaxCodeLength is the longest format code, in bytes, that [Parse] accepts.
// Desktop Excel stops at 255 characters; the margin admits codes other
// producers write while bounding the work a file can ask for.
const MaxCodeLength = 1024

var (
	// ErrSyntax reports a format code Excel would refuse. Every [*Error] for
	// such a code matches it with [errors.Is], and it matches
	// [diag.ErrInvalid].
	ErrSyntax error = &category{"numfmt: invalid format code", diag.ErrInvalid}
	// ErrLimit reports a format code longer than [MaxCodeLength]. It matches
	// [diag.ErrLimit].
	ErrLimit error = &category{"numfmt: format code too long", diag.ErrLimit}
)

// category is an error of this package that belongs to one of the categories
// shared by the module.
type category struct {
	message string
	shared  error
}

func (c *category) Error() string        { return c.message }
func (c *category) Is(target error) bool { return target == c.shared }

// Problem names what is wrong with a format code.
type Problem string

// The problems [Parse] reports.
const (
	TooLong                 Problem = "too-long"
	TooManySections         Problem = "too-many-sections"
	UnterminatedString      Problem = "unterminated-string"
	UnterminatedBracket     Problem = "unterminated-bracket"
	UnknownBracket          Problem = "unknown-bracket"
	InvalidCondition        Problem = "invalid-condition"
	ConditionOnTextSection  Problem = "condition-on-text-section"
	DanglingEscape          Problem = "dangling-escape"
	UnexpectedCharacter     Problem = "unexpected-character"
	MultipleDecimalPoints   Problem = "multiple-decimal-points"
	MultipleExponents       Problem = "multiple-exponents"
	ExponentWithoutDigits   Problem = "exponent-without-digits"
	MixedCodes              Problem = "mixed-codes"
	InvalidDateCode         Problem = "invalid-date-code"
	InvalidFixedDenominator Problem = "fraction-denominator"
)

// Error is the error [Parse] returns.
type Error struct {
	Code    string  // the format code
	Offset  int     // byte offset in Code where the problem was found
	Problem Problem // what is wrong
}

// Error describes the problem and where it is.
func (e *Error) Error() string {
	if e.Problem == TooLong {
		return fmt.Sprintf("numfmt: format code of %d bytes is longer than %d", len(e.Code), MaxCodeLength)
	}
	return fmt.Sprintf("numfmt: format code %q: %s at offset %d", e.Code, e.Problem, e.Offset)
}

// Unwrap returns [ErrLimit] for a code that is too long and [ErrSyntax]
// otherwise.
func (e *Error) Unwrap() error {
	if e.Problem == TooLong {
		return ErrLimit
	}
	return ErrSyntax
}

type tokenKind uint8

const (
	tokLit      tokenKind = iota // text written as it stands
	tokSkip                      // _c
	tokFill                      // *c
	tokDigit                     // 0 # ?
	tokPoint                     // .
	tokComma                     // ,
	tokPercent                   // %
	tokSlash                     // /
	tokNumber                    // 1-9
	tokExp                       // E+ E-
	tokAt                        // @
	tokGeneral                   // General
	tokDen                       // fixed fraction denominator
	tokYear                      // y
	tokMonth                     // m, month or minute until resolved
	tokDay                       // d
	tokHour                      // h
	tokMinute                    // m
	tokSecond                    // s
	tokElapsed                   // [h] [m] [s]
	tokFracSec                   // .0 after seconds
	tokAMPM                      // AM/PM and its forms
	tokEraYear                   // e
	tokEra                       // g
	tokBuddhist                  // b
)

// The part of a number a digit placeholder belongs to.
type role uint8

const (
	roleInt role = iota
	roleDec
	roleExp
	roleNum
	roleDen
)

type token struct {
	kind tokenKind
	ch   byte   // placeholder, elapsed unit, exponent sign
	role role   // for tokDigit
	n    int    // repeat count, or index of a placeholder within its role
	s    string // literal text; the two halves of tokAMPM as "am/pm"
	r    rune   // the character of tokSkip and tokFill
	off  int    // offset in the code
}

type compare uint8

const (
	cmpNone compare = iota
	cmpLT
	cmpLE
	cmpEQ
	cmpNE
	cmpGE
	cmpGT
)

type sectionKind uint8

const (
	kindNumber  sectionKind = iota // placeholders, or only literals
	kindGeneral                    // contains General
	kindDate                       // date or time codes
	kindText                       // the section for text values
)

// Calendar identifiers carried in locale tags.
const (
	calDefault  = 0
	calJapanese = 3
	calTaiwan   = 4
	calKorean   = 5
	calHijri    = 6
	calThai     = 7
)

type localeTag struct {
	locale   *Locale // nil when the tag names no locale
	lcid     uint16
	calendar uint8
	numerals uint8
	present  bool
	gannen   bool // the first year of a Japanese era is written 元
}

type section struct {
	toks      []token
	kind      sectionKind
	op        compare
	opAt      int // offset of the condition in the code
	bound     float64
	color     Color
	tag       localeTag
	dbnum     uint8
	system    uint8 // 1: the system long date, 2: the system long time
	hijri     bool
	hasText   bool
	hasColor  bool
	hasDigits bool

	ints, decs, exps, nums, dens int  // placeholders in each role
	textInt                      bool // the integer digits show among digits written as text
	shownDecs                    int  // decimal places up to the last 0 placeholder
	scale                        int  // power of ten from % and scaling commas
	group                        bool // thousands separators
	sci                          bool
	fraction                     bool
	fixedDen                     int
	denZeros                     int // 0 placeholders in the denominator
	numZero                      bool

	fracSec     int
	ampm        bool
	onlyElapsed bool // one elapsed field and no other date or time code
}

// Format is a parsed number-format code. It is immutable and safe for
// concurrent use.
type Format struct {
	code     string
	sections []section
	numeric  []*section // the sections numbers choose from, at most three
	text     *section   // nil when text is shown unchanged
	cond     bool       // a numeric section has a condition
}

// Code returns the format code f was parsed from.
func (f *Format) Code() string { return f.code }

// MustParse is like [Parse] but panics on an invalid code. It is for codes
// written into a program.
func MustParse(code string) *Format {
	f, err := Parse(code)
	if err != nil {
		panic(err)
	}
	return f
}

// Parse parses a number-format code as it is stored in a workbook. An empty code is General. A code Excel would refuse
// returns an [*Error] matching [ErrSyntax]; a code longer than
// [MaxCodeLength] one matching [ErrLimit].
func Parse(code string) (*Format, error) { return parse(code, false) }

// ParseText parses a code as the TEXT function reads it, which is more
// lenient than a workbook: a letter that is no format code stands for itself,
// so that 0 under "abc" is "a43c", b being the Buddhist year. Everything else
// is as for [Parse].
func ParseText(code string) (*Format, error) { return parse(code, true) }

func parse(code string, lenient bool) (*Format, error) {
	if len(code) > MaxCodeLength {
		return nil, &Error{Code: code, Offset: MaxCodeLength, Problem: TooLong}
	}
	f := &Format{code: code}
	if code == "" {
		code = "General"
	}
	p := parser{code: code, lenient: lenient}
	for {
		start := p.pos
		s, more, err := p.section()
		if err != nil {
			return nil, err
		}
		if len(f.sections) == 4 {
			return nil, p.fail(start, TooManySections)
		}
		if err := p.analyse(&s, start); err != nil {
			return nil, err
		}
		f.sections = append(f.sections, s)
		if !more {
			break
		}
	}
	// The text section is the fourth, or else the first that has an @.
	textAt := -1
	if len(f.sections) == 4 {
		textAt = 3
		if f.sections[3].op != cmpNone {
			return nil, p.fail(f.sections[3].opAt, ConditionOnTextSection)
		}
	} else {
		for i := range f.sections {
			if f.sections[i].hasText {
				textAt = i
				break
			}
		}
	}
	for i := range f.sections {
		s := &f.sections[i]
		if i == textAt {
			s.kind = kindText
			f.text = s
			continue
		}
		f.numeric = append(f.numeric, s)
		f.cond = f.cond || s.op != cmpNone
	}
	return f, nil
}

type parser struct {
	code    string
	pos     int
	lenient bool // letters that are no code are literal
}

func (p *parser) fail(off int, what Problem) error {
	return &Error{Code: p.code, Offset: off, Problem: what}
}

func hasFoldPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// writtenAMPM lists the AM/PM codes that show their own two halves.
var writtenAMPM = [...]string{"上午/下午", "午前/午後", "오전/오후"}

// section reads tokens up to the next unquoted semicolon or the end, and
// reports whether another section follows.
func (p *parser) section() (s section, more bool, err error) {
	var lit []byte
	litOff := 0
	flush := func() {
		if len(lit) > 0 {
			s.toks = append(s.toks, token{kind: tokLit, s: string(lit), off: litOff})
			lit = lit[:0]
		}
	}
	addLit := func(off int, text string) {
		if len(lit) == 0 {
			litOff = off
		}
		lit = append(lit, text...)
	}
	add := func(t token) {
		flush()
		s.toks = append(s.toks, t)
	}
	for p.pos < len(p.code) {
		off := p.pos
		rest := p.code[off:]
		c := rest[0]
		p.pos++
		switch c {
		case ';':
			flush()
			return s, true, nil
		case '"':
			end := strings.IndexByte(p.code[p.pos:], '"')
			if end < 0 {
				return s, false, p.fail(off, UnterminatedString)
			}
			addLit(off, p.code[p.pos:p.pos+end])
			p.pos += end + 1
		case '\\', '_', '*':
			if p.pos >= len(p.code) {
				return s, false, p.fail(off, DanglingEscape)
			}
			r, size := utf8.DecodeRuneInString(p.code[p.pos:])
			switch c {
			case '\\':
				addLit(off, p.code[p.pos:p.pos+size])
			case '_':
				add(token{kind: tokSkip, r: r, off: off})
			case '*':
				add(token{kind: tokFill, r: r, off: off})
			}
			p.pos += size
		case '[':
			end := strings.IndexByte(p.code[p.pos:], ']')
			if end < 0 {
				return s, false, p.fail(off, UnterminatedBracket)
			}
			body := p.code[p.pos : p.pos+end]
			p.pos += end + 1
			if err := p.bracket(&s, body, off, add, addLit); err != nil {
				return s, false, err
			}
		case '0', '#', '?':
			add(token{kind: tokDigit, ch: c, off: off})
		case '1', '2', '3', '4', '5', '6', '7', '8', '9':
			add(token{kind: tokNumber, ch: c, off: off})
		case '.':
			add(token{kind: tokPoint, off: off})
		case ',':
			add(token{kind: tokComma, off: off})
		case '%':
			add(token{kind: tokPercent, off: off})
		case '/':
			add(token{kind: tokSlash, off: off})
		case '@':
			s.hasText = true
			add(token{kind: tokAt, off: off})
		default:
			if c >= utf8.RuneSelf {
				written := false
				for _, w := range writtenAMPM {
					if strings.HasPrefix(rest, w) {
						add(token{kind: tokAMPM, s: w, ch: 'w', off: off})
						p.pos = off + len(w)
						written = true
						break
					}
				}
				if !written {
					_, size := utf8.DecodeRuneInString(rest)
					addLit(off, rest[:size])
					p.pos = off + size
				}
				continue
			}
			l := c | 0x20
			if l < 'a' || l > 'z' {
				addLit(off, rest[:1])
				continue
			}
			switch {
			case hasFoldPrefix(rest, "general"):
				add(token{kind: tokGeneral, off: off})
				p.pos = off + len("general")
			case hasFoldPrefix(rest, "am/pm"):
				add(token{kind: tokAMPM, s: "AM/PM", off: off})
				p.pos = off + len("am/pm")
			case hasFoldPrefix(rest, "a/p"):
				add(token{kind: tokAMPM, s: rest[:3], ch: 'a', off: off})
				p.pos = off + len("a/p")
			case c == 'E' && len(rest) > 1 && (rest[1] == '+' || rest[1] == '-'):
				add(token{kind: tokExp, ch: rest[1], off: off})
				p.pos++
			case l == 'b' && len(rest) > 1 && (rest[1] == '1' || rest[1] == '2'):
				// B1 selects the Gregorian calendar, B2 the Hijri one.
				s.hijri = rest[1] == '2'
				p.pos++
			case l == 'b' && len(rest) > 1 && rest[1] >= '0' && rest[1] <= '9':
				// No other calendar has a number; Excel refuses such a code.
				return s, false, p.fail(off, UnexpectedCharacter)
			default:
				n := 1
				for off+n < len(p.code) && p.code[off+n]|0x20 == l {
					n++
				}
				var kind tokenKind
				// Excel reads a run longer than the longest code as that code:
				// mmmmmm is mmmm, ddddd is dddd and hhh is hh.
				longest, as := MaxCodeLength, 0
				switch l {
				case 'y':
					kind = tokYear
				case 'm':
					kind, longest, as = tokMonth, 5, 4
				case 'd':
					kind, longest, as = tokDay, 4, 4
				case 'h':
					kind, longest, as = tokHour, 2, 2
				case 's':
					kind, longest, as = tokSecond, 2, 2
				case 'e':
					kind = tokEraYear
				case 'g':
					kind = tokEra
				case 'b':
					kind = tokBuddhist
				default:
					// aaa and aaaa name the weekday, as ddd and dddd do.
					if l == 'a' && n >= 3 {
						kind, n, p.pos = tokDay, min(n, 4), off+n
						add(token{kind: kind, n: n, off: off})
						continue
					}
					if !p.lenient {
						return s, false, p.fail(off, UnexpectedCharacter)
					}
					addLit(off, p.code[off:off+n])
					p.pos = off + n
					continue
				}
				width := n
				if n > longest {
					width = as
				}
				add(token{kind: kind, n: width, off: off})
				p.pos = off + n
			}
		}
	}
	flush()
	return s, false, nil
}

var colorNames = [...]string{"black", "white", "red", "green", "blue", "yellow", "magenta", "cyan"}

// bracket interprets the text between [ and ].
func (p *parser) bracket(s *section, body string, off int, add func(token), addLit func(int, string)) error {
	if body == "" {
		return p.fail(off, UnknownBracket)
	}
	switch body[0] {
	case '$':
		text, tag, hasTag := strings.Cut(body[1:], "-")
		if text != "" {
			addLit(off, text)
		}
		if hasTag {
			if !s.setLocale(tag) {
				return p.fail(off, UnknownBracket)
			}
		}
		return nil
	case '<', '>', '=':
		op, n := cmpEQ, 1
		switch {
		case strings.HasPrefix(body, "<="):
			op, n = cmpLE, 2
		case strings.HasPrefix(body, ">="):
			op, n = cmpGE, 2
		case strings.HasPrefix(body, "<>"):
			op, n = cmpNE, 2
		case body[0] == '<':
			op = cmpLT
		case body[0] == '>':
			op = cmpGT
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(body[n:]), 64)
		if err != nil {
			return p.fail(off, InvalidCondition)
		}
		s.op, s.bound, s.opAt = op, v, off
		return nil
	}
	for i, name := range colorNames {
		if strings.EqualFold(body, name) {
			s.color, s.hasColor = Color(i+1), true
			return nil
		}
	}
	if hasFoldPrefix(body, "color") {
		n, err := strconv.Atoi(strings.TrimSpace(body[5:]))
		if err != nil || n < 1 || n > 56 {
			return p.fail(off, UnknownBracket)
		}
		s.color, s.hasColor = Color(n), true
		return nil
	}
	if hasFoldPrefix(body, "dbnum") && len(body) == 6 && body[5] >= '1' && body[5] <= '4' {
		s.dbnum = body[5] - '0'
		return nil
	}
	l := body[0] | 0x20
	if l == 'h' || l == 'm' || l == 's' {
		for i := 1; i < len(body); i++ {
			if body[i]|0x20 != l {
				return p.fail(off, UnknownBracket)
			}
		}
		add(token{kind: tokElapsed, ch: l, n: len(body), off: off})
		return nil
	}
	return p.fail(off, UnknownBracket)
}

// setLocale applies the part of a [$…-tag] after the hyphen: a hexadecimal
// locale identifier, optionally with a calendar and a numeral system in its
// upper bytes, or a language tag.
func (s *section) setLocale(tag string) bool {
	tag, _, _ = strings.Cut(tag, ",")
	if v, err := strconv.ParseUint(tag, 16, 32); err == nil {
		switch v {
		case 0xF800:
			s.system = 1
			return true
		case 0xF400:
			s.system = 2
			return true
		}
		s.tag = localeTag{present: true, lcid: uint16(v), calendar: uint8(v >> 16), numerals: uint8(v >> 24)}
		s.tag.locale = builtinByID(uint16(v))
		return true
	}
	switch {
	case strings.EqualFold(tag, "x-sysdate"):
		s.system = 1
		return true
	case strings.EqualFold(tag, "x-systime"):
		s.system = 2
		return true
	}
	if tag == "" {
		return false
	}
	name, extension, _ := strings.Cut(tag, "-x-")
	s.tag = localeTag{present: true, locale: builtinByName(name)}
	if s.tag.locale != nil {
		s.tag.lcid = s.tag.locale.LCID
	}
	s.tag.gannen = strings.EqualFold(extension, "gannen")
	return true
}

func isDateToken(k tokenKind) bool { return k >= tokYear }

// analyse decides what a section is and gives every token its final meaning.
func (p *parser) analyse(s *section, start int) error {
	var date, general, digit, exp bool
	for _, t := range s.toks {
		switch {
		case isDateToken(t.kind):
			date = true
		case t.kind == tokGeneral:
			general = true
		case t.kind == tokDigit:
			digit = true
		case t.kind == tokExp:
			exp = true
		}
	}
	if s.hasText && (digit || date || general) {
		return p.fail(start, MixedCodes)
	}
	if s.system != 0 {
		s.kind = kindDate
		return nil
	}
	switch {
	case date:
		if exp || general {
			return p.fail(start, MixedCodes)
		}
		s.kind = kindDate
		return p.analyseDate(s)
	case general:
		if digit || exp {
			return p.fail(start, MixedCodes)
		}
		s.kind = kindGeneral
		for i := range s.toks {
			s.literal(i)
		}
		return nil
	}
	s.kind = kindNumber
	s.hasDigits = digit
	return p.analyseNumber(s)
}

// literal turns a punctuation token that has no special meaning where it
// stands into literal text.
func (s *section) literal(i int) {
	t := &s.toks[i]
	switch t.kind {
	case tokPoint:
		t.kind, t.s = tokLit, "."
	case tokComma:
		t.kind, t.s = tokLit, ","
	case tokSlash:
		t.kind, t.s = tokLit, "/"
	case tokPercent:
		t.kind, t.s = tokLit, "%"
	case tokNumber:
		t.kind, t.s = tokLit, string(rune(t.ch))
	}
}

func (p *parser) analyseDate(s *section) error {
	var fields, elapsed int
	var seconds bool
	var prev tokenKind
	for i := 0; i < len(s.toks); i++ {
		t := &s.toks[i]
		switch t.kind {
		case tokDigit:
			return p.fail(t.off, MixedCodes)
		case tokPoint:
			n := 0
			for i+1+n < len(s.toks) && s.toks[i+1+n].kind == tokDigit && s.toks[i+1+n].ch == '0' {
				n++
			}
			if n == 0 {
				s.literal(i)
				continue
			}
			if !seconds {
				return p.fail(t.off, MixedCodes)
			}
			if n > 3 {
				return p.fail(t.off, InvalidDateCode)
			}
			t.kind, t.n = tokFracSec, n
			s.fracSec = max(s.fracSec, n)
			s.toks = append(s.toks[:i+1], s.toks[i+1+n:]...)
			fields++
			continue
		case tokMonth:
			// m is a minute right after hours or right before seconds.
			if t.n <= 2 {
				minute := prev == tokHour
				for j := i + 1; !minute && j < len(s.toks); j++ {
					if u := s.toks[j]; isDateToken(u.kind) {
						if u.kind == tokAMPM {
							continue
						}
						minute = u.kind == tokSecond || u.kind == tokElapsed && u.ch == 's'
						break
					}
				}
				if minute {
					t.kind = tokMinute
				}
			}
		case tokSecond:
			seconds = true
		case tokElapsed:
			elapsed++
			seconds = seconds || t.ch == 's'
		case tokAMPM:
			s.ampm = true
		case tokComma, tokSlash, tokPercent, tokNumber:
			s.literal(i)
		}
		if isDateToken(t.kind) {
			fields++
			if t.kind == tokElapsed && t.ch == 'h' {
				prev = tokHour
			} else if t.kind != tokAMPM {
				prev = t.kind
			}
		}
	}
	s.onlyElapsed = fields == 1 && elapsed == 1
	return nil
}

func (p *parser) analyseNumber(s *section) error {
	point, exp, slash := -1, -1, -1
	for i, t := range s.toks {
		switch t.kind {
		case tokPoint:
			if exp >= 0 {
				s.literal(i)
			} else if point >= 0 {
				return p.fail(t.off, MultipleDecimalPoints)
			} else {
				point = i
			}
		case tokExp:
			if exp >= 0 {
				return p.fail(t.off, MultipleExponents)
			}
			if i+1 >= len(s.toks) || s.toks[i+1].kind != tokDigit {
				return p.fail(t.off, ExponentWithoutDigits)
			}
			exp, s.sci = i, true
		}
	}

	// A slash between a digit placeholder and a denominator makes a fraction.
	numStart, numEnd, denStart, denEnd := -1, -1, -1, -1
	for i, t := range s.toks {
		if t.kind != tokSlash || exp >= 0 {
			continue
		}
		b := i - 1
		for b >= 0 && s.toks[b].kind == tokLit {
			b--
		}
		a := i + 1
		for a < len(s.toks) && s.toks[a].kind == tokLit {
			a++
		}
		if b < 0 || s.toks[b].kind != tokDigit || a >= len(s.toks) || s.toks[a].kind != tokDigit && s.toks[a].kind != tokNumber {
			continue
		}
		if point >= 0 {
			return p.fail(t.off, MixedCodes)
		}
		slash, s.fraction = i, true
		numEnd = b + 1
		for numStart = b; numStart > 0 && s.toks[numStart-1].kind == tokDigit; numStart-- {
		}
		denStart = a
		fixed := s.toks[a].kind == tokNumber
		for denEnd = a; denEnd < len(s.toks); denEnd++ {
			u := s.toks[denEnd]
			if !(u.kind == tokDigit && (!fixed || u.ch == '0') || fixed && u.kind == tokNumber) {
				break
			}
		}
		if fixed {
			if denEnd-denStart > 5 {
				return p.fail(s.toks[a].off, InvalidFixedDenominator)
			}
			for _, u := range s.toks[denStart:denEnd] {
				if u.kind == tokDigit {
					s.fixedDen *= 10
				} else {
					s.fixedDen = s.fixedDen*10 + int(u.ch-'0')
				}
			}
		} else if denEnd-denStart > 6 {
			// Excel takes six placeholders, one more than the digits of a
			// fixed denominator.
			return p.fail(s.toks[a].off, InvalidFixedDenominator)
		}
		break
	}

	// Give every placeholder its role and its index within it.
	for i := range s.toks {
		t := &s.toks[i]
		if t.kind != tokDigit || s.fixedDen > 0 && i >= denStart && i < denEnd {
			continue
		}
		switch {
		case exp >= 0 && i > exp:
			t.role, t.n = roleExp, s.exps
			s.exps++
		case slash >= 0 && i >= numStart && i < numEnd:
			t.role, t.n = roleNum, s.nums
			s.nums++
			s.numZero = s.numZero || t.ch == '0'
		case slash >= 0 && i >= denStart && i < denEnd:
			t.role, t.n = roleDen, s.dens
			s.dens++
			if t.ch == '0' {
				s.denZeros++
			}
		case point >= 0 && i > point:
			t.role, t.n = roleDec, s.decs
			s.decs++
			if t.ch == '0' {
				s.shownDecs = s.decs
			}
		default:
			t.role, t.n = roleInt, s.ints
			s.ints++
		}
	}

	// A comma between integer placeholders groups thousands; commas right
	// after the last placeholder of the number each divide by a thousand.
	for i := 0; i < len(s.toks); i++ {
		if s.toks[i].kind != tokComma {
			continue
		}
		j := i
		for j < len(s.toks) && s.toks[j].kind == tokComma {
			j++
		}
		afterDigit := i > 0 && s.toks[i-1].kind == tokDigit
		laterInt := false
		for _, u := range s.toks[j:] {
			if u.kind == tokDigit && u.role == roleInt {
				laterInt = true
			}
		}
		earlierInt := false
		for _, u := range s.toks[:i] {
			if u.kind == tokDigit && u.role == roleInt {
				earlierInt = true
			}
		}
		// Among digits written as text and no placeholder, Excel drops the
		// comma: 0 under "1,234.5" is "1234.5".
		betweenNumbers := !s.hasDigits && i > 0 && s.toks[i-1].kind == tokNumber
		for k := i; k < j; k++ {
			switch {
			case betweenNumbers:
				// It still groups the value, which is shown before the point.
				s.group, s.textInt = true, true
				s.toks[k] = token{kind: tokLit}
			case earlierInt && laterInt:
				s.group = true
				s.toks[k] = token{kind: tokLit}
			case afterDigit:
				s.scale -= 3
				s.toks[k] = token{kind: tokLit}
			default:
				s.literal(k)
			}
		}
		i = j - 1
	}

	for i := range s.toks {
		switch s.toks[i].kind {
		case tokPercent:
			s.scale += 2
			s.literal(i)
		case tokSlash:
			if i != slash {
				s.literal(i)
			}
		case tokNumber:
			if !(s.fixedDen > 0 && i >= denStart && i < denEnd) {
				s.literal(i)
			}
		}
	}
	if s.fixedDen > 0 {
		n := denEnd - denStart
		s.toks[denStart] = token{kind: tokDen, n: n}
		s.toks = append(s.toks[:denStart+1], s.toks[denEnd:]...)
	}
	return nil
}
