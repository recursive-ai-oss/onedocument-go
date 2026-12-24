// Package numstyle turns the number styles of OpenDocument into number format
// codes and back.
package numstyle

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/internal/odftext"
)

// Number styles (OpenDocument 1.3 Part 3, 16.29) and the number format codes
// of ECMA-376 Part 1, 18.8.31 say the same things in two ways.

func itoa(n int) string { return strconv.Itoa(n) }

func escape(s string) string { return odftext.Escape(s) }

const (
	maxDigits = 30
	// A literal of this many bytes is longer than any workbook takes, so one
	// that is clipped is never mistaken for one that fits.
	maxFormatText   = 1024
	maxFormatParts  = 100
	maxFormatLength = 4096
)

// Reader converts number styles into format codes.
type Reader struct {
	Nodes map[string]markup.Node
	codes map[string]string
}

// NewReader returns a Reader without styles.
func NewReader() Reader {
	return Reader{Nodes: map[string]markup.Node{}, codes: map[string]string{}}
}

var colorNames = map[string]string{"#000000": "Black", "#0000ff": "Blue", "#00ffff": "Cyan", "#00ff00": "Green",
	"#ff00ff": "Magenta", "#ff0000": "Red", "#ffffff": "White", "#ffff00": "Yellow"}

func attr(n markup.Node, space, local string) string {
	v, _ := n.Attr(space, local)
	return v
}

