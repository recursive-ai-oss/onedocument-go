package calc

import "math"

func init() {
	register(Function{Name: "RANDARRAY", MaxArgs: 5, Volatile: true, HandlesErrors: true, Eval: randArray})
}

// randArray is RANDARRAY([rows], [columns], [min], [max], [whole_number]). The
// arguments are converted in order, so the first that fails decides the error.
func randArray(c *Call, args []Value) Value {
	n := [4]float64{1, 1, 0, 1}
	for i := range n {
		if i < len(args) && !args[i].missing {
			f, code := c.Number(args[i])
			if code != 0 {
				return ErrorValue(code)
			}
			n[i] = f
		}
	}
	whole, code := flagArgument(args, 4)
	if code != 0 {
		return ErrorValue(code)
	}
	rows, cols := math.Trunc(n[0]), math.Trunc(n[1])
	low, high := n[2], n[3]
	// The sizes are judged before the bounds.
	switch {
	case rows < 0 || cols < 0 || rows > MaxRows || cols > MaxColumns:
		return ErrorValue(ErrorValueError)
	case rows == 0 || cols == 0:
		return ErrorValue(ErrorCalc)
	case low > high || whole && (low != math.Trunc(low) || high != math.Trunc(high)):
		return ErrorValue(ErrorValueError)
	}
	out := c.NewArray(int(rows), int(cols))
	for i := range out.data {
		r := c.Random()
		var v float64
		if whole {
			v = min(low+math.Floor(float64(r*(high-low+1))), high)
		} else {
			// Written so that no step overflows for bounds far apart.
			v = float64(low*(1-r)) + float64(high*r)
		}
		out.data[i] = NumberValue(v)
	}
	return ArrayValue(out)
}
