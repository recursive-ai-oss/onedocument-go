package depgraph

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// The index is checked against the obvious way of answering the same
// questions.
func TestAgainstSearch(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for trial := range 400 {
		const rows, cols = 12, 5
		var outputs []Output
		var rects []Rect
		for row := int32(1); row <= rows; row++ {
			for col := uint16(1); col <= cols; col++ {
				if rng.IntN(3) == 0 {
					r := Rect{0, row, row, col, col}
					outputs = append(outputs, Output{int32(len(outputs)), r})
					rects = append(rects, r)
				}
			}
		}
		n := len(outputs)
		reads := make([][]Rect, n)
		for i := range reads {
			for range rng.IntN(3) {
				r1, c1 := int32(1+rng.IntN(rows)), uint16(1+rng.IntN(cols))
				r := Rect{0, r1, r1 + int32(rng.IntN(3)/2*rng.IntN(5)), c1, c1 + uint16(rng.IntN(5)/4*2)}
				reads[i] = append(reads[i], r)
			}
		}
		hits := func(r, o Rect) bool {
			return r.Row1 <= o.Row2 && o.Row1 <= r.Row2 && r.Col1 <= o.Col2 && o.Col1 <= r.Col2
		}
		o := NewOwners(1, outputs)
		output := func(i int32) Rect { return rects[i] }
		var members []int32
		for i := range n {
			if rng.IntN(5) != 0 {
				members = append(members, int32(i))
			}
		}
		rng.Shuffle(len(members), func(i, j int) { members[i], members[j] = members[j], members[i] })
		given := slices.Clone(members)
		levels := o.Levels(members, output, func(i int32, yield func(Rect)) {
			for _, r := range reads[i] {
				yield(r)
			}
		})
		level := make([]int32, n)
		for i, m := range members {
			level[m] = levels[i]
			if i > 0 && (uint32(levels[i-1]) > uint32(levels[i]) || levels[i-1] == levels[i] && members[i-1] >= m) {
				t.Fatalf("trial %d: members %v with levels %v are out of order", trial, members, levels)
			}
		}
		slices.Sort(given)
		sorted := slices.Clone(members)
		if slices.Sort(sorted); !slices.Equal(given, sorted) {
			t.Fatalf("trial %d: members changed from %v to %v", trial, given, sorted)
		}
		// Levels by repeated relaxation; what never settles is circular.
		want := make([]int32, n)
		for range n + 2 {
			for _, m := range members {
				l := int32(1)
				for _, r := range reads[m] {
					for _, other := range members {
						if hits(r, rects[other]) {
							l = max(l, want[other]+1)
						}
					}
				}
				want[m] = l
			}
		}
		for _, m := range members {
			w := want[m]
			if w > int32(n) {
				w = -1
			}
			if level[m] != w {
				t.Fatalf("trial %d: node %d has level %d, want %d; reads %v of %v, members %v", trial, m, level[m], w, reads, rects, members)
			}
		}

		set := o.NewSet(n, members, output)
		for _, m := range members {
			if rng.IntN(3) == 0 {
				set.Remove(m, rects[m])
			}
		}
		readers := NewReaders()
		for i := range n {
			for _, r := range reads[i] {
				readers.Add(r, int32(i))
			}
		}
		readers.Build()
		for range 3 {
			for _, rs := range reads {
				for _, r := range rs {
					var got, want []int32
					set.Each(r, func(m int32) { got = append(got, m) })
					for i := range n {
						if set.Has(int32(i)) && hits(r, rects[i]) {
							want = append(want, int32(i))
						}
					}
					slices.Sort(got)
					if !slices.Equal(got, want) {
						t.Fatalf("trial %d: members in %v: %v, want %v", trial, r, got, want)
					}
				}
			}
			taken := map[[2]int]bool{}
			for range 4 {
				row, col := int32(1+rng.IntN(rows)), uint16(1+rng.IntN(cols))
				var got, want []int32
				readers.Take(0, row, col, func(m int32) { got = append(got, m) })
				for i := range n {
					for k, r := range reads[i] {
						if hits(r, Rect{0, row, row, col, col}) && !taken[[2]int{i, k}] {
							taken[[2]int{i, k}] = true
							want = append(want, int32(i))
						}
					}
				}
				slices.Sort(got)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Fatalf("trial %d: readers of %d,%d: %v, want %v", trial, row, col, got, want)
				}
			}
			readers.Reset()
		}
	}
}

// Members far apart in a long column are found, over stretches without any.
func TestSetInLongColumn(t *testing.T) {
	const n = 20000
	outputs := make([]Output, n)
	for i := range outputs {
		outputs[i] = Output{int32(i), Rect{0, int32(i + 1), int32(i + 1), 1, 1}}
	}
	o := NewOwners(1, outputs)
	members := []int32{0, 63, 64, 4095, 4096, 4097, 12345, n - 1}
	set := o.NewSet(n, members, func(i int32) Rect { return outputs[i].Rect })
	set.Remove(64, outputs[64].Rect)
	for _, r := range [][2]int32{{1, n}, {64, 65}, {2, 4096}, {4097, 12345}, {4099, n - 1}, {n, n}} {
		var got, want []int32
		set.Each(Rect{0, r[0], r[1], 1, 1}, func(m int32) { got = append(got, m) })
		for _, m := range members {
			if m != 64 && m+1 >= r[0] && m+1 <= r[1] {
				want = append(want, m)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("rows %v: %v, want %v", r, got, want)
		}
	}
}
