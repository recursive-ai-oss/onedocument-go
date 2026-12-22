package presentation

import (
	"bytes"
	"io"
	"testing"

	"recursiveai.org/go/onedocument/diag"
)

// FuzzOpen opens a presentation and resolves and edits everything in it.
func FuzzOpen(f *testing.F) {
	p, err := New()
	if err != nil {
		f.Fatal(err)
	}
	s, _ := p.AddSlide(p.Layout("Title and Content"))
	s.SetNotesText("notes")
	s.AddComment(Comment{Author: "a", Text: "c"})
	s.SetFooters(Footers{ShowSlideNumber: true, ShowFooter: true, Footer: "f"})
	p.AddSection("one", s)
	tb, _ := s.AddTable(3, 3, Rect{0, 0, 900, 900})
	if t, ok := tb.Table(); ok {
		t.Merge(0, 0, 2, 2)
	}
	s.AddShape("rect", Rect{0, 0, 1, 1})
	for _, write := range []func(io.Writer) (int64, error){p.WriteTo, p.Package().WriteFlatTo} {
		var b bytes.Buffer
		if _, err := write(&b); err != nil {
			f.Fatal(err)
		}
		f.Add(b.Bytes())
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := OpenBytes(data, WithLimits(diag.Limits{MaxTotalSize: 1 << 24, MaxPartSize: 1 << 22, MaxParts: 500, MaxXMLNodes: 1 << 16}))
		if err != nil {
			return
		}
		walk := func(s Surface) {
			s.ColorMap()
			s.Name()
			for sh := range s.base().AllShapes() {
				sh.Chain()
				sh.Text()
				sh.Link()
			}
			r := s.base().Resolve()
			r.Background()
			for sh := range s.base().AllShapes() {
				r.Shape(sh)
				r.Text(sh)
				if t, ok := sh.Table(); ok {
					if c := t.Cell(0, 0); c != nil {
						r.CellText(c)
					}
				}
			}
			for range s.base().Hyperlinks() {
			}
		}
		for m := range p.Masters() {
			walk(m)
			for l := range m.Layouts() {
				walk(l)
			}
		}
		for s := range p.Slides() {
			walk(s)
			if n := s.Notes(); n != nil {
				walk(n)
			}
			s.Comments()
			s.Footers()
			s.Section()
		}
		p.ExtractText()
		// Edits may be refused, but must not panic.
		if s := p.Slide(0); s != nil {
			s.SetNotesText("x")
			s.SetFooters(Footers{ShowDate: true, ShowSlideNumber: true})
			s.AddComment(Comment{Author: "b"})
			s.AddTextBox(Rect{0, 0, 1, 1}, "t")
			s.AddPicture([]byte("GIF89a"), Rect{0, 0, 1, 1})
			for sh := range s.AllShapes() {
				sh.SetBounds(Rect{1, 1, 1, 1})
				sh.SetText("a\nb")
				if t, ok := sh.Table(); ok {
					t.Merge(0, 0, 2, 2)
					t.InsertRow(1)
					t.InsertColumn(0)
					t.RemoveRow(0)
					t.RemoveColumn(1)
				}
			}
			for sh := range s.Shapes() {
				sh.Remove()
			}
			if c, err := p.CopySlide(s); err == nil {
				p.MoveSlide(c, 0)
				p.AddSection("s", c)
			}
			if q, err := New(); err == nil {
				q.ImportSlide(s, nil)
			}
			if l := s.Layout(); l != nil {
				p.AddSlide(l)
			}
			p.RemoveSlide(s)
		}
		p.WriteTo(io.Discard)
	})
}
