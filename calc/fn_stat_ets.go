package calc

import (
	"math"
	"slices"

	"recursiveai.org/go/onedocument/internal/special"
)

// The FORECAST.ETS functions: exponential smoothing with additive error, trend
// and season, as in Hyndman, Koehler, Ord and Snyder, "Forecasting with
// Exponential Smoothing" (2008). Excel does not publish how it starts the
// states and searches for the smoothing parameters, so its forecasts differ.

// maxSeason is the longest season Excel accepts.
const maxSeason = 8760

// series is a history on an even timeline.
type series struct {
	y []float64
	// The timeline is first + i*step, counted in months when months is set.
	first, step float64
	months      bool
}

// position places a time on the timeline, in steps from its start.
func (s *series) position(t float64, date1904 bool) float64 {
	if s.months {
		if m, ok := monthOf(t, date1904); ok {
			t = m
		}
	}
	return (t - s.first) / s.step
}

// monthOf counts the months of a date that is the start of a month, so that
// monthly data, whose days differ in number, is evenly spaced.
func monthOf(t float64, date1904 bool) (float64, bool) {
	if t != math.Trunc(t) || t < 61 || t > 2958465 {
		return 0, false
	}
	epoch := 25569.0 // 1 January 1970
	if date1904 {
		epoch -= 1462
	}
	// Howard Hinnant's civil_from_days.
	z := int(t-epoch) + 719468
	era := z / 146097
	doe := z - era*146097
	yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	if doy-(153*mp+2)/5 != 0 {
		return 0, false
	}
	month := mp + 3
	if month > 12 {
		month -= 12
	}
	year := yoe + era*400
	if month <= 2 {
		year++
	}
	return float64(year*12 + month - 1), true
}

// aggregates are the ways to join values of one time, numbered as Excel does.
var aggregates = [...]func([]float64) Value{
	1: averageOf,
	2: func(x []float64) Value { return NumberValue(float64(len(x))) },
	3: func(x []float64) Value { return NumberValue(float64(len(x))) },
	4: maxOf,
	5: median,
	6: minOf,
	7: func(x []float64) Value { return NumberValue(sumOf(x)) },
}

// history reads the values and their timeline into an even series. Missing
// points are interpolated, or 0 when completion is 0.
func (c *Call) history(values, timeline Value, completion, aggregation float64) (series, ErrorCode) {
	var s series
	_, y, code := c.numbersOf(values)
	if code != 0 {
		return s, code
	}
	_, t, code := c.numbersOf(timeline)
	if code != 0 {
		return s, code
	}
	completion, aggregation = math.Trunc(completion), math.Trunc(aggregation)
	switch {
	case len(y) != len(t):
		return s, ErrorNA
	case completion < 0 || completion > 1 || aggregation < 1 || aggregation > 7:
		return s, ErrorNum
	case len(y) < 2:
		return s, ErrorNum
	}
	s.months = true
	months := make([]float64, len(t))
	for i, v := range t {
		m, ok := monthOf(v, c.e.date1904)
		s.months = s.months && ok
		months[i] = m
	}
	if s.months {
		t = months
	}
	order := make([]int, len(t))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int {
		switch {
		case t[i] < t[j]:
			return -1
		case t[i] > t[j]:
			return 1
		}
		return 0
	})
	var times, joined []float64
	for i := 0; i < len(order); {
		j := i
		var same []float64
		for ; j < len(order) && t[order[j]] == t[order[i]]; j++ {
			same = append(same, y[order[j]])
		}
		times, joined = append(times, t[order[i]]), append(joined, aggregates[int(aggregation)](same).num)
		i = j
	}
	if len(times) < 2 {
		return s, ErrorNum
	}
	s.first, s.step = times[0], math.Inf(1)
	for i := 1; i < len(times); i++ {
		s.step = min(s.step, times[i]-times[i-1])
	}
	last := (times[len(times)-1] - s.first) / s.step
	// Excel accepts a timeline with up to 30 per cent of its points missing.
	if last > float64(len(times))/0.7 {
		return s, ErrorNum
	}
	n := int(math.Round(last)) + 1
	c.Step(n)
	s.y = make([]float64, n)
	at, before := 0, 0.0
	for i, v := range times {
		p := (v - s.first) / s.step
		k := math.Round(p)
		if math.Abs(p-k) > 1e-6 {
			return s, ErrorNum
		}
		for ; at < int(k); at++ {
			if completion == 1 {
				share := float64(at-int((times[i-1]-s.first)/s.step+0.5)) / float64(int(k)-int((times[i-1]-s.first)/s.step+0.5))
				s.y[at] = before + float64(share*(joined[i]-before))
			}
		}
		s.y[at], before = joined[i], joined[i]
		at++
	}
	return s, 0
}

