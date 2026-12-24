package template_test

import (
	"bytes"
	"errors"
	"io"
	"iter"
	"slices"
	"strings"
	"sync"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/template"
)

func renderText(t testing.TB, src string, data any, opts ...template.Option) (string, error) {
	t.Helper()
	tpl, err := template.ParseText(src, opts...)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	_, err = tpl.Render(&b, data)
	return b.String(), err
}

func TestText(t *testing.T) {
	type Base struct{ City string }
	type person struct {
		*Base
		Name   string `template:"who"`
		hidden string
		Tags   iter.Seq[string]
	}
	data := map[string]any{
		"p":    person{Name: "Ada", hidden: "no", Tags: slices.Values([]string{"a", "b"})},
		"rows": []map[string]any{{"n": 1}, {"n": 2}},
		"rev7": 3,
	}
	for src, want := range map[string]string{
		"{{ p.who }}|{{ p.Name }}|{{ p.hidden }}|{{ p.city }}":                                  "Ada|||",
		"{{ p.tags }}|{% for x in p.tags %}{{ x }}{% endfor %}":                                 "a, b|ab",
		"{{ SUM(rows.n) }} {{ rev7 * 2 }} {{ rows.length }}":                                    "3 6 2",
		`{{ "say “hi”" }} {{ “q” }}`:                                                            "say “hi” q",
		"a\n  {%- if true -%}  \nb\n{% endif %}":                                                "a\nb",
		"{% for r in rows %}\n{% if loop.last %}\n{{ r.n }}\n{% endif %}\n{% endfor %}":         "2",
		"{% raw %}\n{{ a }}\n{% endraw %}":                                                      "{{ a }}",
		"{% for r in rows %}{% for r in rows %}{{ loop.parent.index }}{% endfor %}{% endfor %}": "1122",
		"{{ IFERROR(nope + 1, 9) }} {{ LET(a, 2, a * rev7) }}":                                  "9 6",
	} {
		got, err := renderText(t, src, data)
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", src, got, err, want)
		}
	}
}

func TestLimits(t *testing.T) {
	long := make([]int, 11)
	for _, c := range []struct {
		src string
		lim template.Limits
	}{
		{"{% for x in xs %}{% endfor %}", template.Limits{MaxRows: 10}},
		{"{% for x in xs %}{% endfor %}", template.Limits{MaxIterations: 10}},
		{"{% for x in xs %}12345{% endfor %}", template.Limits{MaxOutputCharacters: 20}},
		{"{% for x in xs %}\nline\n{% endfor %}", template.Limits{MaxOutputSize: 20}},
		{"{% if 1 %}{% if 1 %}{% endif %}{% endif %}", template.Limits{MaxBlockDepth: 1}},
		{"{% include 'a' %}", template.Limits{MaxBlockDepth: 5}},
		{"{{ " + strings.Repeat("1+", 100) + "1 }}", template.Limits{File: diag.Limits{MaxFormulaLength: 50}}},
	} {
		_, err := renderText(t, c.src, map[string]any{"xs": long},
			template.WithLimits(c.lim), template.WithIncludes(template.IncludeMap{"a": "{% include 'a' %}"}))
		if !errors.Is(err, diag.ErrLimit) {
			t.Errorf("%q %+v: %v", c.src, c.lim, err)
		}
	}
	// A sequence that never ends is stopped.
	endless := func(yield func(int) bool) {
		for yield(1) {
		}
	}
	_, err := renderText(t, "{% for x in xs %}{% endfor %}", map[string]any{"xs": iter.Seq[int](endless)},
		template.WithLimits(template.Limits{MaxRows: 100}))
	if !errors.Is(err, diag.ErrLimit) {
		t.Errorf("endless sequence: %v", err)
	}
}

