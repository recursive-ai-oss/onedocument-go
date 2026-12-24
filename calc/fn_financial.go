package calc

import (
	"math"

	"recursiveai.org/go/onedocument/internal/special"
)

// The time value of money. Every function here follows the annuity equation
//
//	pv(1+r)^n + pmt(1+r·type)((1+r)^n-1)/r + fv = 0

func init() {
	classic("FV", 3, 5, func(r *argReader) float64 {
		rate, n, pmt, pv, t := r.num(0), r.num(1), r.num(2), r.num(3), paymentType(r.num(4))
		return futureValue(rate, n, pmt, pv, t)
	})
	classic("PV", 3, 5, func(r *argReader) float64 {
		rate, n, pmt, fv, t := r.num(0), r.num(1), r.num(2), r.num(3), paymentType(r.num(4))
		if rate == 0 {
			return -(fv + float64(pmt*n))
		}
		q, q1 := compound(rate, n)
		if q.Hi == 0 || rate == -1 {
			r.fail(ErrorDiv0)
			return 0
		}
		return -special.Prod(rate, t).Plus(1).Times(pmt).Mul(q1).Over(rate).Plus(fv).Div(q).Hi
	})
	classic("PMT", 3, 5, func(r *argReader) float64 {
		rate, n, pv, fv, t := r.num(0), r.num(1), r.num(2), r.num(3), paymentType(r.num(4))
		return payment(r, rate, n, pv, fv, t).Hi
	})
	classic("NPER", 3, 5, func(r *argReader) float64 {
		rate, pmt, pv, fv, t := r.num(0), r.num(1), r.num(2), r.num(3), paymentType(r.num(4))
		if !r.ok() {
			return 0
		}
		if rate == 0 {
			if pmt == 0 {
				r.fail(ErrorDiv0)
			}
			return -(fv + pv) / pmt
		}
		r.require(rate > -1)
		k := pmt * (1 + float64(rate*t)) / rate
		ratio := (k - fv) / (k + pv)
		r.require(ratio > 0)
		return math.Log(ratio) / math.Log1p(rate)
	})
	classic("IPMT", 4, 6, func(r *argReader) float64 {
		pmt, principal := periodPayment(r)
		return pmt.Sub(principal).Hi
	})
	classic("PPMT", 4, 6, func(r *argReader) float64 {
		_, principal := periodPayment(r)
		return principal.Hi
	})
	classic("ISPMT", 4, 4, func(r *argReader) float64 {
		rate, per, n, pv := r.num(0), r.num(1), r.num(2), r.num(3)
		if r.ok() && n == 0 {
			r.fail(ErrorDiv0)
		}
		return pv * rate * (per/n - 1)
	})
	toolPak("CUMIPMT", 6, 6, func(r *argReader) float64 {
		interest, _ := cumulative(r)
		return interest
	})
	toolPak("CUMPRINC", 6, 6, func(r *argReader) float64 {
		_, principal := cumulative(r)
		return principal
	})
	toolPak("EFFECT", 2, 2, func(r *argReader) float64 {
		nominal, periods := r.num(0), r.whole(1)
		r.require(nominal > 0 && periods >= 1)
		return special.Expm1(special.Log1p(special.D(nominal).Over(periods)).Times(periods)).Hi
	})
	toolPak("NOMINAL", 2, 2, func(r *argReader) float64 {
		effective, periods := r.num(0), r.whole(1)
		r.require(effective > 0 && periods >= 1)
		return (power(1+effective, 1/periods) - 1) * periods
	})
	classic("RRI", 3, 3, func(r *argReader) float64 {
		n, pv, fv := r.num(0), r.num(1), r.num(2)
		r.require(n > 0 && pv != 0)
		return power(fv/pv, 1/n) - 1
	})
	classic("PDURATION", 3, 3, func(r *argReader) float64 {
		rate, pv, fv := r.num(0), r.num(1), r.num(2)
		r.require(rate > 0 && pv > 0 && fv > 0)
		return (math.Log(fv) - math.Log(pv)) / math.Log1p(rate)
	})
	toolPak("DOLLARDE", 2, 2, dollarPrice(true))
	toolPak("DOLLARFR", 2, 2, dollarPrice(false))
}

// paymentType is 1 for payments at the start of each period.
func paymentType(t float64) float64 {
	if t != 0 {
		return 1
	}
	return 0
}

