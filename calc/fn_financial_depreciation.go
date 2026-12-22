package calc

import "math"

// Depreciation of an asset.

func init() {
	classic("SLN", 3, 3, func(r *argReader) float64 {
		cost, salvage, life := r.num(0), r.num(1), r.num(2)
		if r.ok() && life == 0 {
			r.fail(ErrorDiv0)
		}
		return (cost - salvage) / life
	})
	classic("SYD", 4, 4, func(r *argReader) float64 {
		cost, salvage, life, per := r.num(0), r.num(1), r.num(2), r.num(3)
		r.require(salvage >= 0 && life > 0 && per > 0 && per <= life)
		return (cost - salvage) * (life - per + 1) * 2 / (life * (life + 1))
	})
	classic("DB", 4, 5, db)
	classic("DDB", 4, 5, func(r *argReader) float64 {
		cost, salvage, life, per, factor := r.num(0), r.num(1), r.num(2), r.num(3), r.opt(4, 2)
		r.require(cost >= 0 && salvage >= 0 && life > 0 && per > 0 && per <= life && factor > 0)
		if !r.ok() {
			return 0
		}
		rate := min(factor/life, 1)
		before := 0.0
		if rate < 1 {
			before = cost * math.Pow(1-rate, per-1)
		} else if per == 1 {
			before = cost
		}
		// The charge of the period, but no further than the salvage value.
		return max(min(before*rate, before-salvage), 0)
	})
	classic("VDB", 5, 7, vdb)
	toolPak("AMORLINC", 6, 7, amorLinear)
	toolPak("AMORDEGRC", 6, 7, amorDegressive)
}

// db is the fixed-declining balance method, whose rate Excel rounds to three
// decimals. The first year has month months; the rest of it follows the life.
func db(r *argReader) float64 {
	cost, salvage, life := r.num(0), r.num(1), r.num(2)
	per, month := r.whole(3), math.Trunc(r.opt(4, 12))
	r.require(cost >= 0 && salvage >= 0 && life > 0 && per >= 1 && month >= 1 && month <= 12)
	extra := 0.0
	if month < 12 {
		extra = 1
	}
	r.require(per <= life+extra)
	if !r.ok() || cost == 0 {
		return 0
	}
	rate := math.Round((1-math.Pow(salvage/cost, 1/life))*1000) / 1000
	first := cost * rate * month / 12
	if per == 1 {
		return first
	}
	// The balance after per-1 periods.
	left := (cost - first) * power(1-rate, per-2)
	if per > life {
		return left * rate * (12 - month) / 12
	}
	return left * rate
}

// vdb is declining balance over any stretch of the life, changing to straight
// line when that writes off more.
func vdb(r *argReader) float64 {
	cost, salvage, life := r.num(0), r.num(1), r.num(2)
	start, end, factor := r.num(3), r.num(4), r.opt(5, 2)
	straight := true
	if len(r.args) > 6 && r.ok() {
		b, code := ToBool(r.args[6])
		if code != 0 {
			r.fail(code)
		}
		straight = !b
	}
	r.require(cost >= 0 && salvage >= 0 && life > 0 && start >= 0 && end >= start && end <= life && factor >= 0)
	if !r.ok() {
		return 0
	}
	sum, book, switched, line := 0.0, cost, false, 0.0
	rate := min(factor/life, 1)
	for i := 0.0; i < math.Ceil(end) && r.ok(); i++ {
		r.c.Step(1)
		charge := min(book*rate, book-salvage)
		if straight && !switched {
			if s := (book - salvage) / (life - i); s > charge {
				switched, line = true, s
			}
		}
		if switched {
			charge = min(line, book-salvage)
		}
		if share := min(end, i+1) - max(start, i); share > 0 {
			sum += float64(charge * share)
		}
		book -= charge
		if book <= salvage {
			break
		}
	}
	return sum
}

// amortization reads what AMORLINC and AMORDEGRC share. The first charge is
// for the part of a year from the purchase to the end of the first period.
func amortization(r *argReader) (cost, salvage, period, rate, fraction float64) {
	cost = r.num(0)
	bought, first := r.day(1), r.day(2)
	salvage, period, rate = r.num(3), r.whole(4), r.num(5)
	basis := math.Trunc(r.opt(6, 0))
	r.require(cost > 0 && salvage >= 0 && salvage <= cost && period >= 0 && rate > 0 &&
		bought <= first && (basis == 0 || basis == 1 || basis == 3 || basis == 4))
	if r.ok() {
		fraction = r.c.yearFraction(bought, first, int(basis))
	}
	return cost, salvage, period, rate, fraction
}

// amorLinear is the French straight-line method.
func amorLinear(r *argReader) float64 {
	cost, salvage, period, rate, fraction := amortization(r)
	if !r.ok() {
		return 0
	}
	yearly := cost * rate
	first := yearly * fraction
	if first == 0 {
		first = yearly
	}
	full := math.Floor((cost - salvage - first) / yearly)
	switch {
	case period == 0:
		return min(first, cost-salvage)
	case period <= full:
		return yearly
	case period == full+1:
		return max(cost-salvage-first-float64(full*yearly), 0)
	}
	return 0
}

// amorDegressive is the French declining method: the rate is raised by a
// coefficient that depends on the life, every charge is a whole number, the
// period before the last takes half of what is left and the last all of it.
func amorDegressive(r *argReader) float64 {
	cost, salvage, period, rate, fraction := amortization(r)
	r.require(rate < 0.5)
	if !r.ok() {
		return 0
	}
	life := 1 / rate
	coefficient := 2.5
	switch {
	case life < 5:
		coefficient = 1.5
	case life <= 6:
		coefficient = 2
	}
	raised := rate * coefficient
	last := math.Ceil(life)
	charge := math.Round(cost * raised * fraction)
	cost -= charge
	left := cost - salvage
	for n := 0.0; n < period; n++ {
		r.c.Step(1)
		if !r.ok() {
			return 0
		}
		switch n + 1 {
		case last - 2:
			charge = math.Round(cost * 0.5)
		case last - 1:
			charge = math.Round(cost)
		default:
			charge = math.Round(raised * cost)
		}
		left -= charge
		if left < 0 {
			if period-n <= 1 {
				return math.Round(cost * 0.5)
			}
			return 0
		}
		cost -= charge
	}
	return charge
}
