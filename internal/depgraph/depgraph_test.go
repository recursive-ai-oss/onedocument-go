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
		level := o.Levels(n, members, output, func(i int32, yield func(Rect)) {
			for _, r := range reads[i] {
				yield(r)
			}
		})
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
