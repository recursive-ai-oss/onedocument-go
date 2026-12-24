package htmlwrite

import (
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/flow"
)

type counter int

func (c *counter) Write(p []byte) (int, error) { *c += counter(len(p)); return len(p), nil }

func TestRepeatedPicture(t *testing.T) {
	img := &flow.Image{Data: make([]byte, 8<<20), ContentType: "image/png", Ext: "png", Alt: "logo"}
	b := &flow.Block{}
	for range 30 {
		b.Inlines = append(b.Inlines, &flow.Inline{Kind: flow.Picture, Image: img})
	}
	var out counter
	var loss diag.LossReport
	if err := Write(&out, &flow.Document{Blocks: []*flow.Block{b}}, Config{}, &loss); err != nil {
		t.Fatal(err)
	}
	// Once and eight times more, in base64.
	if out > 101<<20 || out < 90<<20 || loss.Lossless() {
		t.Errorf("%d bytes, losses %v", out, loss.Losses())
	}
}
