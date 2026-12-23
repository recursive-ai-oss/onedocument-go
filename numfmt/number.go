package numfmt

import (
	"math"
	"strconv"
	"unicode/utf8"
)

// decimal is a non-negative number as Excel sees it: at most 15 significant
// digits. Its value is 0.d[0]d[1]…d[n-1] times ten to the power p.
type decimal struct {
	d    [15]byte // digit values 0 to 9
	n, p int
}

// toDecimal reduces x, which is finite and not negative, to 15 significant
// digits, correctly rounded from its exact binary value.
func toDecimal(x float64) (d decimal) {
	if x == 0 {
		return d
	}
	var buf [32]byte
	b := strconv.AppendFloat(buf[:0], x, 'e', 14, 64)
	// b is d.dddddddddddddde±XX
	d.d[0] = b[0] - '0'
	for i := 1; i < 15; i++ {
		d.d[i] = b[i+1] - '0'
	}
	e := 0
	for _, c := range b[18:] {
		e = e*10 + int(c-'0')
	}
	if b[17] == '-' {
		e = -e
	}
	d.n, d.p = 15, e+1
	d.trim()
	return d
}

func (d *decimal) trim() {
	for d.n > 0 && d.d[d.n-1] == 0 {
		d.n--
	}
	if d.n == 0 {
		d.p = 0
	}
}

// keep rounds d to its first k digits, half away from zero.
func (d *decimal) keep(k int) {
	if k >= d.n {
		return
	}
	if k < 0 {
		*d = decimal{}
		return
	}
	up := d.d[k] >= 5
	d.n = k
	if up {
		i := k - 1
		for ; i >= 0 && d.d[i] == 9; i-- {
			d.n--
		}
		if i < 0 {
			d.d[0], d.n = 1, 1
			d.p++
			return
		}
		d.d[i]++
	}
	d.trim()
}

// round rounds d to the given number of decimal places.
func (d *decimal) round(places int) { d.keep(d.p + places) }

// at returns the digit at index i, counting from the first significant digit.
func (d *decimal) at(i int) byte {
	if i < 0 || i >= d.n {
		return 0
	}
	return d.d[i]
}

// intLen is the number of digits before the decimal point.
func (d *decimal) intLen() int { return max(d.p, 0) }

// place writes what the placeholder with index j out of count shows of the
// integer part of d, which is right-aligned: the first placeholder takes every
// digit the others have no room for. With force, the last placeholder shows a
// digit even when the value has none. sep, if not empty, groups thousands.
func (w *writer) place(d *decimal, ch byte, j, count int, force bool, sep string) {
	m := d.intLen()
	from := count - 1 - j // the position, counted from the right, of this placeholder
	to := from
	if j == 0 {
		to = max(m-1, from)
	}
	for q := to; q >= from; q-- {
		switch {
		case q < m:
			w.digit(d.at(m - 1 - q))
		case ch == '0' || force && q == 0:
			w.digit(0)
		case ch == '?':
			w.dst = append(w.dst, ' ')
			continue
		default:
			continue
		}
		if sep != "" && q > 0 && q%3 == 0 {
			w.dst = append(w.dst, sep...)
		}
	}
}

