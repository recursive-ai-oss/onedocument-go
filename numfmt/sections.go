package numfmt

// Section describes one of the parts of a format code that semicolons divide
// (ECMA-376 Part 1, 18.8.30).
type Section struct {
	// Condition is the comparison of a condition such as [>=100]: "<", "<=",
	// "=", "<>", ">=" or ">", and "" without one. Bound is the number compared
	// with.
	Condition string
	Bound     float64
	// Color is the colour the section asks for, or zero.
	Color Color
	// LCID and Calendar are the language identifier and the calendar type of a
	// locale tag such as [$-030411], zero without one.
	LCID     uint16
	Calendar int
	// Date and Time report date codes (years, months, days, eras) and time
	// codes (hours, minutes, seconds, elapsed time).
	Date, Time bool
	// Percent reports a % sign, Grouping a thousands separator, and Fill a *c
	// code.
	Percent, Grouping, Fill bool
}

var conditionSigns = [...]string{cmpLT: "<", cmpLE: "<=", cmpEQ: "=", cmpNE: "<>", cmpGE: ">=", cmpGT: ">"}

// Sections returns the sections of the code in the order written, one to four.
// An empty code has the one section of General.
func (f *Format) Sections() []Section {
	out := make([]Section, len(f.sections))
	for i := range f.sections {
		s := &f.sections[i]
		o := Section{Condition: conditionSigns[s.op], Color: s.color, LCID: s.tag.lcid, Calendar: int(s.tag.calendar),
			Percent: s.percent(), Grouping: s.group, Fill: s.has(tokFill)}
		if s.op != cmpNone {
			o.Bound = s.bound
		}
		if s.kind == kindDate {
			d := s.fields()
			o.Date = d.year || d.month || d.day || s.system == 1
			o.Time = d.time || s.system == 2
		}
		out[i] = o
	}
	return out
}
