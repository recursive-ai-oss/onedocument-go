package numfmt

import "strings"

// MaxBuiltInID is the largest identifier that has a built-in format.
const MaxBuiltInID = 81

// builtIn lists the built-in formats that are the same in every language
// (ECMA-376 Part 1, 18.8.30). The culture-dependent ones are filled in by
// BuiltInCode. Identifiers 37 to 40 are spelled as Excel saves them.
var builtIn = map[int]string{
	0: "General", 1: "0", 2: "0.00", 3: "#,##0", 4: "#,##0.00",
	9: "0%", 10: "0.00%", 11: "0.00E+00", 12: "# ?/?", 13: "# ??/??",
	15: "d-mmm-yy", 16: "d-mmm", 17: "mmm-yy", 18: "h:mm AM/PM", 19: "h:mm:ss AM/PM",
	20: "h:mm", 21: "h:mm:ss",
	37: "#,##0_);(#,##0)", 38: "#,##0_);[Red](#,##0)",
	39: "#,##0.00_);(#,##0.00)", 40: "#,##0.00_);[Red](#,##0.00)",
	45: "mm:ss", 46: "[h]:mm:ss", 47: "mmss.0", 48: "##0.0E+0", 49: "@",
}

// thaiBuiltIn holds identifiers 59 to 81, with Thai digits written as the
// numeral system D of a locale tag.
var thaiBuiltIn = map[int]string{
	59: "[$-D000000]0", 60: "[$-D000000]0.00", 61: "[$-D000000]#,##0", 62: "[$-D000000]#,##0.00",
	67: "[$-D000000]0%", 68: "[$-D000000]0.00%", 69: "[$-D000000]# ?/?", 70: "[$-D000000]# ??/??",
	71: "[$-D07041E]d/m/yyyy", 72: "[$-D07041E]d-mmm-yy", 73: "[$-D07041E]d-mmm",
	74: "[$-D07041E]mmm-yy", 75: "[$-D00041E]h:mm", 76: "[$-D00041E]h:mm:ss",
	77: "[$-D07041E]d/m/yyyy h:mm", 78: "[$-D00041E]mm:ss", 79: "[$-D00041E][h]:mm:ss",
	80: "[$-D00041E]mm:ss.0", 81: "d/m/bb",
}

// eastAsianBuiltIn holds identifiers 27 to 36 and then 50 to 58, which
// ECMA-376 defines per language.
var eastAsianBuiltIn = map[string][19]string{
	"zh-TW": {
		`[$-404]e/m/d`, `[$-404]e"年"m"月"d"日"`, `[$-404]e"年"m"月"d"日"`, `m/d/yy`, `yyyy"年"m"月"d"日"`,
		`hh"時"mm"分"`, `hh"時"mm"分"ss"秒"`, `上午/下午hh"時"mm"分"`, `上午/下午hh"時"mm"分"ss"秒"`, `[$-404]e/m/d`,
		`[$-404]e/m/d`, `[$-404]e"年"m"月"d"日"`, `上午/下午hh"時"mm"分"`, `上午/下午hh"時"mm"分"ss"秒"`, `[$-404]e"年"m"月"d"日"`,
		`上午/下午hh"時"mm"分"`, `上午/下午hh"時"mm"分"ss"秒"`, `[$-404]e/m/d`, `[$-404]e"年"m"月"d"日"`,
	},
	"zh-CN": {
		`yyyy"年"m"月"`, `m"月"d"日"`, `m"月"d"日"`, `m-d-yy`, `yyyy"年"m"月"d"日"`,
		`h"时"mm"分"`, `h"时"mm"分"ss"秒"`, `上午/下午h"时"mm"分"`, `上午/下午h"时"mm"分"ss"秒"`, `yyyy"年"m"月"`,
		`yyyy"年"m"月"`, `m"月"d"日"`, `yyyy"年"m"月"`, `m"月"d"日"`, `m"月"d"日"`,
		`上午/下午h"时"mm"分"`, `上午/下午h"时"mm"分"ss"秒"`, `yyyy"年"m"月"`, `m"月"d"日"`,
	},
	"ja-JP": {
		`[$-411]ge.m.d`, `[$-411]ggge"年"m"月"d"日"`, `[$-411]ggge"年"m"月"d"日"`, `m/d/yy`, `yyyy"年"m"月"d"日"`,
		`h"時"mm"分"`, `h"時"mm"分"ss"秒"`, `yyyy"年"m"月"`, `m"月"d"日"`, `[$-411]ge.m.d`,
		`[$-411]ge.m.d`, `[$-411]ggge"年"m"月"d"日"`, `yyyy"年"m"月"`, `m"月"d"日"`, `[$-411]ggge"年"m"月"d"日"`,
		`yyyy"年"m"月"`, `m"月"d"日"`, `[$-411]ge.m.d`, `[$-411]ggge"年"m"月"d"日"`,
	},
	"ko-KR": {
		`yyyy"年" mm"月" dd"日"`, `mm-dd`, `mm-dd`, `mm-dd-yy`, `yyyy"년" mm"월" dd"일"`,
		`h"시" mm"분"`, `h"시" mm"분" ss"초"`, `yyyy-mm-dd`, `yyyy-mm-dd`, `yyyy"年" mm"月" dd"日"`,
		`yyyy"年" mm"月" dd"日"`, `mm-dd`, `yyyy-mm-dd`, `yyyy-mm-dd`, `mm-dd`,
		`yyyy-mm-dd`, `yyyy-mm-dd`, `yyyy"年" mm"月" dd"日"`, `mm-dd`,
	},
}

