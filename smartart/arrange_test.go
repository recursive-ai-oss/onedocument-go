package smartart_test

import (
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/smartart"
)

func boxes(t *testing.T, p smartart.Parts, width, height float64) map[string][4]int {
	t.Helper()
	shapes, err := open(t, p).Layout(layout.Pt(width), layout.Pt(height))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][4]int{}
	for _, s := range shapes {
		key := s.Text()
		if key == "" {
			key = s.Geometry
		}
		out[key] = box(s)
	}
	return out
}

func expect(t *testing.T, got map[string][4]int, want map[string][4]int) {
	t.Helper()
	for key, w := range want {
		if got[key] != w {
			t.Errorf("%q: %v, want %v", key, got[key], w)
		}
	}
}

// The second box was made twice as wide and moved down by half its height:
// the row makes room for it and shrinks.
func TestCustomised(t *testing.T) {
	pres := `<dgm:pt modelId="9" type="pres"><dgm:prSet presAssocID="2" presName="node" ` +
		`custScaleX="200000" custLinFactNeighborY="50000"/></dgm:pt></dgm:ptLst>`
	model := strings.Replace(data("A", "B", "C"), `</dgm:ptLst>`, pres, 1)
	expect(t, boxes(t, parts(model, rowLayout), 600, 300), map[string][4]int{
		"A": {0, 120, 120, 60}, "B": {180, 150, 240, 60}, "C": {480, 120, 120, 60},
	})
}

// A column of squares that is too high for the frame shrinks the box beside it
// as much as itself.
func TestOneScale(t *testing.T) {
	def := definition(`<dgm:alg type="lin"/><dgm:constrLst>` +
		`<dgm:constr type="w" for="des" forName="small" refType="w" fact="0.5"/>` +
		`<dgm:constr type="h" for="des" forName="small" refType="w" refFor="des" refForName="small"/>` +
		`<dgm:constr type="w" for="ch" forName="large" refType="w"/>` +
		`<dgm:constr type="h" for="ch" forName="large" refType="w" refFor="ch" refForName="large"/>` +
		`</dgm:constrLst><dgm:layoutNode name="column"><dgm:alg type="lin"><dgm:param type="linDir" val="fromT"/></dgm:alg>` +
		`<dgm:forEach axis="ch" ptType="node" cnt="2"><dgm:layoutNode name="small"><dgm:alg type="tx"/>` +
		`<dgm:shape type="ellipse"/><dgm:presOf axis="self"/></dgm:layoutNode></dgm:forEach></dgm:layoutNode>` +
		`<dgm:forEach axis="ch" ptType="node" st="3"><dgm:layoutNode name="large"><dgm:alg type="tx"/>` +
		`<dgm:shape type="ellipse"/><dgm:presOf axis="self"/></dgm:layoutNode></dgm:forEach>`)
	expect(t, boxes(t, parts(data("A", "B", "C"), def), 600, 200), map[string][4]int{
		"A": {150, 0, 100, 100}, "B": {150, 100, 100, 100}, "C": {250, 0, 200, 200},
	})
}

// A block arrow of a set diameter follows the circle through the two places
// it names.
func TestCurvedArrow(t *testing.T) {
	at := func(name string, l, top int) string {
		c := func(typ string, v int) string {
			return `<dgm:constr type="` + typ + `" for="ch" forName="` + name + `" refType="w" fact="` +
				strconv.FormatFloat(float64(v)/400, 'f', -1, 64) + `"/>`
		}
		return c("l", l) + c("t", top)
	}
	spot := func(name string) string {
		return `<dgm:layoutNode name="` + name + `"><dgm:alg type="sp"/></dgm:layoutNode>`
	}
	def := definition(`<dgm:alg type="composite"/><dgm:constrLst>` + at("from", 200, 100) + at("to", 300, 200) +
		at("arrow", 200, 200) + `<dgm:constr type="diam" for="ch" forName="arrow" refType="w" fact="0.5"/>` +
		`<dgm:constr type="h" for="ch" forName="arrow" refType="w" fact="0.05"/></dgm:constrLst>` +
		spot("from") + spot("to") + `<dgm:layoutNode name="arrow"><dgm:alg type="conn">` +
		`<dgm:param type="connRout" val="curve"/><dgm:param type="srcNode" val="from"/>` +
		`<dgm:param type="dstNode" val="to"/></dgm:alg><dgm:shape type="conn"/></dgm:layoutNode>`)
	// The circle of radius 100 about (200, 200), 26 more for the head.
	expect(t, boxes(t, parts(data(), def), 400, 400), map[string][4]int{"circularArrow": {87, 87, 226, 226}})
}

