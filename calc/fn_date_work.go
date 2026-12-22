package calc

import (
	"math"
	"slices"
)

// Working days: NETWORKDAYS, WORKDAY and their .INTL forms with a choice of
// weekend.

func init() {
	for _, f := range []struct {
		name     string
		max      int
		intl     bool
		function func(r *argReader, intl bool, holidays Value) float64
	}{
		{"NETWORKDAYS", 3, false, networkDays},
		{"NETWORKDAYS.INTL", 4, true, networkDays},
		{"WORKDAY", 3, false, workDay},
		{"WORKDAY.INTL", 4, true, workDay},
	} {
		register(Function{Name: f.name, MinArgs: 2, MaxArgs: f.max, Params: []ArgKind{ArgAny}, Eval: func(c *Call, args []Value) Value {
			// The holidays are a list; the other arguments are single values,
			// spread over arrays.
			holidays := missingValue
			if len(args) == f.max {
				holidays, args = args[f.max-1], args[:f.max-1]
			}
			return c.liftStrict(args, func(r *argReader) Value {
				n := f.function(r, f.intl, holidays)
				return r.value(n)
			})
		}})
	}
}

// workWeek says which days of the week, from Sunday, are worked, and which
// working days are holidays.
type workWeek struct {
	c    *Call
	work [7]bool
	days int   // working days a week
	off  []int // holidays on working days, in order, each once
}

// weekendOf reads the weekend argument of the .INTL functions: a number from
// the published table, or seven characters from Monday, 1 for a day off.
func (r *argReader) weekendOf(i int, intl bool) (w workWeek) {
	w = workWeek{c: r.c, work: [7]bool{false, true, true, true, true, true, false}, days: 5}
	if !intl || i >= len(r.args) || r.args[i].missing || !r.ok() {
		return w
	}
	if v := r.args[i]; v.kind == KindText {
		if len(v.str) != 7 {
			r.fail(ErrorValueError)
			return w
		}
		w.days = 0
		for k := range 7 {
			switch v.str[k] {
			case '0':
				w.work[(k+1)%7] = true
				w.days++
			case '1':
				w.work[(k+1)%7] = false
			default:
				r.fail(ErrorValueError)
			}
		}
		return w
	}
	n, code := r.c.Number(r.args[i])
	if code != 0 {
		r.fail(code)
		return w
	}
	n = math.Trunc(n)
	var off []int
	switch {
	case n >= 1 && n <= 7: // two days, from Saturday and Sunday on
		off = []int{(int(n) + 5) % 7, (int(n) + 6) % 7}
	case n >= 11 && n <= 17: // one day, from Sunday on
		off = []int{int(n) - 11}
	default:
		r.fail(ErrorNum)
		return w
	}
	w.work = [7]bool{true, true, true, true, true, true, true}
	for _, d := range off {
		w.work[d] = false
	}
	w.days = 7 - len(off)
	return w
}

func (w *workWeek) isWorked(day int) bool { return w.work[w.c.dayOfWeek(day)] }

// holidays reads the list of holidays.
func (r *argReader) holidays(w *workWeek, list Value) {
	if list.missing || !r.ok() {
		return
	}
	add := func(v Value) bool {
		if v.kind == KindBlank {
			return true
		}
		if v.kind == KindBool {
			r.fail(ErrorValueError)
			return false
		}
		f, code := r.c.Number(v)
		if code != 0 {
			r.fail(code)
			return false
		}
		if day := r.serial(f); r.ok() && w.isWorked(day) {
			w.off = append(w.off, day)
		}
		return r.ok()
	}
	r.c.Each(list, add)
	slices.Sort(w.off)
	w.off = slices.Compact(w.off)
}

// count is the number of working days from first to last, both included.
func (w *workWeek) count(first, last int) int {
	if last < first {
		return 0
	}
	w.c.Step(1)
	span := last - first + 1
	n := span / 7 * w.days
	for day := first + span/7*7; day <= last; day++ {
		if w.isWorked(day) {
			n++
		}
	}
	from, _ := slices.BinarySearch(w.off, first)
	to, _ := slices.BinarySearch(w.off, last+1)
	return n - (to - from)
}

func networkDays(r *argReader, intl bool, list Value) float64 {
	// The weekend is looked at before the dates.
	w := r.weekendOf(2, intl)
	start, end := r.day(0), r.day(1)
	r.holidays(&w, list)
	if !r.ok() {
		return 0
	}
	if start > end {
		return -float64(w.count(end, start))
	}
	return float64(w.count(start, end))
}

func workDay(r *argReader, intl bool, list Value) float64 {
	start := r.day(0)
	days := r.whole(1)
	// No days away is the start itself, whatever the weekend.
	if !r.ok() || days == 0 {
		return float64(start)
	}
	// A result that no calendar could hold is reported before the weekend
	// and the holidays are looked at.
	limit := dateSystem(r.c.Date1904()).MaxDay()
	if end := float64(start) + days; end < 0 || end > float64(limit) {
		r.fail(ErrorNum)
		return 0
	}
	w := r.weekendOf(2, intl)
	if r.ok() && w.days == 0 {
		r.fail(ErrorValueError)
	}
	r.holidays(&w, list)
	if !r.ok() {
		return 0
	}
	// The nearest day with that many working days between it and the start,
	// found by halving the range of dates.
	n := math.Abs(days)
	low, high := 1, limit-start
	counted := func(d int) int { return w.count(start+1, start+d) }
	if days < 0 {
		high = start
		counted = func(d int) int { return w.count(start-d, start-1) }
	}
	if n > float64(high) || float64(counted(high)) < n {
		r.fail(ErrorNum)
		return 0
	}
	for low < high {
		if mid := (low + high) / 2; float64(counted(mid)) < n {
			low = mid + 1
		} else {
			high = mid
		}
	}
	if days < 0 {
		return float64(start - low)
	}
	return float64(start + low)
}
