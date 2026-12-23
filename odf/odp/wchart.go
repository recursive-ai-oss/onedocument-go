package odp

import (
	"strings"

	"recursiveai.org/go/onedocument/odf/internal/odfchart"
	"recursiveai.org/go/onedocument/presentation"
)

// chart writes a chart shape as a frame with a chart object.
func (w *writer) chart(out *strings.Builder, at place, sh *presentation.Shape) error {
	id := ""
	for d := range sh.Node().Descendants() {
		if d.LocalName() == "chart" {
			id, _ = d.Attr(nsR, "id")
			break
		}
	}
	w.charts.Package = w.p.Package()
	c := w.charts.Of(sh.Surface().Part(), id)
	if c == nil {
		w.lose("charts", "a chart that cannot be read is left out")
		return nil
	}
	box, _, ok := transform(at, sh, at.res.Shape(sh))
	if !ok {
		w.lose("positions", "a shape without a place is put at the top left")
		box = presentation.Rect{Width: 4572000, Height: 2743200}
	}
	o, losses := odfchart.Write(c, odfchart.Options{Width: float64(box.Width) / 12700, Height: float64(box.Height) / 12700})
	for _, l := range losses {
		w.lose(l.Code, l.Message)
	}
	if o == nil {
		return nil
	}
	if err := odfchart.Store(w.out, w.objects+1, o); err != nil {
		return err
	}
	w.objects++
	class := ""
	if ph, is := sh.Placeholder(); is && ph.Type == "chart" {
		class = "chart"
	}
	out.WriteString("<draw:frame" + attribute("draw:name", sh.Name()) + at.identity(sh) + attribute("presentation:class", class) +
		position(box) + ">" + odfchart.Reference(w.objects, o) + titles(sh) + "</draw:frame>")
	return nil
}