// docx makes a document whose body is the given XML.
func docx(t testing.TB, body string) []byte {
	t.Helper()
	p := opc.New()
	main, err := p.Add("/word/document.xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml",
		[]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`+body+`</w:body></w:document>`))
	if err != nil {
		t.Fatal(err)
	}
	p.Relationships().Add("http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument", main)
	var b bytes.Buffer
	if _, err := p.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func body(t testing.TB, document []byte) string {
	t.Helper()
	p, err := opc.OpenBytes(document)
	if err != nil {
		t.Fatal(err)
	}
	data, err := p.MainPart().Data()
	if err != nil {
		t.Fatal(err)
	}
	_, s, _ := strings.Cut(string(data), "<w:body>")
	s, _, _ = strings.Cut(s, "</w:body>")
	return s
}

func para(text string) string { return "<w:p><w:r><w:t>" + text + "</w:t></w:r></w:p>" }
func cell(text string) string { return "<w:tc>" + para(text) + "</w:tc>" }

func TestDocument(t *testing.T) {
	data := map[string]any{"xs": []int{1, 2}, "yes": true, "name": "a<b\tc"}
	for name, c := range map[string]struct{ in, want string }{
		"split tag keeps the first run's format and unknown markup": {
			`<w:p x:a="1" xmlns:x="urn:x"><w:r><w:rPr><w:b/></w:rPr><w:t>{{ na</w:t></w:r><x:mark/><w:r><w:t>me }}</w:t></w:r></w:p>`,
			`<w:p x:a="1" xmlns:x="urn:x"><w:r><w:rPr><w:b/></w:rPr><w:t>a&lt;b</w:t><w:tab/><w:t>c</w:t></w:r><x:mark/></w:p>`,
		},
		"a row of tags and an inline block in a cell beside a row block": {
			"<w:tbl><w:tr>" + cell("{% if yes %}y{% endif %}") + cell("{% for x in xs %}{{ x }}") + cell("{% endfor %}") + "</w:tr></w:tbl>",
			"<w:tbl><w:tr>" + cell("y") + cell("1") + "<w:tc><w:p/></w:tc></w:tr><w:tr>" + cell("y") + cell("2") + "<w:tc><w:p/></w:tc></w:tr></w:tbl>",
		},
		"bookmarks of copies are renamed": {
			para("{% for x in xs %}") + `<w:p><w:bookmarkStart w:id="4" w:name="m"/><w:r><w:t>{{ x }}</w:t></w:r><w:bookmarkEnd w:id="4"/></w:p>` + para("{% endfor %}"),
			`<w:p><w:bookmarkStart w:id="4" w:name="m"/><w:r><w:t>1</w:t></w:r><w:bookmarkEnd w:id="4"/></w:p>` +
				`<w:p><w:bookmarkStart w:id="5" w:name="m_2"/><w:r><w:t>2</w:t></w:r><w:bookmarkEnd w:id="5"/></w:p>`,
		},
		"half a bookmark does not survive its other half": {
			`<w:p><w:r><w:t>{% if not %}</w:t></w:r><w:bookmarkStart w:id="1" w:name="m"/></w:p>` + para("{% endif %}") +
				`<w:p><w:r><w:t>z</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>`,
			`<w:p><w:r><w:t>z</w:t></w:r></w:p>`,
		},
	} {
		tpl, err := template.New(docx(t, c.in))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var out bytes.Buffer
		if _, err := tpl.Render(&out, data); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := body(t, out.Bytes()); got != c.want {
			t.Errorf("%s:\ngot  %s\nwant %s", name, got, c.want)
		}
	}
}

func TestConcurrentRenders(t *testing.T) {
	tpl, err := template.New(docx(t, para("{% for x in xs %}")+
		`<w:p><w:r><w:t>{{ x }} {{ RAND() }} {{ link("https://example.com/", "l") }}</w:t></w:r></w:p>`+
		para("{% endfor %}")+para("{% html h %}")+para("{% markdown m %}")))
	if err != nil {
		t.Fatal(err)
	}
	data := map[string]any{"xs": []int{1, 2, 3}, "h": "<ul><li>a</li></ul>", "m": "# t"}
	var first bytes.Buffer
	if _, err := tpl.Render(&first, data); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var out bytes.Buffer
			if _, err := tpl.Render(&out, data); err != nil || !bytes.Equal(out.Bytes(), first.Bytes()) {
				t.Errorf("a rendering differs: %v", err)
			}
		}()
	}
	wg.Wait()
}

// A paragraph of very many runs and tags must not take quadratic time to read.
func TestManyRuns(t *testing.T) {
	src := "<w:p>" + strings.Repeat("<w:r><w:t>{{ x }}{% if x %}.{% endif %}</w:t></w:r><w:proofErr/>", 20000) + "</w:p>"
	tpl, err := template.New(docx(t, src))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tpl.Render(&bytes.Buffer{}, map[string]any{"x": 1}); err != nil {
		t.Fatal(err)
	}
}

var seeds = []string{
	"{{ a.b }} {% for x in a %}{{ x }}{% else %}-{% endfor %}",
	"{% if a %}\n{% elif b %}\n{% else %}\n{% endif %}",
	"{%- raw -%}{{{% endraw %}{# c #}{{ \"}}\" }}{% include 'i' %}",
	"{% image a width=1in alt='x' %}{{ link(a, 'b') }}{% for x in a scope=table-row %}",
	"{{ LET(x, 1, MAP(a, LAMBDA(y, x + y))) }} {{ A1:B2 }} {{ ‘x’ }} {{",
}

func FuzzText(f *testing.F) {
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		renderText(t, src, map[string]any{"a": []int{1, 2}, "b": "s"}, smallLimits,
			template.WithIncludes(template.IncludeMap{"i": "{{ a }}"}))
	})
}

var smallLimits = template.WithLimits(template.Limits{MaxIterations: 1000, MaxOutputSize: 1 << 20, MaxOutputCharacters: 1 << 16})

func FuzzDocument(f *testing.F) {
	for _, s := range seeds {
		f.Add(para(s))
	}
	f.Add("<w:tbl><w:tr>" + cell("{% for x in a %}") + cell("{% endfor %}") + "</w:tr></w:tbl>")
	f.Add(`<w:p><w:pPr><w:sectPr/></w:pPr><w:r><w:t>{% for x in a scope=section %}{% html b %}{% endfor %}</w:t></w:r></w:p>`)
	f.Fuzz(func(t *testing.T, src string) {
		tpl, err := template.New(docx(t, src), smallLimits)
		if err != nil {
			return
		}
		tpl.Fields()
		tpl.Render(&bytes.Buffer{}, map[string]any{"a": []int{1, 2}, "b": "<p>x</p>"})
	})
}

// The expressions of one rendering are bounded together, not only one by one.
func TestMaxSteps(t *testing.T) {
	tm, err := template.ParseText("{% for i in SEQUENCE(100) %}{{ SUM(SEQUENCE(1000)) }}{% endfor %}",
		template.WithLimits(template.Limits{MaxSteps: 20_000}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = tm.Render(io.Discard, nil)
	var limit *diag.LimitError
	if !errors.As(err, &limit) || limit.Limit != "MaxSteps" {
		t.Fatal(err)
	}
}

// The pieces of a paragraph count against the output, however little each says.
func TestPiecesAreBounded(t *testing.T) {
	tm, err := template.ParseText("{% for i in SEQUENCE(1000) %}{% if i %}x{% endif %}{% endfor %}",
		template.WithLimits(template.Limits{MaxOutputSize: 32_000}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = tm.Render(io.Discard, nil)
	var limit *diag.LimitError
	if !errors.As(err, &limit) || limit.Limit != "MaxOutputSize" {
		t.Fatal(err)
	}
}
