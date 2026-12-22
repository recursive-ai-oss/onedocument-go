package calc

import "math"

// Securities: coupon dates, prices and yields. The formulas are those of the
// published function reference, with A days from the start of the coupon
// period to settlement, E days in the period and DSC days to the next coupon.

func init() {
	toolPak("COUPPCD", 3, 4, coupon(func(s schedule) float64 { return float64(s.previous) }))
	toolPak("COUPNCD", 3, 4, coupon(func(s schedule) float64 { return float64(s.next) }))
	toolPak("COUPNUM", 3, 4, func(r *argReader) float64 {
		return coupon(func(s schedule) float64 {
			r.require(!s.early)
			return float64(s.count)
		})(r)
	})
	toolPak("COUPDAYS", 3, 4, coupon(func(s schedule) float64 { return s.e }))
	toolPak("COUPDAYBS", 3, 4, coupon(func(s schedule) float64 { return s.a }))
	toolPak("COUPDAYSNC", 3, 4, coupon(func(s schedule) float64 { return s.dsc }))
	toolPak("PRICE", 6, 7, price)
	toolPak("YIELD", 6, 7, yield)
	toolPak("DURATION", 5, 6, func(r *argReader) float64 { d, _ := duration(r); return d })
	toolPak("MDURATION", 5, 6, func(r *argReader) float64 { _, m := duration(r); return m })
	toolPak("ACCRINT", 6, 8, accrued)
	toolPak("ACCRINTM", 4, 5, func(r *argReader) float64 {
		issue, settle := r.day(0), r.day(1)
		rate, par, basis := r.num(2), r.opt(3, 1000), r.basis(4)
		r.require(rate > 0 && par > 0 && issue < settle)
		if !r.ok() {
			return 0
		}
		return par * rate * r.c.yearFraction(issue, settle, basis)
	})
	toolPak("DISC", 4, 5, discounted(func(price, redemption, years float64) float64 {
		return (redemption - price) / redemption / years
	}))
	toolPak("INTRATE", 4, 5, discounted(func(investment, redemption, years float64) float64 {
		return (redemption - investment) / investment / years
	}))
	toolPak("YIELDDISC", 4, 5, discounted(func(price, redemption, years float64) float64 {
		return (redemption - price) / price / years
	}))
	toolPak("PRICEDISC", 4, 5, discounted(func(discount, redemption, years float64) float64 {
		return redemption - float64(discount*redemption*years)
	}))
	toolPak("RECEIVED", 4, 5, func(r *argReader) float64 {
		settle, maturity := r.day(0), r.day(1)
		investment, discount, basis := r.num(2), r.num(3), r.basis(4)
		r.require(investment > 0 && discount > 0 && settle < maturity)
		if !r.ok() {
			return 0
		}
		left := 1 - float64(discount*r.c.yearFraction(settle, maturity, basis))
		r.require(left > 0)
		return investment / left
	})
	toolPak("PRICEMAT", 5, 6, func(r *argReader) float64 {
		dim, a, dsm, rate, yld := atMaturity(r)
		r.require(yld >= 0)
		return (100+float64(dim*rate*100))/(1+float64(dsm*yld)) - float64(a*rate*100)
	})
	toolPak("YIELDMAT", 5, 6, func(r *argReader) float64 {
		dim, a, dsm, rate, price := atMaturity(r)
		r.require(price > 0)
		paid := price/100 + float64(a*rate)
		return (1 + float64(dim*rate) - paid) / paid / dsm
	})
	toolPak("TBILLPRICE", 3, 3, func(r *argReader) float64 {
		days, discount := bill(r)
		r.require(discount > 0)
		p := 100 * (1 - discount*days/360)
		r.require(p > 0)
		return p
	})
	toolPak("TBILLYIELD", 3, 3, func(r *argReader) float64 {
		days, price := bill(r)
		r.require(price > 0)
		return (100 - price) / price * 360 / days
	})
	toolPak("TBILLEQ", 3, 3, billEquivalent)
}

