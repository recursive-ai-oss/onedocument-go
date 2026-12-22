// Package cfbio reads and writes compound files ([MS-CFB]). It is the seam
// behind which the container implementation can be replaced, so it offers no
// more than the module needs: streams and storages by path, and writing a whole
// new file.
//
// Paths are storage and stream names joined by "/", which no name may contain
// ([MS-CFB] 2.6.1); the empty path is the root storage. Names may begin with
// control characters, such as "\x05SummaryInformation", and are matched without
// regard to case.
package cfbio

import (
	"encoding/binary"
	"io"
	"io/fs"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
)

// Magic starts every compound file.
const Magic = "\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1"

const (
	headerLen  = 512
	entryLen   = 128
	headerFATs = 109        // DIFAT entries in the header (2.2)
	maxSector  = 0xFFFFFFFA // higher values are markers (2.1)
	difSect    = 0xFFFFFFFC
	fatSect    = 0xFFFFFFFD
	endOfChain = 0xFFFFFFFE
	freeSect   = 0xFFFFFFFF
	noStream   = 0xFFFFFFFF
	miniShift  = 6
	cutoff     = 4096 // streams shorter than this live in the mini stream

	typeStorage = 1
	typeStream  = 2
	typeRoot    = 5
)

var le = binary.LittleEndian

// Entry is a stream or storage.
type Entry struct {
	Name    string
	Storage bool
	// Size is the length of a stream in bytes, and 0 for a storage.
	Size  int64
	CLSID [16]byte
}

type node struct {
	Entry
	start    uint32
	children []uint32
}

// Reader reads one compound file. It may be used by several goroutines if its
// source may.
type Reader struct {
	r     io.ReaderAt
	shift uint
	count int64 // sectors in the file
	fat   []uint32
	nodes []node // index 0 is the root
	lim   diag.Limits

	miniFirst uint32
	miniOnce  sync.Once
	miniFAT   []uint32
	mini      *stream // the stream that holds the mini sectors
	miniErr   error
}

func damaged(msg string) error {
	return diag.NewError(diag.ErrFormat, "packaging.damaged", diag.Location{}, msg)
}

func (f *Reader) readFull(p []byte, off int64) error {
	if got, err := f.r.ReadAt(p, off); got < len(p) {
		if err == nil || err == io.EOF {
			return damaged("the compound file is truncated")
		}
		return err
	}
	return nil
}

func (f *Reader) sector(n uint32, p []byte) error {
	if int64(n) >= f.count {
		return damaged("a compound file sector is outside the file")
	}
	return f.readFull(p, (int64(n)+1)<<f.shift)
}

// chain follows an allocation table from start to the end-of-chain mark and
// returns the first need sectors. A chain that ends with the mark cannot have
// visited a sector twice, and one that runs longer than the table loops, so
// every call terminates.
func chain(table []uint32, start uint32, need, bound int64) ([]uint32, error) {
	if need == 0 {
		return nil, nil
	}
	if need > bound {
		return nil, damaged("a compound file stream is longer than the file")
	}
	out := make([]uint32, 0, need)
	s := start
	for steps := int64(0); s != endOfChain; steps++ {
		if steps >= bound || int64(s) >= bound || int64(s) >= int64(len(table)) {
			return nil, damaged("a compound file sector chain loops or leaves the file")
		}
		if int64(len(out)) < need {
			out = append(out, s)
		}
		s = table[s]
	}
	if int64(len(out)) < need {
		return nil, damaged("a compound file sector chain is shorter than its stream")
	}
	return out, nil
}

