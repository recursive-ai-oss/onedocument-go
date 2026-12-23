package layout

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onefont"
)

type clusterKind uint8

const (
	kText clusterKind = iota
	kSpace
	kTab
	kSoftHyphen
	kObject
	kLineBreak
	kPageBreak
	kColumnBreak
)

func (k clusterKind) isBreak() bool { return k >= kLineBreak }

// cluster is what a line cannot be broken inside.
type cluster struct {
	a, b   int // the runes
	item   int32
	g0, g1 int32 // the glyphs
	adv    Length
	kind   clusterKind
	brk    bool // a line may end before it
	level  uint8
}

// item is a stretch of one span shaped with one face.
type item struct {
	span   int
	style  *Style
	entry  *fontEntry
	size   Length
	raise  Length
	rtl    bool
	asc    Length
	desc   Length
	height Length // of an object
	width  Length
}

type glyph struct {
	id        onefont.GlyphID
	x, y, adv Length
}

// Shaped is a paragraph ready to be broken into lines. It does not change and
// may be used by several goroutines.
type Shaped struct {
	p        Paragraph
	runeSpan []int32 // the span of every rune
	runeAt   []int32 // its index within the span
	shown    []rune  // as drawn
	clusters []cluster
	items    []item
	glyphs   []glyph

	label      []item // one per face of the label
	labelRuns  []shapedLabel
	labelWidth Length
	markItem   item
	hyphens    map[int32]Run // by item, for the optional hyphens
	subs       []Substitution

	// long is set for a paragraph shaped in windows, and then only p is set
	// beside it.
	long *window
}

type shapedLabel struct {
	text   string
	glyphs []glyph
	width  Length
}

// Substitutions returns the families that were asked for and not found, once
// each.
func (s *Shaped) Substitutions() []Substitution {
	if w := s.long; w != nil {
		w.mu.Lock()
		defer w.mu.Unlock()
		return slices.Clone(w.subs)
	}
	return s.subs
}

var plainStyle = &Style{}

func styleOr(s *Style) *Style {
	if s == nil {
		return plainStyle
	}
	return s
}

type slot uint8

const (
	slotASCII slot = iota
	slotHigh
	slotEastAsia
	slotComplex
)

func isEastAsian(r rune) bool {
	return r >= 0x1100 && (r <= 0x11FF || r >= 0x2E80 && r <= 0x9FFF || r >= 0xA000 && r <= 0xA4CF || r >= 0xAC00 && r <= 0xD7AF ||
		r >= 0xF900 && r <= 0xFAFF || r >= 0xFE30 && r <= 0xFE4F || r >= 0xFF00 && r <= 0xFFEF || r >= 0x20000 && r <= 0x3FFFF)
}

func isComplex(r rune) bool {
	return r >= 0x0590 && r <= 0x109F || r >= 0x1780 && r <= 0x17FF || r >= 0xFB1D && r <= 0xFDFF || r >= 0xFE70 && r <= 0xFEFF
}

// slotOf picks the font of a character (ECMA-376 Part 1, 17.3.2.26).
func slotOf(r rune, st *Style) slot {
	switch {
	case st.Complex || isComplex(r):
		return slotComplex
	case isEastAsian(r):
		return slotEastAsia
	case r < 0x80:
		return slotASCII
	case st.EastAsiaHint && (r >= 0x2000 && r <= 0x27BF || r >= 0x00A1 && r <= 0x00FF && !unicode.IsLetter(r)):
		return slotEastAsia
	}
	return slotHigh
}

// face is the font a style asks for in a slot.
type face struct {
	family       string
	size         Length
	bold, italic bool
}

