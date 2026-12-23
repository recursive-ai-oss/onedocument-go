package document

import (
	"slices"
	"strings"
)

// The number formats of ST_NumberFormat (ECMA-376 Part 1, 17.18.59), with the
// behaviour of Word where [MS-OI29500] 2.1.548 says it differs.

const (
	maxFormatted = 32767  // the largest number letters and ordinals are written for
	maxSpelled   = 999999 // Word writes nothing for larger ones in the counting systems
	maxRepeats   = 30     // of a letter, so that a label cannot grow without end
)

// cyclic are the formats that start again after their last character.
var cyclic = map[string][]rune{
	"aiueo":          []rune("ｱｲｳｴｵｶｷｸｹｺｻｼｽｾｿﾀﾁﾂﾃﾄﾅﾆﾇﾈﾉﾊﾋﾌﾍﾎﾏﾐﾑﾒﾓﾔﾕﾖﾗﾘﾙﾚﾛﾜｦﾝ"),
	"aiueoFullWidth": []rune("アイウエオカキクケコサシスセソタチツテトナニヌネノハヒフヘホマミムメモヤユヨラリルレロワヰヱヲン"),
	"iroha":          []rune("ｲﾛﾊﾆﾎﾍﾄﾁﾘﾇﾙｦﾜｶﾖﾀﾚｿﾂﾈﾅﾗﾑｳヰﾉｵｸﾔﾏｹﾌｺｴﾃｱｻｷﾕﾒﾐｼヱﾋﾓｾｽﾝ"),
	"irohaFullWidth": []rune("イロハニホヘトチリヌルヲワカヨタレソツネナラムウヰノオクヤマケフコエテアサキユメミシヱヒモセスン"),
	"chosung":        []rune("ㄱㄴㄷㄹㅁㅂㅅㅇㅈㅊㅋㅌㅍㅎ"),
	"ganada":         []rune("가나다라마바사아자차카타파하"),
}

// repeating are the formats that write their character once more after each
// pass through the set.
var repeating = map[string]struct {
	set           []string
	before, after string
}{
	"lowerLetter":  {set: letters("abcdefghijklmnopqrstuvwxyz")},
	"upperLetter":  {set: letters("ABCDEFGHIJKLMNOPQRSTUVWXYZ")},
	"russianLower": {set: letters("абвгдежзиклмнопрстуфхцчшщыэюя")},
	"russianUpper": {set: letters("АБВГДЕЖЗИКЛМНОПРСТУФХЦЧШЩЫЭЮЯ")},
	"thaiLetters":  {set: letters("กขคงจฉชซฌญฎฏฐฑฒณดตถทธนบปผฝพฟภมยรลวศษสหฬอฮ")},
	// The standard names these two the other way round from their sets, and
	// Word follows the sets.
	"hindiConsonants": {set: append(letters("अआइईउऊऋऌऍऎएऐऑऒओऔ"), "अं", "अः")},
	"hindiVowels":     {set: letters("कखगघङचछजझञटठडढणतथदधनऩपफबभमयरऱलळऴवशषसह")},
	// Word puts a zero-width non-joiner on one side of the Arabic letters.
	"arabicAbjad": {set: letters("أبجدهوزحطيكلمنسعفصقرشتثخذضغظ"), before: "\u200c"},
	"arabicAlpha": {set: letters("أبتثجحخدذرزسشصضطظعغفقكلمنهوي"), after: "\u200c"},
}

// enclosed are the formats with one character for each of the first numbers
// and digits after them.
var enclosed = map[string][]rune{
	"decimalEnclosedCircle":        []rune("①②③④⑤⑥⑦⑧⑨⑩⑪⑫⑬⑭⑮⑯⑰⑱⑲⑳"),
	"decimalEnclosedCircleChinese": []rune("①②③④⑤⑥⑦⑧⑨⑩"),
	"decimalEnclosedFullstop":      []rune("⒈⒉⒊⒋⒌⒍⒎⒏⒐⒑⒒⒓⒔⒕⒖⒗⒘⒙⒚⒛"),
	"decimalEnclosedParen":         []rune("⑴⑵⑶⑷⑸⑹⑺⑻⑼⑽⑾⑿⒀⒁⒂⒃⒄⒅⒆⒇"),
	"ideographEnclosedCircle":      []rune("㈠㈡㈢㈣㈤㈥㈦㈧㈨㈩"),
	"ideographTraditional":         []rune("甲乙丙丁戊己庚辛壬癸"),
	"ideographZodiac":              []rune("子丑寅卯辰巳午未申酉戌亥"),
}

