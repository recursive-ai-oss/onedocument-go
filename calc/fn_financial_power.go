package calc

import "math"

// power is x to the y. For a whole y it carries the rounding errors along, so
// that compounding over hundreds of periods is exact to the last digit, which
// math.Pow is not.
func power(x, y float64) float64 {
	if y != math.Trunc(y) || math.Abs(y) > 1<<20 {
		return math.Pow(x, y)
	}
	hi, lo := 1.0, 0.0
	bh, bl := x, 0.0
	for n := int(math.Abs(y)); n > 0; n >>= 1 {
		if n&1 != 0 {
			hi, lo = mulPair(hi, lo, bh, bl)
		}
		if n > 1 {
			bh, bl = mulPair(bh, bl, bh, bl)
		}
	}
	if math.IsInf(hi, 0) || math.IsNaN(hi+lo) || hi == 0 {
		return math.Pow(x, y)
	}
	if y < 0 {
		q := 1 / hi
		return q + float64(q*(math.FMA(-q, hi, 1)-float64(q*lo)))
	}
	return hi + lo
}

// mulPair multiplies two numbers, each held as a value and its error.
func mulPair(ah, al, bh, bl float64) (float64, float64) {
	p := float64(ah * bh)
	e := math.FMA(ah, bh, -p) + float64(ah*bl) + float64(al*bh)
	s := p + e
	return s, e - (s - p)
}
