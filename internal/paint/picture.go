package paint

import (
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	imagedraw "image/draw"
	"math"
	"strings"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/metafile"
	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/opc"
)

// Picture is a picture of a document: the bytes of its file and how they are
// shown.
type Picture struct {
	// Data is a PNG, JPEG, GIF, BMP, TIFF, EMF or WMF file. It is told apart
	// by its content.
	Data []byte
	// Name is that of the part, which says what the picture should be when its
	// bytes do not.
	Name string
	// Blip is the crop, the stretch or tile and the recolouring, its colours
	// absolute. The zero value shows the whole picture stretched over the
	// area.
	Blip drawing.BlipFill
}

// PartPicture reads the picture in a part. It returns nil for a nil part.
func PartPicture(part *opc.Part, blip *drawing.BlipFill) *Picture {
	if part == nil {
		return nil
	}
	data, err := part.Data()
	if err != nil {
		return nil
	}
	pic := &Picture{Data: data, Name: part.Name()}
	if blip != nil {
		pic.Blip = *blip
	}
	return pic
}

const (
	// maxPicturePixels bounds one picture and maxDocumentPixels all the
	// decoded pictures of a document.
	maxPicturePixels  = 64 << 20
	maxDocumentPixels = 256 << 20
)

// contentKey names a picture by its bytes and what is done to them.
type contentKey struct {
	sum     [sha256.Size]byte
	effects string
}

type pictureKey struct {
	first   *byte
	size    int
	effects string
}

type picture struct {
	handle onerender.ImageHandle
	w, h   int
}

func (p *Painter) addPixels(px Pixels) onerender.ImageHandle {
	p.doc.Images = append(p.doc.Images, px)
	return onerender.ImageHandle(len(p.doc.Images))
}

// decode gives the pixels of a raster picture with its recolouring applied.
func (p *Painter) decode(data []byte, effects []drawing.BlipEffect) *picture {
	key := pictureKey{size: len(data)}
	if len(data) == 0 {
		return nil
	}
	key.first = &data[0]
	if len(effects) > 0 {
		key.effects = fmt.Sprint(effects)
	}
	if pic, ok := p.cache[key]; ok {
		return pic
	}
	// Reading a part again gives other bytes that say the same. The picture is
	// then neither decoded nor written to the file a second time.
	sum := contentKey{sha256.Sum256(data), key.effects}
	if pic, ok := p.contents[sum]; ok {
		return pic
	}
	p.cache[key], p.contents[sum] = nil, nil
	info, err := oneimage.IdentifyBytes(data)
	if err != nil || info.Width <= 0 || info.Height <= 0 {
		return nil
	}
	if info.Width > maxPicturePixels/info.Height || info.Width*info.Height > p.budget {
		return nil
	}
	img, err := oneimage.DecodeBytesContext(p.ctx, data, oneimage.WithLimits(pictureLimits()))
	if err != nil {
		return nil
	}
	bounds := img.Bounds()
	if bounds.Empty() || bounds.Dx() > maxPicturePixels/bounds.Dy() {
		return nil
	}
	out := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	imagedraw.Draw(out, out.Rect, img, bounds.Min, imagedraw.Src)
	p.budget -= bounds.Dx() * bounds.Dy()
	recolor(out.Pix, effects)
	pic := &picture{p.addPixels(Pixels{bounds.Dx(), bounds.Dy(), out.Pix}), bounds.Dx(), bounds.Dy()}
	p.cache[key], p.contents[sum] = pic, pic
	return pic
}

func pictureLimits() oneimage.Limits {
	l := oneimage.DefaultLimits()
	l.MaxPixels, l.MaxTotalPixels = maxPicturePixels, maxDocumentPixels
	return l
}

func isMetafile(pic *Picture) bool {
	if metafile.IsEMF(pic.Data) || metafile.IsWMF(pic.Data) {
		return true
	}
	name := strings.ToLower(pic.Name)
	if strings.HasSuffix(name, ".emf") || strings.HasSuffix(name, ".wmf") {
		_, err := oneimage.IdentifyBytes(pic.Data)
		return err != nil
	}
	return false
}

// pictureFill fills the area with a picture, stretched or tiled (ECMA-376
// Part 1, 20.1.8.14).
func (p *Painter) pictureFill(a *area, blip drawing.BlipFill) {
	if len(a.picture) == 0 {
		p.Report(PictureMissing)
		return
	}
	if blip.Tile != nil {
		p.tiled(a, blip)
		return
	}
	p.stretched(a, &Picture{Data: a.picture, Blip: blip})
}

