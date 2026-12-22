package rtf

import (
	"math"

	"recursiveai.org/go/onedocument/diag"
)

// Kind says what a [Token] is.
type Kind uint8

const (
	// GroupStart is "{".
	GroupStart Kind = iota + 1
	// GroupEnd is "}".
	GroupEnd
	// ControlWord is a backslash, letters and an optional number.
	ControlWord
	// ControlSymbol is a backslash and one character that is not a letter.
	ControlSymbol
	// HexByte is \'hh.
	HexByte
	// Text is a run of other bytes, line breaks included: they carry no
	// meaning in RTF.
	Text
	// Binary is \binN together with its N bytes of data.
	Binary
)

var kindNames = [...]string{"", "group start", "group end", "control word", "control symbol", "hex byte", "text", "binary"}

// String returns the name of the kind.
func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return ""
}

// Token is one piece of an RTF file.
type Token struct {
	Kind Kind
	// Name is the letters of a control word, or the character of a control
	// symbol.
	Name string
	// Param is the number of a control word, when HasParam is set, and the
	// byte of a [HexByte]. A number outside 32 bits is held at the nearest
	// end of the range.
	Param    int32
	HasParam bool
	// Data is the content of a Text or Binary token. It shares memory with
	// the input.
	Data []byte
	// Raw is the bytes of the token as they are in the input, the space that
	// ends a control word included. It shares memory with the input.
	Raw []byte
	// Offset is where the token starts in the input.
	Offset int
}

// Scanner splits RTF into tokens. It accepts any input: what is wrong is read
// as far as it can be and listed by [Scanner.Defects].
type Scanner struct {
	data  []byte
	pos   int
	depth int
	max   int
	log   *diag.Log
	err   error
}

// NewScanner returns a Scanner over data. Of the options, [WithLimits] and
// [WithMaxDepth] apply.
func NewScanner(data []byte, opts ...Option) *Scanner {
	c := newConfig(opts)
	return &Scanner{data: data, max: c.depth, log: diag.NewLog(c.lim.MaxDefects)}
}

// Err returns a [*diag.LimitError] when scanning stopped because groups nest
// too deeply, and nil otherwise.
func (s *Scanner) Err() error { return s.err }

// Defects returns what was wrong with the input read so far.
func (s *Scanner) Defects() []diag.Defect { return s.log.Defects() }

func (s *Scanner) defect(code string, at int, message string) {
	s.log.Add(diag.Defect{Code: code, Severity: diag.Repaired, Message: message, Location: diag.At("", int64(at))})
}

func isLetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func unhex(c byte) (int, bool) {
	switch {
	case isDigit(c):
		return int(c - '0'), true
	case c|0x20 >= 'a' && c|0x20 <= 'f':
		return int(c|0x20-'a') + 10, true
	}
	return 0, false
}

// Next returns the next token. It returns false at the end of the input, and
// when [Scanner.Err] is not nil.
func (s *Scanner) Next() (Token, bool) {
	if s.err != nil || s.pos >= len(s.data) {
		return Token{}, false
	}
	start := s.pos
	t := Token{Offset: start}
	switch s.data[start] {
	case '{':
		if s.depth >= s.max {
			s.err = &diag.LimitError{Limit: "MaxDepth", Max: int64(s.max), Location: diag.At("", int64(start))}
			return Token{}, false
		}
		s.depth++
		s.pos++
		t.Kind = GroupStart
	case '}':
		if s.depth == 0 {
			s.defect("rtf.unbalanced-group", start, "a closing brace closes no group")
		} else {
			s.depth--
		}
		s.pos++
		t.Kind = GroupEnd
	case '\\':
		s.control(&t)
	default:
		i := start + 1
		for i < len(s.data) && s.data[i] != '\\' && s.data[i] != '{' && s.data[i] != '}' {
			i++
		}
		s.pos = i
		t.Kind = Text
		t.Data = s.data[start:i]
	}
	t.Raw = s.data[start:s.pos]
	return t, true
}

func (s *Scanner) control(t *Token) {
	d := s.data
	start := s.pos
	i := start + 1
	if i >= len(d) {
		s.defect("rtf.truncated-input", start, "the input ends inside a control")
		s.pos = len(d)
		t.Kind = ControlSymbol
		return
	}
	if d[i] == '\'' {
		if i+2 < len(d) {
			hi, ok1 := unhex(d[i+1])
			lo, ok2 := unhex(d[i+2])
			if ok1 && ok2 {
				t.Kind, t.Param, t.HasParam = HexByte, int32(hi<<4|lo), true
				s.pos = i + 3
				return
			}
		}
		s.defect("rtf.bad-hex", start, `\' is not followed by two hexadecimal digits`)
		t.Kind, t.Name = ControlSymbol, "'"
		s.pos = i + 1
		return
	}
	if !isLetter(d[i]) {
		t.Kind, t.Name = ControlSymbol, string(d[i:i+1])
		s.pos = i + 1
		return
	}
	j := i
	for j < len(d) && isLetter(d[j]) {
		j++
	}
	t.Kind, t.Name = ControlWord, string(d[i:j])
	neg := j+1 < len(d) && d[j] == '-' && isDigit(d[j+1])
	if neg {
		j++
	}
	if j < len(d) && isDigit(d[j]) {
		var n int64
		over := false
		for ; j < len(d) && isDigit(d[j]); j++ {
			if n = n*10 + int64(d[j]-'0'); n > math.MaxInt32+1 {
				n, over = math.MaxInt32+1, true
			}
		}
		if neg {
			n = -n
		}
		if n > math.MaxInt32 {
			n, over = math.MaxInt32, true
		}
		if over {
			s.defect("rtf.parameter-overflow", start, "a parameter does not fit 32 bits")
		}
		t.Param, t.HasParam = int32(n), true
	}
	if j < len(d) && d[j] == ' ' {
		j++
	}
	s.pos = j
	if t.Name == "bin" {
		n := max(int(t.Param), 0)
		if n > len(d)-j {
			s.defect("rtf.truncated-binary", start, "the binary data runs past the end of the input")
			n = len(d) - j
		}
		t.Kind = Binary
		t.Data = d[j : j+n]
		s.pos = j + n
	}
}
