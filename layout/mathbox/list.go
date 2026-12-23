package mathbox

import (
	"recursiveai.org/go/onedocument/equation"
	"recursiveai.org/go/onedocument/layout/mathbox/mathtable"
	"recursiveai.org/go/onefont"
)

// style is the size and placement an argument is set in (The TeXbook,
// chapter 17).
type style struct {
	display, cramped bool
	// level is 0 for text size, 1 for script, 2 for script of script.
	level int
}

func (s style) script() style {
	return style{cramped: s.cramped, level: min(s.level+1, 2)}
}

func (s style) cramp() style {
	s.cramped = true
	return s
}

func (l *layouter) percent(level int) int64 {
	switch level {
	case 1:
		return int64(max(1, min(l.consts[mathtable.ScriptPercentScaleDown], 100)))
	case 2:
		return int64(max(1, min(l.consts[mathtable.ScriptScriptPercentScaleDown], 100)))
	}
	return 100
}

// size is the em size of a style, for text of the size base.
func (l *layouter) size(st style, base Length) Length {
	return Length(mulDiv(int64(base), l.percent(st.level), 100))
}

// k is a constant of the font as a length in the style.
func (l *layouter) k(st style, c mathtable.Constant) Length {
	return l.scaled(int64(l.consts[c]), l.size(st, l.o.Size))
}

// atom is one thing of a list with its spacing class.
type atom struct {
	class class
	b     *box
	// text is the character, for an atom that is one.
	text rune
	// align marks an alignment point, which draws nothing.
	align bool
	// manual is a stated line break, alignAt the operator it lines up under.
	manual  bool
	alignAt int
	size    Length
	color   string
}

func (l *layouter) format(it equation.Item, p equation.RunProperties) Format {
	var f Format
	if l.o.Format != nil {
		f = l.o.Format(it)
	} else {
		f = Format{Size: Length(p.Size) * (Point / 2), Color: p.Color, Font: p.Font}
	}
	if f.Size <= 0 {
		f.Size = l.o.Size
	}
	f.Size = min(f.Size, maxSize)
	if f.Color == "" {
		f.Color = l.o.Color
	}
	return f
}

// run adds the characters of a run.
func (l *layouter) run(out []atom, it equation.Item, st style, inArray bool) []atom {
	p := it.RunProperties()
	f := l.format(it, p)
	size := l.size(st, f.Size)
	face, family := l.face, l.family
	if p.Normal && f.Font != "" {
		if other, name := l.o.Fonts.Face(f.Font, p.Bold, p.Italic); other != nil {
			face, family = other, name
		}
	}
	first := true
	for _, r := range it.Text() {
		if l.atoms >= maxAtoms {
			l.note("math.limit")
			break
		}
		l.atoms++
		a := atom{size: size, color: f.Color}
		if first {
			first = false
			a.manual, a.alignAt = p.Break, p.AlignAt
			if p.Align && inArray {
				out = append(out, atom{align: true})
			}
		}
		if r == '&' && inArray && !p.Normal && !p.Literal {
			out = append(out, atom{align: true})
			continue
		}
		if r < 0x20 {
			r = ' '
		}
		shown := r
		if !p.Normal {
			shown = mathRune(r, p.Script, p.Style, p.StyleSet)
			if shown != r && face.GlyphIndex(shown) == 0 {
				if other, _ := l.o.Fonts.Covering(shown, false, false); other == nil || other.GlyphIndex(shown) == 0 {
					shown = r
				}
			}
			if !p.Literal {
				a.class = classOf(shown)
			}
		}
		a.text = shown
		if face != l.face && face.GlyphIndex(shown) != 0 {
			a.b = l.glyph(face, family, face.GlyphIndex(shown), size, f.Color, string(shown))
			a.b.single = true
		} else {
			a.b = l.char(shown, size, f.Color)
		}
		out = append(out, a)
	}
	return out
}

// list reads an argument as atoms.
func (l *layouter) list(a equation.Arg, st style, depth int, inArray bool) []atom {
	var out []atom
	if depth > equation.MaxDepth {
		l.note("math.limit")
		return nil
	}
	for it := range a.Items() {
		if l.atoms >= maxAtoms {
			l.note("math.limit")
			break
		}
		switch it.Kind() {
		case equation.Run:
			out = l.run(out, it, st, inArray)
		case equation.Unknown:
			l.note("math.unknown-element")
		default:
			l.atoms++
			out = append(out, l.object(it, st, depth+1))
		}
	}
	return out
}

// arg sets an argument as one box.
func (l *layouter) arg(a equation.Arg, st style, depth int) *box {
	if n := a.Size(); n != 0 {
		st.level = max(0, min(st.level-n, 2))
	}
	return l.hlist(l.list(a, st, depth, false), st)
}

// spaces gives the space before each atom, after turning the binary operators
// that have nothing to join into ordinary characters.
func spaces(atoms []atom, st style) []Length {
	prev := -1
	for i := range atoms {
		a := &atoms[i]
		if a.align {
			continue
		}
		if a.class == classBin && (prev < 0 || atoms[prev].class == classBin || atoms[prev].class == classOp ||
			atoms[prev].class == classRel || atoms[prev].class == classOpen || atoms[prev].class == classPunct) {
			a.class = classOrd
		}
		if prev >= 0 && atoms[prev].class == classBin && (a.class == classRel || a.class == classClose || a.class == classPunct) {
			atoms[prev].class = classOrd
		}
		prev = i
	}
	out := make([]Length, len(atoms))
	prev = -1
	for i := range atoms {
		if atoms[i].align {
			continue
		}
		if prev >= 0 {
			n := spacing[atoms[prev].class][atoms[i].class]
			if n < 0 {
				n = -n
				if st.level > 0 {
					n = 0
				}
			}
			size := atoms[i].size
			if atoms[prev].size > 0 {
				size = atoms[prev].size
			}
			out[i] = Length(mulDiv(int64(size), mu[n], 18))
		}
		prev = i
	}
	return out
}

// join sets atoms from..to side by side, without the space before the first.
func (l *layouter) join(atoms []atom, gaps []Length, from, to int) *box {
	out := &box{}
	n := 0
	for i := from; i < to; i++ {
		a := &atoms[i]
		if a.align {
			continue
		}
		if n > 0 {
			out.w += gaps[i]
		}
		l.put(out, a.b, out.w, 0)
		out.w += a.b.w
		if n++; n == 1 {
			out.single, out.id, out.ic = a.b.single, a.b.id, a.b.ic
		} else {
			out.single, out.id, out.ic = false, onefont.GlyphID(0), 0
		}
	}
	return out
}

func (l *layouter) hlist(atoms []atom, st style) *box {
	// One box as it is needs no copy.
	if len(atoms) == 1 && !atoms[0].align {
		return atoms[0].b
	}
	return l.join(atoms, spaces(atoms, st), 0, len(atoms))
}