// BuiltInCode returns the format code of a built-in number-format identifier,
// for workbooks that use one without defining it. A nil locale means US
// English. Identifiers 5 to 8, 14, 22 and 41 to 44 follow the locale's
// currency and short date; 27 to 36 and 50 to 58 exist only for Chinese,
// Japanese and Korean locales. It reports false for an identifier with no
// format, which a reader treats as General.
func BuiltInCode(id int, loc *Locale) (string, bool) {
	if loc == nil {
		loc = &enUS
	}
	if code, ok := builtIn[id]; ok {
		return code, true
	}
	if code, ok := thaiBuiltIn[id]; ok {
		return code, true
	}
	switch {
	case id >= 5 && id <= 8:
		number := "#,##0"
		if id >= 7 {
			number += ".00"
		}
		amount := currencyAmount(loc, number)
		red := ""
		if id == 6 || id == 8 {
			red = "[Red]"
		}
		return amount + `_);` + red + `\(` + amount + `\)`, true
	case id == 14:
		return loc.ShortDate, true
	case id == 22:
		return loc.ShortDate + " h:mm", true
	case id >= 41 && id <= 44:
		number, zero := "#,##0", `"-"`
		if id >= 43 {
			number, zero = "#,##0.00", `"-"??`
		}
		before, after := "", ""
		if id == 42 || id == 44 {
			if loc.CurrencyAfter {
				after = ` "` + loc.Currency + `"`
			} else {
				before = `"` + loc.Currency + `"`
			}
		}
		return `_(` + before + `* ` + number + after + `_);` +
			`_(` + before + `* \(` + number + `\)` + after + `;` +
			`_(` + before + `* ` + zero + after + `_);_(@_)`, true
	case id >= 27 && id <= 36 || id >= 50 && id <= 58:
		i := id - 27
		if id >= 50 {
			i = id - 50 + 10
		}
		if codes, ok := eastAsianBuiltIn[loc.Name]; ok {
			return codes[i], true
		}
	}
	return "", false
}

func currencyAmount(loc *Locale, number string) string {
	symbol := `"` + strings.ReplaceAll(loc.Currency, `"`, "") + `"`
	if loc.CurrencyAfter {
		return number + " " + symbol
	}
	return symbol + number
}

// BuiltInID returns the lowest built-in identifier whose code under the locale
// is code, so that a writer need not define it. A nil locale means US English.
func BuiltInID(code string, loc *Locale) (int, bool) {
	for id := range MaxBuiltInID + 1 {
		if c, ok := BuiltInCode(id, loc); ok && c == code {
			return id, true
		}
	}
	return 0, false
}
