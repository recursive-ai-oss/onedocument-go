package officeart

import (
	"encoding/binary"
	"errors"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/zipio"
)

// metafile is an OfficeArtBlipEMF of n zero bytes, deflated.
func metafile(n int, claim uint32) Record {
	head := make([]byte, 16+34)
	binary.LittleEndian.PutUint32(head[16:], claim)
	return Record{Type: BlipEMF, Data: append(head, zipio.DeflateZlib(make([]byte, n))...)}
}

func TestExpander(t *testing.T) {
	const size = 12 << 20
	e := NewExpander(diag.Limits{}, 1000)
	first := metafile(size, size)
	a, ok, err := e.Read(first)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	// The same record again is the same data, and costs nothing.
	for range 100 {
		if b, _, err := e.Read(first); err != nil || &b.Data[0] != &a.Data[0] {
			t.Fatal("read again", err)
		}
	}
	if _, _, err := e.Read(metafile(size, size)); err != nil {
		t.Fatal(err)
	}
	// The third passes on its own and not with the others, whatever it claims.
	for _, claim := range []uint32{size, 10} {
		if _, _, err := e.Read(metafile(size, claim)); !errors.Is(err, diag.ErrLimit) {
			t.Errorf("claim %d: %v", claim, err)
		}
	}
}
