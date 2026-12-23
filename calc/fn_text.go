package calc

import (
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// Text functions. Excel counts and cuts text in UTF-16 code units, so these
// do too. The byte-counting variants (LEFTB and its kin) count bytes only
// when the editing language is a double-byte one; with English settings they
// are the same as the plain forms.

func init() {
	one := func(name string, f func(string) string) Function {
		return Function{Name: name, MinArgs: 1, MaxArgs: 1, Eval: textMap(f)}
	}
	for _, suffix := range []string{"", "B"} {
		register(
			Function{Name: "LEFT" + suffix, MinArgs: 1, MaxArgs: 2, Eval: textEnd(false)},
			Function{Name: "RIGHT" + suffix, MinArgs: 1, MaxArgs: 2, Eval: textEnd(true)},
			Function{Name: "MID" + suffix, MinArgs: 3, MaxArgs: 3, Eval: textMid},
			Function{Name: "REPLACE" + suffix, MinArgs: 4, MaxArgs: 4, Eval: textReplace},
			Function{Name: "FIND" + suffix, MinArgs: 2, MaxArgs: 3, Eval: textFind},
			Function{Name: "SEARCH" + suffix, MinArgs: 2, MaxArgs: 3, Eval: textSearch},
		)
	}
	register(
		Function{Name: "LEN", MinArgs: 1, MaxArgs: 1, Eval: length},
		Function{Name: "CONCAT", MinArgs: 1, MaxArgs: 254, Params: []ArgKind{ArgAny}, Eval: concat},
		Function{Name: "LENB", MinArgs: 1, MaxArgs: 1, Eval: length},
		Function{Name: "REPT", MinArgs: 2, MaxArgs: 2, Eval: textRept},
		one("TRIM", trimSpaces),
		one("CLEAN", func(s string) string {
			return strings.Map(func(r rune) rune {
				if r < 32 {
					return -1
				}
				return r
			}, s)
		}),
		one("UPPER", strings.ToUpper),
		one("LOWER", strings.ToLower),
		one("PROPER", proper),
		Function{Name: "EXACT", MinArgs: 2, MaxArgs: 2, Eval: textExact},
		Function{Name: "SUBSTITUTE", MinArgs: 3, MaxArgs: 4, Eval: textSubstitute},
		Function{Name: "CONCATENATE", MinArgs: 1, MaxArgs: 255, Eval: concatenate},
		Function{Name: "TEXTJOIN", MinArgs: 3, MaxArgs: 254, Params: []ArgKind{ArgArray, ArgScalar, ArgAny}, Eval: textJoin},
		Function{Name: "CHAR", MinArgs: 1, MaxArgs: 1, Eval: char},
		Function{Name: "CODE", MinArgs: 1, MaxArgs: 1, Eval: codeFunc},
		Function{Name: "UNICHAR", MinArgs: 1, MaxArgs: 1, Eval: unichar},
		Function{Name: "UNICODE", MinArgs: 1, MaxArgs: 1, Eval: codePoint},
	)
}

// textResult returns s, or #VALUE! when no cell could hold it.
func textResult(s string) Value {
	if len(s) > MaxTextLength && textLen(s) > MaxTextLength {
		return ErrorValue(ErrorValueError)
	}
	return TextValue(s)
}

// textArgs converts the leading arguments to text, stopping at the first that
// cannot be.
func (c *Call) textArgs(args []Value, into ...*string) ErrorCode {
	for i, p := range into {
		s, code := c.Text(args[i])
		if code != 0 {
			return code
		}
		*p = s
	}
	return 0
}

func textMap(f func(string) string) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		s, code := c.Text(args[0])
		if code != 0 {
			return ErrorValue(code)
		}
		c.Step(len(s) / 64)
		return textResult(f(s))
	}
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// unitSlice returns the code units from start up to end, both counted from 0
// and clipped to the text. A surrogate pair cut in two leaves U+FFFD.
func unitSlice(s string, start, end int) string {
	if isASCII(s) {
		end = min(end, len(s))
		return s[min(start, end):end]
	}
	u := utf16.Encode([]rune(s))
	end = min(end, len(u))
	return string(utf16.Decode(u[min(start, end):end]))
}

// count reads a number of characters or a position: truncated, and capped so
// that sums of two cannot overflow.
func (c *Call) count16(v Value) (int, ErrorCode) {
	f, code := c.Number(v)
	if code != 0 {
		return 0, code
	}
	return int(max(-1, min(f, 1<<28))), 0
}

func textEnd(right bool) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		s, code := c.Text(args[0])
		if code != 0 {
			return ErrorValue(code)
		}
		n := 1
		if len(args) > 1 {
			f, code := c.Number(args[1])
			if code != 0 {
				return ErrorValue(code)
			}
			if f < 0 {
				return ErrorValue(ErrorValueError)
			}
			n = int(min(f, 1<<28))
		}
		c.Step(len(s) / 64)
		if right {
			l := textLen(s)
			return TextValue(unitSlice(s, max(l-n, 0), l))
		}
		return TextValue(unitSlice(s, 0, n))
	}
}

