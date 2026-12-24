package paint

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"testing"
)

// A picture read twice is one picture of the file.
func TestSameBytesAreOnePicture(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	p := NewPainter(context.Background(), Config{})
	first, second := p.decode(b.Bytes(), nil), p.decode(bytes.Clone(b.Bytes()), nil)
	if first == nil || first != second || len(p.doc.Images) != 1 {
		t.Errorf("%v and %v, %d pictures", first, second, len(p.doc.Images))
	}
}