func count(n markup.Node, local string, fallback int) int {
	v, ok := n.Attr(odf.NSNumber, local)
	if !ok {
		return fallback
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return max(0, min(i, maxDigits))
}

// Code returns the format code of the data style of a name, "" for none.
func (d *Reader) Code(name string) string {
	if c, ok := d.codes[name]; ok {
		return c
	}
	n, ok := d.Nodes[name]
	code := ""
	if ok {
		code = d.style(n)
	}
	d.codes[name] = code
	return code
}

// style writes one number style with the styles its maps choose.
func (d *Reader) style(n markup.Node) string {
	own := section(n)
	var sections, conditions []string
	for m := range n.Elements() {
		if !m.Is(odf.NSStyle, "map") || len(sections) == 3 {
			continue
		}
		other, ok := d.Nodes[attr(m, odf.NSStyle, "apply-style-name")]
		if !ok {
			continue
		}
		conditions = append(conditions, strings.ReplaceAll(strings.TrimPrefix(attr(m, odf.NSStyle, "condition"), "value()"), " ", ""))
		sections = append(sections, section(other))
	}
	if len(sections) == 0 {
		return own
	}
	// The conditions Excel means when a format states none are left out.
	implied := len(conditions) == 1 && conditions[0] == ">=0" ||
		len(conditions) == 2 && conditions[0] == ">0" && conditions[1] == "<0" ||
		len(conditions) == 3 && conditions[0] == ">0" && conditions[1] == "<0" && conditions[2] == "=0"
	if !implied {
		for i, c := range conditions {
			c = strings.Replace(c, "!=", "<>", 1)
			if at := strings.LastIndexAny(c, "<>="); at >= 0 {
				if _, err := strconv.ParseFloat(c[at+1:], 64); err == nil {
					sections[i] = "[" + c + "]" + sections[i]
				}
			}
		}
	}
	out := strings.Join(append(sections, own), ";")
	if len(out) > maxFormatLength {
		return ""
	}
	return out
}

// section writes the parts of a number style, without its maps.
func section(n markup.Node) string {
	var b strings.Builder
	kind := n.LocalName()
	truncate := attr(n, odf.NSNumber, "truncate-on-overflow") != "false"
	clock := false // [h] has been written
	parts := 0
	literal := func(s string) {
		if len(s) > maxFormatText {
			s = s[:maxFormatText]
		}
		s = strings.ToValidUTF8(s, "")
		if s == "" {
			return
		}
		// Characters a code takes as they stand; '.' and ',' only mean
		// themselves away from digits.
		plain := " -/:()$+%"
		if kind == "date-style" || kind == "time-style" {
			plain = " -/:()$+.,"
		}
		if kind != "percentage-style" && kind != "date-style" && kind != "time-style" {
			plain = plain[:len(plain)-1]
		}
		if strings.Trim(s, plain) == "" {
			b.WriteString(s)
		} else if !strings.Contains(s, `"`) {
			b.WriteString(`"` + s + `"`)
		} else {
			for _, r := range s {
				b.WriteByte('\\')
				b.WriteRune(r)
			}
		}
	}
	for c := range n.Elements() {
		if parts++; parts > maxFormatParts {
			break
		}
		long := attr(c, odf.NSNumber, "style") == "long"
		pick := func(short, longer string) {
			if long {
				b.WriteString(longer)
			} else {
				b.WriteString(short)
			}
		}
		if c.Is(odf.NSStyle, "text-properties") {
			if name, ok := colorNames[strings.ToLower(attr(c, odf.NSFO, "color"))]; ok {
				color := "[" + name + "]"
				rest := b.String()
				b.Reset()
				b.WriteString(color + rest)
			}
			continue
		}
		if c.NamespaceURI() != odf.NSNumber {
			continue
		}
		switch c.LocalName() {
		case "number":
			if _, ok := c.Attr(odf.NSNumber, "decimal-places"); !ok && kind == "number-style" &&
				attr(c, odf.NSNumber, "grouping") != "true" {
				b.WriteString("General")
				continue
			}
			decimals := count(c, "decimal-places", 0)
			minDecimals := count(c, "min-decimal-places", decimals)
			whole := digits(count(c, "min-integer-digits", 1), attr(c, odf.NSNumber, "grouping") == "true")
			texts := map[int]string{} // by the digits to their right
			highest := 0
			for e := range c.Elements() {
				if p := count(e, "position", 0); e.Is(odf.NSNumber, "embedded-text") && p > 0 && p <= maxDigits {
					texts[p] += e.Text()
					highest = max(highest, p)
				}
			}
			if highest == 0 {
				b.WriteString(whole)
			} else {
				for strings.Count(whole, "0")+strings.Count(whole, "#") <= highest {
					whole = "#" + whole
				}
				right := strings.Count(whole, "0") + strings.Count(whole, "#")
				for _, r := range whole {
					if r != ',' {
						if t := texts[right]; t != "" {
							literal(t)
						}
						right--
					}
					b.WriteRune(r)
				}
			}
			if decimals > 0 {
				b.WriteString("." + strings.Repeat("0", min(minDecimals, decimals)) + strings.Repeat("#", max(0, decimals-minDecimals)))
			}
			if f, err := strconv.ParseFloat(attr(c, odf.NSNumber, "display-factor"), 64); err == nil {
				for ; f >= 1000; f /= 1000 {
					b.WriteByte(',')
				}
			}
		case "scientific-number":
			decimals := count(c, "decimal-places", 0)
			b.WriteString(digits(count(c, "min-integer-digits", 1), attr(c, odf.NSNumber, "grouping") == "true"))
			if decimals > 0 {
				b.WriteString("." + strings.Repeat("0", decimals))
			}
			b.WriteString("E+" + strings.Repeat("0", max(1, count(c, "min-exponent-digits", 2))))
		case "fraction":
			if _, ok := c.Attr(odf.NSNumber, "min-integer-digits"); ok {
				b.WriteString(digits(count(c, "min-integer-digits", 0), attr(c, odf.NSNumber, "grouping") == "true") + " ")
			}
			b.WriteString(strings.Repeat("?", max(1, count(c, "min-numerator-digits", 1))) + "/")
			if v := count(c, "denominator-value", 0); attr(c, odf.NSNumber, "denominator-value") != "" && v >= 0 {
				b.WriteString(attr(c, odf.NSNumber, "denominator-value"))
			} else {
				b.WriteString(strings.Repeat("?", max(1, count(c, "min-denominator-digits", 1))))
			}
		case "text", "currency-symbol":
			literal(c.Text())
		case "fill-character":
			if t := []rune(c.Text()); len(t) > 0 {
				b.WriteString("*" + string(t[0]))
			}
		case "year":
			pick("yy", "yyyy")
		case "month":
			if attr(c, odf.NSNumber, "textual") == "true" {
				pick("mmm", "mmmm")
			} else {
				pick("m", "mm")
			}
		case "day":
			pick("d", "dd")
		case "day-of-week":
			pick("ddd", "dddd")
		case "hours":
			if !truncate && !clock {
				clock = true
				pick("[h]", "[hh]")
			} else {
				pick("h", "hh")
			}
		case "minutes":
			if !truncate && !clock {
				clock = true
				pick("[m]", "[mm]")
			} else {
				pick("m", "mm")
			}
		case "seconds":
			if !truncate && !clock {
				clock = true
				pick("[s]", "[ss]")
			} else {
				pick("s", "ss")
			}
			if d := count(c, "decimal-places", 0); d > 0 {
				b.WriteString("." + strings.Repeat("0", d))
			}
		case "am-pm":
			b.WriteString("AM/PM")
		case "text-content":
			b.WriteString("@")
		case "boolean":
			b.WriteString(`"TRUE";"TRUE";"FALSE"`)
		}
	}
	return b.String()
}

func digits(least int, grouping bool) string {
	s := strings.Repeat("0", least)
	if !grouping {
		if s == "" {
			return "#"
		}
		return s
	}
	for len(s) < 4 {
		s = "#" + s
	}
	return s[:len(s)-3] + "," + s[len(s)-3:]
}

// A formatToken is a piece of one section of a format code.
type formatToken struct {
	kind byte // 't' literal text, 'n' digits and their signs, 'd' date part, 'a' AM/PM, '@', '*' fill, 'G' General
	text string
	// embedded is the literal text inside the digits of the whole number, as
	// in 000-0000.
	embedded []embeddedText
}

// An embeddedText stands before the last position digits of the whole number
// (OpenDocument 1.3 part 3, 16.29.4 <number:embedded-text>).
type embeddedText struct {
	position int
	text     string
}

// splitFormat cuts a format code into its sections and their conditions and
// colors.
func splitFormat(code string) (sections [][]formatToken, conditions, colors []string) {
	tokens := []formatToken{}
	condition, color := "", ""
	flush := func() {
		sections, conditions, colors = append(sections, tokens), append(conditions, condition), append(colors, color)
		tokens, condition, color = []formatToken{}, "", ""
	}
	add := func(kind byte, text string) {
		if n := len(tokens); n > 0 && tokens[n-1].kind == kind && (kind == 't' || kind == 'n') {
			tokens[n-1].text += text
			return
		}
		tokens = append(tokens, formatToken{kind: kind, text: text})
	}
	lower := func(i int) byte {
		if code[i] >= 'A' && code[i] <= 'Z' {
			return code[i] + 'a' - 'A'
		}
		return code[i]
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		switch {
		case c == '"':
			end := strings.IndexByte(code[i+1:], '"')
			if end < 0 {
				end = len(code) - i - 1
			}
			add('t', code[i+1:i+1+end])
			i += end + 1
		case c == '\\' && i+1 < len(code):
			n := 1
			for i+1+n < len(code) && code[i+1+n]&0xC0 == 0x80 {
				n++
			}
			add('t', code[i+1:i+1+n])
			i += n
		case c == '_' && i+1 < len(code):
			add('t', " ")
			i++
		case c == '*' && i+1 < len(code):
			add('*', code[i+1:i+2])
			i++
		case c == '[':
			end := strings.IndexByte(code[i:], ']')
			if end < 0 {
				end = len(code) - i - 1
			}
			inner := code[i+1 : i+max(end, 1)]
			i += end
			switch {
			case inner != "" && strings.Trim(strings.ToLower(inner), "h") == "":
				add('d', "["+strings.ToLower(inner)+"]")
			case inner != "" && (strings.Trim(strings.ToLower(inner), "m") == "" || strings.Trim(strings.ToLower(inner), "s") == ""):
				add('d', "["+strings.ToLower(inner)+"]")
			case strings.HasPrefix(inner, "$"):
				symbol, _, _ := strings.Cut(inner[1:], "-")
				if symbol != "" {
					add('t', symbol)
				}
			case inner != "" && strings.ContainsRune("<>=", rune(inner[0])):
				condition = inner
			default:
				for hex, name := range colorNames {
					if strings.EqualFold(name, inner) {
						color = hex
					}
				}
			}
		case c == ';':
			flush()
			if len(sections) == 4 {
				return
			}
		case c == '@':
			add('@', "@")
		case len(code)-i >= 7 && strings.EqualFold(code[i:i+7], "General"):
			add('G', "General")
			i += 6
		case len(code)-i >= 5 && strings.EqualFold(code[i:i+5], "AM/PM"):
			add('a', "AM/PM")
			i += 4
		case strings.IndexByte("ymdhs", lower(i)) >= 0:
			n := i + 1
			for n < len(code) && lower(n) == lower(i) {
				n++
			}
			add('d', strings.ToLower(code[i:n]))
			i = n - 1
		case c == 'E' && i+1 < len(code) && (code[i+1] == '+' || code[i+1] == '-'):
			add('n', code[i:i+2])
			i++
		case strings.IndexByte("0#?.,%/", c) >= 0:
			// A separator between date parts is text.
			if n := len(tokens); (c == '/' || c == ',' || c == '.') && n > 0 && tokens[n-1].kind != 'n' && tokens[n-1].kind != 't' {
				add('t', code[i:i+1])
				continue
			}
			add('n', code[i:i+1])
		default:
			add('t', code[i:i+1])
		}
	}
	flush()
	return
}

// Styles writes the number styles that a format code needs, the one of
// the given name last, and reports whether they say everything the code does.
func Styles(name, code string) (string, bool) {
	sections, conditions, colors := splitFormat(code)
	if len(sections) > 4 {
		return "", false
	}
	text := -1
	for i, s := range sections {
		if i == 3 || len(sections) > 1 && slices.ContainsFunc(s, func(t formatToken) bool { return t.kind == '@' }) {
			text = i
		}
	}
	var out strings.Builder
	exact := true
	last := len(sections) - 1
	var maps strings.Builder
	implied := []string{">=0"}
	if last == 2 && text < 0 || last == 3 {
		implied = []string{">0", "<0", "=0"}
	}
	for i := 0; i < last; i++ {
		sub := name + "P" + itoa(i)
		s, ok := numberStyle(sub, sections[i], colors[i], "", true)
		exact = exact && ok
		out.WriteString(s)
		cond := conditions[i]
		if cond == "" {
			if i >= len(implied) {
				continue
			}
			cond = implied[i]
		}
		cond = strings.Replace(cond, "<>", "!=", 1)
		maps.WriteString(`<style:map style:condition="value()` + escape(cond) + `" style:apply-style-name="` + sub + `"/>`)
	}
	s, ok := numberStyle(name, sections[last], colors[last], maps.String(), false)
	out.WriteString(s)
	return out.String(), exact && ok && len(sections) < 4
}

func numberStyle(name string, tokens []formatToken, color, maps string, volatile bool) (string, bool) {
	exact := true
	var body strings.Builder
	date, datePart, percent, textual, currency := false, false, false, false, false
	for _, t := range tokens {
		switch t.kind {
		case 'd':
			date = true
			datePart = datePart || t.text[0] == 'y' || t.text[0] == 'd'
		case 'n':
			percent = percent || strings.Contains(t.text, "%")
		case '@':
			textual = true
		case 't':
			currency = currency || strings.ContainsAny(t.text, "$€£¥")
		}
	}
	// The schema allows one number:text and one fill character between two
	// other elements, so text is held back until the next one.
	var pending strings.Builder
	filled := false
	flush := func() {
		if pending.Len() > 0 {
			body.WriteString("<number:text>" + escape(pending.String()) + "</number:text>")
			pending.Reset()
		}
	}
	element := func(x string) {
		flush()
		filled = false
		body.WriteString(x)
	}
	textElement := func(s string) { pending.WriteString(s) }
	style := func(isLong bool) string {
		if isLong {
			return ` number:style="long"`
		}
		return ""
	}
	elapsed := false
	written := false // the number element
	if !date && !textual {
		tokens = joinDigits(tokens)
	}
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		switch t.kind {
		case 't':
			textElement(t.text)
		case '*':
			if filled {
				exact = false
				continue
			}
			flush()
			filled = true
			body.WriteString("<number:fill-character>" + escape(t.text) + "</number:fill-character>")
		case '@':
			element("<number:text-content/>")
		case 'a':
			if !date {
				exact = false
				continue
			}
			element("<number:am-pm/>")
		case 'G':
			if written || date || textual {
				exact = false
				continue
			}
			element(`<number:number number:min-integer-digits="1"/>`)
			written = true
		case 'd':
			letter := t.text[0]
			if letter == '[' {
				elapsed, letter = true, t.text[1]
				t.text = t.text[1 : len(t.text)-1]
			}
			n := len(t.text)
			switch letter {
			case 'y':
				element("<number:year" + style(n > 2) + "/>")
			case 'd':
				if n > 2 {
					element("<number:day-of-week" + style(n > 3) + "/>")
				} else {
					element("<number:day" + style(n > 1) + "/>")
				}
			case 'h':
				element("<number:hours" + style(n > 1) + "/>")
			case 's':
				decimals := ""
				if i+1 < len(tokens) && tokens[i+1].kind == 'n' && strings.HasPrefix(tokens[i+1].text, ".0") ||
					i+1 < len(tokens) && tokens[i+1].kind == 't' && strings.HasPrefix(tokens[i+1].text, ".0") {
					rest := strings.TrimLeft(tokens[i+1].text[1:], "0")
					decimals = ` number:decimal-places="` + itoa(len(tokens[i+1].text)-1-len(rest)) + `"`
					tokens[i+1].text = rest
				}
				element("<number:seconds" + style(n > 1) + decimals + "/>")
			case 'm':
				if minutes(tokens, i) {
					element("<number:minutes" + style(n > 1) + "/>")
				} else if n > 2 {
					element(`<number:month number:textual="true"` + style(n > 3) + "/>")
					exact = exact && n < 5
				} else {
					element("<number:month" + style(n > 1) + "/>")
				}
			}
		case 'n':
			if date || written {
				textElement(t.text)
				exact = exact && date
				continue
			}
			before, s, after, ok := numberElement(t.text)
			if s != "" && (written || date || textual) {
				// A style holds one number.
				exact = false
				continue
			}
			textElement(before)
			if s != "" {
				element(embed(s, t.embedded))
				written = true
			}
			textElement(after)
			exact = exact && ok
		}
	}
	flush()
	kind := "number-style"
	switch {
	case date && datePart:
		kind = "date-style"
	case date:
		kind = "time-style"
	case textual:
		kind = "text-style"
	case percent:
		kind = "percentage-style"
	case currency && written:
		kind = "number-style"
	}
	attrs := ` style:name="` + name + `"`
	if volatile {
		attrs += ` style:volatile="true"`
	}
	if elapsed && kind == "time-style" {
		attrs += ` number:truncate-on-overflow="false"`
	}
	properties := ""
	if color != "" {
		properties = `<style:text-properties fo:color="` + color + `"/>`
	}
	return "<number:" + kind + attrs + ">" + properties + body.String() + maps + "</number:" + kind + ">", exact
}

