package calc

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/internal/pcre"
)

// The regular-expression functions. Patterns have PCRE2's syntax. A pattern
// that isn't valid, and a match that takes more work than allowed, give
// #VALUE!.

func init() {
	register(
		Function{Name: "REGEXTEST", MinArgs: 2, MaxArgs: 3, Eval: regexTest},
		Function{Name: "REGEXEXTRACT", MinArgs: 2, MaxArgs: 4, Eval: regexExtract},
		Function{Name: "REGEXREPLACE", MinArgs: 3, MaxArgs: 5, Eval: regexReplace},
	)
}

// compileRegex compiles a pattern, charging the evaluation for its length.
func (c *Call) compileRegex(pattern string, caseless bool) (*pcre.Regexp, ErrorCode) {
	c.step(1 + len(pattern)/16)
	re, err := pcre.Compile(pattern, caseless)
	if err != nil {
		return nil, ErrorValueError
	}
	// Counted repeats make a short pattern compile to a large program.
	c.step(re.Size() / 16)
	return re, 0
}

// search runs f on a matcher over text and charges the evaluation for the
// work the matcher did.
func (c *Call) search(re *pcre.Regexp, text []rune, f func(*pcre.Matcher) error) ErrorCode {
	m := re.NewMatcher(text)
	budget := m.Steps
	err := f(m)
	c.Step(1 + (budget-max(m.Steps, 0))/8)
	if err != nil {
		return ErrorValueError
	}
	return 0
}

// regexMatcher returns a test of whether a text holds a match of pattern. It
// is what REGEXTEST and the lookup functions' regular-expression mode share.
func (c *Call) regexMatcher(pattern string, caseless bool) (func(string) (bool, ErrorCode), ErrorCode) {
	re, code := c.compileRegex(pattern, caseless)
	if code != 0 {
		return nil, code
	}
	return func(text string) (matched bool, code ErrorCode) {
		code = c.search(re, []rune(text), func(m *pcre.Matcher) error {
			found, err := m.Find(0, false)
			matched = found != nil
			return err
		})
		return matched, code
	}, 0
}

// regexArguments reads the text, the pattern and the case argument at
// position last: 0, the default, to match case and 1 to ignore it.
func (c *Call) regexArguments(args []Value, last int) (text, pattern string, caseless bool, code ErrorCode) {
	if text, code = c.Text(args[0]); code != 0 {
		return
	}
	if pattern, code = c.Text(args[1]); code != 0 {
		return
	}
	mode, code := c.regexOption(args, last)
	if code == 0 && mode != 0 && mode != 1 {
		code = ErrorValueError
	}
	return text, pattern, mode == 1, code
}

// regexOption reads an optional whole number, 0 when left out.
func (c *Call) regexOption(args []Value, i int) (int, ErrorCode) {
	if i >= len(args) || args[i].missing {
		return 0, 0
	}
	f, code := c.Number(args[i])
	return int(max(min(math.Trunc(f), 1<<30), -(1 << 30))), code
}

func regexTest(c *Call, args []Value) Value {
	text, pattern, caseless, code := c.regexArguments(args, 2)
	if code != 0 {
		return ErrorValue(code)
	}
	match, code := c.regexMatcher(pattern, caseless)
	if code != 0 {
		return ErrorValue(code)
	}
	matched, code := match(text)
	if code != 0 {
		return ErrorValue(code)
	}
	return BoolValue(matched)
}

// regexExtract returns the first match (mode 0), all matches in a row (1) or
// the groups of the first match in a row (2).
func regexExtract(c *Call, args []Value) Value {
	mode, code := c.regexOption(args, 2)
	if code != 0 {
		return ErrorValue(code)
	}
	text, pattern, caseless, code := c.regexArguments(args, 3)
	if code != 0 {
		return ErrorValue(code)
	}
	re, code := c.compileRegex(pattern, caseless)
	if code != 0 {
		return ErrorValue(code)
	}
	if mode < 0 || mode > 2 || mode == 2 && re.NumGroups() == 0 {
		return ErrorValue(ErrorValueError)
	}
	runes := []rune(text)
	var found [][]int
	limit := 1
	if mode == 1 {
		limit = MaxColumns + 1
	}
	code = c.search(re, runes, func(m *pcre.Matcher) (err error) {
		found, err = m.All(limit)
		return err
	})
	if code != 0 {
		return ErrorValue(code)
	}
	if len(found) == 0 {
		return ErrorValue(ErrorNA)
	}
	switch mode {
	case 0:
		return TextValue(string(runes[found[0][0]:found[0][1]]))
	case 1:
		if len(found) > MaxColumns {
			return ErrorValue(ErrorValueError)
		}
		out := c.NewArray(1, len(found))
		for i, m := range found {
			out.data[i] = TextValue(string(runes[m[0]:m[1]]))
		}
		return ArrayValue(out)
	}
	out := c.NewArray(1, re.NumGroups())
	for i := range out.data {
		from, to := found[0][2*i+2], found[0][2*i+3]
		if from < 0 {
			out.data[i] = ErrorValue(ErrorNA)
		} else {
			out.data[i] = TextValue(string(runes[from:to]))
		}
	}
	return ArrayValue(out)
}

