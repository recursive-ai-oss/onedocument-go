package cfbio

import (
	"bufio"
	"io"
	"slices"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
)

// Item is a stream or storage of a file to be written.
type Item struct {
	// Path is the name of the item and of the storages that hold it, which
	// need no items of their own.
	Path string
	// Storage marks a storage; it then has no content.
	Storage bool
	CLSID   [16]byte
	// Size is the length of the stream, and Content must write exactly that
	// many bytes.
	Size    int64
	Content func(io.Writer) error
}

// Bytes is the item of a stream held in memory.
func Bytes(path string, data []byte) Item {
	return Item{Path: path, Size: int64(len(data)), Content: func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	}}
}

// maxFile keeps files clear of the range lock sector (2.8), which this writer
// does not allocate.
const maxFile = 0x7FFFFF00

type wnode struct {
	name               string
	item               *Item
	storage            bool
	children           []*wnode
	id                 uint32
	left, right, child uint32
	red                bool
	start              uint32
	order              int // position of the item in the list
}

func invalid(msg string) error {
	return diag.NewError(diag.ErrInvalid, "packaging.invalid-compound-file", diag.Location{}, msg)
}

func buildTree(items []Item) (*wnode, []*wnode, error) {
	root := &wnode{name: "Root Entry", storage: true}
	all := []*wnode{root}
	for i := range items {
		it := &items[i]
		at := root
		names := strings.Split(it.Path, "/")
		for depth, name := range names {
			if n := len(utf16.Encode([]rune(name))); n == 0 || n > 31 || strings.ContainsAny(name, `\:!`) {
				return nil, nil, invalid("a compound file name is empty, longer than 31 characters or holds a reserved character")
			}
			last := depth == len(names)-1
			var next *wnode
			for _, c := range at.children {
				if compareNames(c.name, name) == 0 {
					next = c
					break
				}
			}
			if next == nil {
				next = &wnode{name: name, storage: !last || it.Storage, id: uint32(len(all))}
				if last {
					next.item, next.order = it, i
				}
				at.children = append(at.children, next)
				all = append(all, next)
			} else if !next.storage || last && (!it.Storage || next.item != nil) {
				return nil, nil, invalid("two compound file items have one path")
			} else if last {
				next.item, next.order = it, i
			}
			at = next
		}
	}
	return root, all, nil
}

// link arranges sorted siblings as a balanced search tree. Every level but the
// last is full, so colouring the last one red and the rest black gives a valid
// red-black tree.
func link(s []*wnode) uint32 {
	full := 0 // depth of the deepest level
	for 1<<(full+1) <= len(s) {
		full++
	}
	perfect := len(s) == 1<<(full+1)-1
	var build func(s []*wnode, depth int) uint32
	build = func(s []*wnode, depth int) uint32 {
		if len(s) == 0 {
			return noStream
		}
		m := len(s) / 2
		n := s[m]
		n.red = depth == full && !perfect
		n.left, n.right = build(s[:m], depth+1), build(s[m+1:], depth+1)
		return n.id
	}
	return build(s, 0)
}

// Write writes a new compound file holding the items. The same items give the
// same bytes: no times are recorded. Sectors are 512 bytes (version 3).
//
// Contents are written without seeking and without being held in memory, in
// this order: first the streams of 4096 bytes or more, then the shorter ones,
// each group in the order of items. A short stream may therefore depend on
// what writing a long one computed.
func Write(w io.Writer, items []Item) error { return write(w, items, 9) }