// stretched lays the source rectangle of a picture over the fill rectangle of
// the area, and shows what is inside the area's path.
func (p *Painter) stretched(a *area, pic *Picture) {
	sides := func(r drawing.Opt[drawing.RelativeRect]) (l, t, rr, b float64) {
		if !r.Set {
			return 0, 0, 0, 0
		}
		f := func(v drawing.Percentage) float64 { return max(-100, min(fraction(v), 100)) }
		return f(r.Value.Left), f(r.Value.Top), f(r.Value.Right), f(r.Value.Bottom)
	}
	sl, st, sr, sb := sides(pic.Blip.Source)
	dl, dt, dr, db := sides(pic.Blip.Stretch)
	shownW, shownH := 1-sl-sr, 1-st-sb
	dw, dh := a.w*(1-dl-dr), a.h*(1-dt-db)
	if !(shownW > 1e-6) || !(shownH > 1e-6) || !(dw > 0) || !(dh > 0) {
		return
	}
	// full is where the whole picture would lie.
	full := onerender.Rect{W: dw / shownW, H: dh / shownH}
	full.X, full.Y = a.w*dl-float64(sl*full.W), a.h*dt-float64(st*full.H)
	if isMetafile(pic) {
		p.clipped(a.path, a.rule, func() {
			p.clipped(rectPath(a.w*dl, a.h*dt, dw, dh), onerender.FillNonZero, func() {
				p.metafile(pic.Data, full)
			})
		})
		return
	}
	img := p.decode(pic.Data, pic.Blip.Effects)
	if img == nil {
		p.Report(PictureDamaged)
		return
	}
	// The part of the picture that exists and is shown.
	x0, x1 := max(sl, 0), min(1-sr, 1)
	y0, y1 := max(st, 0), min(1-sb, 1)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	src := onerender.Rect{X: x0 * float64(img.w), Y: y0 * float64(img.h), W: (x1 - x0) * float64(img.w), H: (y1 - y0) * float64(img.h)}
	dst := onerender.Rect{X: full.X + float64(x0*full.W), Y: full.Y + float64(y0*full.H), W: (x1 - x0) * full.W, H: (y1 - y0) * full.H}
	p.clipped(a.path, a.rule, func() {
		p.list.DrawImage(p.next(), onerender.ImageData{Image: img.handle, Src: src}, dst)
	})
}

// tiled repeats a picture over the area (ECMA-376 Part 1, 20.1.8.58).
func (p *Painter) tiled(a *area, blip drawing.BlipFill) {
	img := p.decode(a.picture, blip.Effects)
	if img == nil {
		p.Report(PictureDamaged)
		return
	}
	t := blip.Tile
	dpi := float64(blip.DPI.Or(96))
	if !(dpi > 0) {
		dpi = 96
	}
	tw := float64(img.w) * 96 / dpi * math.Abs(fraction(t.ScaleX))
	th := float64(img.h) * 96 / dpi * math.Abs(fraction(t.ScaleY))
	if !(tw >= 0.5) || !(th >= 0.5) {
		return
	}
	// The alignment says which corner, side or centre of the area a tile
	// starts from.
	var x, y float64
	switch t.Align {
	case "t", "ctr", "b":
		x = (a.w - tw) / 2
	case "tr", "r", "br":
		x = a.w - tw
	}
	switch t.Align {
	case "l", "ctr", "r":
		y = (a.h - th) / 2
	case "bl", "b", "br":
		y = a.h - th
	}
	x += float64(t.OffsetX) * pxPerEMU
	y += float64(t.OffsetY) * pxPerEMU
	h := img.handle
	if flipX, flipY := strings.Contains(t.Flip, "x"), strings.Contains(t.Flip, "y"); flipX || flipY {
		h = p.mirrored(img, flipX, flipY)
		if flipX {
			tw *= 2
		}
		if flipY {
			th *= 2
		}
	}
	bounds := a.path.Bounds()
	p.clipped(a.path, a.rule, func() {
		p.list.DrawImage(p.next(), onerender.ImageData{Image: h, Tiled: true, TileArea: bounds}, onerender.Rect{X: x, Y: y, W: tw, H: th})
	})
}

