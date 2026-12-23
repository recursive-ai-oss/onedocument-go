package pptbin_test

import (
	"errors"
	"os"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/pptbin"
	"recursiveai.org/go/onedocument/presentation"
)

func read(t *testing.T, b []byte, opts ...pptbin.Option) (*presentation.Presentation, *diag.LossReport) {
	t.Helper()
	p, loss, err := pptbin.ReadBytes(b, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return p, loss
}

// parts returns all the XML of the converted package.
func parts(t *testing.T, p *presentation.Presentation) string {
	t.Helper()
	var all strings.Builder
	for part := range p.Package().Parts() {
		d, err := part.Data()
		if err != nil {
			t.Fatal(err)
		}
		all.Write(d)
		rels, err := part.Relationships()
		if err != nil {
			t.Fatal(err)
		}
		for r := range rels.All() {
			if r.External {
				// Addresses are escaped when the relationships are written.
				all.WriteString("\n" + strings.NewReplacer("<", "&lt;", ">", "&gt;").Replace(r.Target))
			}
		}
	}
	return all.String()
}

func slideText(t *testing.T, p *presentation.Presentation) []string {
	t.Helper()
	var out []string
	for s := range p.Slides() {
		if err := s.Load(); err != nil {
			t.Fatal(err)
		}
		var texts []string
		for sh := range s.Shapes() {
			texts = append(texts, sh.Text())
		}
		out = append(out, strings.Join(texts, "|"))
	}
	return out
}

func TestSlidesAndText(t *testing.T) {
	bold := join(words(1), shorts(1))
	d := deck{slides: [][]byte{
		drawing(shape{kind: 202, id: 2, anchor: [4]int{576, 576, 2880, 1152}, text: textRecords(4, "Héllo\rworld", bold)}.bytes()),
		drawing(textBox(2, "second")),
	}}
	p, loss := read(t, d.bytes())
	if got := slideText(t, p); strings.Join(got, "/") != "Héllo\nworld/second" {
		t.Errorf("text %q", got)
	}
	if !loss.Lossless() {
		t.Errorf("losses %v", loss.Losses())
	}
	if size := p.SlideSize(); size.CX != 9144000 || size.CY != 6858000 {
		t.Errorf("size %v", size)
	}
	if x := parts(t, p); !strings.Contains(x, `b="1"`) || !strings.Contains(x, `<a:off x="914400" y="914400"/><a:ext cx="3657600" cy="914400"/>`) {
		t.Error("the run is not bold or the box is not where the file has it")
	}
	f, err := pptbin.OpenBytes(d.bytes())
	if err != nil {
		t.Fatal(err)
	}
	if text, err := f.ExtractText(); err != nil || text != "Héllo\nworld\nsecond" {
		t.Errorf("extracted %q, %v", text, err)
	}
	if n := len(f.Slides()); n != 2 || len(f.UserEdits()) != 1 || f.Fonts()[0] != "Arial" {
		t.Errorf("file layer: %d slides, %d edits, fonts %q", n, len(f.UserEdits()), f.Fonts())
	}
}

func TestOutlineText(t *testing.T) {
	ref := shape{kind: 1, id: 2, anchor: [4]int{0, 0, 576, 576}, text: atom(0x0F9E, words(0))}
	d := deck{slides: [][]byte{drawing(ref.bytes())}, outline: textRecords(1, "from the list", nil)}
	p, _ := read(t, d.bytes())
	if got := slideText(t, p); got[0] != "from the list" {
		t.Errorf("text %q", got)
	}
}

// Values from the file cannot add markup, and a link cannot run a script.
func TestHostileValues(t *testing.T) {
	const evil = `"><evil a="`
	link := func(id uint32, target string) []byte {
		return container(0x0FD7, atom(0x0FD3, words(id)), rec(0x0FBA, 1, 0, wide(target)))
	}
	click := func(id uint32) []byte {
		return container(0x0FF2, atom(0x0FF3, words(0, id), []byte{4, 0, 0, 0, 8, 0, 0, 0}))
	}
	var shapes [][]byte
	for i := range 4 {
		shapes = append(shapes, shape{kind: 1, id: 2 + i, anchor: [4]int{0, 0, 576, 576}, client: click(uint32(1 + i)),
			props: []property{{id: 0x380, data: wide(evil)}, {id: 0x381, data: wide(evil)}},
			text:  textRecords(4, evil+"]]>\x01", nil)}.bytes())
	}
	d := deck{slides: [][]byte{drawing(shapes...)}, extra: container(0x0409,
		link(1, "javascript:alert(1)"), link(2, " \tVbScRiPt:x"), link(3, "data:text/html,x"), link(4, "https://example.org/"+evil))}
	p, loss := read(t, d.bytes())
	x := parts(t, p)
	for _, bad := range []string{"<evil", "javascript", "VbScRiPt", "data:", "\x01"} {
		if strings.Contains(x, bad) {
			t.Errorf("the package holds %q", bad)
		}
	}
	if !strings.Contains(x, "https://example.org/") {
		t.Error("the allowed link is gone")
	}
	if len(loss.Losses()) == 0 {
		t.Error("dropped links are not reported")
	}
	// Every part still parses.
	if got := slideText(t, p); !strings.HasPrefix(got[0], evil) {
		t.Errorf("text %q", got)
	}
}

func TestTable(t *testing.T) {
	cell := func(id, x, y int, text string) []byte {
		return shape{kind: 1, id: id, flags: 2, anchor: [4]int{x, y, x + 576, y + 288}, text: textRecords(4, text, nil)}.bytes()
	}
	// The cells carry client anchors in the group's space, which is the
	// anchor of the group.
	group := container(0xF003,
		container(0xF004, rec(0xF009, 0, 1, words(0, 0, 1152, 576)), rec(0xF00A, 0, 2, words(2, 0x201)),
			rec(0xF122, 1, 3, shorts(0x39F), words(1)), atom(0xF010, shorts(0, 0, 1152, 576))),
		cell(3, 0, 0, "a"), cell(4, 576, 0, "b"), cell(5, 0, 288, "c"), cell(6, 576, 288, "d"))
	p, loss := read(t, deck{slides: [][]byte{drawing(group)}}.bytes())
	x := parts(t, p)
	if strings.Count(x, "<a:tc>") != 4 || strings.Count(x, "<a:gridCol ") != 2 || !loss.Lossless() {
		t.Errorf("not a table of two by two: %v", loss.Losses())
	}
}

func TestDamage(t *testing.T) {
	d := deck{slides: [][]byte{drawing(textBox(2, "kept"))}}
	document, user := d.streams()

	t.Run("no current user", func(t *testing.T) {
		p, _ := read(t, compound(document))
		if got := slideText(t, p); got[0] != "kept" || len(p.Defects()) == 0 {
			t.Errorf("text %q, defects %v", got, p.Defects())
		}
	})
	t.Run("wrong offset", func(t *testing.T) {
		bad := append([]byte(nil), user...)
		le.PutUint32(bad[16:], 4)
		p, _ := read(t, compound(document, bad))
		if len(p.Defects()) == 0 {
			t.Error("no defect")
		}
	})
	t.Run("looping edits", func(t *testing.T) {
		bad := append([]byte(nil), document...)
		at := le.Uint32(user[16:])
		le.PutUint32(bad[at+16:], at)
		p, _ := read(t, compound(bad, user))
		if len(p.Defects()) == 0 {
			t.Error("no defect")
		}
	})
	t.Run("nothing there", func(t *testing.T) {
		_, _, err := pptbin.ReadBytes(compound(make([]byte, 64), user))
		if !errors.Is(err, diag.ErrFormat) {
			t.Errorf("error %v", err)
		}
	})
	t.Run("style counts past the text", func(t *testing.T) {
		text := join(atom(0x0F9F, words(4)), atom(0x0FA0, wide("abc")), atom(0x0FA1, words(0x7FFFFFFF), shorts(0), words(0), words(0x7FFFFFFF), words(0)))
		p, _ := read(t, deck{slides: [][]byte{drawing(shape{kind: 202, id: 2, anchor: [4]int{0, 0, 576, 576}, text: text}.bytes())}}.bytes())
		if got := slideText(t, p); got[0] != "abc" || len(p.Defects()) == 0 {
			t.Errorf("text %q, defects %v", got, p.Defects())
		}
	})
}

func TestDeepGroups(t *testing.T) {
	inner := textBox(2, "deep")
	for range 500 {
		inner = container(0xF003, container(0xF004, rec(0xF00A, 0, 2, words(3, 0x201))), inner)
	}
	_, loss := read(t, deck{slides: [][]byte{drawing(inner)}}.bytes())
	if loss.Lossless() {
		t.Error("shapes left out are not reported")
	}
}

func TestLimits(t *testing.T) {
	big := deck{slides: [][]byte{drawing(textBox(2, strings.Repeat("x", 3000)))}}.bytes()
	shared := []byte{}
	for i := range 200 {
		shared = append(shared, shape{kind: 1, id: 2 + i, anchor: [4]int{0, 0, 576, 576}, text: atom(0x0F9E, words(0))}.bytes()...)
	}
	// One text shown many times counts each time against what is written.
	repeated := deck{slides: [][]byte{drawing(shared)}, outline: textRecords(1, strings.Repeat("x", 3000), nil)}.bytes()
	for name, c := range map[string]struct {
		file []byte
		lim  diag.Limits
	}{
		"MaxPartSize":    {big, diag.Limits{MaxPartSize: 2048}},
		"MaxParts":       {deck{slides: [][]byte{drawing(), drawing(), drawing()}}.bytes(), diag.Limits{MaxParts: 3}},
		"MaxTotalSize":   {repeated, diag.Limits{MaxTotalSize: 200_000}},
		"MaxRecordCount": {big, diag.Limits{MaxRecordCount: 3}},
		"MaxRecordSize":  {big, diag.Limits{MaxRecordSize: 1024}},
	} {
		if _, _, err := pptbin.ReadBytes(c.file, pptbin.WithLimits(c.lim)); !errors.Is(err, diag.ErrLimit) {
			t.Errorf("%s: error %v", name, err)
		}
	}
}

func TestSameBytes(t *testing.T) {
	b := deck{slides: [][]byte{drawing(textBox(2, "one")), drawing(textBox(2, "two"))}}.bytes()
	var out [2]strings.Builder
	for i := range out {
		p, _ := read(t, b)
		if _, err := p.Package().WriteTo(&out[i]); err != nil {
			t.Fatal(err)
		}
	}
	if out[0].String() != out[1].String() {
		t.Error("two conversions differ")
	}
}

func FuzzRead(f *testing.F) {
	f.Add(deck{slides: [][]byte{drawing(textBox(2, "seed"))}}.bytes())
	if b, err := os.ReadFile("../officecrypt/testdata/plain.ppt"); err == nil {
		f.Add(b)
	}
	lim := diag.Limits{MaxPartSize: 1 << 22, MaxTotalSize: 1 << 24, MaxSpinCount: 1000}
	f.Fuzz(func(t *testing.T, b []byte) {
		file, err := pptbin.OpenBytes(b, pptbin.WithLimits(lim), pptbin.WithPassword("test-password"))
		if err != nil {
			return
		}
		_, _ = file.ExtractText()
		_, _, _ = file.Presentation()
	})
}

// The streams are fuzzed apart from the compound file that holds them, which
// a mutation of the whole file rarely leaves readable.
func FuzzStream(f *testing.F) {
	d := deck{slides: [][]byte{drawing(textBox(2, "seed"))}, outline: textRecords(1, "outline", nil)}
	document, user := d.streams()
	f.Add(document, user)
	lim := diag.Limits{MaxPartSize: 1 << 20, MaxTotalSize: 1 << 22, MaxParts: 1000}
	f.Fuzz(func(t *testing.T, document, user []byte) {
		file, err := pptbin.OpenBytes(compound(document, user), pptbin.WithLimits(lim))
		if err != nil {
			return
		}
		_, _ = file.ExtractText()
		p, _, err := file.Presentation()
		if err != nil {
			return
		}
		for s := range p.Slides() {
			if err := s.Load(); err != nil && !errors.Is(err, diag.ErrLimit) {
				t.Errorf("a written slide does not read: %v", err)
			}
		}
	})
}
