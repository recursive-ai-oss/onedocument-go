package pptbin_test

import (
	"context"
	"testing"

	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/pptbin"
)

func TestCancel(t *testing.T) {
	read := func(slides, boxes int) func(context.Context) error {
		var d deck
		for range slides {
			var shapes [][]byte
			for i := range boxes {
				shapes = append(shapes, textBox(1025+i, "line"))
			}
			d.slides = append(d.slides, drawing(shapes...))
		}
		b := d.bytes()
		return func(ctx context.Context) error {
			_, _, err := pptbin.ReadBytesContext(ctx, b)
			return err
		}
	}
	if err := stop.Verify(read(1, 1), read(20, 50)); err != nil {
		t.Error(err)
	}
}