// season finds the length of the season as the lag, from 2 to half the
// history, with the strongest autocorrelation of the detrended values, or 0
// when none is strong.
func (c *Call) season(y []float64) int {
	n := len(y)
	x := make([]float64, n)
	for i := range x {
		x[i] = float64(i)
	}
	mx, sxx := moments(x)
	my := meanOf(y)
	xy := 0.0
	for i, v := range y {
		xy += float64((x[i] - mx) * (v - my))
	}
	rest := make([]float64, n)
	total := 0.0
	for i, v := range y {
		rest[i] = v - my - float64(xy/sxx*(x[i]-mx))
		total += float64(rest[i] * rest[i])
	}
	scale := 0.0
	for _, v := range y {
		scale = max(scale, math.Abs(v))
	}
	if total <= float64(n)*scale*scale*1e-20 {
		return 0
	}
	best, strength := 0, 0.3
	for lag := 2; lag <= min(n/2, maxSeason); lag++ {
		c.Step(n - lag)
		s := 0.0
		for i := lag; i < n; i++ {
			s += float64(rest[i] * rest[i-lag])
		}
		// Multiples of a season correlate as well; they must beat it clearly.
		if r := s / total; r > strength {
			best, strength = lag, r+0.05
		}
	}
	return best
}

// model is a fitted smoothing model.
type model struct {
	alpha, beta, gamma float64
	level, slope       float64
	season             []float64 // indexed by time modulo its length
	n                  int
	errors             []float64 // of the one-step forecasts
	sse                float64
}

// run smooths the history with the given parameters.
func (c *Call) run(y []float64, m int, alpha, beta, gamma float64) model {
	c.Step(len(y))
	s := model{alpha: alpha, beta: beta, gamma: gamma, n: len(y), errors: make([]float64, 0, len(y))}
	start := 1
	if m > 1 {
		// The first two seasons give the slope, the first the season.
		first, second := meanOf(y[:m]), meanOf(y[m:2*m])
		s.slope = (second - first) / float64(m)
		mid := float64(m-1) / 2
		s.season = make([]float64, m)
		for i := range m {
			s.season[i] = y[i] - (first + float64((float64(i)-mid)*s.slope))
		}
		s.level = first + float64(mid*s.slope)
		start = m
	} else {
		s.level, s.slope = y[0], y[1]-y[0]
	}
	for t := start; t < len(y); t++ {
		forecast := s.level + s.slope
		if m > 1 {
			forecast += s.season[t%m]
		}
		e := y[t] - forecast
		s.errors = append(s.errors, e)
		s.sse += float64(e * e)
		s.level += s.slope + float64(alpha*e)
		s.slope += float64(beta * e)
		if m > 1 {
			s.season[t%m] += float64(gamma * e)
		}
	}
	return s
}

