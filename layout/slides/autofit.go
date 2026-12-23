package slides

import (
	"strconv"
	"time"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/refit"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/presentation"
)

// shrinkSteps are the pairs of font scale and line spacing reduction that a
// text set to shrink is tried at, in the order tried: values PowerPoint is seen
// to store. The format does not say how they are chosen.
var shrinkSteps = [...]struct{ scale, reduction drawing.Percentage }{
	{100000, 0}, {100000, 10000}, {100000, 20000}, {92500, 10000}, {92500, 20000}, {85000, 20000},
	{77500, 20000}, {70000, 20000}, {62500, 20000}, {55000, 20000}, {47500, 20000}, {40000, 20000},
	{32500, 20000}, {25000, 20000},
}

// turned reports text that runs down or up the shape.
func turned(p drawing.BodyProperties) bool {
	switch p.Vertical.Value {
	case "vert", "eaVert", "mongolianVert", "vert270":
		return true
	}
	return stacked(p.Vertical.Value)
}

// autofit fits the text of a shape to it, or the shape to its text (ECMA-376
// Part 1, 21.1.2.1): it sets the scale that text is set at, or the height of
// the box of obj.
func (b *builder) autofit(obj *Object, text *presentation.Text, turn bool) error {
	mode, fit := b.config.autofit, text.Body.Autofit.Value
	// What the file records was worked out for other text where the text has
	// just been written.
	if mode == layout.AutofitStored && refit.From(b.ctx).Has(obj.Shape.Surface().Part().Name(), obj.Shape.ID()) {
		mode = layout.AutofitComputed
	}
	if mode == layout.AutofitStored {
		return nil
	}
	switch fit.Kind {
	case drawing.AutofitShrink:
		stored := fit.FontScale > 0 && fit.FontScale != drawing.Percent100 || fit.LineSpacingReduction != 0
		if stored && mode == layout.AutofitStoredFirst {
			return nil
		}
		return b.shrink(obj, text, turn)
	case drawing.AutofitShape:
		if turn || text.Body.Columns.Value > 1 {
			return nil
		}
		return b.resize(obj, *text, mode)
	}
	return nil
}

// shrink takes the first step at which the text fits, the last when none does.
func (b *builder) shrink(obj *Object, text *presentation.Text, turn bool) error {
	inner := inset(b.textArea(obj), text.Body)
	width, height := inner.Width, inner.Height
	if turn && !stacked(text.Body.Vertical.Value) {
		width, height = height, width
	}
	at := func(i int) {
		text.Body.Autofit.Value.FontScale = shrinkSteps[i].scale
		text.Body.Autofit.Value.LineSpacingReduction = shrinkSteps[i].reduction
	}
	fits := func(i int) (bool, error) {
		at(i)
		lines, tall, err := b.flow(*text, width, height)
		if err != nil || tall > height {
			return false, err
		}
		if text.Body.Wrap.Value == "none" {
			for _, l := range lines {
				if l.Right-l.X > width {
					return false, nil
				}
			}
		}
		return true, nil
	}
	// Text that fits as it is, the usual case, is set once; otherwise the steps,
	// each smaller than the one before, are searched by halving.
	ok, err := fits(0)
	if err != nil || ok {
		at(0)
		return err
	}
	low, high := 1, len(shrinkSteps)-1
	for low < high {
		mid := (low + high) / 2
		if ok, err = fits(mid); err != nil {
			return err
		}
		if ok {
			high = mid
		} else {
			low = mid + 1
		}
	}
	at(low)
	return nil
}

// resize makes the box as tall as the text and the insets need, keeping the
// edge or centre the text is anchored to. With the stored height first it is
// left alone where it is within a point of that.
func (b *builder) resize(obj *Object, text presentation.Text, mode layout.Autofit) error {
	area := b.textArea(obj)
	inner := inset(area, text.Body)
	_, tall, err := b.flow(text, inner.Width, inner.Height)
	if err != nil {
		return err
	}
	if mode == layout.AutofitStoredFirst && tall <= inner.Height+layout.Point && tall >= inner.Height-layout.Point {
		return nil
	}
	// What the geometry leaves to text is a share of the box.
	need := tall + area.Height - inner.Height
	if area.Height > 0 && area.Height != obj.Box.Height {
		need = layout.Length(float64(need) * (float64(obj.Box.Height) / float64(area.Height)))
	}
	need = max(0, min(need, maxLength))
	grown := need - obj.Box.Height
	switch text.Body.Anchor.Value {
	case "ctr":
		obj.Box.Y -= grown / 2
	case "b":
		obj.Box.Y -= grown
	}
	obj.Box.Height = need
	return nil
}

// dateText writes a time as the field type asks (ECMA-376 Part 1, 21.1.2.2.4),
// in United States English. Another type, datetimeFigureOut among them, is
// written as datetime1.
func dateText(field string, t time.Time) string {
	hour := strconv.Itoa(t.Hour())
	switch field {
	case "datetime2":
		return t.Format("Monday, January 2, 2006")
	case "datetime3":
		return t.Format("2 January 2006")
	case "datetime4":
		return t.Format("January 2, 2006")
	case "datetime5":
		return t.Format("2-Jan-06")
	case "datetime6":
		return t.Format("January 06")
	case "datetime7":
		return t.Format("Jan-06")
	case "datetime8":
		return t.Format("1/2/2006 3:04 PM")
	case "datetime9":
		return t.Format("1/2/2006 3:04:05 PM")
	case "datetime10":
		return hour + t.Format(":04")
	case "datetime11":
		return hour + t.Format(":04:05")
	case "datetime12":
		return t.Format("3:04 PM")
	case "datetime13":
		return t.Format("3:04:05 PM")
	}
	return t.Format("1/2/2006")
}
