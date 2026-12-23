package render

import (
	"bytes"
	"encoding/base64"
	"math"

	"recursiveai.org/go/onerender"
	"recursiveai.org/go/onerender/raster"
)

// The pixels of one rasterised region and of all those of a page.
const (
	maxRegionPixels = 16 << 20
	maxRasterPixels = 64 << 20
)

// inexpressible reports an item that SVG 1.1 has nothing for.
func (s *svgWriter) inexpressible(it *onerender.Item) bool {
	switch it.Kind {
	case onerender.ItemFillRect, onerender.ItemFillRoundedRect, onerender.ItemFillPath:
		if it.Paint.Kind == onerender.PaintSolid {
			return false
		}
		g, _ := s.l.GradientOf(it.Paint.Gradient)
		return g != nil && g.Kind == onerender.PaintConic
	case onerender.ItemBorder, onerender.ItemBoxShadow:
		return true
	}
	return false
}

// rasterize puts item k into the file as a picture of itself, at twice the
// size it has on the page. The groups around it in the file transform and clip
// the picture as they would the item.
func (s *svgWriter) rasterize(k int, it *onerender.Item) {
	area := it.Local
	scale := 2.0
	items := s.l.Items()
	for p := it.Parent; p >= 0; p = items[p].Parent {
		if items[p].Kind == onerender.ItemPushTransform {
			m := items[p].Matrix
			scale *= max(math.Hypot(m[0], m[1]), math.Hypot(m[2], m[3]))
		}
	}
	if !(area.W > 0 && area.H > 0 && scale > 0) {
		return
	}
	scale = min(scale, math.Sqrt(maxRegionPixels/(area.W*area.H)), (raster.MaxDimension-1)/max(area.W, area.H))
	w, h := math.Ceil(area.W*scale), math.Ceil(area.H*scale)
	if !(w >= 1 && h >= 1 && w*h <= maxRasterPixels-float64(s.rasterized)) {
		return
	}
	s.rasterized += int(w * h)
	list := onerender.NewDisplayList()
	if list.PushTransform(1, onerender.Matrix{scale, 0, 0, scale, -area.X * scale, -area.Y * scale}) != nil {
		return
	}
	paint := it.Paint
	if paint.Kind != onerender.PaintSolid {
		if g, stops := s.l.GradientOf(paint.Gradient); g != nil {
			var err error
			if paint, err = list.AddGradient(*g, stops); err != nil {
				return
			}
		}
	}
	var err error
	switch it.Kind {
	case onerender.ItemFillRect:
		err = list.FillRect(2, it.Rect, paint)
	case onerender.ItemFillRoundedRect:
		err = list.FillRoundedRect(2, it.Rect, it.Radii, paint)
	case onerender.ItemFillPath:
		err = list.FillPath(2, s.l.PathOf(k), it.Rule, paint)
	case onerender.ItemBorder:
		if b := s.l.BorderOf(k); b != nil {
			err = list.DrawBorder(2, it.Rect, it.Radii, b.Sides)
		}
	case onerender.ItemBoxShadow:
		if d := s.l.ShadowOf(k); d != nil {
			err = list.DrawShadow(2, it.Rect, it.Radii, *d)
		}
	}
	if err != nil || list.PopTransform() != nil {
		return
	}
	img, err := s.o.Rasterizer(list, int(w), int(h), raster.Options{DevicePixelRatio: 1, Images: s.d})
	if err != nil || img == nil {
		return
	}
	var b bytes.Buffer
	if raster.EncodePNG(&b, img) != nil {
		return
	}
	s.body.WriteString(`<image x="` + s.number(area.X) + `" y="` + s.number(area.Y) + `" width="` + s.number(w/scale) +
		`" height="` + s.number(h/scale) + `" preserveAspectRatio="none" href="data:image/png;base64,` +
		base64.StdEncoding.EncodeToString(b.Bytes()) + `"/>`)
}