// basis reads a day-count basis, 0 when not given.
func (r *argReader) basis(i int) int {
	b := math.Trunc(r.opt(i, 0))
	r.require(b >= 0 && b <= 4)
	return int(b)
}

// frequency reads the number of coupons a year.
func (r *argReader) frequency(i int) int {
	f := r.whole(i)
	r.require(f == 1 || f == 2 || f == 4)
	if !r.ok() {
		return 1
	}
	return int(f)
}

// couponDates is the schedule of coupon dates that falls on one date: every
// 12/frequency months before and after it, at the ends of months when it is at
// the end of one.
type couponDates struct {
	c      *Call
	anchor ymd
	months int
	toEnd  bool
}

func (c *Call) couponDates(anchor, frequency int) couponDates {
	a := c.ymdOf(anchor)
	return couponDates{c: c, anchor: a, months: 12 / frequency, toEnd: a.d >= monthDays(a.y, a.m)}
}

// date is the k-th coupon date after the anchor, or before it when k < 0.
func (s couponDates) date(k int) int { return s.c.addMonths(s.anchor, k*s.months, s.toEnd) }

// actualEnd is the date Excel measures an actual-days period to: the given
// number of months after its start on the same day, or on the maturity's day
// when maturity falls in February, and not moved to the end of the month.
func (s couponDates) actualEnd(start int) int {
	at := s.c.ymdOf(start)
	if s.anchor.m == 2 {
		at.d = s.anchor.d
	}
	return s.c.addMonths(at, s.months, false)
}

// around returns k such that date(k) <= day < date(k+1).
func (s couponDates) around(day int) int {
	d := s.c.ymdOf(day)
	k := floorDiv((d.y-s.anchor.y)*12+d.m-s.anchor.m, s.months)
	for s.date(k) > day {
		k--
	}
	for s.date(k+1) <= day {
		k++
	}
	return k
}

// length is the number of days of the coupon period from start to end.
func (c *Call) periodLength(start, end, frequency, basis int) float64 {
	switch basis {
	case 1:
		return float64(end - start)
	case 3:
		return 365 / float64(frequency)
	}
	return 360 / float64(frequency)
}

// schedule describes the coupon period that holds a settlement date.
type schedule struct {
	previous, next, count int
	a, e, dsc             float64
	// early is set when the period starts before the first date.
	early bool
}

func (c *Call) schedule(settle, maturity, frequency, basis int) schedule {
	dates := c.couponDates(maturity, frequency)
	k := dates.around(settle)
	s := schedule{previous: dates.date(k), next: dates.date(k + 1), count: -k}
	s.early = s.previous < 0
	s.previous = max(s.previous, 0)
	s.a = c.dayCount(s.previous, settle, basis)
	// On actual days Excel does not measure to the next coupon date.
	s.e = c.periodLength(s.previous, s.next, frequency, basis)
	if basis == 1 {
		s.e = float64(dates.actualEnd(s.previous) - s.previous)
	}
	switch basis {
	case 0:
		s.dsc = s.e - s.a
		if s.early {
			s.dsc = c.dayCount(settle, s.next, basis)
		}
	case 4:
		s.dsc = c.dayCount(settle, s.next, basis)
	default:
		s.dsc = float64(s.next - settle)
	}
	return s
}

func coupon(pick func(schedule) float64) func(r *argReader) float64 {
	return func(r *argReader) float64 {
		settle, maturity := r.day(0), r.day(1)
		frequency, basis := r.frequency(2), r.basis(3)
		r.require(settle < maturity)
		if !r.ok() {
			return 0
		}
		return pick(r.c.schedule(settle, maturity, frequency, basis))
	}
}

// bond is a security that pays a coupon at every date up to maturity.
type bond struct {
	schedule
	rate, redemption, frequency float64
}

// price of a bond at a yield.
func (b bond) price(c *Call, yld float64) float64 {
	payment := 100 * b.rate / b.frequency
	accrued := payment * b.a / b.e
	base := 1 + yld/b.frequency
	if b.count == 1 {
		return (payment+b.redemption)/(float64((b.e-b.a)/b.e*yld/b.frequency)+1) - accrued
	}
	first := (b.e - b.a) / b.e
	sum := b.redemption / math.Pow(base, float64(b.count-1)+first)
	c.Step(b.count)
	for k := range b.count {
		sum += payment / math.Pow(base, float64(k)+first)
	}
	return sum - accrued
}