func (st *Style) face(s slot) face {
	f := face{family: st.Font, size: st.Size, bold: st.Bold, italic: st.Italic}
	switch s {
	case slotHigh:
		if st.HighFont != "" {
			f.family = st.HighFont
		}
	case slotEastAsia:
		if st.EastAsiaFont != "" {
			f.family = st.EastAsiaFont
		}
	case slotComplex:
		if st.ComplexFont != "" {
			f.family = st.ComplexFont
		}
		if st.SizeComplex > 0 {
			f.size = st.SizeComplex
		}
		f.bold, f.italic = st.BoldComplex, st.ItalicComplex
	}
	if f.family == "" {
		f.family = "Times New Roman"
	}
	if f.size <= 0 {
		f.size = 10 * Point
	}
	f.size = min(f.size, 2000*Point)
	return f
}

// fontCache remembers what the paragraphs of one layout have looked up: a face
// for a family, and a face for a character that one lacks.
type fontCache struct {
	found   map[face]foundFont
	covered map[coverKey]*fontEntry
	shaper  onefont.Shaper
	options map[optionKey][]onefont.ShapeOption

	// Room that shaping a paragraph needs and does not keep, used again for
	// the next.
	seg      onefont.Segmenter
	breaks   []onefont.LineBreak
	logical  []rune
	byteRune []int32
	mayBreak []bool
	levels   []uint8

	// shaped holds what short stretches shaped to, so that the values, marks
	// and labels that come again and again are shaped once.
	shaped map[shapedKey]shapedText

	// single and glyphs are the room of texts set directly.
	single shaper
	glyphs []glyph
}

// The stretches remembered are short and no more than this many.
const maxShapedText, maxShaped = 32, 4096

type shapedKey struct {
	text    string
	entry   *fontEntry
	size    Length
	scale   int
	options optionKey
}

type shapedText struct {
	glyphs   []glyph
	clusters []int
}

// maxScratch is the longest paragraph whose room is held on to.
const maxScratch = 1 << 13

// room returns n zeroed elements, in *s when they are few enough to keep.
func room[T any](s *[]T, n int) []T {
	if n > maxScratch {
		return make([]T, n)
	}
	if n > cap(*s) {
		*s = make([]T, n)
	}
	out := (*s)[:n]
	clear(out)
	return out
}

type foundFont struct {
	entry *fontEntry
	kind  SubstitutionKind
}

type coverKey struct {
	r            rune
	bold, italic bool
}

func newFontCache() *fontCache {
	return &fontCache{found: map[face]foundFont{}, covered: map[coverKey]*fontEntry{}, options: map[optionKey][]onefont.ShapeOption{}}
}

type shaper struct {
	s     *Shaped
	fonts *Fonts
	cache *fontCache
	run   onefont.Run
	asked map[string]bool
	// Storage used again from item to item.
	at     []int
	groups []group
}

// group is the glyphs of one cluster of a shaped run.
type group struct {
	at     int
	g0, g1 int32
}

func (sh *shaper) covering(r rune, bold, italic bool) *fontEntry {
	key := coverKey{r, bold, italic}
	e, ok := sh.cache.covered[key]
	if !ok {
		e = sh.fonts.covering(r, bold, italic)
		sh.cache.covered[key] = e
	}
	return e
}

// replaced records a font stood in for, each family once.
func (sh *shaper) replaced(s Substitution) {
	if !sh.asked[s.Requested] {
		sh.asked[s.Requested] = true
		sh.s.subs = append(sh.s.subs, s)
	}
}

// match is the font of the set that serves a face.
func (c *fontCache) match(fonts *Fonts, f face) foundFont {
	key := face{family: f.family, bold: f.bold, italic: f.italic}
	found, ok := c.found[key]
	if !ok {
		found.entry, found.kind = fonts.match(f.family, f.bold, f.italic)
		c.found[key] = found
	}
	return found
}

func (sh *shaper) resolve(f face) *fontEntry {
	found := sh.cache.match(sh.fonts, f)
	if e := found.entry; e != nil && found.kind != Exact {
		sh.replaced(Substitution{f.family, e.family, found.kind})
	}
	return found.entry
}

