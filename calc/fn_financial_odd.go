package calc

import "math"

// Bonds whose first or last coupon period is shorter or longer than the rest.
// The odd stretch is measured in periods of the regular schedule.

func init() {
	toolPak("ODDFPRICE", 8, 9, func(r *argReader) float64 {
		b, yld := oddFirst(r)
		r.require(yld >= 0)
		if !r.ok() {
			return 0
		}
		return b.price(yld)
	})
	toolPak("ODDFYIELD", 8, 9, func(r *argReader) float64 {
		b, price := oddFirst(r)
		r.require(price > 0)
		if !r.ok() {
			return 0
		}
		return r.solveYield(price, b.payment*b.frequency/100, int(b.frequency), b.price)
	})
	toolPak("ODDLPRICE", 7, 8, func(r *argReader) float64 {
		b, yld := oddLast(r)
		r.require(yld >= 0)
		if !r.ok() {
			return 0
		}
		return (float64(b.coupons*b.payment)+b.redemption)/(b.remaining*yld/b.frequency+1) - float64(b.accrued*b.payment)
	})
	toolPak("ODDLYIELD", 7, 8, func(r *argReader) float64 {
		b, price := oddLast(r)
		r.require(price > 0)
		if !r.ok() {
			return 0
		}
		paid := price + float64(b.accrued*b.payment)
		return (b.redemption + float64(b.coupons*b.payment) - paid) / paid * b.frequency / b.remaining
	})
}

type oddFirstBond struct {
	c                              *Call
	payment, redemption, frequency float64
	// The odd first coupon and the interest accrued, in periods.
	coupon, accrued float64
	// ahead is the time to the first coupon date in periods; count is the
	// number of coupon dates from it to maturity.
	ahead float64
	count int
}

func oddFirst(r *argReader) (b oddFirstBond, last float64) {
	settle, maturity, issue, first := r.day(0), r.day(1), r.day(2), r.day(3)
	rate, x, redemption := r.num(4), r.num(5), r.num(6)
	frequency, basis := r.frequency(7), r.basis(8)
	r.require(rate >= 0 && redemption > 0 && issue < settle && settle < first && first < maturity)
	if !r.ok() {
		return b, 0
	}
	c := r.c
	b = oddFirstBond{c: c, payment: 100 * rate / float64(frequency), redemption: redemption, frequency: float64(frequency)}
	dates := c.couponDates(maturity, frequency)
	at := dates.around(first)
	r.require(dates.date(at) == first)
	if !r.ok() {
		return b, 0
	}
	b.count = 1 - at
	// Walk back over the quasi-coupon periods that make up the odd one.
	for k := at - 1; r.ok(); k-- {
		c.Step(1)
		from, to := dates.date(k), dates.date(k+1)
		length := c.periodLength(from, to, frequency, basis)
		start := max(from, issue)
		days := length
		if start > from {
			days = c.dayCount(start, to, basis)
		}
		b.coupon += days / length
		if settle > start {
			b.accrued += c.dayCount(start, min(to, settle), basis) / length
		}
		if settle >= from && settle < to {
			var dsc float64
			switch basis {
			case 2, 3, 1:
				dsc = float64(to - settle)
			default:
				dsc = length - c.dayCount(from, settle, basis)
			}
			b.ahead = dsc/length + float64(at-1-k)
		}
		if from <= issue {
			break
		}
	}
	return b, x
}

func (b oddFirstBond) price(yld float64) float64 {
	base := 1 + yld/b.frequency
	sum := b.redemption/math.Pow(base, float64(b.count-1)+b.ahead) + b.payment*b.coupon/math.Pow(base, b.ahead)
	b.c.Step(b.count)
	for k := 1; k < b.count; k++ {
		sum += b.payment / math.Pow(base, float64(k)+b.ahead)
	}
	return sum - float64(b.payment*b.accrued)
}

type oddLastBond struct {
	payment, redemption, frequency float64
	// The odd coupon, the interest accrued and the time left, in periods.
	coupons, accrued, remaining float64
}

func oddLast(r *argReader) (b oddLastBond, x float64) {
	settle, maturity, previous := r.day(0), r.day(1), r.day(2)
	rate, x, redemption := r.num(3), r.num(4), r.num(5)
	frequency, basis := r.frequency(6), r.basis(7)
	r.require(rate >= 0 && redemption > 0 && previous < settle && settle < maturity)
	if !r.ok() {
		return b, 0
	}
	// An odd last period counts actual days on every basis but the 30/360 ones.
	if basis == 2 || basis == 3 {
		basis = 1
	}
	c := r.c
	b = oddLastBond{payment: 100 * rate / float64(frequency), redemption: redemption, frequency: float64(frequency)}
	dates := c.couponDates(previous, frequency)
	for k := 0; r.ok() && dates.date(k) < maturity; k++ {
		c.Step(1)
		from, to := dates.date(k), dates.date(k+1)
		length := c.periodLength(from, to, frequency, basis)
		end := min(to, maturity)
		b.coupons += c.dayCount(from, end, basis) / length
		if settle > from {
			b.accrued += c.dayCount(from, min(end, settle), basis) / length
		}
		if start := max(from, settle); end > start {
			b.remaining += c.dayCount(start, end, basis) / length
		}
	}
	return b, x
}