func price(r *argReader) float64 {
	settle, maturity := r.day(0), r.day(1)
	rate, yld, redemption := r.num(2), r.num(3), r.num(4)
	frequency, basis := r.frequency(5), r.basis(6)
	r.require(rate >= 0 && yld >= 0 && redemption > 0 && settle < maturity)
	if !r.ok() {
		return 0
	}
	b := bond{r.c.schedule(settle, maturity, frequency, basis), rate, redemption, float64(frequency)}
	if r.require(!b.early); !r.ok() {
		return 0
	}
	return b.price(r.c, yld)
}

func yield(r *argReader) float64 {
	settle, maturity := r.day(0), r.day(1)
	rate, pr, redemption := r.num(2), r.num(3), r.num(4)
	frequency, basis := r.frequency(5), r.basis(6)
	r.require(rate >= 0 && pr > 0 && redemption > 0 && settle < maturity)
	if !r.ok() {
		return 0
	}
	b := bond{r.c.schedule(settle, maturity, frequency, basis), rate, redemption, float64(frequency)}
	if r.require(!b.early); !r.ok() {
		return 0
	}
	if b.count == 1 {
		paid := pr/100 + float64(b.a/b.e*rate/b.frequency)
		return (redemption/100 + rate/b.frequency - paid) / paid * b.frequency * b.e / (b.e - b.a)
	}
	return r.solveYield(pr, rate, frequency, func(y float64) float64 { return b.price(r.c, y) })
}

// solveYield finds the yield at which a price, which falls as the yield rises,
// is the one given, to the last digit. Excel looks for it by Newton's method
// from the coupon rate, and gives #NUM! for a price so far above the bond's
// that the first step leaves the yields there are.
func (r *argReader) solveYield(target, rate float64, frequency int, price func(float64) float64) float64 {
	at := price(rate)
	if slope := (price(rate+1e-6) - at) / 1e-6; !(rate+(target-at)/slope > -float64(frequency)) {
		r.fail(ErrorNum)
		return 0
	}
	low, high := -float64(frequency), 1.0
	for price(high) > target {
		r.c.Step(1)
		low, high = high, high*2
		if high > 1e12 {
			r.fail(ErrorNum)
			return 0
		}
	}
	for r.ok() {
		r.c.Step(1)
		mid := low + float64((high-low)/2)
		if mid <= low || mid >= high {
			break
		}
		if p := price(mid); p > target {
			low = mid
		} else {
			high = mid
		}
	}
	if math.Abs(price(low)-target) < math.Abs(price(high)-target) {
		return low
	}
	return high
}

// duration returns the Macaulay and the modified duration.
func duration(r *argReader) (macaulay, modified float64) {
	settle, maturity := r.day(0), r.day(1)
	rate, yld := r.num(2), r.num(3)
	frequency, basis := r.frequency(4), r.basis(5)
	r.require(rate >= 0 && yld >= 0 && settle < maturity)
	if !r.ok() {
		return 0, 0
	}
	s := r.c.schedule(settle, maturity, frequency, basis)
	f := float64(frequency)
	payment, base, first := 100*rate/f, 1+yld/f, (s.e-s.a)/s.e
	if r.require(!s.early); !r.ok() {
		return 0, 0
	}
	value, weighted := 0.0, 0.0
	r.c.Step(s.count)
	for k := 1; k <= s.count; k++ {
		t := float64(k-1) + first
		flow := payment
		if k == s.count {
			flow += 100
		}
		pv := flow / math.Pow(base, t)
		value += pv
		weighted += float64(t * pv)
	}
	macaulay = weighted / value / f
	return macaulay, macaulay / base
}