// number writes a section of digit placeholders, plain or scientific.
func (w *writer) number(s *section, abs float64, sign bool) {
	d := toDecimal(abs)
	if d.n > 0 {
		d.p += s.scale
	}
	exp := 0
	if s.sci {
		if d.n > 0 {
			// The exponent is a multiple of the number of integer
			// placeholders, so ##0.0E+0 gives engineering notation.
			step := max(s.ints, 1)
			lead := 1
			if s.ints == 0 {
				lead = 0
			}
			e := d.p - lead
			exp = e / step * step
			if e%step < 0 {
				exp -= step
			}
			for {
				m := d
				m.p -= exp
				m.round(s.decs)
				if m.p <= s.ints {
					d = m
					break
				}
				exp += step
			}
		}
	} else {
		d.round(s.decs)
	}
	// A number that rounds to zero loses its sign, unless the section has no
	// placeholders to round it with.
	if sign && (d.n > 0 || !s.hasDigits && abs != 0) {
		w.dst = append(w.dst, '-')
	}
	sep := ""
	if s.group {
		sep = w.sep.Group
	}
	// The number of decimal places that hold a digit.
	shown := max(min(d.n-d.p, s.decs), s.shownDecs)
	var e decimal
	if s.sci {
		e = toDecimal(math.Abs(float64(exp)))
	}
	for i := range s.toks {
		t := &s.toks[i]
		switch t.kind {
		case tokDigit:
			switch t.role {
			case roleInt:
				ch := t.ch
				if s.sci && abs == 0 {
					ch = '0' // a zero mantissa fills every integer placeholder
				}
				w.place(&d, ch, t.n, s.ints, false, sep)
			case roleDec:
				switch {
				case t.n < shown:
					w.digit(d.at(d.p + t.n))
				case t.ch == '?':
					w.dst = append(w.dst, ' ')
				}
			case roleExp:
				w.place(&e, t.ch, t.n, s.exps, exp == 0, "")
			}
		case tokPoint:
			// Without integer placeholders the integer digits go here, also in a
			// code with no placeholder at all: Excel shows 3 under 1.5 as 13.5.
			if s.ints == 0 {
				w.place(&d, '#', 0, 1, false, sep)
			}
			w.dst = append(w.dst, w.sep.Decimal...)
		case tokExp:
			w.dst = append(w.dst, 'E')
			if exp < 0 {
				w.dst = append(w.dst, '-')
			} else if t.ch == '+' {
				w.dst = append(w.dst, '+')
			}
		default:
			w.common(t)
		}
	}
}

// maxNumerator is the largest numerator a fraction can show.
const maxNumerator = math.MaxInt32

// convergent returns the last continued-fraction convergent of x whose
// denominator is at most maxDen and whose numerator fits in 31 bits. It is
// what Excel shows, and is not always the closest fraction.
func convergent(x float64, maxDen int) (num, den float64, ok bool) {
	a := math.Floor(x)
	if a > maxNumerator {
		return 0, 0, false
	}
	num, den = a, 1
	pnum, pden := 1.0, 0.0
	whole := math.Round(x)
	for i := 0; i < 64; i++ {
		rest := x - a
		if rest <= 0 {
			break
		}
		x = 1 / rest
		a = math.Floor(x)
		n, d := float64(a*num)+pnum, float64(a*den)+pden
		if !(d <= float64(maxDen)) || n > maxNumerator {
			if i == 0 {
				// Not even one step fits: the number is rounded instead.
				return whole, 1, whole <= maxNumerator
			}
			break
		}
		pnum, pden, num, den = num, den, n, d
	}
	return num, den, true
}

