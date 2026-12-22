package template_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/template"
)

// slides makes a presentation with a slide for each argument, which holds a
// text box for each of its texts.
func slides(t testing.TB, decks ...[]string) []byte {
	p, err := presentation.New()
	if err != nil {
		t.Fatal(err)
	}
	for _, texts := range decks {
		s, err := p.AddSlide(p.Layout("Blank"))
		if err != nil {
			t.Fatal(err)
		}
		for i, text := range texts {
			if _, err := s.AddTextBox(presentation.Rect{X: 100, Y: drawing.EMU(i) * 1000000, Width: 2000000, Height: 1000000}, text); err != nil {
				t.Fatal(err)
			}
		}
	}
	var buf bytes.Buffer
	if _, err := p.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// told lists the text of the shapes of each slide and of its notes.
func told(t testing.TB, file []byte) string {
	p, err := presentation.OpenBytes(file)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for s := range p.Slides() {
		var shapes []string
		ids := map[uint32]bool{}
		for sh := range s.Shapes() {
			if ids[sh.ID()] {
				t.Error("two shapes have the id", sh.ID())
			}
			ids[sh.ID()] = true
			shapes = append(shapes, strings.ReplaceAll(sh.Text(), "\n", "/"))
		}
		line := strings.Join(shapes, ",")
		if n := s.NotesText(); n != "" {
			line += " (" + n + ")"
		}
		out = append(out, "["+line+"]")
	}
	return strings.Join(out, "")
}

func renderDeck(t testing.TB, file []byte, data any, opts ...template.Option) (string, *template.Report, error) {
	tm, err := template.New(file, opts...)
	if err != nil {
		return "", nil, err
	}
	var out, again bytes.Buffer
	report, err := tm.Render(&out, data)
	if err != nil {
		return "", nil, err
	}
	if _, ok := data.(*fakeRows); !ok {
		if _, err := tm.Render(&again, data); err != nil || !bytes.Equal(out.Bytes(), again.Bytes()) {
			t.Error("a second rendering differs", err)
		}
	}
	return told(t, out.Bytes()), report, nil
}

func TestPresentation(t *testing.T) {
	for _, c := range []struct {
		name   string
		slides [][]string
		want   string
		codes  string
	}{
		{"value", [][]string{{"Hi {{ items.length }}"}}, "[Hi 2]", "[]"},
		{"paragraphs", [][]string{{"top\n{% for i in items %}\n{{ i.name }}\n{% endfor %}"}}, "[top/Pen/Ink]", "[]"},
		{"shapes", [][]string{{"{% for i in items %}{{ i.name }}", "{{ i.qty }}{% endfor %}"}}, "[Pen,2,Ink,5]", "[]"},
		{"slides", [][]string{{"a"}, {"{% for i in items %}{{ i.name }}"}, {"{{ i.qty }}{% endfor %}"}, {"z"}},
			"[a][Pen][2][Ink][5][z]", "[]"},
		{"no slides", [][]string{{"{% for i in none scope=slide %}x{% endfor %}"}, {"z"}}, "[z]", "[]"},
		{"false shape", [][]string{{"{% if false %}x{% endif %}", "y"}}, "[y]", "[]"},
		{"scope", [][]string{{"{% for i in items scope=sheet %}{{ i.qty }}{% endfor %}"}}, "[25]",
			"[pptx.template-scope-unsupported]"},
		{"inline", [][]string{{"{% for i in items scope=inline %}{{ i.name }}"}, {"lost{% endfor %}"}}, "[PenInk][]",
			"[pptx.template-orphan-unit]"},
	} {
		got, report, err := renderDeck(t, slides(t, c.slides...), map[string]any{"items": stock["items"], "none": []int{}})
		if err != nil {
			t.Error(c.name, err)
			continue
		}
		var codes []string
		for _, d := range report.Defects {
			codes = append(codes, d.Code)
		}
		if got != c.want || fmt.Sprint(codes) != c.codes {
			t.Errorf("%s: %s %v, want %s %s", c.name, got, codes, c.want, c.codes)
		}
	}
}

func TestPresentationNotes(t *testing.T) {
	p, err := presentation.OpenBytes(slides(t, []string{"{% for i in items scope=slide %}{{ i.name }}{% endfor %}"}))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Slide(0).SetNotesText("about {{ i.name }}"); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := p.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	got, _, err := renderDeck(t, buf.Bytes(), stock)
	if err != nil || got != "[Pen (about Pen)][Ink (about Ink)]" {
		t.Error(got, err)
	}
}

// fakeRows stands for *sql.Rows.
type fakeRows struct {
	rows [][]any
	at   int
	err  error
}

func (r *fakeRows) Columns() ([]string, error) { return []string{"Name", "Qty"}, nil }
func (r *fakeRows) Next() bool                 { r.at++; return r.at <= len(r.rows) }
func (r *fakeRows) Err() error                 { return r.err }
func (r *fakeRows) Scan(dest ...any) error {
	for i, d := range dest {
		*d.(*any) = r.rows[r.at-1][i]
	}
	return nil
}

func TestRows(t *testing.T) {
	file := slides(t, []string{"{% for i in items %}{{ i.name }}={{ i.qty }};{% endfor %}"})
	rows := &fakeRows{rows: [][]any{{[]byte("Pen"), int64(2)}, {"Ink", nil}}}
	tm, err := template.New(file)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := tm.Render(&out, map[string]any{"items": rows}); err != nil {
		t.Fatal(err)
	}
	if got := told(t, out.Bytes()); got != "[Pen=2;Ink=;]" {
		t.Error(got)
	}
	broken := errors.New("connection lost")
	if _, err := tm.Render(&out, map[string]any{"items": &fakeRows{err: broken}}); !errors.Is(err, broken) {
		t.Error(err)
	}
	tm, err = template.New(file, template.WithLimits(template.Limits{MaxRows: 1}))
	if err != nil {
		t.Fatal(err)
	}
	rows.at = 0
	if _, err := tm.Render(&out, map[string]any{"items": rows}); !errors.Is(err, diag.ErrLimit) {
		t.Error(err)
	}
}

func FuzzPresentation(f *testing.F) {
	f.Add("{% for x in xs %}{{ x }}", "{% endfor %}")
	f.Add("{% for x in xs scope=slide %}", "{% else %}{% endfor %}")
	f.Add("{% if xs scope=inline %}", "{% image x %}{% endif %}")
	f.Fuzz(func(t *testing.T, a, b string) {
		if len(a)+len(b) > 1000 {
			return
		}
		p, err := presentation.New()
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{a, b} {
			s, err := p.AddSlide(p.Layout("Blank"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.AddTextBox(presentation.Rect{Width: 100, Height: 100}, text); err != nil {
				return
			}
		}
		var buf, out bytes.Buffer
		if _, err := p.WriteTo(&buf); err != nil {
			return
		}
		tm, err := template.New(buf.Bytes(), template.WithLimits(template.Limits{MaxIterations: 20}))
		if err != nil {
			return
		}
		if _, err := tm.Render(&out, map[string]any{"xs": []int{1, 2, 3}}); err == nil {
			if _, err := presentation.OpenBytes(out.Bytes()); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func ExampleNew_presentation() {
	p, _ := presentation.New()
	s, _ := p.AddSlide(p.Layout("Blank"))
	s.AddTextBox(presentation.Rect{Width: 2000000, Height: 500000}, "{% for i in items scope=slide %}{{ i.name }}{% endfor %}")
	var file, out bytes.Buffer
	p.WriteTo(&file)

	t, err := template.New(file.Bytes())
	if err != nil {
		fmt.Println(err)
		return
	}
	if _, err := t.Render(&out, stock); err != nil {
		fmt.Println(err)
		return
	}
	p, _ = presentation.OpenBytes(out.Bytes())
	for s := range p.Slides() {
		for sh := range s.Shapes() {
			fmt.Println(s.Index()+1, sh.Text())
		}
	}
	// Output:
	// 1 Pen
	// 2 Ink
}
