package limits

import (
	"testing"

	"recursiveai.org/go/onedocument/diag"
)

func TestExpanded(t *testing.T) {
	for _, c := range []struct{ size, want int64 }{
		{0, 32 << 20}, {1 << 10, 32 << 20}, {1 << 20, 200 << 20}, {1 << 40, 2 << 30},
	} {
		if got := Expanded(diag.Limits{}, c.size); got != c.want {
			t.Errorf("Expanded(%d) = %d, want %d", c.size, got, c.want)
		}
	}
	// A caller raises it, and lowers it.
	if got := Expanded(diag.Limits{MaxExpansionRatio: 1000}, 1<<20); got != 1000<<20 {
		t.Errorf("raised: %d", got)
	}
	if got := Expanded(diag.Limits{MaxTotalSize: 100}, 1<<20); got != 100 {
		t.Errorf("lowered: %d", got)
	}
}

func TestRepeats(t *testing.T) {
	var r Repeats
	a, b := make([]byte, 40<<20), make([]byte, 40<<20)
	// Each picture once, one of them once more, and no more than that.
	for i, c := range []struct {
		data []byte
		want bool
	}{{a, true}, {b, true}, {a, true}, {a, false}, {b, false}, {nil, true}} {
		if got := r.Allow(c.data); got != c.want {
			t.Errorf("step %d: %t", i, got)
		}
	}
}
