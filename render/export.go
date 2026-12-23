package render

import (
	"context"
	"image"
	"image/color"
	"io"
	"math"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/onerender/raster"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/paint"
)

// TIFFCompression is how the pixels of a TIFF file are packed.
type TIFFCompression uint8

// The compressions.
const (
	Deflate TIFFCompression = iota
	LZW
	PackBits
	Uncompressed
)

// ImageOptions say how pages are drawn and written. The zero value is a PNG
// file at [DefaultDPI] pixels to the inch on white paper.
type ImageOptions struct {
	Format format.Format
	// DPI is the resolution in pixels to the inch, 1 to [MaxDPI]; 0 means
	// [DefaultDPI]. Width and Height, in pixels, take its place: with one of
	// them the other follows the shape of the page, and with both the page
	// fits inside them.
	DPI           float64
	Width, Height int
	// Quality is that of JPEG and of lossy WebP, 1 to 100; 0 means 90.
	Quality int
	// Lossy writes WebP with loss; without it WebP keeps every pixel.
	Lossy       bool
	Compression TIFFCompression
	// Transparent leaves the paper out. JPEG is always white.
	Transparent bool
}

// MaxDPI is the highest resolution an image may be asked for in.
const MaxDPI = 2400

func invalid(what string) error {
	return diag.NewError(diag.ErrInvalid, "render.option", diag.Location{}, what)
}

func (o ImageOptions) check() error {
	switch {
	case o.Format != format.Unknown && o.Format != format.PNG && o.Format != format.JPEG && o.Format != format.TIFF && o.Format != format.WebP:
		return invalid("there is no such image format")
	case !(o.DPI == 0 || o.DPI >= 1 && o.DPI <= MaxDPI):
		return invalid("the resolution is not between 1 and 2400")
	case o.Width < 0 || o.Height < 0:
		return invalid("a side of an image cannot be negative")
	case o.Quality < 0 || o.Quality > 100:
		return invalid("the quality is not between 1 and 100")
	case o.Compression > Uncompressed:
		return invalid("there is no such compression")
	}
	return nil
}

// draw draws page i as the options say.
func (d *Result) draw(ctx context.Context, i int, o ImageOptions) (*image.NRGBA, error) {
	if i < 0 || i >= len(d.Pages) {
		return nil, diag.NewError(diag.ErrInvalid, "render.page", diag.Location{}, "there is no such page")
	}
	page := d.Pages[i]
	wide, high := paint.Px(page.Width), paint.Px(page.Height)
	if !(wide > 0 && high > 0) {
		return nil, invalid("the page has no size")
	}
	var scale float64
	var w, h float64
	switch {
	case o.Width > 0 && (o.Height <= 0 || float64(o.Width)*high <= float64(o.Height)*wide):
		scale = float64(o.Width) / wide
		w, h = float64(o.Width), math.Round(float64(high*scale))
	case o.Height > 0:
		scale = float64(o.Height) / high
		w, h = math.Round(float64(wide*scale)), float64(o.Height)
	default:
		dpi := o.DPI
		if dpi == 0 {
			dpi = DefaultDPI
		}
		scale = dpi / 96
		w, h = math.Round(float64(wide*scale)), math.Round(float64(high*scale))
	}
	w, h = max(1, w), max(1, h)
	if w > raster.MaxDimension || h > raster.MaxDimension || w*h > raster.MaxPixels {
		return nil, diag.NewError(diag.ErrLimit, "render.image-size", diag.Location{}, "the image of the page would be too large")
	}
	opts := raster.Options{DevicePixelRatio: scale, Images: d}
	if o.Transparent && o.Format != format.JPEG {
		opts.Background = color.Transparent
	}
	img, err := raster.RenderContext(ctx, page.List, int(w), int(h), opts)
	if err != nil && ctx.Err() == nil {
		return nil, diag.NewError(diag.ErrLimit, "render.image", diag.Location{}, err.Error())
	}
	return img, err
}

// WriteImage writes page i, counted from 0, as a picture. It fails with
// [diag.ErrInvalid] for a page that does not exist or an option out of range,
// and with [diag.ErrLimit] when the picture would have more than 64 Mi pixels
// or a side over 16384.
func (d *Result) WriteImage(w io.Writer, i int, o ImageOptions) error {
	return d.WriteImageContext(context.Background(), w, i, o)
}

// WriteImageContext is [Result.WriteImage], stopping with the context's
// error when the context ends.
func (d *Result) WriteImageContext(ctx context.Context, w io.Writer, i int, o ImageOptions) error {
	if err := o.check(); err != nil {
		return err
	}
	img, err := d.draw(ctx, i, o)
	if err != nil {
		return err
	}
	quality := o.Quality
	if quality == 0 {
		quality = 90
	}
	switch o.Format {
	case format.JPEG:
		// Full colour resolution: halved, the edges of text fringe.
		return oneimage.EncodeJPEG(w, img, &oneimage.JPEGOptions{Quality: quality, Subsampling: oneimage.JPEGSubsample444})
	case format.TIFF:
		return oneimage.EncodeTIFF(w, img, o.tiff())
	case format.WebP:
		return oneimage.EncodeWebP(w, img, &oneimage.WebPOptions{Lossless: !o.Lossy, Quality: quality})
	}
	return raster.EncodePNG(w, img)
}

func (o ImageOptions) tiff() *oneimage.TIFFOptions {
	return &oneimage.TIFFOptions{Compression: [...]oneimage.TIFFCompression{oneimage.TIFFCompressionDeflate,
		oneimage.TIFFCompressionLZW, oneimage.TIFFCompressionPackBits, oneimage.TIFFCompressionNone}[o.Compression]}
}

// maxTIFFPixels bounds the pixels of the pages of one TIFF file, which are
// held together while it is written.
const maxTIFFPixels = 256 << 20

// WriteTIFF writes every page into one TIFF file, a page to a directory. The
// Format of the options is not read. It fails as [Result.WriteImage] does,
// and with [diag.ErrLimit] for more than 256 Mi pixels in all.
func (d *Result) WriteTIFF(w io.Writer, o ImageOptions) error {
	return d.WriteTIFFContext(context.Background(), w, o)
}

// WriteTIFFContext is [Result.WriteTIFF], stopping with the context's error
// when the context ends.
func (d *Result) WriteTIFFContext(ctx context.Context, w io.Writer, o ImageOptions) error {
	o.Format = format.TIFF
	if err := o.check(); err != nil {
		return err
	}
	if len(d.Pages) == 0 {
		return diag.NewError(diag.ErrInvalid, "render.no-pages", diag.Location{}, "there is no page to write")
	}
	var file oneimage.Image
	total := 0
	for i := range d.Pages {
		img, err := d.draw(ctx, i, o)
		if err != nil {
			return err
		}
		if total += img.Rect.Dx() * img.Rect.Dy(); total > maxTIFFPixels {
			return diag.NewError(diag.ErrLimit, "render.image-size", diag.Location{}, "the images of the pages would be too large together")
		}
		file.Frames = append(file.Frames, oneimage.Frame{Image: img})
	}
	return oneimage.EncodeTIFF(w, &file, o.tiff())
}