func textMid(c *Call, args []Value) Value {
	s, code := c.Text(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	start, code := c.count16(args[1])
	if code != 0 {
		return ErrorValue(code)
	}
	n, code := c.count16(args[2])
	if code != 0 {
		return ErrorValue(code)
	}
	if start < 1 || n < 0 {
		return ErrorValue(ErrorValueError)
	}
	c.Step(len(s) / 64)
	return TextValue(unitSlice(s, start-1, start-1+n))
}

func textReplace(c *Call, args []Value) Value {
	old, code := c.Text(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	start, code := c.count16(args[1])
	if code != 0 {
		return ErrorValue(code)
	}
	n, code := c.count16(args[2])
	if code != 0 {
		return ErrorValue(code)
	}
	repl, code := c.Text(args[3])
	if code != 0 {
		return ErrorValue(code)
	}
	if start < 1 || n < 0 {
		return ErrorValue(ErrorValueError)
	}
	c.Step((len(old) + len(repl)) / 64)
	return textResult(unitSlice(old, 0, start-1) + repl + unitSlice(old, start-1+n, textLen(old)))
}

// findArguments reads the arguments of FIND and SEARCH and returns the text
// to search from the start position on, with that position counted from 0.
func (c *Call) findArguments(args []Value) (find, rest string, skipped int, failed ErrorCode) {
	var within string
	if code := c.textArgs(args, &find, &within); code != 0 {
		return "", "", 0, code
	}
	start := 1
	if len(args) > 2 {
		var code ErrorCode
		if start, code = c.count16(args[2]); code != 0 {
			return "", "", 0, code
		}
	}
	l := textLen(within)
	if start < 1 || start > max(l, 1) {
		return "", "", 0, ErrorValueError
	}
	c.Step(len(within) / 64)
	return find, unitSlice(within, start-1, l), start - 1, 0
}

func textFind(c *Call, args []Value) Value {
	find, rest, skipped, code := c.findArguments(args)
	if code != 0 {
		return ErrorValue(code)
	}
	i := strings.Index(rest, find)
	if i < 0 {
		return ErrorValue(ErrorValueError)
	}
	return NumberValue(float64(skipped + textLen(rest[:i]) + 1))
}

func textSearch(c *Call, args []Value) Value {
	find, rest, skipped, code := c.findArguments(args)
	if code != 0 {
		return ErrorValue(code)
	}
	runes := foldRunes(rest)
	i := compileWildcard(find).search(c, runes)
	if i < 0 {
		return ErrorValue(ErrorValueError)
	}
	units := skipped + 1
	for _, r := range runes[:i] {
		units += utf16.RuneLen(r)
	}
	return NumberValue(float64(units))
}

func textRept(c *Call, args []Value) Value {
	s, code := c.Text(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	f, code := c.Number(args[1])
	if code != 0 {
		return ErrorValue(code)
	}
	if f < 0 {
		return ErrorValue(ErrorValueError)
	}
	if s == "" || f < 1 {
		return TextValue("")
	}
	if f >= MaxTextLength+1 || int(f)*textLen(s) > MaxTextLength {
		return ErrorValue(ErrorValueError)
	}
	c.Step(int(f) * len(s) / 64)
	return TextValue(strings.Repeat(s, int(f)))
}

// trimSpaces is TRIM: only the space character counts; those at the ends go
// and runs inside become one.
func trimSpaces(s string) string {
	words := strings.Split(s, " ")
	n := 0
	for _, w := range words {
		if w != "" {
			words[n] = w
			n++
		}
	}
	return strings.Join(words[:n], " ")
}

// proper capitalises each letter that follows something other than a letter
// and lowers the rest.
func proper(s string) string {
	inWord := false
	return strings.Map(func(r rune) rune {
		was := inWord
		inWord = unicode.IsLetter(r)
		if was {
			return unicode.ToLower(r)
		}
		return unicode.ToUpper(r)
	}, s)
}

func textExact(c *Call, args []Value) Value {
	var a, b string
	if code := c.textArgs(args, &a, &b); code != 0 {
		return ErrorValue(code)
	}
	return BoolValue(a == b)
}

func textSubstitute(c *Call, args []Value) Value {
	var s, old, repl string
	if code := c.textArgs(args, &s, &old, &repl); code != 0 {
		return ErrorValue(code)
	}
	which := 0
	if len(args) > 3 {
		n, code := c.count16(args[3])
		if code != 0 {
			return ErrorValue(code)
		}
		if n < 1 {
			return ErrorValue(ErrorValueError)
		}
		which = n
	}
	c.Step((len(s) + len(repl)) / 64)
	if old == "" {
		return TextValue(s)
	}
	if which == 0 {
		n := strings.Count(s, old)
		// Every byte of the result is at least a third of a code unit.
		if n > 0 && len(repl)-len(old) > (3*MaxTextLength-len(s))/n {
			return ErrorValue(ErrorValueError)
		}
		return textResult(strings.ReplaceAll(s, old, repl))
	}
	at := 0
	for n := 1; ; n++ {
		i := strings.Index(s[at:], old)
		if i < 0 {
			return TextValue(s)
		}
		at += i
		if n == which {
			return textResult(s[:at] + repl + s[at+len(old):])
		}
		at += len(old)
	}
}

func concatenate(c *Call, args []Value) Value {
	var b strings.Builder
	for _, a := range args {
		s, code := c.Text(a)
		if code != 0 {
			return ErrorValue(code)
		}
		// What no cell could hold is not built, but a later error still counts.
		if b.Len() <= 3*MaxTextLength {
			b.WriteString(s)
		}
	}
	c.Step(b.Len() / 64)
	return TextValue(cutText(b.String()))
}

// textList reads a delimiter argument: one text or an array of them.
func (c *Call) textList(v Value) ([]string, ErrorCode) {
	values := []Value{v}
	if a := v.Array(); a != nil {
		values = a.data
	}
	out := make([]string, len(values))
	for i, x := range values {
		s, code := c.Text(x)
		if code != 0 {
			return nil, code
		}
		out[i] = s
	}
	return out, 0
}

// textJoin is TEXTJOIN(delimiter, ignore_empty, text...). An array of
// delimiters is used in turn.
func textJoin(c *Call, args []Value) Value {
	delimiters, failed := c.textList(args[0])
	if failed != 0 {
		return ErrorValue(failed)
	}
	skip, failed := ToBool(args[1])
	if failed != 0 {
		return ErrorValue(failed)
	}
	var b strings.Builder
	n, units := 0, 0
	add := func(v Value) bool {
		s, code := c.Text(v)
		if code != 0 {
			failed = code
			return false
		}
		if s == "" && skip {
			return true
		}
		if n > 0 {
			d := delimiters[(n-1)%len(delimiters)]
			units += textLen(d)
			b.WriteString(d)
		}
		n++
		if units += textLen(s); units > MaxTextLength {
			failed = ErrorCalc
			return false
		}
		b.WriteString(s)
		return true
	}
	for _, a := range args[2:] {
		if areas := a.Areas(); len(areas) == 1 && !skip {
			// Blank cells count here, so the whole block is needed.
			a = c.Value(a)
		}
		c.Each(a, add)
		if failed != 0 {
			return ErrorValue(failed)
		}
	}
	return TextValue(b.String())
}

// windows1252 holds the characters of codes 128 to 159 of the Windows
// Latin-1 code page, which CHAR and CODE use. Zero stands for a code with no
// character of its own.
var windows1252 = [32]rune{
	'€', 0, '‚', 'ƒ', '„', '…', '†', '‡', 'ˆ', '‰', 'Š', '‹', 'Œ', 0, 'Ž', 0,
	0, '‘', '’', '“', '”', '•', '–', '—', '˜', '™', 'š', '›', 'œ', 0, 'ž', 'Ÿ',
}

func char(c *Call, args []Value) Value {
	n, code := c.count16(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	if n < 1 || n > 255 {
		return ErrorValue(ErrorValueError)
	}
	r := rune(n)
	if n >= 128 && n < 160 && windows1252[n-128] != 0 {
		r = windows1252[n-128]
	}
	return TextValue(string(r))
}

// firstRune returns the first character of a text argument, which must not be
// empty.
func (c *Call) firstRune(v Value) (rune, ErrorCode) {
	s, code := c.Text(v)
	if code != 0 {
		return 0, code
	}
	if s == "" {
		return 0, ErrorValueError
	}
	r, _ := utf8.DecodeRuneInString(s)
	return r, 0
}

func codeFunc(c *Call, args []Value) Value {
	r, failed := c.firstRune(args[0])
	if failed != 0 {
		return ErrorValue(failed)
	}
	if r < 256 {
		return NumberValue(float64(r))
	}
	for i, x := range windows1252 {
		if x == r {
			return NumberValue(float64(128 + i))
		}
	}
	// A character outside the code page becomes '?'.
	return NumberValue('?')
}

func unichar(c *Call, args []Value) Value {
	n, failed := c.count16(args[0])
	if failed != 0 {
		return ErrorValue(failed)
	}
	switch {
	case n < 1 || n > unicode.MaxRune:
		return ErrorValue(ErrorValueError)
	case utf16.IsSurrogate(rune(n)):
		return ErrorValue(ErrorNA)
	}
	return TextValue(string(rune(n)))
}

func codePoint(c *Call, args []Value) Value {
	r, failed := c.firstRune(args[0])
	if failed != 0 {
		return ErrorValue(failed)
	}
	return NumberValue(float64(r))
}

func length(c *Call, args []Value) Value {
	s, code := c.Text(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	return NumberValue(float64(textLen(s)))
}

func concat(c *Call, args []Value) Value {
	var b strings.Builder
	var failed ErrorCode
	units := 0
	add := func(v Value) bool {
		s, code := c.Text(v)
		if code != 0 {
			failed = code
			return false
		}
		// Stop before building text that no cell could hold.
		if units += textLen(s); units > MaxTextLength {
			failed = ErrorCalc
			return false
		}
		b.WriteString(s)
		return true
	}
	for _, a := range args {
		c.Each(a, add)
		if failed != 0 {
			return ErrorValue(failed)
		}
	}
	return TextValue(b.String())
}
