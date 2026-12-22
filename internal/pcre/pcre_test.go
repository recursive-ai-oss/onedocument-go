package pcre

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestFind(t *testing.T) {
	for _, tt := range []struct {
		pattern, text string
		want          []int
	}{
		{`a.c`, "abc", []int{0, 3}},
		{`a.c`, "a\nc", nil},
		{`(?s)a.c`, "a\nc", []int{0, 3}},
		{`[[:alpha:]\d-]+`, " a-1 ", []int{1, 4}},
		{`[^[:^digit:]]`, "ab7", []int{2, 3}},
		{`[]a-]+`, "-]a", []int{0, 3}},
		{`[\Q]\E]`, "x]", []int{1, 2}},
		{`\Qa.b\E+`, "a.bbb", []int{0, 5}},
		{`((?:(\N|\2)+))`, "A\ncc", []int{0, 1, 0, 1, 0, 1}},
		{`x(a\Kb)y(?1)`, "xabyab", []int{5, 6, 1, 3}},
		{`a\N{2,}`, "abc\n", []int{0, 3}},
		{`.*\R`, "\r", []int{0, 1}},
		{`[zyxa-cb-e]+`, "fabcdexyzf", []int{1, 9}},
		{`x{,2}y`, "xxxy", []int{1, 4}},
		{`x{a}`, "x{a}", []int{0, 4}},
		{"(?x) a b \\  # comment\n c", "ab c", []int{0, 4}},
		{`a$`, "a\n", []int{0, 1}},
		{`a\z`, "a\n", nil},
		{`(?m)^b$`, "a\nb\nc", []int{2, 3}},
		{`a\Rb`, "a\r\nb", []int{0, 4}},
		{`\x41\x{42}\103\n`, "ABC\n", []int{0, 4}},
		{`(a*)*b`, "aab", []int{0, 3, 2, 2}},
		{`(a|ab)(c|bcd)(d*)$`, "abcd", []int{0, 4, 0, 1, 1, 4, 4, 4}},
		{`(?|(a)|(b))\1`, "bb", []int{0, 2, 0, 1}},
		{`(?<=ab|c)x`, "abx", []int{2, 3}},
		{`(?<=^a{1,3})x`, "aaax", []int{3, 4}},
		{`(?<=(a{1,3}))x`, "aaax", []int{3, 4, 0, 3}},
		{`(?<!ab{0,2})x`, "abbx cx", []int{6, 7}},
		{`(?<!a)x`, "ax bx", []int{4, 5}},
		{`(?=(a+))a*b\1`, "baaabac", []int{3, 6, 3, 4}},
		{`(?(?=a)ab|cd)`, "cd", []int{0, 2}},
		{`(?(DEFINE)(?<d>\d\d))(?&d):(?&d)`, "12:34", []int{0, 5, -1, -1}},
		{`^((.)(?:(?1)|.?)\2)$`, "abcba", []int{0, 5, 0, 5, 0, 1}},
		{`(?:(a)|b){2,3}+c`, "abac", []int{0, 4, 2, 3}},
		{`(?U)<.+>`, "<a><b>", []int{0, 3}},
		{`a(*FAIL)|b`, "ab", []int{1, 2}},
		{`\bfoo\b`, "a foo!", []int{2, 5}},
		{`[\p{Greek}]+`, "x αβ", []int{2, 4}},
	} {
		re, err := Compile(tt.pattern, false)
		if err != nil {
			t.Errorf("%s: %v", tt.pattern, err)
			continue
		}
		got, err := re.NewMatcher([]rune(tt.text)).Find(0, false)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("%s on %q = %v, %v, want %v", tt.pattern, tt.text, got, err, tt.want)
		}
	}
}

