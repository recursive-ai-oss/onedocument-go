package pages_test

import (
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/layout"
)

func TestFloatsKeptApart(t *testing.T) {
	apart := func(run string) string { return strings.Replace(run, `allowOverlap="1"`, `allowOverlap="0"`, 1) }
	none := `<wp:wrapNone/>`
	body := withRun(para("a", ""), anchored(0, 0, 50, 24, none)+apart(anchored(20, 10, 40, 24, none)))
	f := lay(t, body).Pages[0].Floats
	if len(f) != 2 || f[1].X != f[0].X+50*pt || f[1].Y != f[0].Y+10*pt {
		t.Errorf("beside: %v %v", f[0].Rect, f[1].Rect)
	}
	body = withRun(para("a", ""), anchored(0, 0, 5000, 24, none)+apart(anchored(10, 0, 40, 24, none)))
	f = lay(t, body).Pages[0].Floats
	if len(f) != 2 || f[1].X != f[0].X+10*pt || f[1].Y != f[0].Y+24*pt {
		t.Errorf("below: %v %v", f[0].Rect, f[1].Rect)
	}
}

// Word drops the space before a paragraph that another paragraph's page break
// puts at the top of a page.
func TestSpaceBeforeAfterPageBreak(t *testing.T) {
	body := para("a", "") + `<w:p><w:r><w:br w:type="page"/></w:r></w:p>` + para("b", `<w:spacing w:before="600"/>`)
	r := lay(t, body)
	var top layout.Length
	if len(r.Pages) == 2 && len(r.Pages[1].Body) > 0 {
		top = r.Pages[1].Body[0].Top
	}
	if top != r.Pages[0].Body[0].Top {
		t.Errorf("%d pages, second starts at %v", len(r.Pages), top.Points())
	}
}