// piece is a part of a replacement: literal text, then a group unless the
// number is negative.
type piece struct {
	text  string
	group int
}

// parseReplacement reads the replacement syntax of PCRE2: $$ is a dollar
// sign, and $n, ${n}, $name and ${name} stand for what a group matched.
func parseReplacement(re *pcre.Regexp, s string) ([]piece, ErrorCode) {
	var pieces []piece
	var text strings.Builder
	for {
		before, after, found := strings.Cut(s, "$")
		text.WriteString(before)
		if !found {
			return append(pieces, piece{text.String(), -1}), 0
		}
		if rest, ok := strings.CutPrefix(after, "$"); ok {
			text.WriteByte('$')
			s = rest
			continue
		}
		braced := strings.HasPrefix(after, "{")
		if braced {
			after = after[1:]
		}
		word := func(digits bool) int {
			n := 0
			for n < len(after) {
				c := after[n]
				if !(c >= '0' && c <= '9' || !digits && (c == '_' || c|0x20 >= 'a' && c|0x20 <= 'z')) {
					break
				}
				n++
			}
			return n
		}
		n := word(true)
		group := -1
		if n > 0 {
			if g, err := strconv.Atoi(after[:n]); err == nil && g <= re.NumGroups() {
				group = g
			}
		} else {
			n = word(false)
			group = re.GroupIndex(after[:n])
		}
		s = after[n:]
		if braced {
			var closed bool
			s, closed = strings.CutPrefix(s, "}")
			if !closed {
				group = -1
			}
		}
		if group < 0 {
			return nil, ErrorValueError
		}
		pieces = append(pieces, piece{text.String(), group})
		text.Reset()
	}
}

// textUnits counts the UTF-16 code units of text.
func textUnits(runes []rune) int {
	n := len(runes)
	for _, r := range runes {
		if r > 0xFFFF && r <= utf8.MaxRune {
			n++
		}
	}
	return n
}

// regexReplace replaces every match, or the one of the given number; negative
// numbers count from the last.
func regexReplace(c *Call, args []Value) Value {
	replacement, code := c.Text(args[2])
	if code != 0 {
		return ErrorValue(code)
	}
	occurrence, code := c.regexOption(args, 3)
	if code != 0 {
		return ErrorValue(code)
	}
	text, pattern, caseless, code := c.regexArguments(args, 4)
	if code != 0 {
		return ErrorValue(code)
	}
	re, code := c.compileRegex(pattern, caseless)
	if code != 0 {
		return ErrorValue(code)
	}
	pieces, code := parseReplacement(re, replacement)
	if code != 0 {
		return ErrorValue(code)
	}
	runes := []rune(text)
	var found [][]int
	limit := math.MaxInt
	if occurrence > 0 {
		limit = occurrence
	}
	code = c.search(re, runes, func(m *pcre.Matcher) (err error) {
		found, err = m.All(limit)
		return err
	})
	if code != 0 {
		return ErrorValue(code)
	}
	if n := occurrence; n != 0 {
		if n < 0 {
			n += len(found) + 1
		}
		if n < 1 || n > len(found) {
			return TextValue(text)
		}
		found = found[n-1 : n]
	}
	var out []rune
	units, done := 0, 0
	// put appends and reports whether the text is still short enough.
	put := func(s []rune) bool {
		c.step(1 + len(s)/16)
		if units += textUnits(s); units > MaxTextLength {
			return false
		}
		out = append(out, s...)
		return true
	}
	literals := make([][]rune, len(pieces))
	for i, p := range pieces {
		literals[i] = []rune(p.text)
	}
	for _, m := range found {
		// \K can make a match reach back into the one before.
		start := max(m[0], done)
		ok := put(runes[done:start])
		for i, p := range pieces {
			ok = ok && put(literals[i])
			if p.group >= 0 && m[2*p.group] >= 0 {
				ok = ok && put(runes[m[2*p.group]:m[2*p.group+1]])
			}
		}
		if !ok {
			return ErrorValue(ErrorValueError)
		}
		done = max(m[1], start)
	}
	if !put(runes[done:]) {
		return ErrorValue(ErrorValueError)
	}
	return TextValue(string(out))
}
