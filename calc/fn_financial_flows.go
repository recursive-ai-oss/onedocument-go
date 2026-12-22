package calc

import "math"

// Functions of a series of cash flows.

func init() {
	register(
		Function{Name: "NPV", MinArgs: 2, MaxArgs: 255, Params: []ArgKind{ArgScalar, ArgAny}, Eval: npv},
		Function{Name: "IRR", MinArgs: 1, MaxArgs: 2, Params: []ArgKind{ArgAny, ArgScalar}, Eval: irr},
		Function{Name: "MIRR", MinArgs: 3, MaxArgs: 3, Params: []ArgKind{ArgAny, ArgScalar, ArgScalar}, Eval: mirr},
		Function{Name: "XNPV", MinArgs: 3, MaxArgs: 3, Params: []ArgKind{ArgAny}, Eval: xnpv},
		Function{Name: "XIRR", MinArgs: 2, MaxArgs: 3, Params: []ArgKind{ArgAny}, Eval: xirr},
		Function{Name: "FVSCHEDULE", MinArgs: 2, MaxArgs: 2, Params: []ArgKind{ArgAny}, Eval: fvSchedule},
	)
	classic("RATE", 3, 6, rate)
}

func npv(c *Call, args []Value) Value {
	r := argReader{c: c, args: args}
	rate := r.num(0)
	if r.ok() && rate == -1 {
		return ErrorValue(ErrorDiv0)
	}
	sum, q := 0.0, 1.0
	code := c.Numbers(args[1:], func(f float64) {
		q *= 1 + rate
		sum += f / q
	})
	if code != 0 {
		return ErrorValue(code)
	}
	return r.value(sum)
}

// flows reads the cash flows of IRR and MIRR: the numbers of a reference or an
// array, whose other values are passed over, or a single number.
func (c *Call) flows(v Value) (list []float64, code ErrorCode) {
	if v.kind != KindReference && v.kind != KindArray {
		if v.kind == KindError {
			return nil, v.code
		}
		if f, bad := c.Number(v); bad == 0 && v.kind == KindNumber {
			list = append(list, f)
		}
		return list, 0
	}
	c.Each(v, func(x Value) bool {
		switch x.kind {
		case KindNumber:
			list = append(list, x.num)
		case KindError:
			code = x.code
			return false
		}
		return true
	})
	return list, code
}

func bothSigns(values []float64) bool {
	positive, negative := false, false
	for _, v := range values {
		positive = positive || v > 0
		negative = negative || v < 0
	}
	return positive && negative
}

// Iteration limits of the rate functions.
const (
	maxRateSteps = 100
	rateEpsilon  = 1e-14
)

// newton finds a rate above -1 at which f is zero, starting from guess. A step
// that would leave the domain, or take the function further from zero, is
// halved, so that long series which plain iteration throws away are solved.
func (c *Call) newton(guess float64, cost int, f func(rate float64) (value, slope float64)) (float64, bool) {
	x := guess
	y, d := f(x)
	for range maxRateSteps {
		c.Step(cost)
		if y == 0 {
			return x, true
		}
		step := y / d
		if math.IsNaN(step) || math.IsInf(step, 0) {
			return 0, false
		}
		var next, ny, nd float64
		for i := 0; ; i++ {
			c.Step(cost)
			next = x - step
			if next > -1 {
				ny, nd = f(next)
				if math.Abs(ny) <= math.Abs(y) {
					break
				}
			}
			if math.Abs(step) <= rateEpsilon*max(1, math.Abs(x)) {
				return x, true // no closer value of x exists
			}
			if i == 60 {
				return 0, false
			}
			step /= 2
		}
		if math.Abs(next-x) <= rateEpsilon*math.Abs(next) {
			return next, true
		}
		x, y, d = next, ny, nd
	}
	return 0, false
}