func (w *writer) fraction(s *section, abs float64, sign bool) Status {
	x := abs
	if s.scale != 0 {
		x *= math.Pow10(s.scale)
		if math.IsInf(x, 0) {
			return NotRepresentable
		}
	}
	whole, frac := 0.0, x
	if s.ints > 0 {
		whole = math.Floor(x)
		frac = x - whole
	}
	var num, den float64
	if s.fixedDen > 0 {
		den = float64(s.fixedDen)
		scaled := float64(frac * den)
		if scaled > maxNumerator {
			return NotRepresentable
		}
		r := toDecimal(scaled)
		r.round(0)
		for i := 0; i < r.p; i++ {
			num = num*10 + float64(r.at(i))
		}
	} else {
		maxDen := 1
		for range s.dens {
			maxDen *= 10
		}
		var ok bool
		if num, den, ok = convergent(frac, maxDen-1); !ok {
			return NotRepresentable
		}
	}
	if s.ints > 0 && num == den {
		whole, num = whole+1, 0
	}
	if s.ints == 0 && num == 0 {
		sign = false
	}
	if sign && abs != 0 {
		w.dst = append(w.dst, '-')
	}
	blank := s.ints > 0 && num == 0 && !s.numZero
	sep := ""
	if s.group {
		sep = w.sep.Group
	}
	wd, nd, dd := toDecimal(whole), toDecimal(num), toDecimal(den)
	for i := range s.toks {
		t := &s.toks[i]
		switch t.kind {
		case tokDigit:
			switch t.role {
			case roleInt:
				w.place(&wd, t.ch, t.n, s.ints, num == 0, sep)
			case roleNum:
				if blank {
					w.dst = append(w.dst, ' ')
				} else {
					w.place(&nd, t.ch, t.n, s.nums, true, "")
				}
			case roleDen:
				// The denominator is left-aligned.
				switch {
				case blank:
					w.dst = append(w.dst, ' ')
				case t.n == 0:
					for range s.denZeros - dd.p {
						w.digit(0)
					}
					w.place(&dd, '#', 0, 1, false, "")
				case t.ch == '?' && t.n >= max(dd.p, s.denZeros):
					w.dst = append(w.dst, ' ')
				}
			}
		case tokDen:
			if blank {
				for range t.n {
					w.dst = append(w.dst, ' ')
				}
			} else {
				w.place(&dd, '#', 0, 1, false, "")
			}
		case tokSlash:
			if blank {
				w.dst = append(w.dst, ' ')
			} else {
				w.dst = append(w.dst, '/')
			}
		default:
			w.common(t)
		}
	}
	return OK
}

// general writes x as the General format does, in at most the width of the
// options. It reports false when the width is too small for the number.
func (w *writer) general(x float64) bool {
	width := w.o.GeneralWidth
	if width <= 0 {
		width = 11
	}
	d := toDecimal(x)
	if w.places != nil {
		// Fractions round as in the plain form; whole digits are all kept.
		switch {
		case d.p > 0:
			d.round(max(11-d.p-1, 0))
		case d.p > -9:
			d.round(9)
		}
		start := len(w.dst)
		w.spell(&d)
		return w.o.GeneralWidth <= 0 || utf8.RuneCount(w.dst[start:]) <= w.o.GeneralWidth
	}
	if d.n == 0 {
		w.digit(0)
		return true
	}
	// The scientific form: as many digits as fit beside E+nn.
	sci, e := d, d.p-1
	var digits int
	for {
		expLen := 4
		if e >= 100 || e <= -100 {
			expLen = 5
		}
		if digits = width - expLen; digits > 1 {
			digits-- // the decimal point
		}
		sci = d
		sci.keep(max(digits, 1))
		if sci.p-1 == e {
			break
		}
		e = sci.p - 1
	}
	fits := digits >= 1

	// The plain form: what fits after the point.
	plain := d
	if d.p > 0 {
		plain.round(max(width-d.p-1, 0))
		if plain.p > width {
			if !fits {
				return false
			}
			w.scientific(&sci)
			return true
		}
	} else {
		// Below one the plain form wins unless the scientific form keeps
		// more of the digits.
		plain.round(max(width-2, 0))
		if fits && sci.n > plain.n {
			w.scientific(&sci)
			return true
		}
	}
	if plain.n == 0 {
		w.digit(0)
		return true
	}
	if plain.p <= 0 {
		w.digit(0)
	} else {
		for i := range plain.p {
			w.digit(plain.at(i))
		}
	}
	if plain.n > plain.p {
		w.dst = append(w.dst, w.sep.Decimal...)
		for i := plain.p; i < plain.n; i++ {
			w.digit(plain.at(i))
		}
	}
	return true
}

func (w *writer) scientific(d *decimal) {
	w.digit(d.at(0))
	if d.n > 1 {
		w.dst = append(w.dst, w.sep.Decimal...)
		for i := 1; i < d.n; i++ {
			w.digit(d.at(i))
		}
	}
	e := d.p - 1
	w.dst = append(w.dst, 'E')
	if e < 0 {
		w.dst = append(w.dst, '-')
		e = -e
	} else {
		w.dst = append(w.dst, '+')
	}
	if e >= 100 {
		w.digit(byte(e / 100))
	}
	w.digit(byte(e / 10 % 10))
	w.digit(byte(e % 10))
}