// NewReader reads the allocation table and the directory of the compound file
// of the given size in r. At most lim.MaxParts directory entries are accepted.
// Damage is an error matching [diag.ErrFormat].
func NewReader(r io.ReaderAt, size int64, lim diag.Limits) (*Reader, error) {
	f := &Reader{r: r, lim: lim.WithDefaults()}
	var h [headerLen]byte
	if size < headerLen {
		return nil, damaged("the compound file is truncated")
	}
	if err := f.readFull(h[:], 0); err != nil {
		return nil, err
	}
	shift := uint(le.Uint16(h[30:]))
	if string(h[:8]) != Magic || shift != 9 && shift != 12 {
		return nil, damaged("not a compound file")
	}
	f.shift = shift
	f.count = max(size>>shift-1, 0)
	if size&(1<<shift-1) != 0 {
		f.count++ // a short last sector
	}
	f.count = min(f.count, maxSector)
	if err := f.readFAT(h[:]); err != nil {
		return nil, err
	}
	f.miniFirst = le.Uint32(h[60:])
	if err := f.readDirectory(le.Uint32(h[48:])); err != nil {
		return nil, err
	}
	return f, nil
}

func (f *Reader) readFAT(h []byte) error {
	nFAT := int64(le.Uint32(h[44:]))
	per := int64(1) << (f.shift - 2)
	// A real file needs no more table sectors than cover its sectors.
	if nFAT > f.count || nFAT > f.count/per+2 {
		return damaged("the compound file declares too many table sectors")
	}
	at := make([]uint32, 0, nFAT)
	for i := 0; i < headerFATs && int64(len(at)) < nFAT; i++ {
		at = append(at, le.Uint32(h[76+4*i:]))
	}
	sec := make([]byte, 1<<f.shift)
	for difat, steps := le.Uint32(h[68:]), int64(0); int64(len(at)) < nFAT && difat <= maxSector; steps++ {
		if steps > f.count {
			return damaged("the compound file table chain loops")
		}
		if err := f.sector(difat, sec); err != nil {
			return err
		}
		for i := 0; i < len(sec)-4 && int64(len(at)) < nFAT; i += 4 {
			at = append(at, le.Uint32(sec[i:]))
		}
		difat = le.Uint32(sec[len(sec)-4:])
	}
	f.fat = make([]uint32, 0, int64(len(at))*per)
	for _, n := range at {
		if err := f.sector(n, sec); err != nil {
			return err
		}
		for i := 0; i < len(sec); i += 4 {
			f.fat = append(f.fat, le.Uint32(sec[i:]))
		}
	}
	return nil
}

func (f *Reader) readDirectory(start uint32) error {
	per := 1 << f.shift / entryLen
	var dir []byte
	sec := make([]byte, 1<<f.shift)
	for s, steps := start, int64(0); s <= maxSector; steps++ {
		if steps >= f.count || int64(s) >= int64(len(f.fat)) {
			return damaged("the compound file directory chain loops or leaves the file")
		}
		if len(dir)/entryLen >= f.lim.MaxParts+per {
			return &diag.LimitError{Limit: "MaxParts", Max: int64(f.lim.MaxParts)}
		}
		if err := f.sector(s, sec); err != nil {
			return err
		}
		dir = append(dir, sec...)
		s = f.fat[s]
	}
	n := uint32(len(dir) / entryLen)
	if n == 0 {
		return damaged("the compound file has no directory")
	}
	// The children of a storage form a binary tree of siblings (2.6.4). Every
	// entry is taken at most once, so a looping tree cannot keep the walk going.
	raw := func(id uint32) []byte { return dir[int(id)*entryLen : (int(id)+1)*entryLen] }
	seen := make([]bool, n)
	seen[0] = true
	f.nodes = []node{f.decode(raw(0))}
	type job struct {
		parent int
		child  uint32
	}
	queue := []job{{0, le.Uint32(raw(0)[76:])}}
	for len(queue) > 0 {
		q := queue[0]
		queue = queue[1:]
		// An in-order walk lists the siblings in their sorted order.
		var stack []uint32
		for id := q.child; ; {
			for id != noStream && id < n && !seen[id] {
				seen[id] = true
				stack = append(stack, id)
				id = le.Uint32(raw(id)[68:])
			}
			if len(stack) == 0 {
				break
			}
			id = stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			e := raw(id)
			if kind := e[66]; kind == typeStorage || kind == typeStream {
				if nd := f.decode(e); nd.Name != "" {
					at := len(f.nodes)
					f.nodes = append(f.nodes, nd)
					f.nodes[q.parent].children = append(f.nodes[q.parent].children, uint32(at))
					if len(f.nodes) > f.lim.MaxParts+1 {
						return &diag.LimitError{Limit: "MaxParts", Max: int64(f.lim.MaxParts)}
					}
					if kind == typeStorage {
						queue = append(queue, job{at, le.Uint32(e[76:])})
					}
				}
			}
			id = le.Uint32(e[72:])
		}
	}
	return nil
}