// fitModel searches the parameters with the least squared error: a coarse
// grid, then ever finer steps about the best point. beta never exceeds alpha,
// nor gamma the rest up to 1, as the model requires.
func (c *Call) fitModel(y []float64, m int) model {
	try := func(a, b, g float64) model {
		a = max(0.001, min(a, 0.999))
		b = max(0.001, min(b, a))
		if m > 1 {
			g = max(0.001, min(g, 1-a))
		} else {
			g = 0
		}
		return c.run(y, m, a, b, g)
	}
	best := try(0.1, 0.01, 0.1)
	for _, a := range []float64{0.001, 0.25, 0.5, 0.9} {
		for _, b := range []float64{0.001, 0.1, 0.3} {
			for _, g := range []float64{0.001, 0.25, 0.75} {
				if s := try(a, b, g); s.sse < best.sse {
					best = s
				}
				if m <= 1 {
					break
				}
			}
		}
	}
	for step := 0.125; step > 0.0005; {
		improved := false
		for _, d := range [...][3]float64{{1, 0, 0}, {-1, 0, 0}, {0, 1, 0}, {0, -1, 0}, {0, 0, 1}, {0, 0, -1}} {
			s := try(best.alpha+float64(d[0]*step), best.beta+float64(d[1]*step), best.gamma+float64(d[2]*step))
			if s.sse < best.sse {
				best, improved = s, true
			}
		}
		if !improved {
			step /= 2
		}
	}
	return best
}

// ahead is the forecast h steps after the last value, h >= 1.
func (s *model) ahead(h int) float64 {
	f := s.level + float64(float64(h)*s.slope)
	if m := len(s.season); m > 0 {
		f += s.season[(s.n-1+h)%m]
	}
	return f
}

// etsRequest is what the four functions share.
type etsRequest struct {
	series series
	model  model
	period int
}

// options reads the optional numbers of an ETS function, from args[from] on.
func (c *Call) options(args []Value, from int, defaults ...float64) ([]float64, ErrorCode) {
	for i := range defaults {
		if k := from + i; k < len(args) && !args[k].missing {
			f, code := c.Number(c.operand(args[k]))
			if code != 0 {
				return nil, code
			}
			defaults[i] = f
		}
	}
	return defaults, 0
}

// ets reads the history and fits the model. seasonality is 1 to have the
// season found, 0 for none, or its length.
func (c *Call) ets(values, timeline Value, seasonality, completion, aggregation float64) (etsRequest, ErrorCode) {
	var r etsRequest
	var code ErrorCode
	if r.series, code = c.history(values, timeline, completion, aggregation); code != 0 {
		return r, code
	}
	seasonality = math.Trunc(seasonality)
	if seasonality < 0 || seasonality > maxSeason {
		return r, ErrorNum
	}
	switch {
	case seasonality == 1:
		r.period = c.season(r.series.y)
	case seasonality > 1:
		r.period = int(seasonality)
	}
	// Two whole seasons are needed to start.
	if len(r.series.y) < 2*r.period {
		r.period = 0
	}
	r.model = c.fitModel(r.series.y, r.period)
	return r, 0
}

// horizons applies eval to each target time, given as whole and part steps
// after the last value; h is negative for a time within the history.
func (c *Call) horizons(r etsRequest, target Value, eval func(h float64) float64) Value {
	return c.Lift(func(a []Value) Value {
		t, code := c.Number(a[0])
		if code != 0 {
			return ErrorValue(code)
		}
		h := r.series.position(t, c.e.date1904) - float64(len(r.series.y)-1)
		if h < -float64(len(r.series.y)-1)-1e-9 || h > 1e6 {
			return numError
		}
		c.Step(int(max(h, 0)))
		return NumberValue(eval(h))
	}, target)
}

// between interpolates a function of whole steps.
func between(h float64, at func(int) float64) float64 {
	lo := int(h)
	f := h - float64(lo)
	v := at(lo)
	if f > 1e-9 {
		v += float64(f * (at(lo+1) - v))
	}
	return v
}

func forecastETS(c *Call, args []Value) Value {
	o, code := c.options(args, 3, 1, 1, 1)
	if code != 0 {
		return ErrorValue(code)
	}
	r, code := c.ets(args[1], args[2], o[0], o[1], o[2])
	if code != 0 {
		return ErrorValue(code)
	}
	y := r.series.y
	return c.horizons(r, args[0], func(h float64) float64 {
		// A time within the history answers what the history holds there.
		if h < 1e-9 {
			return between(max(float64(len(y)-1)+h, 0), func(k int) float64 { return y[min(k, len(y)-1)] })
		}
		return between(h, func(k int) float64 {
			if k == 0 {
				return y[len(y)-1]
			}
			return r.model.ahead(k)
		})
	})
}

