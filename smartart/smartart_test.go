package smartart_test

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/smartart"
)

func box(s *smartart.Shape) [4]int {
	at := func(l layout.Length) int { return int((l + layout.Point/2) / layout.Point) }
	return [4]int{at(s.Box.X), at(s.Box.Y), at(s.Box.Width), at(s.Box.Height)}
}

func open(t testing.TB, p smartart.Parts) *smartart.Diagram {
	t.Helper()
	d, err := smartart.New(p)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Three boxes and two gaps of half a box share a row of 600 points, and text
// of 62 points is the largest that fits between the insets of a box 75 high.
func TestRow(t *testing.T) {
	d := open(t, parts(data("A", "B", "C"), rowLayout))
	shapes, err := d.Layout(layout.Pt(600), layout.Pt(300))
	if err != nil {
		t.Fatal(err)
	}
	want := [][4]int{{0, 113, 150, 75}, {225, 113, 150, 75}, {450, 113, 150, 75}}
	if len(shapes) != len(want) {
		t.Fatalf("%d shapes", len(shapes))
	}
	for i, s := range shapes {
		if box(s) != want[i] || s.Text() != string(rune('A'+i)) || s.FontSize != 62 || s.Geometry != "rect" {
			t.Errorf("shape %d: %v %q %v %q", i, box(s), s.Text(), s.FontSize, s.Geometry)
		}
	}
}

func texts(n smartart.Node) string {
	var out []string
	for _, k := range n.Children() {
		s := k.Text()
		if len(k.Children()) > 0 {
			s += "(" + texts(k) + ")"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestEdit(t *testing.T) {
	d := open(t, parts(data("A", "B", "C"), rowLayout))
	root := d.Root()
	b := root.Children()[1]
	if err := b.SetText("<Bee> & co"); err != nil {
		t.Fatal(err)
	}
	new, err := root.Insert(1, "D")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := new.Insert(0, "d"); err != nil {
		t.Fatal(err)
	}
	if err := root.Children()[3].Move(new, 9); err != nil {
		t.Fatal(err)
	}
	if got, want := texts(root), "A D(d C) <Bee> & co"; got != want {
		t.Fatalf("%q, want %q", got, want)
	}
	if err := new.Move(new.Children()[0], 0); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("moving under itself: %v", err)
	}
	if err := new.Remove(); err != nil {
		t.Fatal(err)
	}
	if !new.IsZero() || new.Remove() == nil {
		t.Error("a removed node is still there")
	}
	// What was written reads back as the same tree.
	again := open(t, parts(string(d.Data()), rowLayout))
	if got, want := texts(again.Root()), "A <Bee> & co"; got != want {
		t.Errorf("read back %q, want %q", got, want)
	}
}

func TestStaleDrawing(t *testing.T) {
	p := parts(data("A", "B"), rowLayout)
	p.Drawing = []byte(drawingOf("A", "old"))
	for _, tc := range []struct {
		mode   smartart.Regeneration
		source smartart.Source
		reason smartart.Reason
	}{
		{smartart.WhenMissingOrStale, smartart.LaidOut, smartart.Stale},
		{smartart.Always, smartart.LaidOut, smartart.Forced},
		{smartart.Never, smartart.StoredDrawing, ""},
	} {
		r, err := open(t, p).Shapes(layout.Pt(600), layout.Pt(300), smartart.WithRegeneration(tc.mode))
		if err != nil {
			t.Fatal(err)
		}
		if r.Source != tc.source || r.Reason != tc.reason || len(r.Shapes) != 2 {
			t.Errorf("mode %d: %v %q %d", tc.mode, r.Source, r.Reason, len(r.Shapes))
		}
	}
}

// Every algorithm, over trees of several sizes, gives finite shapes.
func TestAlgorithms(t *testing.T) {
	for _, alg := range []string{"lin", "snake", "cycle", "pyra", "composite", "hierChild", "hierRoot", "tx", "sp", "unknown"} {
		for n := range 6 {
			var names []string
			for i := range n {
				names = append(names, strconv.Itoa(i))
			}
			d := open(t, parts(data(names...), strings.Replace(rowLayout, `type="lin"`, `type="`+alg+`"`, 1)))
			shapes, err := d.Layout(layout.Pt(400), layout.Pt(200))
			if err != nil {
				t.Fatalf("%s of %d: %v", alg, n, err)
			}
			var got []string
			for _, s := range shapes {
				if text := s.Text(); text != "" {
					got = append(got, text)
				}
				if b := box(s); b[2] < 0 || b[3] < 0 || b[0] < -400 || b[0] > 800 {
					t.Errorf("%s of %d: box %v", alg, n, b)
				}
			}
			if !slices.Equal(got, names) {
				t.Errorf("%s of %d: texts %v", alg, n, got)
			}
		}
	}
}

func TestLimits(t *testing.T) {
	many := make([]string, 6000)
	for i := range many {
		many[i] = "x"
	}
	// Points: more than the data model may hold.
	if _, err := smartart.New(smartart.Parts{Data: []byte(data(make([]string, 20_000)...))}); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("points: %v", err)
	}
	// Depth: a chain of nodes.
	if _, err := smartart.New(smartart.Parts{Data: []byte(chain(100))}); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("depth: %v", err)
	}
	for name, p := range map[string]smartart.Parts{
		// More layout nodes than are made.
		"nodes": parts(data(many...), rowLayout),
		// A layout that walks the whole tree for every point.
		"steps": parts(data(many[:4000]...), definition(`<dgm:alg type="lin"/>`+
			`<dgm:forEach axis="ch"><dgm:forEach axis="root des"/></dgm:forEach>`)),
		// A forEach that calls itself on the same point.
		"recursion": parts(data("a"), definition(`<dgm:alg type="lin"/>`+
			`<dgm:forEach name="f" axis="self"><dgm:forEach ref="f"/></dgm:forEach>`)),
	} {
		_, err := open(t, p).Layout(layout.Pt(600), layout.Pt(300))
		if !errors.Is(err, diag.ErrLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func FuzzDefinition(f *testing.F) {
	f.Add([]byte(rowLayout))
	f.Add([]byte(definition(`<dgm:alg type="cycle"/><dgm:forEach axis="ch"><dgm:layoutNode><dgm:alg type="tx"/></dgm:layoutNode></dgm:forEach>`)))
	model := []byte(data("A", "B", "C"))
	f.Fuzz(func(t *testing.T, def []byte) {
		d := open(t, smartart.Parts{Data: model, Layout: def, Colors: def, Style: def, Drawing: def})
		d.Shapes(layout.Pt(600), layout.Pt(300))
		d.Layout(layout.Pt(600), layout.Pt(300))
	})
}

func FuzzData(f *testing.F) {
	f.Add([]byte(data("A", "B")))
	f.Add([]byte(chain(4)))
	f.Fuzz(func(t *testing.T, model []byte) {
		d, err := smartart.New(smartart.Parts{Data: model, Layout: []byte(rowLayout)})
		if err != nil {
			return
		}
		d.Layout(layout.Pt(600), layout.Pt(300))
		root := d.Root()
		if kids := root.Children(); len(kids) > 0 {
			kids[0].SetText("x")
			kids[len(kids)-1].Move(root, 0)
			kids[0].Remove()
		}
		root.Insert(0, "y")
		if _, err := smartart.New(smartart.Parts{Data: d.Data()}); err != nil && !errors.Is(err, diag.ErrLimit) {
			t.Fatalf("an edited model does not read: %v", err)
		}
		d.Layout(layout.Pt(600), layout.Pt(300))
	})
}
