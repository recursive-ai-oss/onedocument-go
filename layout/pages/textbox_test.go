package pages_test

import (
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/layout/pages"
)

// boxTexts are the lines of the text boxes, floating and set in the line, with
// where each starts from the left.
func boxTexts(r *pages.Result) map[string]float64 {
	out := map[string]float64{}
	add := func(f *pages.Float) {
		for _, l := range f.Lines {
			out[strings.TrimSpace(l.Text)] = float64(l.Left) / float64(pt)
		}
	}
	for _, p := range r.Pages {
		for _, f := range p.Floats {
			add(f)
		}
	}
	for _, f := range r.InlineText {
		add(f)
	}
	return out
}

func vmlBox(style, inner string) string {
	return `<w:r><w:pict><v:shape xmlns:v="urn:schemas-microsoft-com:vml" style="` + style + `"><v:textbox><w:txbxContent>` +
		inner + `</w:txbxContent></v:textbox></v:shape></w:pict></w:r>`
}

func TestTextBoxInTextBox(t *testing.T) {
	for _, inner := range []string{"width:80pt;height:40pt", "position:absolute;width:80pt;height:40pt"} {
		// The inner box is taller than what the outer one has left.
		body := withRun(para("body", ""), vmlBox("width:100pt;height:30pt",
			withRun(para("outer", ""), vmlBox(inner, para("leaf", "")))+para("below", "")))
		r := lay(t, body)
		got := boxTexts(r)
		if _, ok := got["leaf"]; !ok {
			t.Errorf("%s: no inner text in %v", inner, got)
		}
		if !slices.Contains(r.Notes, "layout.text-box-overflow") {
			t.Errorf("%s: the line left out is not noted: %v %v", inner, r.Notes, got)
		}
	}
}

func TestTextBoxesOfGroup(t *testing.T) {
	shape := func(left, text string) string {
		return `<v:shape style="left:` + left + `;top:0;width:1000;height:1000"><v:textbox inset="0,0,0,0"><w:txbxContent>` + para(text, "") + `</w:txbxContent></v:textbox></v:shape>`
	}
	for _, place := range []string{"", "position:absolute;"} {
		body := withRun(para("body", ""), `<w:r><w:pict><v:group xmlns:v="urn:schemas-microsoft-com:vml" style="`+place+
			`width:300pt;height:100pt" coordsize="3000,1000">`+shape("0", "first")+shape("2000", "second")+`</v:group></w:pict></w:r>`)
		got := boxTexts(lay(t, body))
		if d := got["second"] - got["first"]; d < 199 || d > 201 {
			t.Errorf("%q: the boxes of the group stand %v apart: %v", place, d, got)
		}
	}
}

// The boxes of a DrawingML group stand where the group's coordinates put them.
func TestTextBoxesOfDrawingGroup(t *testing.T) {
	shape := func(x, text string) string {
		return `<wps:wsp><wps:spPr><a:xfrm><a:off x="` + x + `" y="0"/><a:ext cx="1270000" cy="1270000"/></a:xfrm></wps:spPr><wps:txbx><w:txbxContent>` +
			para(text, "") + `</w:txbxContent></wps:txbx><wps:bodyPr lIns="0"/></wps:wsp>`
	}
	// The group is shown at half the size of its coordinates.
	body := withRun(para("body", ""), `<w:r><w:drawing><wp:inline xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"><wp:extent cx="3810000" cy="1270000"/>`+
		`<a:graphic xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:graphicData uri="group" xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape" xmlns:wpg="http://schemas.microsoft.com/office/word/2010/wordprocessingGroup">`+
		`<wpg:wgp><wpg:grpSpPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="3810000" cy="1270000"/><a:chOff x="0" y="0"/><a:chExt cx="7620000" cy="2540000"/></a:xfrm></wpg:grpSpPr>`+
		shape("0", "first")+shape("5080000", "second")+`</wpg:wgp></a:graphicData></a:graphic></wp:inline></w:drawing></w:r>`)
	got := boxTexts(lay(t, body))
	if d := got["second"] - got["first"]; d < 199 || d > 201 {
		t.Errorf("the boxes of the group stand %v apart: %v", d, got)
	}
}