// Products are wrapped in float64 so that no processor fuses them with the
// addition that follows, which would change the last digit.

// compound returns (1+rate)^n and that less one, without the rounding of
// 1+rate, which would be multiplied by the number of periods.
func compound(rate, n float64) (q, q1 special.DD) {
	if rate > -1 {
		e := special.Log1p(special.D(rate)).Times(n)
		return special.Exp(e), special.Expm1(e)
	}
	q = special.D(power(1+rate, n))
	return q, q.Plus(-1)
}

func futureValue(rate, n, pmt, pv, t float64) float64 {
	if rate == 0 {
		return -(pv + float64(pmt*n))
	}
	q, q1 := compound(rate, n)
	annuity := special.Prod(rate, t).Plus(1).Times(pmt).Mul(q1).Over(rate)
	return -q.Times(pv).Add(annuity).Hi
}

func payment(r *argReader, rate, n, pv, fv, t float64) special.DD {
	if !r.ok() {
		return special.D(0)
	}
	if rate == 0 {
		r.require(n != 0)
		return special.Sum(fv, pv).Over(n).Neg()
	}
	q, q1 := compound(rate, n)
	den := special.Prod(rate, t).Plus(1).Mul(q1)
	r.require(den.Hi != 0)
	return q.Times(pv).Plus(fv).Times(rate).Div(den).Neg()
}

// principalPart is what the payment of one period repays. It is computed on
// its own, not as the payment less the interest, which would cancel to noise
// when nearly all of a payment is interest.
func principalPart(rate, per, n float64, pmt special.DD, pv, fv, t float64) special.DD {
	switch {
	case rate == 0 || t == 1 && per == 1:
		return pmt
	}
	_, q1 := compound(rate, n)
	grown, _ := compound(rate, per-1-t)
	return special.Sum(pv, fv).Neg().Times(rate).Mul(grown).Div(q1)
}

// periodPayment returns one payment and the principal in it, for IPMT and PPMT.
func periodPayment(r *argReader) (pmt, principal special.DD) {
	rate, per, n := r.num(0), r.num(1), r.num(2)
	pv, fv, t := r.num(3), r.num(4), paymentType(r.num(5))
	r.require(per >= 1 && per < n+1)
	pmt = payment(r, rate, n, pv, fv, t)
	if !r.ok() {
		return special.D(0), special.D(0)
	}
	return pmt, principalPart(rate, per, n, pmt, pv, fv, t)
}

// costlyStep is what one term of a sum in double-double arithmetic, with its
// powers and logarithms, counts against the evaluation's limit: such a term
// takes about as long as that many ordinary steps, and how many terms there
// are is an argument.
const costlyStep = 50

// cumulative returns the interest and principal paid from one period to
// another.
func cumulative(r *argReader) (interest, principal float64) {
	rate, n, pv := r.num(0), r.num(1), r.num(2)
	first, last, t := math.Ceil(r.num(3)), r.whole(4), r.whole(5)
	r.require(rate > 0 && n >= 1 && pv > 0 && first >= 1 && last >= first && last <= n && (t == 0 || t == 1))
	pmt := payment(r, rate, n, pv, 0, t)
	if !r.ok() {
		return 0, 0
	}
	var paidInterest, repaid special.DD
	for per := first; per <= last; per++ {
		r.c.Step(costlyStep)
		part := principalPart(rate, per, n, pmt, pv, 0, t)
		if t == 0 || per > 1 {
			paidInterest = paidInterest.Add(pmt.Sub(part))
		}
		repaid = repaid.Add(part)
	}
	interest, principal = paidInterest.Hi, repaid.Hi
	// Over the whole life the loan is repaid exactly.
	if first == 1 && last == n {
		principal = -pv
	}
	return interest, principal
}

// dollarPrice converts between a price whose fraction counts parts of a dollar,
// such as 1.02 for one and two sixteenths, and a decimal price.
func dollarPrice(toDecimal bool) func(r *argReader) float64 {
	return func(r *argReader) float64 {
		x, fraction := r.num(0), r.whole(1)
		r.require(fraction >= 0)
		if r.ok() && fraction == 0 {
			r.fail(ErrorDiv0)
		}
		if !r.ok() {
			return 0
		}
		whole := math.Trunc(x)
		scale := power(10, math.Ceil(math.Log10(fraction)))
		if toDecimal {
			return whole + (x-whole)*scale/fraction
		}
		return whole + (x-whole)*fraction/scale
	}
}
