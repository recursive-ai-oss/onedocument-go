package opc

import (
	"io"

	"recursiveai.org/go/onedocument/internal/partsource"
)

func init() {
	partsource.Of = func(p any) io.WriterTo {
		if q, ok := p.(*Part); ok {
			return q.writer
		}
		return nil
	}
}