func rate(r *argReader) float64 {
	n, pmt, pv := r.num(0), r.num(1), r.num(2)
	fv, t, guess := r.num(3), paymentType(r.num(4)), r.opt(5, 0.1)
	// Flows that all go one way have no rate.
	r.require(n > 0 && !(pv >= 0 && pmt >= 0 && fv >= 0) && !(pv <= 0 && pmt <= 0 && fv <= 0))
	if r.ok() && guess <= -1 {
		r.fail(ErrorValueError)
	}
	if !r.ok() {
		return 0
	}
	x, found := r.c.newton(guess, 1, func(x float64) (float64, float64) {
		if math.Abs(x) < 1e-10 {
			// The series of the equation about a rate of zero.
			s := n * (n - 1) / 2
			slope := float64(pv*n) + float64(pmt*(s+float64(t*n)))
			return pv + float64(pmt*n) + fv + float64(slope*x), slope
		}
		q, q1 := power(1+x, n), power(1+x, n-1)
		annuity := (q - 1) / x
		y := float64(pv*q) + float64(pmt*(1+float64(x*t))*annuity) + fv
		slope := float64(pv*n*q1) + float64(pmt*(float64(t*annuity)+(1+float64(x*t))*(float64(n*q1)-annuity)/x))
		return y, slope
	})
	r.require(found)
	return x
}