// minutes tells whether the m at i counts minutes: it follows hours or comes
// before seconds (ECMA-376 Part 1, 18.8.31).
func minutes(tokens []formatToken, i int) bool {
	if len(tokens[i].text) > 2 {
		return false
	}
	if tokens[i].text[0] == '[' {
		return true
	}
	for j := i - 1; j >= 0 && j > i-4; j-- {
		if t := tokens[j]; t.kind == 'd' {
			if strings.Contains(t.text, "h") {
				return true
			}
			break
		}
	}
	for j := i + 1; j < len(tokens) && j < i+4; j++ {
		if t := tokens[j]; t.kind == 'd' {
			return strings.Contains(t.text, "s")
		}
	}
	return false
}

// joinDigits puts together the digit runs that are one number: the parts of
// a fraction, and the groups of a whole number with text between them.
func joinDigits(tokens []formatToken) []formatToken {
	isNumber := func(t formatToken) bool { return t.kind == 'n' && strings.ContainsAny(t.text, "0#?") }
	for i := range tokens {
		if tokens[i].kind != 'n' || !strings.Contains(tokens[i].text, "/") {
			continue
		}
		out := slices.Clone(tokens[:i])
		fraction, rest := tokens[i], tokens[i+1:]
		// A fixed denominator was read as text.
		if strings.HasSuffix(fraction.text, "/") && len(rest) > 0 && rest[0].kind == 't' {
			after := strings.TrimLeft(rest[0].text, "0123456789")
			fraction.text += rest[0].text[:len(rest[0].text)-len(after)]
			rest = slices.Clone(rest)
			rest[0].text = after
			if len(rest) > 1 && after == "" && rest[1].kind == 'n' && strings.Trim(rest[1].text, "0") == "" {
				fraction.text += rest[1].text
				rest = rest[2:]
			}
		}
		if n := len(out); n > 1 && isNumber(out[n-2]) && out[n-1].kind == 't' && strings.Trim(out[n-1].text, " ") == "" {
			fraction.text = out[n-2].text + " " + fraction.text
			out = out[:n-2]
		}
		return append(append(out, fraction), rest...)
	}
	first := slices.IndexFunc(tokens, isNumber)
	if first < 0 {
		return tokens
	}
	last := first
	for last+2 < len(tokens) && tokens[last+1].kind == 't' && isNumber(tokens[last+2]) &&
		!strings.ContainsAny(tokens[last].text, ".E%") {
		last += 2
	}
	if last == first {
		return tokens
	}
	joined := formatToken{kind: 'n'}
	right := 0 // digits of the whole number to the right
	for i := last; i >= first; i-- {
		if t := tokens[i]; t.kind == 't' {
			if right > 0 && t.text != "" {
				joined.embedded = append(joined.embedded, embeddedText{right, t.text})
			}
		} else {
			joined.text = t.text + joined.text
			whole, _, _ := strings.Cut(t.text, ".")
			right += strings.Count(whole, "0") + strings.Count(whole, "#") + strings.Count(whole, "?")
		}
	}
	slices.Reverse(joined.embedded)
	return append(append(slices.Clone(tokens[:first]), joined), tokens[last+1:]...)
}

