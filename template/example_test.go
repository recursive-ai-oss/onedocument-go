package template_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/template"
)

type Item struct {
	Name  string
	Price float64
	Qty   int
}

var order = map[string]any{
	"customer": "Ada",
	"items":    []Item{{"Pen", 1.5, 2}, {"Ink", 4, 1}},
}

func ExampleParseText() {
	t, err := template.ParseText(`Dear {{ customer }},
{% for i in items %}
{{ loop.index }}. {{ i.name }}: {{ TEXT(i.price * i.qty, "0.00") }}
{% endfor %}
Total {{ SUM(items.price * items.qty) }}`)
	if err != nil {
		fmt.Println(err)
		return
	}
	if _, err := t.Render(os.Stdout, order); err != nil {
		fmt.Println(err)
	}
	// Output:
	// Dear Ada,
	// 1. Pen: 3.00
	// 2. Ink: 4.00
	// Total 7
}

// letter makes a small template document.
func letter(lines ...string) []byte {
	d := document.New()
	body, _ := d.Body()
	first, _ := body.Paragraph(0)
	first.AddRun(lines[0])
	for _, l := range lines[1:] {
		body.AddParagraph(l)
	}
	var b bytes.Buffer
	d.WriteTo(&b)
	return b.Bytes()
}

// text reads the text of a rendered document.
func text(b []byte) string {
	d, err := document.OpenBytes(b)
	if err != nil {
		return err.Error()
	}
	body, _ := d.Body()
	return body.Text()
}

func ExampleNew() {
	t, err := template.New(letter("Dear {{ customer }},", "{% for i in items %}", "{{ i.name }} x {{ i.qty }}", "{% endfor %}"))
	if err != nil {
		fmt.Println(err)
		return
	}
	var out bytes.Buffer
	if _, err := t.Render(&out, order); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(text(out.Bytes()))
	// Output:
	// Dear Ada,
	// Pen x 2
	// Ink x 1
}

func ExampleTemplate_Fields() {
	t, _ := template.ParseText("{% for i in order.items %}{{ i.qty * rate }}{% endfor %}")
	fmt.Println(t.Fields())
	// Output: [order.items order.items.qty rate]
}

func ExampleTemplate_Defects() {
	t, _ := template.ParseText("{{ SHOUT(name) }}")
	for _, d := range t.Defects() {
		fmt.Println(d.Code, d.Severity)
	}
	// Output: template.unknown-function dropped
}

func ExampleParseError() {
	_, err := template.ParseText("Hello {% nope %}\n{% endif %}")
	var pe *template.ParseError
	if errors.As(err, &pe) {
		for _, d := range pe.Defects {
			fmt.Println(d.Code, d.Location.Offset)
		}
	}
	// Output:
	// template.unknown-tag 6
	// template.unexpected-tag 0
}

func ExampleStrict() {
	t, _ := template.ParseText("{{ nobody }}", template.Strict())
	_, err := t.Render(os.Stdout, nil)
	fmt.Println(errors.Is(err, diag.ErrInvalid))
	// Output: true
}

func ExampleTemplate_Render() {
	t, _ := template.ParseText("Hello {{ who }}!")
	report, _ := t.Render(os.Stdout, nil)
	fmt.Println()
	fmt.Println(report.Defects[0].Code)
	// Output:
	// Hello !
	// template.missing-data
}

func ExampleXML() {
	data, _ := template.XML([]byte(`<order code="007"><total>12.5</total></order>`))
	t, _ := template.ParseText("{{ code }}: {{ total * 2 }}")
	t.Render(os.Stdout, data)
	// Output: 007: 25
}

func ExampleWithIncludes() {
	t, _ := template.ParseText("{% include 'sign' %}", template.WithIncludes(template.IncludeMap{"sign": "Yours, {{ name }}"}))
	t.Render(os.Stdout, map[string]string{"name": "Ada"})
	// Output: Yours, Ada
}

func ExampleWithFunctions() {
	double := calc.Function{Name: "DOUBLE", MinArgs: 1, MaxArgs: 1, Eval: func(_ *calc.Call, args []calc.Value) calc.Value {
		f, code := calc.ToNumber(args[0], calc.NumberContext{})
		if code != 0 {
			return calc.ErrorValue(code)
		}
		return calc.NumberValue(2 * f)
	}}
	functions := calc.NewRegistry()
	functions.Register(double)
	t, _ := template.ParseText("{{ DOUBLE(21) }}", template.WithFunctions(functions))
	t.Render(os.Stdout, nil)
	// Output: 42
}

func ExampleWithDelimiters() {
	t, _ := template.ParseText("<< x >> {{ x }}", template.WithDelimiters(template.Delimiters{
		ExpressionOpen: "<<", ExpressionClose: ">>", BlockOpen: "<%", BlockClose: "%>", CommentOpen: "<#", CommentClose: "#>",
	}))
	t.Render(os.Stdout, map[string]int{"x": 1})
	// Output: 1 {{ x }}
}

func ExampleWithLimits() {
	t, _ := template.ParseText("{% for n in SEQUENCE(100) %}.{% endfor %}", template.WithLimits(template.Limits{MaxIterations: 10}))
	_, err := t.Render(os.Stdout, nil)
	fmt.Println(errors.Is(err, diag.ErrLimit))
	// Output: true
}

func ExampleWithClock() {
	now := time.Date(2024, 3, 9, 13, 5, 0, 0, time.UTC)
	t, _ := template.ParseText(`{{ TEXT(TODAY(), "yyyy-mm-dd") }}`, template.WithClock(func() time.Time { return now }))
	t.Render(os.Stdout, nil)
	// Output: 2024-03-09
}

func ExampleWithRandomSeed() {
	render := func(seed uint64) string {
		t, _ := template.ParseText("{{ RANDBETWEEN(1, 1000000) }}", template.WithRandomSeed(seed))
		var b strings.Builder
		t.Render(&b, nil)
		return b.String()
	}
	first, again, other := render(7), render(7), render(8)
	fmt.Println(first == again, first == other)
	// Output: true false
}

func ExampleWithOutputFormat() {
	d := document.New()
	d.SetFormat(format.DOTX)
	var tpl, out bytes.Buffer
	d.WriteTo(&tpl)
	t, _ := template.New(tpl.Bytes(), template.WithOutputFormat(format.DOCX))
	t.Render(&out, nil)
	made, _ := document.OpenBytes(out.Bytes())
	fmt.Println(made.Format())
	// Output: docx
}

func ExampleOpen() {
	f, _ := os.CreateTemp("", "*.docx")
	defer os.Remove(f.Name())
	f.Write(letter("{{ customer }}"))
	f.Close()
	t, err := template.Open(f.Name())
	if err != nil {
		fmt.Println(err)
		return
	}
	// Rendering over the template's own file replaces it only on success.
	if _, err := t.RenderFile(f.Name(), order); err != nil {
		fmt.Println(err)
		return
	}
	b, _ := os.ReadFile(f.Name())
	fmt.Println(text(b))
	// Output: Ada
}
