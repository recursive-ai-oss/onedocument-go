package calc

import (
	"slices"
	"unicode"
)

// TEXTBEFORE, TEXTAFTER and TEXTSPLIT.

func init() {
	register(
		Function{Name: "TEXTBEFORE", MinArgs: 2, MaxArgs: 6, Params: []ArgKind{ArgScalar, ArgArray, ArgScalar, ArgScalar, ArgScalar, ArgScalar}, HandlesErrors: true, Eval: textAround(false)},
		Function{Name: "TEXTAFTER", MinArgs: 2, MaxArgs: 6, Params: []ArgKind{ArgScalar, ArgArray, ArgScalar, ArgScalar, ArgScalar, ArgScalar}, HandlesErrors: true, Eval: textAround(true)},
		Function{Name: "TEXTSPLIT", MinArgs: 2, MaxArgs: 6, Params: []ArgKind{ArgScalar, ArgArray, ArgArray, ArgScalar, ArgScalar, ArgArray}, HandlesErrors: true, Eval: textSplit},
	)
}

// firstError returns the first error among the arguments before n, looking
// inside arrays. It is for functions that let an error through in their last
// argument only.
func firstError(args []Value, n int) ErrorCode {
	for _, v := range args[:min(n, len(args))] {
		if v.kind == KindError {
			return v.code
		}
		if a := v.Array(); a != nil {
			for _, x := range a.data {
				if x.kind == KindError {
					return x.code
				}
			}
		}
	}
	return 0
}

// option reads an optional whole number that must lie in lo..hi.
func (c *Call) option(args []Value, i, fallback, lo, hi int) (int, ErrorCode) {
	f, code := c.integer(args, i, float64(fallback))
	if code != 0 {
		return 0, code
	}
	if f < float64(lo) || f > float64(hi) {
		return 0, ErrorValueError
	}
	return int(f), 0
}

// delimiterSet is the delimiters of a split, ready to be found in a text.
type delimiterSet struct {
	list [][]rune // longest first
	fold bool
}

func (c *Call) newDelimiters(v Value, fold bool) (delimiterSet, ErrorCode) {
	texts, code := c.textList(v)
	if code != 0 {
		return delimiterSet{}, code
	}
	d := delimiterSet{fold: fold}
	for _, s := range texts {
		r := []rune(s)
		if fold {
			r = lowerRunes(r)
		}
		d.list = append(d.list, r)
	}
	slices.SortStableFunc(d.list, func(a, b []rune) int { return len(b) - len(a) })
	return d, 0
}

func lowerRunes(r []rune) []rune {
	out := make([]rune, len(r))
	for i, x := range r {
		out[i] = unicode.ToLower(x)
	}
	return out
}

// empty reports whether one of the delimiters is the empty text.
func (d delimiterSet) empty() bool { return len(d.list) > 0 && len(d.list[len(d.list)-1]) == 0 }

// span is where a delimiter stands in a text.
type span struct{ from, to int }

// find returns the delimiters of text from left to right without overlaps, or
// from right to left when backwards.
func (d delimiterSet) find(c *Call, text []rune, backwards bool) []span {
	if d.fold {
		text = lowerRunes(text)
	}
	var out []span
	for i := 0; i < len(text); {
		c.Step(1 + len(d.list)/16)
		n := 0
		for _, x := range d.list {
			at := i
			if backwards {
				at = len(text) - i - len(x)
			}
			if len(x) > 0 && at >= 0 && at+len(x) <= len(text) && slices.Equal(text[at:at+len(x)], x) {
				n = len(x)
				if backwards {
					out = append(out, span{at, at + n})
				} else {
					out = append(out, span{i, i + n})
				}
				break
			}
		}
		i += max(n, 1)
	}
	return out
}