// embed puts the embedded texts into a number:number element.
func embed(element string, texts []embeddedText) string {
	open, ok := strings.CutSuffix(element, "/>")
	if len(texts) == 0 || !ok || !strings.HasPrefix(element, "<number:number ") {
		return element
	}
	var b strings.Builder
	b.WriteString(open + ">")
	for _, t := range texts {
		b.WriteString(`<number:embedded-text number:position="` + itoa(t.position) + `">` + escape(t.text) + "</number:embedded-text>")
	}
	return b.String() + "</number:number>"
}

// numberElement writes the digits of a section, with the percent signs
// around them, which are text.
func numberElement(s string) (before, element, after string, exact bool) {
	if i := strings.IndexByte(s, '%'); i == 0 {
		before, s = "%", s[1:]
	} else if i > 0 {
		s, after = s[:i], s[i:]
	}
	if !strings.ContainsAny(s, "0#?") {
		return before + s + after, "", "", true
	}
	element, exact = digitElement(s)
	return before, element, after, exact
}

func digitElement(s string) (string, bool) {
	exact := true
	exponent := ""
	if i := strings.IndexByte(s, 'E'); i >= 0 {
		s, exponent = s[:i], s[i+2:]
	}
	if numerator, denominator, ok := strings.Cut(s, "/"); ok {
		out := "<number:fraction"
		whole := ""
		if i := strings.IndexByte(numerator, ' '); i >= 0 {
			whole, numerator = numerator[:i], numerator[i+1:]
		}
		if whole != "" {
			out += ` number:min-integer-digits="` + itoa(strings.Count(whole, "0")) + `"`
		}
		out += ` number:min-numerator-digits="` + itoa(len(numerator)) + `"`
		if n, err := strconv.Atoi(denominator); err == nil && n > 0 {
			out += ` number:denominator-value="` + itoa(n) + `"`
		} else {
			out += ` number:min-denominator-digits="` + itoa(len(denominator)) + `"`
		}
		plain := strings.Trim(whole, "#0") == "" && strings.Trim(numerator, "?") == "" &&
			(strings.Trim(denominator, "?") == "" || strings.Trim(denominator, "0123456789") == "")
		return out + "/>", plain && exponent == ""
	}
	scale := len(s) - len(strings.TrimRight(s, ","))
	s = strings.TrimRight(s, ",")
	whole, decimals, _ := strings.Cut(s, ".")
	grouping := ""
	if strings.Contains(whole, ",") {
		grouping = ` number:grouping="true"`
	}
	least := strings.Count(whole, "0")
	places := min(strings.Count(decimals, "0")+strings.Count(decimals, "#")+strings.Count(decimals, "?"), maxDigits)
	exact = !strings.Contains(s, "?")
	out := ` number:decimal-places="` + itoa(places) + `"`
	if m := strings.Count(decimals, "0"); m != places {
		out += ` number:min-decimal-places="` + itoa(m) + `"`
	} else if exponent == "" {
		out += ` number:min-decimal-places="` + itoa(places) + `"`
	}
	out += ` number:min-integer-digits="` + itoa(min(least, maxDigits)) + `"` + grouping
	if exponent != "" {
		return `<number:scientific-number` + out + ` number:min-exponent-digits="` + itoa(max(1, strings.Count(exponent, "0"))) + `"/>`, exact
	}
	if scale > 0 {
		out += ` number:display-factor="1` + strings.Repeat("000", min(scale, 5)) + `"`
	}
	return "<number:number" + out + "/>", exact
}