func (sh *shaper) newItem(span int, st *Style, e *fontEntry, size Length, rtl bool) item {
	it := item{span: span, style: st, entry: e, size: size, rtl: rtl, raise: max(-1000*Point, min(1000*Point, st.Raise))}
	switch {
	case st.Superscript:
		it.size, it.raise = scale(size, 65, 100), it.raise+scale(size, 35, 100)
	case st.Subscript:
		it.size, it.raise = scale(size, 65, 100), it.raise-scale(size, 14, 100)
	}
	m := e.metrics
	upem := int64(max(m.UnitsPerEm, 1))
	// The ascent includes the line gap, as word processors set it.
	it.asc = max(0, Length(mulDiv(int64(m.Ascender)+int64(max(m.LineGap, 0)), int64(it.size), upem))+it.raise)
	it.desc = max(0, Length(mulDiv(-int64(m.Descender), int64(it.size), upem))-it.raise)
	return it
}

type optionKey struct {
	rtl, kern bool
	language  string
}

func shapeOptions(dir onefont.Direction, key optionKey) []onefont.ShapeOption {
	// Word sets ligatures and kerning only where a run asks for them.
	features := []onefont.Feature{{Tag: onefont.MakeTag("liga")}, {Tag: onefont.MakeTag("clig")}}
	if !key.kern {
		features = append(features, onefont.Feature{Tag: onefont.MakeTag("kern")})
	}
	opts := []onefont.ShapeOption{onefont.WithDirection(dir), onefont.WithFeatures(features...)}
	if key.language != "" {
		opts = append(opts, onefont.WithLanguage(key.language))
	}
	return opts
}

// glyphsOf shapes text with an item's face and appends its glyphs, in the order
// they are drawn, returning the byte offset of the cluster of each.
func (sh *shaper) glyphsOf(dst []glyph, clusters []int, text string, it *item) ([]glyph, []int, error) {
	dir := onefont.DirectionLTR
	if it.rtl {
		dir = onefont.DirectionRTL
	}
	key := optionKey{it.rtl, it.style.Kern > 0 && it.size >= it.style.Kern, it.style.Language}
	var memo shapedKey
	if len(text) <= maxShapedText {
		memo = shapedKey{text, it.entry, it.size, it.style.Scale, key}
		if t, ok := sh.cache.shaped[memo]; ok {
			return append(dst, t.glyphs...), append(clusters, t.clusters...), nil
		}
	}
	first, firstCluster := len(dst), len(clusters)
	opts, ok := sh.cache.options[key]
	if !ok {
		opts = shapeOptions(dir, key)
		sh.cache.options[key] = opts
	}
	face := it.entry.get()
	if err := sh.cache.shaper.Shape(&sh.run, text, face, opts...); err != nil {
		return dst, clusters, diag.NewError(diag.ErrFormat, "layout.shaping", diag.Location{}, err.Error())
	}
	upem := int64(max(it.entry.metrics.UnitsPerEm, 1))
	pct := int64(100)
	if it.style.Scale > 0 {
		pct = int64(min(it.style.Scale, 600))
	}
	size := int64(it.size)
	for i, id := range sh.run.Glyphs {
		dst = append(dst, glyph{id: id,
			x:   Length(mulDiv(int64(sh.run.OffsetX[i])*size, pct, upem*100)),
			y:   Length(mulDiv(int64(sh.run.OffsetY[i]), size, upem)),
			adv: Length(mulDiv(int64(sh.run.AdvanceX[i])*size, pct, upem*100))})
		clusters = append(clusters, sh.run.Clusters[i])
	}
	if memo.entry != nil && len(sh.cache.shaped) < maxShaped {
		if sh.cache.shaped == nil {
			sh.cache.shaped = map[shapedKey]shapedText{}
		}
		// The text is a piece of the paragraph's, which is not to be held.
		memo.text = strings.Clone(text)
		sh.cache.shaped[memo] = shapedText{slices.Clone(dst[first:]), slices.Clone(clusters[firstCluster:])}
	}
	return dst, clusters, nil
}

