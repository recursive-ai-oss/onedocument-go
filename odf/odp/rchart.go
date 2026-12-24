package odp

import (
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/internal/odfchart"
)

const nsC = "http://schemas.openxmlformats.org/drawingml/2006/chart"

// chart converts a frame that holds a chart object into a graphic frame with
// its chart part, and reports whether the object is a chart.
func (t *tree) chart(n, object markup.Node, class string) (box, bool, error) {
	if !object.Is(odf.NSDraw, "object") {
		return box{}, false, nil
	}
	d, err := odfchart.Find(t.r.p, object)
	if err != nil {
		t.r.lose("charts", "a chart that cannot be read was left out")
		return box{}, false, nil
	}
	if d == nil {
		return box{}, false, nil
	}
	c, losses := d.Convert(false)
	for _, l := range losses {
		t.r.lose(l.Code, l.Message)
	}
	if c == nil || t.r.charts >= maxSlides {
		return box{}, false, nil
	}
	if t.r.spent += len(c.XML); t.r.spent > maxChars {
		t.r.lose("charts", "charts with very much data were left out")
		return box{}, false, nil
	}
	t.r.charts++
	number := itoa(int64(t.r.charts))
	part, err := c.Add(t.r.pkg, "/ppt/charts/chart"+number+".xml", "/ppt/embeddings/Microsoft_Excel_Worksheet"+number+".xlsx")
	if err != nil {
		return box{}, false, err
	}
	rel, err := t.r.relate(t.part, "chart", part)
	if err != nil {
		return box{}, false, err
	}
	b := t.bounds(n)
	name, err := t.cNvPr(n, t.number(n), "Chart")
	if err != nil {
		return box{}, false, err
	}
	ph := ""
	if class != "" {
		ph = t.placeholder(class, b)
	}
	t.out.WriteString("<p:graphicFrame><p:nvGraphicFramePr>" + name + "<p:cNvGraphicFramePr/><p:nvPr>" + ph +
		"</p:nvPr></p:nvGraphicFramePr>" + b.xfrm("p:xfrm") + `<a:graphic><a:graphicData uri="` + nsC + `"><c:chart xmlns:c="` +
		nsC + `" r:id="` + rel + `"/></a:graphicData></a:graphic></p:graphicFrame>`)
	return b, true, nil
}
