package calc

import "math"

func init() {
	register(Function{Name: "DATE", MinArgs: 3, MaxArgs: 3, Eval: date})
}

// date is DATE(year, month, day). Years below 1900 count from 1900, and month
// and day roll over into the neighbouring years and months.
func date(c *Call, args []Value) Value {
	var n [3]float64
	for i := range n {
		f, code := c.Number(args[i])
		if code != 0 {
			return ErrorValue(code)
		}
		if math.Abs(f) > 1e7 {
			return ErrorValue(ErrorNum)
		}
		n[i] = math.Floor(f)
	}
	y := int(n[0])
	if y < 1900 {
		y += 1900
	}
	// The month, after rolling over, must be one the date system has.
	first := 1900
	if c.Date1904() {
		first = 1904
	}
	if year := y + floorDiv(int(n[1])-1, 12); y < 0 || y > 9999 || year < first || year > 9999 {
		return ErrorValue(ErrorNum)
	}
	serial, ok := dateSerial(y, int(n[1]), int(n[2]), c.Date1904())
	if !ok {
		return ErrorValue(ErrorNum)
	}
	return NumberValue(serial)
}