func (f *Reader) decode(e []byte) node {
	var nd node
	if length := int(le.Uint16(e[64:])); length >= 2 && length <= 64 {
		name := make([]uint16, length/2-1)
		for i := range name {
			name[i] = le.Uint16(e[2*i:])
		}
		nd.Name = string(utf16.Decode(name))
	}
	nd.Storage = e[66] != typeStream
	copy(nd.CLSID[:], e[80:96])
	if e[66] == typeStream || e[66] == typeRoot {
		nd.start = le.Uint32(e[116:])
		size := le.Uint64(e[120:])
		// Version 3 writers may leave rubbish in the high half (2.6.1).
		if f.shift == 9 {
			size &= 0xFFFFFFFF
		}
		nd.Size = int64(min(size, 1<<62))
	}
	return nd
}

func (f *Reader) find(path string) (*node, bool) {
	nd := &f.nodes[0]
	if path == "" {
		return nd, true
	}
	for _, name := range strings.Split(path, "/") {
		var next *node
		for _, c := range nd.children {
			if compareNames(f.nodes[c].Name, name) == 0 {
				next = &f.nodes[c]
				break
			}
		}
		if next == nil {
			return nil, false
		}
		nd = next
	}
	return nd, true
}

// Stat returns the stream or storage at path.
func (f *Reader) Stat(path string) (Entry, bool) {
	nd, ok := f.find(path)
	if !ok {
		return Entry{}, false
	}
	return nd.Entry, true
}

// List returns what the storage at path holds, in the order of the directory
// tree. It returns nil if there is no storage at path.
func (f *Reader) List(path string) []Entry {
	nd, ok := f.find(path)
	if !ok {
		return nil
	}
	out := make([]Entry, len(nd.children))
	for i, c := range nd.children {
		out[i] = f.nodes[c].Entry
	}
	return out
}

// Open returns the stream at path. Nothing is read until the stream is. A path
// that names no stream is an error matching [fs.ErrNotExist].
func (f *Reader) Open(path string) (*io.SectionReader, error) {
	nd, ok := f.find(path)
	if !ok || nd.Storage {
		return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	}
	s, err := f.stream(nd)
	if err != nil {
		return nil, err
	}
	return io.NewSectionReader(s, 0, nd.Size), nil
}

// ReadFile returns the whole of the stream at path, which may be no longer than
// the MaxPartSize limit.
func (f *Reader) ReadFile(path string) ([]byte, error) {
	s, err := f.Open(path)
	if err != nil {
		return nil, err
	}
	if s.Size() > f.lim.MaxPartSize {
		return nil, &diag.LimitError{Limit: "MaxPartSize", Max: f.lim.MaxPartSize, Location: diag.Location{Part: path}}
	}
	p := make([]byte, s.Size())
	if n, err := s.ReadAt(p, 0); n < len(p) {
		return nil, err
	}
	return p, nil
}

// stream maps offsets in a stream to offsets in its source.
type stream struct {
	src     io.ReaderAt
	shift   uint
	base    int64 // offset of sector 0 in src
	sectors []uint32
	size    int64
}