// digitSets are the positional formats, by their digits from zero.
var digitSets = map[string][]rune{
	"decimalFullWidth":           []rune("０１２３４５６７８９"),
	"decimalFullWidth2":          []rune("０１２３４５６７８９"),
	"thaiNumbers":                []rune("๐๑๒๓๔๕๖๗๘๙"),
	"hindiNumbers":               []rune("०१२३४५६७८९"),
	"ideographDigital":           []rune("〇一二三四五六七八九"),
	"japaneseDigitalTenThousand": []rune("〇一二三四五六七八九"),
	"taiwaneseDigital":           []rune("○一二三四五六七八九"),
	"koreanDigital":              []rune("영일이삼사오육칠팔구"),
	"koreanDigital2":             []rune("零一二三四五六七八九"),
}

// myriads is a counting system that names the powers of ten up to ten
// thousand.
type myriads struct {
	digits           []rune // one to nine
	ten, hundred     string
	thousand, myriad string
	// zero marks an empty place, in the Chinese systems.
	zero string
	// bareOne says where "one" is left out before the name of a power.
	bareOne bareOne
}

type bareOne uint8

const (
	oneWritten bareOne = iota
	oneLeftOfTeens
	oneLeftOfPowers // before ten, hundred and thousand
)

var myriadSystems = map[string]*myriads{
	"chineseCountingThousand":   {[]rune("一二三四五六七八九"), "十", "百", "千", "万", "零", oneLeftOfTeens},
	"taiwaneseCountingThousand": {[]rune("一二三四五六七八九"), "十", "百", "千", "萬", "零", oneLeftOfTeens},
	"chineseLegalSimplified":    {[]rune("壹贰叁肆伍陆柒捌玖"), "拾", "佰", "仟", "萬", "零", oneWritten},
	"ideographLegalTraditional": {[]rune("壹貳叁肆伍陸柒捌玖"), "拾", "佰", "仟", "萬", "零", oneWritten},
	"japaneseCounting":          {[]rune("一二三四五六七八九"), "十", "百", "千", "万", "", oneLeftOfPowers},
	"japaneseLegal":             {[]rune("壱弐参四伍六七八九"), "拾", "百", "阡", "萬", "", oneWritten},
	"koreanCounting":            {[]rune("일이삼사오육칠팔구"), "십", "백", "천", "만", "", oneLeftOfPowers},
}

// group writes a number below ten thousand.
func (m *myriads) group(n int, chineseThousand, above bool) string {
	var b strings.Builder
	rest := n % 10000
	for _, p := range []struct {
		size  int
		name  string
		above int // the gap is marked for numbers from here to ten times it
	}{{1000, m.thousand, 10000}, {100, m.hundred, 1000}, {10, m.ten, 100}} {
		d := rest / p.size % 10
		switch {
		case d > 0:
			if !(d == 1 && (m.bareOne == oneLeftOfPowers || m.bareOne == oneLeftOfTeens && p.size == 10 && n < 20 && !above)) {
				b.WriteRune(m.digits[d-1])
			}
			b.WriteString(p.name)
		case m.zero != "" && n > p.above && n < 10*p.above && rest%p.size != 0 &&
			// Word leaves the zero out after ten thousands here.
			!(chineseThousand && p.size == 1000):
			b.WriteString(m.zero)
		}
	}
	if d := rest % 10; d > 0 {
		b.WriteRune(m.digits[d-1])
	}
	return b.String()
}

func (m *myriads) format(n int, name string) string {
	s := ""
	if n >= 10000 {
		s = m.group(n/10000, false, true) + m.myriad
	}
	return s + m.group(n, name == "chineseCountingThousand", n >= 10000)
}

func positional(n int, digits []rune) string {
	out := []rune{digits[n%10]}
	for n /= 10; n > 0; n /= 10 {
		out = append(out, digits[n%10])
	}
	slices.Reverse(out)
	return string(out)
}

func letters(s string) []string { return strings.Split(s, "") }

