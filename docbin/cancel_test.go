package docbin_test

import (
	"context"
	"testing"

	"recursiveai.org/go/onedocument/docbin"
	"recursiveai.org/go/onedocument/internal/stop"
)

func TestCancel(t *testing.T) {
	read := func(paragraphs int) func(context.Context) error {
		var f file
		for range paragraphs {
			f.paras = append(f.paras, text("line"))
		}
		b := f.bytes()
		return func(ctx context.Context) error {
			_, _, err := docbin.ReadBytesContext(ctx, b)
			return err
		}
	}
	if err := stop.Verify(read(1), read(1000)); err != nil {
		t.Error(err)
	}
}