func (s *stream) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fs.ErrInvalid
	}
	var done int
	for len(p) > 0 && off < s.size {
		i := off >> s.shift
		within := off & (1<<s.shift - 1)
		// Consecutive sectors are read in one go.
		n := int64(1)<<s.shift - within
		for j := i + 1; n < int64(len(p)) && j < int64(len(s.sectors)) && s.sectors[j] == s.sectors[j-1]+1; j++ {
			n += 1 << s.shift
		}
		n = min(n, int64(len(p)), s.size-off)
		got, err := s.src.ReadAt(p[:n], s.base+int64(s.sectors[i])<<s.shift+within)
		done += got
		if int64(got) < n {
			if err == nil || err == io.EOF {
				err = damaged("the compound file is truncated")
			}
			return done, err
		}
		p = p[n:]
		off += n
	}
	if len(p) > 0 {
		return done, io.EOF
	}
	return done, nil
}

func sectorsFor(size int64, shift uint) int64 { return (size + 1<<shift - 1) >> shift }

func (f *Reader) regular(start uint32, size int64) (*stream, error) {
	if size > f.count<<f.shift {
		return nil, damaged("a compound file stream is longer than the file")
	}
	sectors, err := chain(f.fat, start, sectorsFor(size, f.shift), f.count)
	if err != nil {
		return nil, err
	}
	return &stream{src: f.r, shift: f.shift, base: 1 << f.shift, sectors: sectors, size: size}, nil
}

func (f *Reader) loadMini() {
	if f.mini, f.miniErr = f.regular(f.nodes[0].start, f.nodes[0].Size); f.miniErr != nil {
		return
	}
	sec := make([]byte, 1<<f.shift)
	for s, steps := f.miniFirst, int64(0); s <= maxSector; steps++ {
		if steps >= f.count || int64(s) >= int64(len(f.fat)) {
			f.miniErr = damaged("the compound file mini table chain loops or leaves the file")
			return
		}
		if f.miniErr = f.sector(s, sec); f.miniErr != nil {
			return
		}
		for i := 0; i < len(sec); i += 4 {
			f.miniFAT = append(f.miniFAT, le.Uint32(sec[i:]))
		}
		s = f.fat[s]
	}
}

func (f *Reader) stream(nd *node) (*stream, error) {
	if nd.Size >= cutoff {
		return f.regular(nd.start, nd.Size)
	}
	if nd.Size == 0 {
		return &stream{shift: miniShift}, nil
	}
	f.miniOnce.Do(f.loadMini)
	if f.miniErr != nil {
		return nil, f.miniErr
	}
	sectors, err := chain(f.miniFAT, nd.start, sectorsFor(nd.Size, miniShift), f.mini.size>>miniShift)
	if err != nil {
		return nil, err
	}
	return &stream{src: f.mini, shift: miniShift, sectors: sectors, size: nd.Size}, nil
}

// RootEntries returns the streams and storages directly in the root storage.
func RootEntries(r io.ReaderAt, size int64, lim diag.Limits) ([]Entry, error) {
	f, err := NewReader(r, size, lim)
	if err != nil {
		return nil, err
	}
	return f.List(""), nil
}

// compareNames orders names as the directory tree does: the shorter first, and
// names of one length by their upper-cased UTF-16 code units (2.6.4).
func compareNames(a, b string) int {
	x, y := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	if len(x) != len(y) {
		if len(x) < len(y) {
			return -1
		}
		return 1
	}
	for i := range x {
		c, d := upper(x[i]), upper(y[i])
		if c != d {
			if c < d {
				return -1
			}
			return 1
		}
	}
	return 0
}

func upper(c uint16) uint16 {
	if c >= 0xD800 && c < 0xE000 {
		return c
	}
	if u := unicode.ToUpper(rune(c)); u <= 0xFFFF {
		return uint16(u)
	}
	return c
}