// Shape shapes a paragraph with the fonts of the set. It fails with
// [diag.ErrUnsupported] when the set has no usable font.
func (f *Fonts) Shape(p Paragraph) (*Shaped, error) { return f.shape(p, newFontCache()) }

func (f *Fonts) shape(p Paragraph, cache *fontCache) (*Shaped, error) {
	if long(&p) {
		return f.shapeLong(p, cache)
	}
	return f.shapeWhole(p, cache)
}

func (f *Fonts) shapeWhole(p Paragraph, cache *fontCache) (*Shaped, error) {
	s := &Shaped{p: p}
	sh := &shaper{s: s, fonts: f, cache: cache, asked: map[string]bool{}}

	// The text the break and direction rules read, and the text drawn.
	total := 0
	for i := range p.Spans {
		if p.Spans[i].Kind == TextSpan {
			total += utf8.RuneCountInString(p.Spans[i].Text)
		} else {
			total++
		}
	}
	logical := room(&cache.logical, total)[:0]
	s.shown, s.runeSpan, s.runeAt = make([]rune, 0, total), make([]int32, 0, total), make([]int32, 0, total)
	s.clusters, s.glyphs = make([]cluster, 0, total), make([]glyph, 0, total)
	s.items = make([]item, 0, len(p.Spans))
	for i := range p.Spans {
		sp := &p.Spans[i]
		var text string
		switch sp.Kind {
		case TextSpan:
			text = sp.Text
		case TabSpan:
			text = "\t"
		case ObjectSpan:
			text = "\uFFFC"
			if m, ok := sp.Source.(*MathSource); ok {
				for _, sub := range m.replaced {
					sh.replaced(sub)
				}
			}
		default:
			text = "\u2028"
		}
		k := 0
		for _, r := range text {
			if sp.Kind == TextSpan && (r < 0x20 || r == 0x2028 || r == 0x2029 || r == 0x85) {
				r = ' '
			}
			shown := r
			switch {
			case r == 0x2011:
				shown = '-'
			case sp.Kind == TextSpan && styleOr(sp.Style).Caps:
				shown = unicode.ToUpper(r)
			}
			logical = append(logical, r)
			s.shown = append(s.shown, shown)
			s.runeSpan = append(s.runeSpan, int32(i))
			s.runeAt = append(s.runeAt, int32(k))
			k++
		}
	}
	n := len(logical)

	text := string(logical)
	byteRune := room(&cache.byteRune, len(text)+1)
	for i, k := 0, 0; i < len(text); k++ {
		_, size := utf8.DecodeRuneInString(text[i:])
		byteRune[i] = int32(k)
		i += size
	}
	byteRune[len(text)] = int32(n)
	mayBreak := room(&cache.mayBreak, n+1)
	breaks := cache.seg.AppendLineBreaks(cache.breaks[:0], text)
	for _, b := range breaks {
		mayBreak[byteRune[b.Pos]] = true
	}
	if cap(breaks) <= maxScratch {
		cache.breaks = breaks
	}
	if p.OfficeBrackets {
		officeBrackets(logical, mayBreak)
	}

	levels := room(&cache.levels, n)
	base := uint8(0)
	if p.RightToLeft {
		base = 1
	}
	if p.RightToLeft || strings.ContainsFunc(text, func(r rune) bool { return r >= 0x0590 }) {
		dir := onefont.DirectionLTR
		if p.RightToLeft {
			dir = onefont.DirectionRTL
		}
		last := base
		for i, l := range onefont.ResolveBidi(text, dir).Levels() {
			if i >= n {
				break
			}
			if uint8(l) <= 127 {
				last = uint8(l)
			}
			levels[i] = last
		}
	}

	mark := styleOr(p.Mark)
	mf := mark.face(slotASCII)
	var e *fontEntry
	if p.Mark == nil && len(p.Spans) > 0 {
		// No mark was asked for, so the default font that stands for it is
		// not one to report as replaced.
		e, _ = sh.fonts.match(mf.family, mf.bold, mf.italic)
	} else {
		e = sh.resolve(mf)
	}
	if e == nil {
		return nil, diag.NewError(diag.ErrUnsupported, "layout.no-font", diag.Location{}, "layout has no font to draw with")
	}
	s.markItem = sh.newItem(-1, mark, e, mf.size, false)

	// Cut the text into stretches of one span, direction and face.
	for i := 0; i < n; {
		span := int(s.runeSpan[i])
		sp := &p.Spans[span]
		st := styleOr(sp.Style)
		if sp.Kind != TextSpan || logical[i] == 0xAD {
			sl := slotASCII
			fc := st.face(sl)
			it := sh.newItem(span, st, sh.resolve(fc), fc.size, levels[i]&1 == 1)
			c := cluster{a: i, b: i + 1, item: int32(len(s.items)), level: levels[i]}
			switch sp.Kind {
			case TabSpan:
				c.kind = kTab
			case LineBreakSpan:
				c.kind = kLineBreak
			case PageBreakSpan:
				c.kind = kPageBreak
			case ColumnBreakSpan:
				c.kind = kColumnBreak
			case ObjectSpan:
				c.kind = kObject
				it.width = max(0, min(sp.Width, maxTwips*twip))
				it.height = max(0, min(sp.Height, maxTwips*twip))
				it.asc, it.desc, c.adv = it.height, max(0, min(sp.Depth, maxTwips*twip)), it.width
			default:
				c.kind = kSoftHyphen
			}
			s.items = append(s.items, it)
			s.clusters = append(s.clusters, c)
			i++
			continue
		}
		var fc face
		var use *fontEntry
		small := false
		j := i
		for ; j < n && int(s.runeSpan[j]) == span && levels[j] == levels[i] && logical[j] != 0xAD; j++ {
			r := s.shown[j]
			if j > i && (unicode.Is(unicode.M, r) || r == 0x200C || r == 0x200D) {
				continue
			}
			sl := slotOf(r, st)
			want := st.face(sl)
			isSmall := st.SmallCaps && !st.Caps && unicode.IsLower(r)
			if isSmall {
				want.size = scale(want.size, 80, 100)
				r = unicode.ToUpper(r)
			}
			entry := sh.resolve(want)
			if r != ' ' && r != 0xA0 && entry.get().GlyphIndex(r) == 0 {
				if other := sh.covering(r, want.bold, want.italic); other != nil {
					entry = other
				}
			}
			// A space stays with the font before it.
			if r == ' ' && j > i && want.size == fc.size {
				continue
			}
			if j == i {
				fc, use, small = want, entry, isSmall
			} else if entry != use || want.size != fc.size || isSmall != small {
				break
			}
			s.shown[j] = r
		}
		it := sh.newItem(span, st, use, fc.size, levels[i]&1 == 1)
		if err := sh.add(it, i, j, levels[i]); err != nil {
			return nil, err
		}
		i = j
	}

	for i := range s.clusters {
		c := &s.clusters[i]
		c.brk = i > 0 && (mayBreak[c.a] || p.BreakAnywhere)
		if c.kind == kText && c.b == c.a+1 && logical[c.a] == ' ' {
			c.kind = kSpace
		}
	}

	for i := range s.clusters {
		if c := &s.clusters[i]; c.kind == kSoftHyphen {
			if s.hyphens == nil {
				s.hyphens = map[int32]Run{}
			}
			it := &s.items[c.item]
			gs, _, err := sh.glyphsOf(nil, nil, "-", it)
			if err != nil {
				return nil, err
			}
			r := s.runOf(it)
			r.Kind, r.Text = HyphenRun, "-"
			for _, g := range gs {
				r.Glyphs = append(r.Glyphs, Glyph{ID: g.id, X: r.Width + g.x, Y: g.y, Advance: g.adv})
				r.Width += g.adv
			}
			s.hyphens[c.item] = r
		}
	}

	if l := p.Label; l != nil && l.Text != "" {
		if err := sh.label(l); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// officeBrackets corrects where lines may end beside brackets; see
// [Paragraph.OfficeBrackets].
func officeBrackets(text []rune, mayBreak []bool) {
	opening := func(r rune) bool { return r == '(' || r == '[' || r == '{' }
	closing := func(r rune) bool { return r == ')' || r == ']' || r == '}' }
	// last is the last rune before i that is no space.
	var last rune
	for i := 1; i < len(text); i++ {
		before, r := text[i-1], text[i]
		if before != ' ' {
			last = before
		}
		switch {
		case before == ' ' && r != ' ' && (closing(r) || opening(last)):
			mayBreak[i] = true
		case closing(before) && opening(r):
			mayBreak[i] = false
		}
	}
}

// add shapes the runes i to j as one item.
func (sh *shaper) add(it item, i, j int, level uint8) error {
	s := sh.s
	index := int32(len(s.items))
	s.items = append(s.items, it)
	text := string(s.shown[i:j])
	first := len(s.glyphs)
	gs, at, err := sh.glyphsOf(s.glyphs, sh.at[:0], text, &it)
	if err != nil {
		return err
	}
	s.glyphs, sh.at = gs, at
	// The glyphs of a cluster are together, and clusters never turn back: in
	// reading order, a right-to-left run holds them last first.
	groups := sh.groups[:0]
	for k, b := range at {
		if n := len(groups); n > 0 && groups[n-1].at == b {
			groups[n-1].g1++
			continue
		}
		g := int32(first + k)
		groups = append(groups, group{b, g, g + 1})
	}
	if it.rtl {
		slices.Reverse(groups)
	}
	sh.groups = groups
	runes, off := i, 0
	var open *cluster
	flush := func(end int) {
		if open != nil {
			open.b = end
			open.adv += it.style.LetterSpacing
		}
	}
	for _, r := range text {
		var g group
		starts := len(groups) > 0 && groups[0].at <= off
		if starts {
			g, groups = groups[0], groups[1:]
		}
		if starts || open == nil {
			flush(runes)
			s.clusters = append(s.clusters, cluster{a: runes, item: index, g0: g.g0, g1: g.g1, level: level})
			open = &s.clusters[len(s.clusters)-1]
			for _, x := range s.glyphs[g.g0:g.g1] {
				open.adv += x.adv
			}
		}
		off += utf8.RuneLen(r)
		runes++
	}
	flush(runes)
	return nil
}

// label shapes a list label, face by face.
func (sh *shaper) label(l *Label) error {
	s := sh.s
	st := styleOr(l.Style)
	text := []rune(l.Text)
	for i := 0; i < len(text); {
		var use *fontEntry
		var fc face
		j := i
		for ; j < len(text); j++ {
			want := st.face(slotOf(text[j], st))
			entry := sh.resolve(want)
			if text[j] != ' ' && entry.get().GlyphIndex(text[j]) == 0 {
				if other := sh.covering(text[j], want.bold, want.italic); other != nil {
					entry = other
				}
			}
			if j == i {
				use, fc = entry, want
			} else if entry != use || want.size != fc.size {
				break
			}
		}
		it := sh.newItem(-1, st, use, fc.size, s.p.RightToLeft)
		part := string(text[i:j])
		gs, _, err := sh.glyphsOf(nil, nil, part, &it)
		if err != nil {
			return err
		}
		w := Length(0)
		for _, g := range gs {
			w += g.adv
		}
		w += st.LetterSpacing * Length(j-i)
		s.label = append(s.label, it)
		s.labelRuns = append(s.labelRuns, shapedLabel{part, gs, w})
		s.labelWidth += w
		i = j
	}
	return nil
}