func irr(c *Call, args []Value) Value {
	values, code := c.flows(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	r := argReader{c: c, args: args}
	guess := r.opt(1, 0.1)
	if r.ok() && guess <= -1 {
		r.fail(ErrorValueError)
	}
	r.require(bothSigns(values))
	if !r.ok() {
		return ErrorValue(r.code)
	}
	x, found := c.newton(guess, len(values), func(x float64) (value, slope float64) {
		// Horner's rule on the polynomial in 1+x.
		for _, v := range values {
			slope = float64(slope*(1+x)) + value
			value = float64(value*(1+x)) + v
		}
		// Dividing by (1+x)^(n-1) keeps the size of the net present value.
		q := power(1+x, float64(len(values)-1))
		return value / q, (slope - float64(len(values)-1)*value/(1+x)) / q
	})
	r.require(found)
	return r.value(x)
}

func mirr(c *Call, args []Value) Value {
	if args[0].missing {
		return ErrorValue(ErrorValueError)
	}
	values, code := c.flows(args[0])
	if code != 0 {
		return ErrorValue(code)
	}
	r := argReader{c: c, args: args}
	finance, reinvest := r.num(1), r.num(2)
	if !r.ok() {
		return ErrorValue(r.code)
	}
	n := len(values)
	gain, cost := 0.0, 0.0
	for i, v := range values {
		c.Step(1)
		if v > 0 {
			gain += float64(v * power(1+reinvest, float64(n-1-i)))
		} else if v < 0 {
			cost += v / power(1+finance, float64(i))
		}
	}
	if n < 2 || cost == 0 {
		return ErrorValue(ErrorDiv0)
	}
	return NumberValue(power(-gain/cost, 1/float64(n-1)) - 1)
}

// series reads the values of XNPV, XIRR and FVSCHEDULE, every one of which
// must be a number; a blank cell is 0.
func (r *argReader) series(i int, bad ErrorCode) []float64 {
	if !r.ok() {
		return nil
	}
	v := r.args[i]
	if v.missing {
		r.fail(ErrorNA)
		return nil
	}
	if v.kind == KindReference {
		if len(v.Areas()) != 1 {
			r.fail(ErrorValueError)
			return nil
		}
		v = r.c.Value(v)
	}
	// A single value that is no number is #VALUE!, one in a list is what the
	// function says.
	if v.kind != KindArray && v.kind != KindReference {
		bad = ErrorValueError
	}
	values := []Value{v}
	if a := v.Array(); a != nil {
		values = a.data
	}
	list := make([]float64, 0, len(values))
	for _, x := range values {
		r.c.Step(1)
		switch x.kind {
		case KindNumber, KindBlank:
			list = append(list, x.num)
		case KindError:
			r.fail(x.code)
			return nil
		default:
			if v.kind == KindText {
				if f, code := r.c.Number(x); code == 0 {
					list = append(list, f)
					continue
				}
			}
			r.fail(bad)
			return nil
		}
	}
	return list
}

// datedFlows reads the values and dates of XNPV and XIRR and returns the years
// from the first date to each, counting 365 days to a year.
func (r *argReader) datedFlows(values, dates int) (flows, years []float64) {
	flows = r.series(values, ErrorNum)
	days := r.series(dates, ErrorValueError)
	r.require(len(flows) == len(days) && len(flows) > 0)
	if !r.ok() {
		return nil, nil
	}
	first := r.serial(days[0])
	for i, d := range days {
		day := r.serial(d)
		r.require(day >= first)
		days[i] = float64(day-first) / 365
	}
	return flows, days
}

func presentValue(rate float64, flows, years []float64) float64 {
	sum := 0.0
	for i, v := range flows {
		sum += v / math.Pow(1+rate, years[i])
	}
	return sum
}

func xnpv(c *Call, args []Value) Value {
	if a := args[0].Array(); a != nil && a.rows*a.cols > 1 {
		return c.Lift(func(one []Value) Value { return xnpv(c, []Value{one[0], args[1], args[2]}) }, args[0])
	}
	r := argReader{c: c, args: []Value{c.Value(args[0]), args[1], args[2]}, strict: true}
	rate := r.num(0)
	flows, years := r.datedFlows(1, 2)
	r.require(rate > 0)
	if !r.ok() {
		return ErrorValue(r.code)
	}
	return NumberValue(presentValue(rate, flows, years))
}

// xirr brackets the rate and halves the bracket until the step is below 5e-9,
// then answers the end where the value is not positive, which is how Excel
// comes to a rate of 2.98E-9 for flows that exactly pay back.
func xirr(c *Call, args []Value) Value {
	r := argReader{c: c, args: args, strict: true}
	if args[0].missing {
		return ErrorValue(ErrorNA)
	}
	flows, years := r.datedFlows(0, 1)
	guess := 0.1
	if len(args) > 2 && !args[2].missing {
		r.args = []Value{2: c.Value(args[2])}
		guess = r.num(2)
	}
	r.require(bothSigns(flows) && guess > -1)
	if !r.ok() {
		return ErrorValue(r.code)
	}
	if guess == 0 {
		guess = 0.1
	}
	f := func(x float64) float64 {
		c.Step(len(flows))
		return presentValue(x, flows, years)
	}
	low, high, ok := bracket(f, guess)
	if !ok {
		return ErrorValue(ErrorNum)
	}
	// from is the end where the value is not positive.
	from, to := high, low
	if f(low) < 0 {
		from, to = low, high
	}
	for step := to - from; math.Abs(step) >= 5e-9; {
		step /= 2
		if mid := from + float64(step); f(mid) <= 0 {
			from = mid
		}
	}
	return NumberValue(from)
}

// bracket finds two rates a guess apart between which f changes sign, going up
// from zero while the value comes closer to zero and down otherwise.
func bracket(f func(float64) float64, guess float64) (low, high float64, ok bool) {
	low, high = 0, guess
	fl, fh := f(low), f(high)
	if fl == 0 {
		return low, high, true
	}
	step := guess
	if fl*fh > 0 && math.Abs(fh) > math.Abs(fl) && guess > 0 {
		step, high = -guess, -guess
		fh = f(high)
	}
	for i := 0; fl*fh > 0; i++ {
		if i > 100 {
			step *= 2
		}
		next := high + step
		if next <= -1 {
			next = (high - 1) / 2
		}
		if i == 1000 || next <= -1 || math.IsInf(next, 0) {
			return 0, 0, false
		}
		low, fl, high = high, fh, next
		fh = f(high)
	}
	return low, high, !math.IsNaN(fl) && !math.IsNaN(fh)
}

func fvSchedule(c *Call, args []Value) Value {
	if a := args[0].Array(); a != nil && a.rows*a.cols > 1 {
		return c.Lift(func(one []Value) Value { return fvSchedule(c, []Value{one[0], args[1]}) }, args[0])
	}
	r := argReader{c: c, args: []Value{c.Value(args[0]), args[1]}, strict: true}
	total := r.num(0)
	for _, rate := range r.series(1, ErrorValueError) {
		total *= 1 + rate
	}
	return r.value(total)
}