// hebrewNumeral writes n, from 1 to 9999, in Hebrew letters.
func hebrewNumeral(n int) string {
	ones := []rune("אבגדהוזחט")
	tens := []rune("יכלמנסעפצ")
	hundreds := []rune("קרשתךםןףץ")
	var out []rune
	if d := n / 1000; d > 0 {
		out = append(out, ones[d-1])
	}
	if d := n / 100 % 10; d > 0 {
		out = append(out, hundreds[d-1])
	}
	// Fifteen and sixteen are nine and six or seven, not ten and five or six.
	switch r := n % 100; r {
	case 15:
		return string(out) + "טו"
	case 16:
		return string(out) + "טז"
	default:
		if d := r / 10; d > 0 {
			out = append(out, tens[d-1])
		}
		if d := r % 10; d > 0 {
			out = append(out, ones[d-1])
		}
	}
	return string(out)
}

var koreanUnits = []string{"", "하나", "둘", "셋", "넷", "다섯", "여섯", "일곱", "여덟", "아홉"}
var koreanTens = []string{"", "열", "스물", "서른", "마흔", "쉰", "예순", "일흔", "여든", "아흔"}

var thaiDigits = []string{"ศูนย์", "หนึ่ง", "สอง", "สาม", "สี่", "ห้า", "หก", "เจ็ด", "แปด", "เก้า"}

// thaiNumeral spells n, from 1 to 999999999, in Thai.
func thaiNumeral(n int) string {
	if n >= 1_000_000 {
		s := thaiNumeral(n/1_000_000) + "ล้าน"
		if n%1_000_000 != 0 {
			s += thaiNumeral(n % 1_000_000)
		}
		return s
	}
	var b strings.Builder
	for _, p := range []struct {
		size int
		name string
	}{{100000, "แสน"}, {10000, "หมื่น"}, {1000, "พัน"}, {100, "ร้อย"}} {
		if d := n / p.size % 10; d > 0 {
			b.WriteString(thaiDigits[d] + p.name)
		}
	}
	switch d := n / 10 % 10; d {
	case 0:
	case 1:
		b.WriteString("สิบ")
	case 2:
		b.WriteString("ยี่สิบ")
	default:
		b.WriteString(thaiDigits[d] + "สิบ")
	}
	switch d := n % 10; {
	case d == 1 && n%100 > 10:
		b.WriteString("เอ็ด")
	case d > 0:
		b.WriteString(thaiDigits[d])
	}
	return b.String()
}

var vietnameseDigits = []string{"không", "một", "hai", "ba", "bốn", "năm", "sáu", "bảy", "tám", "chín"}

// vietnameseNumeral spells n, from 1 to 999999, in Vietnamese.
func vietnameseNumeral(n int) string {
	var words []string
	below := func(n int, inner bool) {
		h, t, u := n/100, n/10%10, n%10
		if h > 0 || inner {
			words = append(words, vietnameseDigits[h], "trăm")
		}
		switch {
		case t == 1:
			words = append(words, "mười")
		case t > 1:
			words = append(words, vietnameseDigits[t], "mươi")
		case u > 0 && (h > 0 || inner):
			words = append(words, "linh")
		}
		switch {
		case u == 0:
		case u == 1 && t > 1:
			words = append(words, "mốt")
		case u == 5 && t > 0:
			words = append(words, "lăm")
		default:
			words = append(words, vietnameseDigits[u])
		}
	}
	if n >= 1000 {
		below(n/1000, false)
		words = append(words, "nghìn")
		if n%1000 != 0 {
			below(n%1000, true)
		}
	} else {
		below(n, false)
	}
	return strings.Join(words, " ")
}

var hindiWords = strings.Fields("एक दो तीन चार पाँच छह सात आठ नौ दस " +
	"ग्यारह बारह तेरह चौदह पंद्रह सोलह सत्रह अठारह उन्नीस बीस " +
	"इक्कीस बाईस तेईस चौबीस पच्चीस छब्बीस सत्ताईस अट्ठाईस उनतीस तीस " +
	"इकतीस बत्तीस तैंतीस चौंतीस पैंतीस छत्तीस सैंतीस अड़तीस उनतालीस चालीस " +
	"इकतालीस बयालीस तैंतालीस चवालीस पैंतालीस छियालीस सैंतालीस अड़तालीस उनचास पचास " +
	"इक्यावन बावन तिरपन चौवन पचपन छप्पन सत्तावन अट्ठावन उनसठ साठ " +
	"इकसठ बासठ तिरसठ चौंसठ पैंसठ छियासठ सड़सठ अड़सठ उनहत्तर सत्तर " +
	"इकहत्तर बहत्तर तिहत्तर चौहत्तर पचहत्तर छिहत्तर सतहत्तर अठहत्तर उनासी अस्सी " +
	"इक्यासी बयासी तिरासी चौरासी पचासी छियासी सत्तासी अट्ठासी नवासी नब्बे " +
	"इक्यानवे बानवे तिरानवे चौरानवे पचानवे छियानवे सत्तानवे अट्ठानवे निन्यानवे")

