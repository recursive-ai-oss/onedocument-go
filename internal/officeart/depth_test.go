package officeart

import (
	"encoding/binary"
	"testing"

	"recursiveai.org/go/onedocument/diag"
)

func TestGroupDepthLimit(t *testing.T) {
	container := func(typ uint16, data []byte) []byte {
		b := binary.LittleEndian.AppendUint16([]byte{0x0F, 0}, typ)
		return append(binary.LittleEndian.AppendUint32(b, uint32(len(data))), data...)
	}
	// Three groups, one within the other, each with the shape of the group.
	var b []byte
	for range 3 {
		b = container(SpgrContainer, append(container(SpContainer, nil), b...))
	}
	for depth, tooDeep := range map[int]bool{0: false, 3: false, 2: true} {
		lim := diag.Limits{MaxRecursionDepth: depth}
		if got := TooDeep(b, lim); got != tooDeep {
			t.Errorf("depth %d: too deep %v", depth, got)
		}
		levels := 0
		for s := Shapes(b, lim); len(s) > 0; s = s[0].Children {
			levels++
		}
		if want := min(3, lim.Recursion(32)); levels != want {
			t.Errorf("depth %d: %d levels, want %d", depth, levels, want)
		}
	}
}