// B stands beside A, not beside A's two children, which reach under it.
func TestTreePacking(t *testing.T) {
	def := definition(`<dgm:alg type="hierChild"/><dgm:constrLst>` +
		`<dgm:constr type="w" for="des" forName="box" refType="w" fact="0.2"/>` +
		`<dgm:constr type="h" for="des" forName="box" refType="w" fact="0.1"/>` +
		`<dgm:constr type="sibSp" refType="w" fact="0.05"/><dgm:constr type="sp" refType="w" fact="0.05"/></dgm:constrLst>` +
		`<dgm:forEach name="each" axis="ch" ptType="node"><dgm:layoutNode name="tree"><dgm:alg type="hierRoot"/>` +
		`<dgm:layoutNode name="box"><dgm:alg type="tx"/><dgm:shape type="rect"/><dgm:presOf axis="self"/></dgm:layoutNode>` +
		`<dgm:layoutNode name="under"><dgm:alg type="hierChild"/><dgm:forEach ref="each"/></dgm:layoutNode>` +
		`</dgm:layoutNode></dgm:forEach>`)
	tree := model([]string{"A", "B", "x", "y"}, func(i int) int { return []int{0, 0, 1, 1}[i] })
	expect(t, boxes(t, parts(tree, def), 600, 300), map[string][4]int{
		"A": {203, 75, 120, 60}, "B": {353, 75, 120, 60}, "x": {128, 165, 120, 60}, "y": {278, 165, 120, 60},
	})
}

// Nodes a rule lets grow are as high as the longest text needs at the size
// that their widest word allows, and share both.
func TestGrows(t *testing.T) {
	def := definition(`<dgm:alg type="lin"/><dgm:constrLst>` +
		`<dgm:constr type="w" for="ch" forName="node" refType="w" fact="0.3"/>` +
		`<dgm:constr type="primFontSz" for="ch" forName="node" val="40"/>` +
		`<dgm:constr type="h" for="ch" forName="node" refType="primFontSz" refFor="ch" refForName="node"/>` +
		`</dgm:constrLst><dgm:ruleLst><dgm:rule type="primFontSz" for="ch" forName="node" val="5"/></dgm:ruleLst>` +
		`<dgm:forEach axis="ch" ptType="node"><dgm:layoutNode name="node"><dgm:alg type="tx"/>` +
		`<dgm:shape type="rect"/><dgm:presOf axis="self"/>` +
		`<dgm:ruleLst><dgm:rule type="h" val="INF"/></dgm:ruleLst></dgm:layoutNode></dgm:forEach>`)
	shapes, err := open(t, parts(data("one two three four five six", "a"), def)).Layout(layout.Pt(300), layout.Pt(400))
	if err != nil {
		t.Fatal(err)
	}
	if len(shapes) != 2 {
		t.Fatalf("%d shapes", len(shapes))
	}
	long, short := shapes[0], shapes[1]
	if long.FontSize != 34 || short.FontSize != 34 || box(long)[3] != box(short)[3] || box(long)[3] <= 80 {
		t.Errorf("sizes %v and %v in boxes %v and %v", long.FontSize, short.FontSize, box(long), box(short))
	}
}