func TestBadPatterns(t *testing.T) {
	for _, pattern := range []string{
		"(", ")", "[a", `a\`, "*", "a|+", "^*", "a{2,1}", "a{65536}", "[z-a]", `\j`, `\2(a)`, `\k<x>`, "(?<a>)(?<a>)",
		"(?<=a+)", "(?<=a{1,256})", `(a)(?<=\1)`, "(*SKIP)", `\X`, "(?(2)a)", "(?(1)a|b|c)", "(?z)", `\p{Nope}`, "[[:nope:]]", "(?2)(a)",
	} {
		if _, err := Compile(pattern, false); !errors.Is(err, ErrSyntax) {
			t.Errorf("Compile(%q) = %v, want ErrSyntax", pattern, err)
		}
	}
}

// Each limit has an input that reaches it.
func TestLimits(t *testing.T) {
	for name, pattern := range map[string]string{
		"length":          strings.Repeat("a", maxPattern+1),
		"program size":    "(?:ab){65535}",
		"nested repeats":  "((?:){65535}){65535}",
		"repeated groups": "(?:(?:a|b){1000}){1000}",
	} {
		if _, err := Compile(pattern, false); !errors.Is(err, ErrLimit) {
			t.Errorf("%s: Compile = %v, want ErrLimit", name, err)
		}
	}
	for _, pattern := range []string{
		strings.Repeat("(", maxNesting+1) + strings.Repeat(")", maxNesting+1),
		strings.Repeat("()", maxGroups+1),
		"[" + strings.Repeat(`\d`, maxClassSets+2) + "]",
	} {
		if _, err := Compile(pattern, false); !errors.Is(err, ErrSyntax) {
			t.Errorf("Compile(%.20q...) = %v, want ErrSyntax", pattern, err)
		}
	}
	for name, tt := range map[string]struct{ pattern, text string }{
		"steps":     {`(a+)+$`, strings.Repeat("a", 40) + "!"},
		"recursion": {`(?R)`, "a"},
		"backtrack": {`(?:a|b)*c`, strings.Repeat("a", 600_000)},
	} {
		re, err := Compile(tt.pattern, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := re.NewMatcher([]rune(tt.text)).Find(0, false); !errors.Is(err, ErrLimit) {
			t.Errorf("%s: Find = %v, want ErrLimit", name, err)
		}
	}
}

func FuzzMatch(f *testing.F) {
	for _, s := range [][2]string{
		{`(a+)+$`, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa!"},
		{`(a|a)*b`, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		{`(a*)*(a*)*(a*)*c`, "aaaaaaaaaaaaaaaaaaaaaaaa"},
		{`^(\w+\s?)*$`, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa!"},
		{`(.*)(.*)(.*)(.*)(.*)x\5`, "abababababababababababab"},
		{`((?R)|a)*+(?R)?`, "aaaa"},
		{`(?i)(?<=ab|c)(?<n>x){2,}?(?(n)\k<n>|y)`, "abXXx"},
		{`(?x)[^[:alpha:]\p{L}]\Q*\E\G\K(?>a|b)(?!c)`, "1*a"},
		{`(?:(?=(a))\1){3}|(?(?!b)c|d)`, "aaab"},
	} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, pattern, text string) {
		if len(pattern) > 200 || len(text) > 200 {
			return
		}
		re, err := Compile(pattern, len(text)%2 == 0)
		if err != nil {
			if !errors.Is(err, ErrSyntax) && !errors.Is(err, ErrLimit) {
				t.Fatal(err)
			}
			return
		}
		runes := []rune(text)
		m := re.NewMatcher(runes)
		m.Steps = 100_000
		all, err := m.All(100)
		if err != nil && !errors.Is(err, ErrLimit) {
			t.Fatal(err)
		}
		for _, found := range all {
			for i := 0; i < len(found); i += 2 {
				if found[i] > found[i+1] || found[i+1] > len(runes) || (found[i] < 0) != (found[i+1] < 0) {
					t.Fatalf("%q on %q: bounds %v", pattern, text, found)
				}
			}
		}
	})
}