// hindiNumeral spells n, from 1 to 999999, in Hindi.
func hindiNumeral(n int) string {
	var words []string
	for _, p := range []struct {
		size int
		name string
	}{{100000, "लाख"}, {1000, "हज़ार"}, {100, "सौ"}} {
		if q := n / p.size; q > 0 {
			words = append(words, hindiWords[q-1], p.name)
			n %= p.size
		}
	}
	if n > 0 {
		words = append(words, hindiWords[n-1])
	}
	return strings.Join(words, " ")
}

var (
	ones = []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve",
		"thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen"}
	tens     = []string{"", "", "twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety"}
	ordinals = map[string]string{"one": "first", "two": "second", "three": "third", "five": "fifth", "eight": "eighth",
		"nine": "ninth", "twelve": "twelfth"}
)

// cardinal spells a number below a million in English.
func cardinal(n int) string {
	switch {
	case n < 20:
		return ones[n]
	case n < 100:
		if n%10 == 0 {
			return tens[n/10]
		}
		return tens[n/10] + "-" + ones[n%10]
	case n < 1000:
		s := ones[n/100] + " hundred"
		if n%100 != 0 {
			s += " " + cardinal(n%100)
		}
		return s
	}
	s := cardinal(n/1000) + " thousand"
	if n%1000 != 0 {
		s += " " + cardinal(n%1000)
	}
	return s
}

func ordinalWords(n int) string {
	s := cardinal(n)
	i := strings.LastIndexAny(s, " -") + 1
	last := s[i:]
	switch {
	case ordinals[last] != "":
		last = ordinals[last]
	case strings.HasSuffix(last, "y"):
		last = strings.TrimSuffix(last, "y") + "ieth"
	default:
		last += "th"
	}
	return s[:i] + last
}