func confidenceETS(c *Call, args []Value) Value {
	o, code := c.options(args, 3, 0.95, 1, 1, 1)
	if code != 0 {
		return ErrorValue(code)
	}
	if o[0] <= 0 || o[0] >= 1 {
		return numError
	}
	r, code := c.ets(args[1], args[2], o[1], o[2], o[3])
	if code != 0 {
		return ErrorValue(code)
	}
	m := &r.model
	variance := 0.0
	if len(m.errors) > 0 {
		variance = m.sse / float64(len(m.errors))
	}
	z := special.NormalInv((1 + o[0]) / 2)
	return c.horizons(r, args[0], func(h float64) float64 {
		h = max(h, 0)
		// The variance of the forecast h steps ahead (chapter 6).
		sum, done := 1.0, 1
		return between(h, func(k int) float64 {
			if k == 0 {
				return 0
			}
			for ; done < k; done++ {
				w := m.alpha + float64(m.beta*float64(done))
				if p := len(m.season); p > 0 && done%p == 0 {
					w += m.gamma
				}
				sum += float64(w * w)
			}
			return float64(z * math.Sqrt(float64(variance*sum)))
		})
	})
}

func seasonalityETS(c *Call, args []Value) Value {
	o, code := c.options(args, 2, 1, 1)
	if code != 0 {
		return ErrorValue(code)
	}
	s, code := c.history(args[0], args[1], o[0], o[1])
	if code != 0 {
		return ErrorValue(code)
	}
	return NumberValue(float64(c.season(s.y)))
}

func statisticETS(c *Call, args []Value) Value {
	o, code := c.options(args, 2, 0, 1, 1, 1)
	if code != 0 {
		return ErrorValue(code)
	}
	kind := math.Trunc(o[0])
	if kind < 1 || kind > 8 {
		return numError
	}
	r, code := c.ets(args[0], args[1], o[1], o[2], o[3])
	if code != 0 {
		return ErrorValue(code)
	}
	m, y := &r.model, r.series.y
	skipped := len(y) - len(m.errors)
	absolute, squared, symmetric := 0.0, 0.0, 0.0
	for i, e := range m.errors {
		actual := y[skipped+i]
		absolute += math.Abs(e)
		squared += float64(e * e)
		if d := math.Abs(actual) + math.Abs(actual-e); d != 0 {
			symmetric += 2 * math.Abs(e) / d
		}
	}
	n := float64(max(len(m.errors), 1))
	switch kind {
	case 1:
		return NumberValue(m.alpha)
	case 2:
		return NumberValue(m.beta)
	case 3:
		return NumberValue(m.gamma)
	case 4: // mean absolute scaled error: against repeating the last value
		naive := 0.0
		for i := 1; i < len(y); i++ {
			naive += math.Abs(y[i] - y[i-1])
		}
		naive /= float64(len(y) - 1)
		if naive == 0 {
			return ErrorValue(ErrorDiv0)
		}
		return NumberValue(absolute / n / naive)
	case 5:
		return NumberValue(symmetric / n)
	case 6:
		return NumberValue(absolute / n)
	case 7:
		return NumberValue(math.Sqrt(squared / n))
	}
	return NumberValue(r.series.step)
}

func init() {
	register(
		Function{Name: "FORECAST.ETS", MinArgs: 3, MaxArgs: 6, Params: []ArgKind{ArgAny, ArgArray, ArgArray, ArgAny}, Eval: forecastETS},
		Function{Name: "FORECAST.ETS.CONFINT", MinArgs: 3, MaxArgs: 7, Params: []ArgKind{ArgAny, ArgArray, ArgArray, ArgAny}, Eval: confidenceETS},
		Function{Name: "FORECAST.ETS.SEASONALITY", MinArgs: 2, MaxArgs: 4, Params: []ArgKind{ArgArray, ArgArray, ArgAny}, Eval: seasonalityETS},
		Function{Name: "FORECAST.ETS.STAT", MinArgs: 3, MaxArgs: 6, Params: []ArgKind{ArgArray, ArgArray, ArgAny}, Eval: statisticETS},
	)
}
