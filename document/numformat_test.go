package document

import "testing"

func TestFormatNumber(t *testing.T) {
	for _, c := range []struct {
		format string
		n      int
		want   string
	}{
		{"aiueoFullWidth", 1, "ア"}, {"aiueo", 47, "ｱ"}, {"iroha", 1, "ｲ"}, {"ganada", 15, "가"}, {"russianLower", 30, "аа"},
		{"upperLetter", 53, "AAA"}, {"thaiLetters", 3, "ค"}, {"hindiConsonants", 1, "अ"}, {"hindiVowels", 1, "क"},
		{"hebrew1", 15, "טו"}, {"hebrew1", 2024, "בכד"}, {"hebrew2", 23, "\u200fאת"}, {"chicago", 9, "***"}, {"chicago", 117, ""},
		{"thaiNumbers", 12, "๑๒"}, {"ideographDigital", 10, "一〇"}, {"taiwaneseDigital", 10, "一○"}, {"hex", 65536, ""},
		{"decimalEnclosedFullstop", 3, "⒊"}, {"decimalEnclosedCircle", 21, "21"}, {"decimalEnclosedCircleChinese", 11, "11"},
		{"ideographTraditional", 11, "11"}, {"ideographZodiac", 12, "亥"}, {"ideographZodiacTraditional", 11, "甲戌"},
		{"ideographEnclosedCircle", 3, "㈢"}, {"chineseCounting", 13, "十三"}, {"chineseCounting", 100, "一○○"},
		{"chineseCountingThousand", 10, "十"}, {"chineseCountingThousand", 1005, "一千〇五"}, {"chineseCountingThousand", 10005, "一万五"},
		{"chineseCountingThousand", 100000, "一十万"}, {"chineseCountingThousand", 1000000, ""},
		{"chineseLegalSimplified", 10005, "壹萬零伍"}, {"ideographLegalTraditional", 105, "壹佰零伍"},
		{"taiwaneseCountingThousand", 10005, "一萬零五"}, {"japaneseCounting", 3, "三"}, {"japaneseCounting", 1111, "千百十一"},
		{"japaneseLegal", 10, "壱拾"}, {"japaneseLegal", 100000000, "壱億"}, {"koreanCounting", 11, "십일"},
		{"koreanDigital", 1, "일"}, {"koreanDigital2", 10, "一零"}, {"japaneseDigitalTenThousand", 2, "二"},
		{"japaneseDigitalTenThousand", 10000, ""}, {"koreanLegal", 21, "스물하나"}, {"koreanLegal", 105, "백오"},
		{"thaiCounting", 21, "ยี่สิบเอ็ด"}, {"thaiCounting", 101, "หนึ่งร้อยเอ็ด"}, {"thaiCounting", 1, "หนึ่ง"}, {"vietnameseCounting", 105, "một trăm lẻ năm"}, {"vietnameseCounting", 25, "hai mươi lăm"},
		{"hindiCounting", 125, "एक सौ पच्चीस"}, {"numberInDash", 7, "- 7 -"}, {"bahtText", 7, "7"}, {"dollarText", 7, "7"},
	} {
		if got := formatNumber(c.n, c.format); got != c.want {
			t.Errorf("%s %d = %q, want %q", c.format, c.n, got, c.want)
		}
	}
	// Every format takes any number without failing.
	for _, f := range []string{"chineseCounting", "thaiCounting", "hindiCounting", "vietnameseCounting", "koreanLegal", "japaneseLegal", "hebrew1", "hebrew2", "arabicAbjad", "koreanCounting"} {
		for _, n := range []int{-1, 0, 1, 99, 100, 101, 1000, 9999, 10000, 999999, 1000000, 99999999, 2147483647} {
			formatNumber(n, f)
		}
	}
	if got := customFormat(7, "001, 002, 003, ..."); got != "007" {
		t.Error("custom", got)
	}
}