func capitalise(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func roman(n int) string {
	var b strings.Builder
	for _, r := range []struct {
		v int
		s string
	}{{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"}, {10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}} {
		for n >= r.v {
			b.WriteString(r.s)
			n -= r.v
		}
	}
	return b.String()
}

// customFormat writes n the way a custom format such as "001, 002, 003, ..."
// shows it: padded with zeros to the width of its first item. Other custom
// formats give decimal.
func customFormat(n int, pattern string) string {
	first, _, _ := strings.Cut(pattern, ",")
	first = strings.TrimSpace(first)
	s := itoa(n)
	if n >= 0 && len(first) <= 16 && strings.TrimLeft(first, "0") == "1" && len(s) < len(first) {
		s = strings.Repeat("0", len(first)-len(s)) + s
	}
	return s
}

// FormatListNumber writes n as a list label or page number does in the number
// format, a value of ST_NumberFormat such as "decimal", "lowerRoman" or
// "cardinalText" (ECMA-376 Part 1, 17.18.59). A format that is not known, and
// a number the format cannot show, give decimal; "none" and numbers past the
// limits where Word writes nothing give the empty string. The words of
// cardinalText and ordinalText are English.
func FormatListNumber(format string, n int) string { return formatNumber(n, format) }

// ListNumberExact reports whether the text [FormatListNumber] gives for n is
// fixed by the format's description alone. It is false for the formats that
// spell numbers out or depend on a language's conventions, where a word
// processor may write something else, and for a format that is not known.
func ListNumberExact(format string, n int) bool {
	switch format {
	case "none", "bullet":
		return true
	case "decimal", "decimalZero", "decimalFullWidth", "decimalHalfWidth", "ordinal":
		return n >= 0
	case "upperRoman", "lowerRoman":
		return n > 0 && n <= maxFormatted
	case "upperLetter", "lowerLetter":
		return n > 0 && (n-1)/26 < maxRepeats
	case "decimalEnclosedCircle":
		return n >= 1 && n <= 20
	}
	return false
}

// formatNumber writes n in a number format. A format that is not known, and
// most values a format cannot show, give decimal; past the limits where Word
// writes nothing the result is empty. The words of cardinalText and
// ordinalText are English.
func formatNumber(n int, format string) string {
	if format == "none" {
		return ""
	}
	if n < 0 {
		return itoa(n)
	}
	if digits := digitSets[format]; digits != nil {
		if format == "japaneseDigitalTenThousand" && n > 9999 {
			return ""
		}
		return positional(n, digits)
	}
	switch format {
	case "decimalZero":
		if n < 10 {
			return "0" + itoa(n)
		}
	case "hex":
		if n > 0xFFFF {
			return ""
		}
		const digits = "0123456789ABCDEF"
		out := []byte{digits[n%16]}
		for n /= 16; n > 0; n /= 16 {
			out = append(out, digits[n%16])
		}
		slices.Reverse(out)
		return string(out)
	case "numberInDash":
		return "- " + itoa(n) + " -"
	}
	if n == 0 {
		switch format {
		case "cardinalText":
			return "Zero"
		case "ordinal":
			return "0th"
		case "chineseCounting", "taiwaneseCounting":
			return "○"
		}
		return "0"
	}
	if set := cyclic[format]; set != nil {
		return string(set[(n-1)%len(set)])
	}
	if r, ok := repeating[format]; ok {
		times := (n-1)/len(r.set) + 1
		if times > maxRepeats {
			return itoa(n)
		}
		return r.before + strings.Repeat(r.set[(n-1)%len(r.set)], times) + r.after
	}
	if set := enclosed[format]; set != nil {
		if n <= len(set) {
			return string(set[n-1])
		}
		return itoa(n)
	}
	if m := myriadSystems[format]; m != nil {
		switch {
		case format == "japaneseLegal" && n >= 100_000_000:
			if n >= 1_000_000_000 {
				return itoa(n)
			}
			s := m.group(n/100_000_000, false, true) + "億"
			if rest := n % 100_000_000; rest >= 10000 {
				s += m.format(rest, format)
			} else if rest > 0 {
				s += m.group(rest, false, true)
			}
			return s
		case n > maxSpelled:
			if format == "japaneseLegal" {
				return itoa(n)
			}
			return ""
		}
		return m.format(n, format)
	}
	switch format {
	case "upperRoman":
		if n <= maxFormatted {
			return strings.ToUpper(roman(n))
		}
	case "lowerRoman":
		if n <= maxFormatted {
			return roman(n)
		}
	case "hebrew1":
		if n <= 9999 {
			return hebrewNumeral(n)
		}
	case "hebrew2":
		set := []rune("אבגדהוזחטיכלמנסעפצקרשת")
		if times := (n - 1) / len(set); times < maxRepeats {
			// Word starts the label with a right-to-left mark.
			return "\u200f" + string(set[(n-1)%len(set)]) + strings.Repeat("ת", times)
		}
	case "chineseCounting", "taiwaneseCounting":
		digits := []rune("○一二三四五六七八九")
		switch {
		case n < 10:
			return string(digits[n])
		case n < 100:
			s := "十"
			if n >= 20 {
				s = string(digits[n/10]) + s
			}
			if n%10 != 0 {
				s += string(digits[n%10])
			}
			return s
		}
		return positional(n, digits)
	case "ideographZodiacTraditional":
		return string(enclosed["ideographTraditional"][(n-1)%10]) + string(enclosed["ideographZodiac"][(n-1)%12])
	case "koreanLegal":
		switch {
		case n < 100:
			return koreanTens[n/10] + koreanUnits[n%10]
		case n > 9_999_999:
			return ""
		}
		m := myriadSystems["koreanCounting"]
		if n >= 10000 {
			return m.group(n/10000, false, true) + m.myriad + m.group(n, false, true)
		}
		return m.group(n, false, false)
	case "thaiCounting":
		if n <= maxSpelled {
			return thaiNumeral(n)
		}
	case "vietnameseCounting":
		if n <= maxSpelled {
			return vietnameseNumeral(n)
		}
	case "hindiCounting":
		if n <= maxSpelled {
			return hindiNumeral(n)
		}
	case "ordinal":
		suffix := "th"
		if n%100 < 11 || n%100 > 13 {
			switch n % 10 {
			case 1:
				suffix = "st"
			case 2:
				suffix = "nd"
			case 3:
				suffix = "rd"
			}
		}
		return itoa(n) + suffix
	case "cardinalText":
		if n > maxSpelled {
			return ""
		}
		return capitalise(cardinal(n))
	case "ordinalText":
		if n > maxSpelled {
			return ""
		}
		return capitalise(ordinalWords(n))
	case "chicago":
		if n > 116 {
			return ""
		}
		return strings.Repeat([]string{"*", "†", "‡", "§"}[(n-1)%4], (n-1)/4+1)
	}
	return itoa(n)
}
