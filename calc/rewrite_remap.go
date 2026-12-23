package calc

// RemapRows moves the rows of a sheet in a way a function describes, such as
// when rows are repeated or left out.
type RemapRows struct {
	Sheet string
	// Map returns where the rows from to to (from <= to) are now, and false
	// when nothing is left of them, which makes the reference #REF!. cell is
	// set for a reference to a single cell, of which only the first result is
	// used.
	Map func(from, to int, cell bool) (int, int, bool)
}

// RemapColumns is [RemapRows] for columns.
type RemapColumns struct {
	Sheet string
	Map   func(from, to int, cell bool) (int, int, bool)
}

func (RemapRows) edit()    {}
func (RemapColumns) edit() {}

// remap moves the two ends of a span, which may stand in either order.
func remap(a, b *int, cell bool, to func(int, int, bool) (int, int, bool)) bool {
	lo, hi := a, b
	if *lo > *hi {
		lo, hi = hi, lo
	}
	from, end, ok := to(*lo, *hi, cell)
	if !ok {
		return false
	}
	*lo, *hi = from, end
	if cell {
		*hi = from
	}
	return true
}
