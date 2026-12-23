package render_test

import (
	"context"
	"testing"

	"recursiveai.org/go/onedocument/internal/paint"
	"recursiveai.org/go/onedocument/render"
)

// newPainter drives the engine as the packages that paint documents do.
func newPainter(t testing.TB, options ...render.Option) *paint.Painter {
	t.Helper()
	c, err := paint.NewConfig(options)
	if err != nil {
		t.Fatal(err)
	}
	return paint.NewPainter(context.Background(), c)
}

func finish(p *paint.Painter) (*render.Result, error) {
	b, err := p.Finish()
	if err != nil {
		return nil, err
	}
	return paint.Wrap(b).(*render.Result), nil
}
