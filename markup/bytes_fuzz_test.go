package markup_test

import (
	"bytes"
	"io"
	"testing"

	"recursiveai.org/go/onedocument/markup"
)

// FuzzBytesReader checks that reading in place and reading from a stream give
// the same tokens, for documents and for fragments.
func FuzzBytesReader(f *testing.F) {
	addSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, opts := range [][]markup.Option{
			{markup.WithLimits(fuzzLimits)},
			{markup.WithLimits(fuzzLimits), markup.WithFragment(), markup.WithBufferSize(16)},
		} {
			a, b := markup.NewBytesReader(data, opts...), markup.NewReader(bytes.NewReader(data), opts...)
			for {
				x, errA := a.Next()
				y, errB := b.Next()
				if errA != nil || errB != nil {
					if (errA == io.EOF) != (errB == io.EOF) || errA == nil || errB == nil {
						// MaxPartSize bounds the whole input in memory and one
						// token of a stream.
						if int64(len(data)) <= fuzzLimits.MaxPartSize {
							t.Fatalf("%v, %v", errA, errB)
						}
					}
					break
				}
				if x != y || a.Offset() != b.Offset() || !bytes.Equal(a.Raw(), b.Raw()) {
					t.Fatalf("%d %d %q, %d %d %q", x, a.Offset(), a.Raw(), y, b.Offset(), b.Raw())
				}
				for range a.Attrs() {
				}
			}
		}
	})
}