// write is Write with the sector size as a power of two: 9 for version 3 and
// 12 for version 4.
func write(w io.Writer, items []Item, shift uint) error {
	size := int64(1) << shift
	per := size / 4
	root, all, err := buildTree(items)
	if err != nil {
		return err
	}
	for _, n := range all {
		if n.storage {
			slices.SortFunc(n.children, func(a, b *wnode) int { return compareNames(a.name, b.name) })
			n.child = link(n.children)
		}
	}
	root.left, root.right = noStream, noStream

	var large, small []*wnode
	var largeSectors, miniSectors int64
	for _, n := range all[1:] {
		if n.storage {
			continue
		}
		if n.item.Size < 0 || n.item.Size > maxFile {
			return diag.NewError(diag.ErrUnsupported, "packaging.compound-file-too-large", diag.Location{}, "a compound file of 2 GB or more cannot be written")
		}
		if n.item.Size >= cutoff {
			large = append(large, n)
			largeSectors += sectorsFor(n.item.Size, shift)
		} else {
			small = append(small, n)
			miniSectors += sectorsFor(n.item.Size, miniShift)
		}
	}
	// A storage item listed after its contents took its id early; contents are
	// written in the order of the items.
	order := func(a, b *wnode) int { return a.order - b.order }
	slices.SortFunc(large, order)
	slices.SortFunc(small, order)

	dirSectors := sectorsFor(int64(len(all))*entryLen, shift)
	miniFATSectors := sectorsFor(miniSectors*4, shift)
	streamSectors := sectorsFor(miniSectors<<miniShift, shift)
	data := dirSectors + miniFATSectors + largeSectors + streamSectors
	var nFAT, nDIF int64
	for {
		f := sectorsFor((data+nFAT+nDIF)*4, shift)
		var d int64
		if f > headerFATs {
			d = (f - headerFATs + per - 2) / (per - 1)
		}
		if f == nFAT && d == nDIF {
			break
		}
		nFAT, nDIF = f, d
	}
	if (1+nFAT+nDIF+data)<<shift > maxFile {
		return diag.NewError(diag.ErrUnsupported, "packaging.compound-file-too-large", diag.Location{}, "a compound file of 2 GB or more cannot be written")
	}

	// Lay the chains out one after another and fill the table as we go.
	fat := make([]uint32, nFAT*per)
	for i := range fat {
		fat[i] = freeSect
	}
	next := uint32(0)
	mark := func(n int64, v uint32) {
		for range n {
			fat[next] = v
			next++
		}
	}
	run := func(n int64) uint32 {
		if n == 0 {
			return endOfChain
		}
		start := next
		for i := range n {
			fat[next] = next + 1
			if i == n-1 {
				fat[next] = endOfChain
			}
			next++
		}
		return start
	}
	mark(nFAT, fatSect)
	mark(nDIF, difSect)
	dirStart := run(dirSectors)
	miniFATStart := run(miniFATSectors)
	for _, n := range large {
		n.start = run(sectorsFor(n.item.Size, shift))
	}
	root.start = run(streamSectors)

	miniFAT := make([]uint32, miniFATSectors*per)
	for i := range miniFAT {
		miniFAT[i] = freeSect
	}
	mini := uint32(0)
	for _, n := range small {
		count := sectorsFor(n.item.Size, miniShift)
		n.start = endOfChain
		if count > 0 {
			n.start = mini
		}
		for i := range count {
			miniFAT[mini] = mini + 1
			if i == count-1 {
				miniFAT[mini] = endOfChain
			}
			mini++
		}
	}

	bw := bufio.NewWriterSize(w, 32<<10)
	h := make([]byte, size) // version 4 pads the header to a sector
	copy(h, Magic)
	le.PutUint16(h[24:], 0x003E)
	le.PutUint16(h[26:], 3)
	if shift == 12 {
		le.PutUint16(h[26:], 4)
		le.PutUint32(h[40:], uint32(dirSectors))
	}
	le.PutUint16(h[28:], 0xFFFE)
	le.PutUint16(h[30:], uint16(shift))
	le.PutUint16(h[32:], miniShift)
	le.PutUint32(h[44:], uint32(nFAT))
	le.PutUint32(h[48:], dirStart)
	le.PutUint32(h[56:], cutoff)
	le.PutUint32(h[60:], miniFATStart)
	le.PutUint32(h[64:], uint32(miniFATSectors))
	firstDIF := uint32(endOfChain)
	if nDIF > 0 {
		firstDIF = uint32(nFAT)
	}
	le.PutUint32(h[68:], firstDIF)
	le.PutUint32(h[72:], uint32(nDIF))
	for i := range int64(headerFATs) {
		v := uint32(freeSect)
		if i < nFAT {
			v = uint32(i)
		}
		le.PutUint32(h[76+4*i:], v)
	}
	bw.Write(h)
	writeTable(bw, fat)
	for d := range nDIF {
		sec := make([]uint32, per)
		for i := range per - 1 {
			sec[i] = freeSect
			if n := headerFATs + d*(per-1) + i; n < nFAT {
				sec[i] = uint32(n)
			}
		}
		sec[per-1] = endOfChain
		if d < nDIF-1 {
			sec[per-1] = uint32(nFAT + d + 1)
		}
		writeTable(bw, sec)
	}
	for i := range dirSectors * (size / entryLen) {
		var n *wnode
		if i < int64(len(all)) {
			n = all[i]
		}
		writeEntry(bw, n, i == 0, miniSectors<<miniShift)
	}
	writeTable(bw, miniFAT)
	for _, n := range large {
		if err := writeContent(bw, n.item, shift); err != nil {
			return err
		}
	}
	for _, n := range small {
		if err := writeContent(bw, n.item, miniShift); err != nil {
			return err
		}
	}
	bw.Write(make([]byte, streamSectors<<shift-miniSectors<<miniShift))
	return bw.Flush()
}

