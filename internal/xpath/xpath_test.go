package xpath

import (
	"strings"
	"testing"
)

const sample = `<?xml version="1.0"?><r xmlns:x="urn:x" xml:lang="en-GB">
<i id="a" n="1">one</i><i id="b" n="2">two</i><i id="c" n="3">t<![CDATA[hr]]>ee</i>
<!--note--><?pi data?><x:j x:k="v">9</x:j><g><i>4</i></g></r>`

// Each expression selects the string-values joined by commas.
func TestSelect(t *testing.T) {
	d, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	for expr, want := range map[string]string{
		"/r/i":                                 "one,two,three",
		"//i":                                  "one,two,three,4",
		"//i[2]":                               "two",
		"(//i)[last()]":                        "4",
		"//i[position()<3]":                    "one,two,4",
		"//i[@n>1 and @n!=3]":                  "two",
		"//i[.='two']/@id":                     "b",
		"//@id[2=1] | //g/i":                   "4",
		"//i[@id='c']/preceding-sibling::i[1]": "two",
		"//i[1]/following-sibling::*[1]":       "two",
		"//g/ancestor::*/@xml:lang":            "en-GB",
		"//g/preceding::i[1]":                  "three",
		"//i[1]/following::i[last()]":          "4",
		"//x:j":                                "9",
		"//x:*/@x:k":                           "v",
		"//comment()":                          "note",
		"//processing-instruction('pi')":       "data",
		"//i[contains(., 'o')]":                "one,two",
		"//i[starts-with(.,'t') and string-length()=5]":                      "three",
		"//*[name()='x:j' and namespace-uri()='urn:x' and local-name()='j']": "9",
		"//i[substring(.,2,1)='w']":                                          "two",
		"//i[translate(.,'ow','0')='t0']":                                    "two",
		"/r[sum(i/@n)=6 and count(i)=3]/i[1]":                                "one",
		"/r[lang('en')]/i[number(@n) mod 2 = 0]":                             "two",
		"/r/i[concat(@id,'-',-(-@n))='b-2']":                                 "two",
		"/r/i[round(2.5)]/.. /i[floor(1.9)]":                                 "one",
		"//i[not(normalize-space(' a  b ')!='a b')][1][substring-before(.,'n')='o' or substring-after(.,'fo')='']": "one,4",
		"//nothing": "",
	} {
		got, err := d.Select(expr, func(int) {})
		if err != nil {
			t.Errorf("%s: %v", expr, err)
			continue
		}
		if s := strings.Join(got, ","); s != want {
			t.Errorf("%s = %q, want %q", expr, s, want)
		}
	}
	for _, expr := range []string{"", "count(//i)", "//i[", "//q:j", "$v", "nope()", "//i]", "'a'", "namespace::*",
		strings.Repeat("(", 100) + "/" + strings.Repeat(")", 100), strings.Repeat("1+", 3000) + "1"} {
		if got, err := d.Select(expr, func(int) {}); err == nil {
			t.Errorf("%q selected %q", expr, got)
		}
	}
}

func TestLimits(t *testing.T) {
	d, err := Parse([]byte("<r>" + strings.Repeat("<a>x</a>", 200) + "</r>"))
	if err != nil {
		t.Fatal(err)
	}
	// Work is reported as it is done, so the caller can stop it.
	work := 0
	stopped := func() (stop bool) {
		defer func() { stop = recover() != nil }()
		_, _ = d.Select("//a[//a[//a]]", func(n int) {
			if work += n; work > 100_000 {
				panic("enough")
			}
		})
		return false
	}()
	if !stopped {
		t.Error("the evaluation was not stopped")
	}
	long := "'" + strings.Repeat("y", 10000) + "'"
	if _, err := d.Select("/r[concat("+strings.TrimSuffix(strings.Repeat(long+",", 3), ",")+")]", func(int) {}); err != nil {
		t.Error(err)
	}
	grow := "concat(" + strings.Repeat("string(/),", 6000) + "'')"
	big, err := Parse([]byte("<r>" + strings.Repeat("z", 1000) + "</r>"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := big.Select("/r["+grow+"]", func(int) {}); err != errTooLong {
		t.Error("a long string:", err)
	}
	if _, err := Parse([]byte(`<!DOCTYPE r [<!ENTITY a "b">]><r>&a;</r>`)); err == nil {
		t.Error("a document type declaration was read")
	}
	if _, err := Parse([]byte(strings.Repeat("<a>", 100000))); err == nil {
		t.Error("deep nesting was read")
	}
}

func FuzzSelect(f *testing.F) {
	f.Add(sample, "//i[@n>1]/preceding::*[last()] | //@*")
	f.Add("<a/>", "substring(concat(name(),'x'),0 div 0, -1)")
	f.Add("<a><b/></a>", "(//b)[1]/ancestor-or-self::node()[2]")
	f.Fuzz(func(t *testing.T, doc, expr string) {
		if len(doc) > 1<<12 || len(expr) > 1<<10 {
			return
		}
		d, err := Parse([]byte(doc))
		if err != nil {
			return
		}
		defer func() {
			if r := recover(); r != nil && r != "enough" {
				panic(r)
			}
		}()
		work := 0
		got, err := d.Select(expr, func(n int) {
			if work += n; work > 100_000 {
				panic("enough")
			}
		})
		if err != nil && got != nil {
			t.Fatal("a result with an error")
		}
	})
}