// mirrored is the tile of a picture that is flipped in every other tile.
func (p *Painter) mirrored(img *picture, flipX, flipY bool) onerender.ImageHandle {
	src := p.doc.Images[img.handle-1]
	w, h := src.W, src.H
	if flipX {
		w *= 2
	}
	if flipY {
		h *= 2
	}
	if w > p.budget/h {
		return img.handle
	}
	p.budget -= w * h
	out := make([]byte, 4*w*h)
	for y := range h {
		sy := y
		if sy >= src.H {
			sy = h - 1 - y
		}
		for x := range w {
			sx := x
			if sx >= src.W {
				sx = w - 1 - x
			}
			copy(out[4*(y*w+x):][:4], src.RGBA[4*(sy*src.W+sx):])
		}
	}
	return p.addPixels(Pixels{w, h, out})
}

// recolor applies the effects of a blip to straight RGBA pixels, in order
// (ECMA-376 Part 1, 20.1.8).
func recolor(pix []byte, effects []drawing.BlipEffect) {
	for _, e := range effects {
		var apply func(c color.NRGBA) color.NRGBA
		one, _ := e.Color.Resolve(drawing.ColorContext{})
		two, _ := e.Color2.Resolve(drawing.ColorContext{})
		byteOf := func(v float64) uint8 { return uint8(max(0, min(math.Round(v), 255))) }
		lum := func(c color.NRGBA) float64 {
			return (float64(299*int(c.R)) + float64(587*int(c.G)) + float64(114*int(c.B))) / 1000
		}
		switch e.Kind {
		case "grayscl":
			apply = func(c color.NRGBA) color.NRGBA {
				v := byteOf(lum(c))
				return color.NRGBA{v, v, v, c.A}
			}
		case "biLevel":
			apply = func(c color.NRGBA) color.NRGBA {
				var v uint8
				if lum(c) >= 255*fraction(e.Amount) {
					v = 255
				}
				return color.NRGBA{v, v, v, c.A}
			}
		case "lum":
			bright, contrast := fraction(e.Brightness), max(-1, min(fraction(e.Contrast), 0.999))
			gain := 1 + contrast
			if contrast > 0 {
				gain = 1 / (1 - contrast)
			}
			f := func(v uint8) uint8 { return byteOf(float64((float64(v)-127.5)*gain) + 127.5 + float64(255*bright)) }
			apply = func(c color.NRGBA) color.NRGBA { return color.NRGBA{f(c.R), f(c.G), f(c.B), c.A} }
		case "duotone":
			apply = func(c color.NRGBA) color.NRGBA {
				t := lum(c) / 255
				f := func(a, b uint8) uint8 { return byteOf(float64(float64(a)*(1-t)) + float64(float64(b)*t)) }
				return color.NRGBA{f(one.R, two.R), f(one.G, two.G), f(one.B, two.B), c.A}
			}
		case "clrChange":
			near := func(a, b uint8) bool { return int(a)-int(b) <= 2 && int(b)-int(a) <= 2 }
			apply = func(c color.NRGBA) color.NRGBA {
				if !near(c.R, one.R) || !near(c.G, one.G) || !near(c.B, one.B) {
					return c
				}
				if e.UseAlpha {
					return two
				}
				return color.NRGBA{two.R, two.G, two.B, c.A}
			}
		case "clrRepl":
			apply = func(c color.NRGBA) color.NRGBA { return color.NRGBA{one.R, one.G, one.B, c.A} }
		case "alphaModFix":
			apply = func(c color.NRGBA) color.NRGBA {
				c.A = byteOf(float64(c.A) * fraction(e.Amount))
				return c
			}
		case "alphaRepl":
			apply = func(c color.NRGBA) color.NRGBA {
				c.A = byteOf(255 * fraction(e.Amount))
				return c
			}
		case "alphaBiLevel":
			apply = func(c color.NRGBA) color.NRGBA {
				if float64(c.A) >= 255*fraction(e.Amount) {
					c.A = 255
				} else {
					c.A = 0
				}
				return c
			}
		default:
			continue
		}
		for i := 0; i+3 < len(pix); i += 4 {
			c := apply(color.NRGBA{pix[i], pix[i+1], pix[i+2], pix[i+3]})
			pix[i], pix[i+1], pix[i+2], pix[i+3] = c.R, c.G, c.B, c.A
		}
	}
}
