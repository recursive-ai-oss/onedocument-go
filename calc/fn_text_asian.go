package calc

import (
	"strconv"
	"strings"
)

// Functions for East Asian and Thai text: ASC, DBCS, JIS, PHONETIC and
// BAHTTEXT.

func init() {
	register(
		Function{Name: "ASC", MinArgs: 1, MaxArgs: 1, Eval: textMap(halfWidth)},
		// Excel widens characters only when the editing language is a
		// double-byte one. With English settings DBCS returns its text.
		Function{Name: "DBCS", MinArgs: 1, MaxArgs: 1, Eval: textMap(func(s string) string { return s })},
		// JIS is what Japanese Excel calls DBCS; English Excel does not
		// know the name.
		Function{Name: "JIS", MinArgs: 1, MaxArgs: 1, Params: []ArgKind{ArgAny}, Eval: func(*Call, []Value) Value { return ErrorValue(ErrorName) }},
		Function{Name: "PHONETIC", MinArgs: 1, MaxArgs: 1, Params: []ArgKind{ArgAny}, Eval: phonetic},
		Function{Name: "BAHTTEXT", MinArgs: 1, MaxArgs: 1, Eval: bahtText},
	)
}

// kana maps the full-width katakana and punctuation from U+30A1 on to their
// half-width forms, voiced ones as a letter and a mark.
var kana = strings.Fields("ｧ ｱ ｨ ｲ ｩ ｳ ｪ ｴ ｫ ｵ ｶ ｶﾞ ｷ ｷﾞ ｸ ｸﾞ ｹ ｹﾞ ｺ ｺﾞ ｻ ｻﾞ ｼ ｼﾞ ｽ ｽﾞ ｾ ｾﾞ ｿ ｿﾞ ﾀ ﾀﾞ ﾁ ﾁﾞ ｯ ﾂ ﾂﾞ ﾃ ﾃﾞ ﾄ ﾄﾞ " +
	"ﾅ ﾆ ﾇ ﾈ ﾉ ﾊ ﾊﾞ ﾊﾟ ﾋ ﾋﾞ ﾋﾟ ﾌ ﾌﾞ ﾌﾟ ﾍ ﾍﾞ ﾍﾟ ﾎ ﾎﾞ ﾎﾟ ﾏ ﾐ ﾑ ﾒ ﾓ ｬ ﾔ ｭ ﾕ ｮ ﾖ ﾗ ﾘ ﾙ ﾚ ﾛ ﾜ ﾜ ｲ ｴ ｦ ﾝ ｳﾞ")

var kanaMarks = map[rune]string{'。': "｡", '「': "｢", '」': "｣", '、': "､", '・': "･", 'ー': "ｰ", '゛': "ﾞ", '゜': "ﾟ"}

func halfWidth(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 0xFF01 && r <= 0xFF5E:
			b.WriteRune(r - 0xFF00 + 0x20)
		case r == 0x3000:
			b.WriteByte(' ')
		case r >= 0x30A1 && int(r-0x30A1) < len(kana):
			b.WriteString(kana[r-0x30A1])
		case kanaMarks[r] != "":
			b.WriteString(kanaMarks[r])
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// PhoneticResolver supplies the phonetic guides (furigana) of cells, for
// PHONETIC. Without it, or for a cell without a guide, PHONETIC gives the
// cell's text.
type PhoneticResolver interface {
	// Phonetic returns the guide of the text in c, and false when it has
	// none.
	Phonetic(c Cell) (string, bool)
}

func phonetic(c *Call, args []Value) Value {
	areas := args[0].Areas()
	if len(areas) == 0 {
		if args[0].kind == KindError {
			return args[0]
		}
		return ErrorValue(ErrorValueError)
	}
	a := areas[0]
	a.Row2, a.Column2 = a.Row1, a.Column1
	v := c.cell(a)
	if r, ok := c.Resolver().(PhoneticResolver); ok && a.Book == "" {
		if s, ok := r.Phonetic(Cell{Sheet: a.Sheet, Row: a.Row1, Column: a.Column1}); ok {
			return textResult(s)
		}
	}
	if v.kind == KindText || v.kind == KindError {
		return v
	}
	return TextValue("")
}

var (
	thaiDigits = [...]string{"ศูนย์", "หนึ่ง", "สอง", "สาม", "สี่", "ห้า", "หก", "เจ็ด", "แปด", "เก้า"}
	thaiPlaces = [...]string{"", "สิบ", "ร้อย", "พัน", "หมื่น", "แสน"}
)

// thaiNumber writes a string of digits in Thai words. Six places repeat,
// joined by the word for a million.
func thaiNumber(b *strings.Builder, digits string, higher bool) {
	if len(digits) > 6 {
		head := digits[:len(digits)-6]
		thaiNumber(b, head, higher)
		b.WriteString("ล้าน")
		higher = higher || strings.Trim(head, "0") != ""
		digits = digits[len(digits)-6:]
	}
	for i := range len(digits) {
		d, place := int(digits[i]-'0'), len(digits)-1-i
		if d == 0 {
			continue
		}
		switch {
		case place == 1 && d == 1:
		case place == 1 && d == 2:
			b.WriteString("ยี่")
		case place == 0 && d == 1 && (higher || strings.Trim(digits[:i], "0") != ""):
			b.WriteString("เอ็ด")
			continue
		default:
			b.WriteString(thaiDigits[d])
		}
		b.WriteString(thaiPlaces[place])
	}
}

// bahtText writes an amount of money in Thai.
func bahtText(c *Call, args []Value) Value {
	f, code := c.Number(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	f = roundPlaces(f, 2)
	negative := f < 0
	if negative {
		f = -f
	}
	if f >= 1e100 {
		return ErrorValue(ErrorValueError)
	}
	whole, satang, _ := strings.Cut(strconv.FormatFloat(f, 'f', 2, 64), ".")
	var b strings.Builder
	if negative {
		b.WriteString("ลบ")
	}
	if whole != "0" {
		thaiNumber(&b, whole, false)
		b.WriteString("บาท")
	} else if satang == "00" {
		b.WriteString(thaiDigits[0] + "บาท")
	}
	if satang == "00" {
		b.WriteString("ถ้วน")
	} else {
		thaiNumber(&b, satang, false)
		b.WriteString("สตางค์")
	}
	return textResult(b.String())
}