// accrued is ACCRINT: the interest of each period of the schedule through the
// first interest date that lies between issue and settlement.
func accrued(r *argReader) float64 {
	issue, first, settle := r.day(0), r.day(1), r.day(2)
	rate, par := r.num(3), r.opt(4, 1000)
	frequency, basis := r.frequency(5), r.basis(6)
	fromIssue := true
	if len(r.args) > 7 && !r.args[7].missing && r.ok() {
		b, code := ToBool(r.args[7])
		if code != 0 {
			r.fail(code)
		}
		fromIssue = b
	}
	r.require(rate > 0 && par > 0 && issue < settle)
	if !r.ok() {
		return 0
	}
	// Without the calculation method Excel counts the days from issue to
	// settlement in one stretch once the first interest date has passed.
	if !fromIssue && settle > first {
		return par * rate * r.c.yearFraction(issue, settle, basis)
	}
	start := issue
	dates := r.c.couponDates(first, frequency)
	sum := 0.0
	for k := dates.around(start); r.ok() && dates.date(k) < settle; k++ {
		r.c.Step(1)
		from, to := dates.date(k), dates.date(k+1)
		if r.require(from >= 0); !r.ok() {
			break
		}
		if from >= start && to <= settle {
			sum++
			continue
		}
		sum += r.c.dayCount(max(from, start), min(to, settle), basis) / r.c.periodLength(from, to, frequency, basis)
	}
	return par * rate / float64(frequency) * sum
}

// discounted makes the functions of a security sold at a discount, from two
// amounts and the years between settlement and maturity.
func discounted(fn func(x, redemption, years float64) float64) func(r *argReader) float64 {
	return func(r *argReader) float64 {
		settle, maturity := r.day(0), r.day(1)
		x, redemption, basis := r.num(2), r.num(3), r.basis(4)
		r.require(x > 0 && redemption > 0 && settle < maturity)
		if !r.ok() {
			return 0
		}
		return fn(x, redemption, r.c.yearFraction(settle, maturity, basis))
	}
}

// atMaturity reads the arguments of PRICEMAT and YIELDMAT: the years from
// issue to maturity, issue to settlement and settlement to maturity, the rate
// and the last number.
func atMaturity(r *argReader) (dim, a, dsm, rate, last float64) {
	settle, maturity, issue := r.day(0), r.day(1), r.day(2)
	rate, last = r.num(3), r.num(4)
	basis := r.basis(5)
	r.require(rate >= 0 && settle < maturity && issue <= settle)
	if !r.ok() {
		return 0, 0, 1, 0, 1
	}
	a = r.c.yearFraction(issue, settle, basis)
	if basis != 1 {
		dim = r.c.yearFraction(issue, maturity, basis)
		return dim, a, dim - a, rate, last
	}
	// On actual days one year length serves all three spans: that of the
	// time from issue to settlement.
	year := 365.0
	if a > 0 {
		year = float64(settle-issue) / a
	} else if leapYear(r.c.ymdOf(issue).y) {
		year = 366
	}
	return float64(maturity-issue) / year, a, float64(maturity-settle) / year, rate, last
}

// bill reads the arguments of the Treasury bill functions, whose bills run at
// most a year.
func bill(r *argReader) (days, last float64) {
	settle, maturity := r.day(0), r.day(1)
	last = r.num(2)
	if !r.ok() {
		return 1, 0
	}
	s := r.c.ymdOf(settle)
	r.require(settle < maturity && maturity <= r.c.addMonths(s, 12, false))
	return float64(maturity - settle), last
}

// billEquivalent is the bond-equivalent yield of a Treasury bill.
func billEquivalent(r *argReader) float64 {
	days, discount := bill(r)
	r.require(discount > 0)
	if days <= 182 {
		left := 360 - float64(discount*days)
		r.require(left > 0)
		return 365 * discount / left
	}
	price := 1 - discount*days/360
	r.require(price > 0)
	if !r.ok() {
		return 0
	}
	year := 365.0
	if days == 366 {
		year = 366
	}
	t := days / year
	return (float64(-2*t) + 2*math.Sqrt(float64(t*t)-float64((2*t-1)*(1-1/price)))) / (float64(2*t) - 1)
}