// writeTable and writeEntry leave errors to the final Flush, which bufio keeps.
func writeTable(w *bufio.Writer, t []uint32) {
	var b [4]byte
	for _, v := range t {
		le.PutUint32(b[:], v)
		w.Write(b[:])
	}
}

func writeEntry(w *bufio.Writer, n *wnode, root bool, miniSize int64) {
	var e [entryLen]byte
	if n == nil {
		le.PutUint32(e[68:], noStream)
		le.PutUint32(e[72:], noStream)
		le.PutUint32(e[76:], noStream)
		w.Write(e[:])
		return
	}
	name := utf16.Encode([]rune(n.name))
	for i, c := range name {
		le.PutUint16(e[2*i:], c)
	}
	le.PutUint16(e[64:], uint16(2*len(name)+2))
	child := uint32(noStream)
	var size int64
	switch {
	case root:
		e[66], child, size = typeRoot, n.child, miniSize
	case n.storage:
		e[66], child = typeStorage, n.child
	default:
		e[66], size = typeStream, n.item.Size
	}
	if !n.red {
		e[67] = 1
	}
	le.PutUint32(e[68:], n.left)
	le.PutUint32(e[72:], n.right)
	le.PutUint32(e[76:], child)
	if n.item != nil {
		copy(e[80:96], n.item.CLSID[:])
	}
	if root || !n.storage {
		le.PutUint32(e[116:], n.start)
	}
	le.PutUint64(e[120:], uint64(size))
	w.Write(e[:])
}

type counted struct {
	w    io.Writer
	left int64
}

func (c *counted) Write(p []byte) (int, error) {
	if int64(len(p)) > c.left {
		return 0, invalid("a compound file stream is longer than declared")
	}
	n, err := c.w.Write(p)
	c.left -= int64(n)
	return n, err
}

func writeContent(w *bufio.Writer, it *Item, shift uint) error {
	if it.Size == 0 {
		return nil
	}
	if it.Content == nil {
		return invalid("a compound file stream has no content")
	}
	c := &counted{w: w, left: it.Size}
	if err := it.Content(c); err != nil {
		return err
	}
	if c.left != 0 {
		return invalid("a compound file stream is shorter than declared")
	}
	_, err := w.Write(make([]byte, sectorsFor(it.Size, shift)<<shift-it.Size))
	return err
}
