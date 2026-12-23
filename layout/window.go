package layout

import (
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

// Shaping holds some hundred bytes for every character, so a very long
// paragraph is shaped a stretch at a time. A line is taken from the stretch
// only if it ends well before the stretch does, where nothing that follows
// could have changed it; otherwise a new stretch starts with the line.
const (
	windowRunes = 1 << 16
	windowGuard = 1 << 12
)

// window is the stretch of a long paragraph that is shaped. In such a
// paragraph the position of a line is that of its first character.
type window struct {
	mu    sync.Mutex
	fonts *Fonts
	cache *fontCache
	p     Paragraph
	// starts holds the position of every span, and the length after them.
	starts []int

	s        *Shaped
	from, to int
	// span, pos and byte are a place already found in a span's text.
	span, pos, byte int
	subs            []Substitution
}

// long reports whether p is to be shaped in windows. Text that may run right
// to left is not: its order is settled over the paragraph as a whole.
func long(p *Paragraph) bool {
	size := 0
	for i := range p.Spans {
		size += len(p.Spans[i].Text) + 1
	}
	if size <= windowRunes || p.RightToLeft {
		return false
	}
	for i := range p.Spans {
		if strings.ContainsFunc(p.Spans[i].Text, func(r rune) bool {
			return r >= 0x590 && r < 0x900 || r >= 0x200F && r <= 0x2069 && isDirection(r) ||
				r >= 0xFB1D && r < 0xFF00 || r >= 0x10800 && r < 0x1F000
		}) {
			return false
		}
	}
	return true
}

func isDirection(r rune) bool {
	return r == 0x200F || r >= 0x202A && r <= 0x202E || r >= 0x2066
}

// runes is the number of positions a span takes.
func (sp *Span) runes() int {
	if sp.Kind == TextSpan {
		return utf8.RuneCountInString(sp.Text)
	}
	return 1
}

func (f *Fonts) shapeLong(p Paragraph, cache *fontCache) (*Shaped, error) {
	w := &window{fonts: f, cache: cache, p: p, starts: make([]int, len(p.Spans)+1), span: -1}
	for i := range p.Spans {
		w.starts[i+1] = w.starts[i] + p.Spans[i].runes()
	}
	if err := w.move(0, windowRunes); err != nil {
		return nil, err
	}
	return &Shaped{p: p, long: w}, nil
}

func (w *window) total() int { return w.starts[len(w.starts)-1] }

// skip is the byte offset n characters after that at b.
func skip(text string, b, n int) int {
	for ; n > 0 && b < len(text); n-- {
		_, size := utf8.DecodeRuneInString(text[b:])
		b += size
	}
	return b
}

// offset is where the character at position at starts in the text of span i. It
// is remembered, for the next stretch starts further on.
func (w *window) offset(i, at int) int {
	pos, b := w.starts[i], 0
	if w.span == i && w.pos <= at {
		pos, b = w.pos, w.byte
	}
	w.span, w.pos, w.byte = i, at, skip(w.p.Spans[i].Text, b, at-pos)
	return w.byte
}

// move shapes the stretch of about size characters from position at, ending
// it after a space where there is one.
func (w *window) move(at, size int) error {
	first := sort.SearchInts(w.starts, at+1) - 1
	p := w.p
	if at > 0 {
		p.FirstLine, p.Label = 0, nil
	}
	p.Spans = nil
	to, cut := at, false
	for i := first; i < len(w.p.Spans) && to < at+size; i++ {
		sp := w.p.Spans[i]
		from, end := max(at, w.starts[i]), w.starts[i+1]
		if sp.Kind == TextSpan {
			sp.Start += from - w.starts[i]
			a := w.offset(i, from)
			if end <= at+size {
				sp.Text = sp.Text[a:]
			} else {
				end = at + size
				b := skip(sp.Text, a, end-from)
				if k := strings.LastIndexByte(sp.Text[a:b], ' '); k >= 0 {
					end -= utf8.RuneCountInString(sp.Text[a+k+1 : b])
					b = a + k + 1
				}
				sp.Text, cut = sp.Text[a:b], true
			}
		}
		p.Spans = append(p.Spans, sp)
		// What follows a span cut short is not part of the stretch.
		if to = end; cut {
			break
		}
	}
	s, err := w.fonts.shapeWhole(p, w.cache)
	if err != nil {
		return err
	}
	w.s, w.from, w.to = s, at, to
	for _, sub := range s.subs {
		if !slices.ContainsFunc(w.subs, func(o Substitution) bool { return o.Requested == sub.Requested }) {
			w.subs = append(w.subs, sub)
		}
	}
	return nil
}

// line breaks off the line at position at with cut, which is given the shaped
// stretch and the position within it.
func (w *window) line(at int, cut func(s *Shaped, at int) (Line, bool)) (Line, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	at = max(0, min(at, w.total()))
	size := windowRunes
	for {
		if at < w.from || at >= w.to && w.to < w.total() {
			// The same fonts shaped the first window, so this cannot fail.
			if w.move(at, size) != nil {
				return Line{Next: w.total(), Last: true}, true
			}
		}
		s := w.s
		n := len(s.clusters)
		local := sort.Search(n, func(i int) bool { return s.clusters[i].a >= at-w.from })
		l, ok := cut(s, local)
		if !ok && l.Next == 0 {
			return l, false
		}
		if w.to < w.total() && l.Next > n-windowGuard {
			if at == w.from {
				size *= 2
			}
			if w.move(at, size) != nil {
				return Line{Next: w.total(), Last: true}, true
			}
			continue
		}
		if l.Next < n {
			l.Next = w.from + s.clusters[l.Next].a
		} else {
			l.Next = w.to
		}
		l.First = at == 0
		return l, ok
	}
}

// widths is [Shaped.Widths] a stretch at a time. The widest of a paragraph
// this long is far past any page, and the sum of the stretches serves.
func (w *window) widths() (narrowest, widest Length) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for at := 0; at < w.total(); {
		if w.move(at, windowRunes) != nil {
			break
		}
		n, m := w.s.Widths()
		// Every stretch is measured with the room of a first line, as a paragraph
		// shaped whole is.
		if at > 0 {
			n, m = n+max(0, w.p.FirstLine), m+max(0, w.p.FirstLine)
		}
		narrowest, widest = max(narrowest, n), widest+m
		// The next stretch starts at the last place a line may end, so that no
		// word is measured in two parts.
		next := w.to
		for i := len(w.s.clusters) - 1; i > 0 && next < w.total(); i-- {
			if w.s.clusters[i].brk && w.s.clusters[i].a > 0 {
				next = w.from + w.s.clusters[i].a
				break
			}
		}
		at = next
	}
	return narrowest, max(widest, narrowest)
}
