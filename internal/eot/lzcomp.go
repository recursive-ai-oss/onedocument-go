package eot

// The decompressor of MicroType Express, LZCOMP: an LZ77 whose literals,
// lengths and distances are coded with adaptive Huffman trees.

type bits struct {
	data []byte
	pos  int // in bits
	bad  bool
}

func (b *bits) bit() int {
	if b.pos >= 8*len(b.data) {
		b.bad = true
		return 0
	}
	v := int(b.data[b.pos>>3]>>(7-b.pos&7)) & 1
	b.pos++
	return v
}

func (b *bits) value(n int) int {
	v := 0
	for range n {
		v = v<<1 | b.bit()
	}
	return v
}

type node struct {
	up, left, right int
	symbol          int // -1 for an inner node
	weight          int
}

// huffman is an adaptive Huffman tree; node 1 is the root, and the nodes are
// kept in order of falling weight.
type huffman struct {
	tree []node
	leaf []int
}

func newHuffman(symbols int) *huffman {
	h := &huffman{tree: make([]node, 2*symbols), leaf: make([]int, symbols)}
	for i := 2; i < 2*symbols; i++ {
		h.tree[i].up, h.tree[i].weight = i/2, 1
	}
	for i := 1; i < symbols; i++ {
		h.tree[i].left, h.tree[i].right, h.tree[i].symbol = 2*i, 2*i+1, -1
	}
	for i := range symbols {
		h.tree[symbols+i].symbol, h.leaf[i] = i, symbols+i
	}
	for i := symbols - 1; i >= 1; i-- {
		h.tree[i].weight = h.tree[2*i].weight + h.tree[2*i+1].weight
	}
	// The trees start out expecting what the coded data holds most.
	if symbols > 256 && symbols < 512 {
		h.count(h.leaf[256])
		h.count(h.leaf[257])
		for range 12 {
			h.count(h.leaf[symbols-3])
		}
		for range 6 {
			h.count(h.leaf[symbols-2])
		}
	} else {
		for range 2 {
			for i := range symbols {
				h.count(h.leaf[i])
			}
		}
	}
	return h
}

// count adds one to the weight of a node and those above it.
func (h *huffman) count(a int) {
	t := h.tree
	for ; a > 1; a = t[a].up {
		weight := t[a].weight
		b := a - 1
		if t[b].weight == weight {
			for t[b].weight == weight {
				b--
			}
			if b++; b > 1 {
				h.swap(a, b)
				a = b
			}
		}
		t[a].weight = weight + 1
	}
	t[a].weight++
}

// swap exchanges two nodes of one weight, and what hangs below them.
func (h *huffman) swap(a, b int) {
	t := h.tree
	upA, upB := t[a].up, t[b].up
	t[a], t[b] = t[b], t[a]
	t[a].up, t[b].up = upA, upB
	for _, i := range [2]int{a, b} {
		if s := t[i].symbol; s >= 0 {
			h.leaf[s] = i
		} else {
			t[t[i].left].up, t[t[i].right].up = i, i
		}
	}
}

func (h *huffman) read(b *bits) int {
	a := 1
	for h.tree[a].symbol < 0 {
		if b.bit() != 0 {
			a = h.tree[a].right
		} else {
			a = h.tree[a].left
		}
	}
	s := h.tree[a].symbol
	h.count(a)
	return s
}

// preload is what both sides have before the first byte, to copy from.
func preload(dst []byte) []byte {
	for k := range 32 {
		for j := range 96 {
			dst = append(dst, byte(k), byte(j))
		}
	}
	for j := range 256 {
		dst = append(dst, byte(j), byte(j), byte(j), byte(j))
	}
	return dst
}

const preloadSize = 2*32*96 + 4*256

// unpack decompresses one block. A version other than 1 says first whether the
// bytes are also run-length coded.
func unpack(data []byte, version byte) ([]byte, error) {
	in := &bits{data: data}
	runs := version != 1 && in.bit() != 0
	distances, lengths := newHuffman(8), newHuffman(8)
	size := in.value(24)
	// The number of three-bit digits the longest distance needs.
	ranges := 1
	for 1<<(3*ranges) < size {
		ranges++
	}
	dup2 := 256 + 8*ranges
	symbols := newHuffman(dup2 + 3)
	// One compressed bit gives at most a bounded number of bytes, but a long
	// copy costs only a few, so the output grows as it is made.
	out := preload(make([]byte, 0, preloadSize+min(size, 8*len(data))))
	end := preloadSize + size
	for len(out) < end {
		if in.bad {
			return nil, errDamaged
		}
		switch s := symbols.read(in); {
		case s < 256:
			out = append(out, byte(s))
		case s >= dup2:
			out = append(out, out[len(out)-2*(s-dup2+1)])
		default:
			n := (s-256)/8 + 1
			digit, length := (s-256)%8, 0
			for {
				length = length<<2 | digit&3
				if length > end {
					return nil, errDamaged
				}
				if digit&4 == 0 || in.bad {
					break
				}
				digit = lengths.read(in)
			}
			length += 2
			distance := 0
			for range n {
				distance = distance<<3 | distances.read(in)
			}
			distance++
			if distance >= 512 {
				length++
			}
			// The distance is to the last byte of what is copied.
			from := len(out) - distance - length + 1
			if from < 0 || length > end-len(out) {
				return nil, errDamaged
			}
			for i := range length {
				out = append(out, out[from+i])
			}
		}
	}
	if in.bad {
		return nil, errDamaged
	}
	if runs {
		return expand(out[preloadSize:])
	}
	return out[preloadSize:], nil
}

// expand undoes the run-length coding: the first byte is the escape; escape, 0
// is the escape itself and escape, n, v is n times v.
func expand(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, nil
	}
	escape := data[0]
	var out []byte
	for i := 1; i < len(data); i++ {
		switch {
		case data[i] != escape:
			out = append(out, data[i])
		case i+1 < len(data) && data[i+1] == 0:
			out = append(out, escape)
			i++
		case i+2 < len(data):
			for range data[i+1] {
				out = append(out, data[i+2])
			}
			i += 2
		default:
			return nil, errDamaged
		}
		if len(out) > MaxFont {
			return nil, errDamaged
		}
	}
	return out, nil
}