// textAround is TEXTBEFORE or TEXTAFTER(text, delimiter, instance,
// match_mode, match_end, if_not_found). A negative instance counts from the
// end; match_end makes the end of the text (the start, when counting from the
// end) one more delimiter.
func textAround(after bool) func(*Call, []Value) Value {
	return func(c *Call, args []Value) Value {
		if code := firstError(args, 5); code != 0 {
			return ErrorValue(code)
		}
		s, code := c.Text(args[0])
		if code != 0 {
			return ErrorValue(code)
		}
		instance, code := c.option(args, 2, 1, -MaxTextLength, MaxTextLength)
		if code != 0 {
			return ErrorValue(code)
		}
		mode, code := c.option(args, 3, 0, 0, 1)
		if code != 0 {
			return ErrorValue(code)
		}
		atEnd, code := c.option(args, 4, 0, 0, 1)
		if code != 0 {
			return ErrorValue(code)
		}
		d, code := c.newDelimiters(args[1], mode == 1)
		if code != 0 {
			return ErrorValue(code)
		}
		text := []rune(s)
		n := max(instance, -instance)
		if n == 0 {
			return ErrorValue(ErrorValueError)
		}
		if d.empty() {
			// The empty text is found at the near end.
			if (instance > 0) == after {
				return TextValue(s)
			}
			return TextValue("")
		}
		if n > max(textLen(s), 1) {
			return ErrorValue(ErrorValueError)
		}
		found := d.find(c, text, instance < 0)
		var at span
		switch {
		case n <= len(found):
			at = found[n-1]
		case n == len(found)+1 && atEnd == 1:
			if instance > 0 {
				at = span{len(text), len(text)}
			}
		default:
			if len(args) > 5 && !args[5].missing {
				// The value given for this case comes back as text.
				if other, code := c.Text(args[5]); code == 0 {
					return TextValue(other)
				}
				return args[5]
			}
			return ErrorValue(ErrorNA)
		}
		if after {
			return TextValue(string(text[at.to:]))
		}
		return TextValue(string(text[:at.from]))
	}
}

// splitText cuts text at the delimiters, dropping empty pieces when asked.
func (d delimiterSet) split(c *Call, text []rune, skip bool) [][]rune {
	var out [][]rune
	from := 0
	add := func(to int) {
		if to > from || !skip {
			out = append(out, text[from:to])
		}
	}
	for _, x := range d.find(c, text, false) {
		add(x.from)
		from = x.to
	}
	add(len(text))
	return out
}

// textSplit is TEXTSPLIT(text, column_delimiter, row_delimiter, ignore_empty,
// match_mode, pad_with).
func textSplit(c *Call, args []Value) Value {
	if code := firstError(args, 5); code != 0 {
		return ErrorValue(code)
	}
	s, code := c.Text(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	skip, code := c.option(args, 3, 0, -1<<30, 1<<30)
	if code != 0 {
		return ErrorValue(code)
	}
	mode, code := c.option(args, 4, 0, 0, 1)
	if code != 0 {
		return ErrorValue(code)
	}
	var sets [2]delimiterSet
	for i := range sets {
		if i+1 >= len(args) || args[i+1].missing {
			continue
		}
		if sets[i], code = c.newDelimiters(args[i+1], mode == 1); code != 0 {
			return ErrorValue(code)
		}
		if sets[i].empty() {
			return ErrorValue(ErrorValueError)
		}
	}
	cols, rows := sets[0], sets[1]
	if s == "" || len(cols.list)+len(rows.list) == 0 {
		return ErrorValue(ErrorValueError)
	}
	pad := ErrorValue(ErrorNA)
	if len(args) > 5 && !args[5].missing {
		if pad = args[5]; pad.kind == KindArray {
			return ErrorValue(ErrorValueError)
		}
	}
	var table [][][]rune
	width := 0
	for _, line := range rows.split(c, []rune(s), skip != 0) {
		pieces := cols.split(c, line, skip != 0)
		if len(pieces) == 0 {
			continue
		}
		table = append(table, pieces)
		width = max(width, len(pieces))
	}
	if len(table) == 0 {
		return ErrorValue(ErrorCalc)
	}
	out := c.NewArray(len(table), width)
	for r, pieces := range table {
		for k := range width {
			v := pad
			if k < len(pieces) {
				v = TextValue(string(pieces[k]))
			}
			out.data[r*width+k] = v
		}
	}
	return ArrayValue(out)
}
